"""Fixed snapshot reader in the execution-owned Spark JVM."""
import json
import os
import operator
import re
from pathlib import Path
import shlex
import sys
import time


# Native Iceberg types, before Spark converts e.g. UUID to string.
_FIELD_TYPES = {
    'BOOLEAN': 'bool', 'INTEGER': 'int', 'LONG': 'bigint', 'FLOAT': 'float', 'DOUBLE': 'double',
    'DECIMAL': 'decimal', 'DATE': 'date', 'TIMESTAMP': 'timestamp', 'STRING': 'string',
    'UUID': 'uuid', 'BINARY': 'bytes', 'FIXED': 'bytes', 'LIST': 'array', 'STRUCT': 'json',
}

INTEGER_STATS = "integer-stats/v1"
DECIMAL_STATS = "decimal-stats/v1"


def _name(value):
    if not isinstance(value, str) or not value.strip() or '\x00' in value:
        raise ValueError('invalid Iceberg field name')
    return value.lower()


def _decimal_identity(field):
    if field['type'] != 'decimal':
        return 'decimal' not in field
    pair = field.get('decimal')
    if not isinstance(pair, dict) or set(pair) != {"precision", "scale"}:
        return False
    p, s = pair.get('precision'), pair.get('scale')
    return type(p) is int and type(s) is int and 0 <= s <= p and 1 <= p <= 38


def lease_fields(lease):
    selection = lease.get('field_selection')
    explicit = lease.get('explicit_projection', False)
    if not isinstance(selection, list) or not selection or type(explicit) is not bool:
        raise ValueError('invalid Iceberg field selection')
    ids, names, outputs = set(), set(), set()
    for field in selection:
        field_id = field['field_id']
        name = _name(field['name'])
        alias = field.get('alias', '')
        output = name if alias == '' else _name(alias)
        if (not lease['table_uuid'] or field['table_uuid'] != lease['table_uuid']
                or type(field_id) is not int or field_id <= 0 or field_id in ids
                or type(field['nullable']) is not bool or field['type'] not in _FIELD_TYPES.values()
                or not _decimal_identity(field) or name in names or output in outputs or alias and (not explicit or alias == field['name'])):
            raise ValueError('invalid Iceberg field selection')
        ids.add(field_id)
        names.add(name)
        outputs.add(output)
    return selection


def _native_schema(metadata, lease):
    snapshot = metadata.currentSnapshot()
    version = lease['version']
    if (metadata.formatVersion() != 2 or metadata.uuid() != lease['table_uuid']
            or metadata.metadataFileLocation() != version['metadata_location']
            or ('-1' if snapshot is None else str(snapshot.snapshotId())) != version['snapshot_id']):
        raise ValueError('Iceberg table or snapshot changed')
    by_id, by_name = {}, {}
    for source in metadata.schema().columns():
        field_id, name = source.fieldId(), _name(source.name())
        if field_id <= 0 or field_id in by_id or name in by_name:
            raise ValueError('ambiguous Iceberg schema')
        by_id[field_id], by_name[name] = source, field_id
    if not by_id:
        raise ValueError('missing Iceberg schema')
    return by_id, by_name


def _projection(metadata, lease):
    by_id, by_name = _native_schema(metadata, lease)
    selection = lease_fields(lease)
    explicit = lease.get('explicit_projection', False)
    if not explicit and list(by_id) != [field['field_id'] for field in selection]:
        raise ValueError('Iceberg schema changed')
    projection = []
    for field in selection:
        field_id = field['field_id']
        source = by_id.get(field_id)
        if (source is None or by_name.get(_name(field['name']), field_id) != field_id
                or source.isOptional() != field['nullable']
                or _FIELD_TYPES.get(source.type().typeId().name()) != field['type']
                or field['type'] == 'decimal' and field['decimal'] != {
                    'precision': source.type().precision(), 'scale': source.type().scale()}):
            raise ValueError('Iceberg field changed')
        output = (field.get('alias') or field['name']) if explicit else source.name()
        projection.append((source.name(), output, field))
    return projection


def _filtered_frame(frame, metadata, lease, column):
    from pyspark.sql.functions import lit

    predicate = lease['filter']
    if (not isinstance(predicate, dict) or set(predicate) != {'groups'}
            or not isinstance(predicate['groups'], list) or not predicate['groups']):
        raise ValueError('invalid Iceberg filter groups')
    groups = predicate['groups']
    fields = []
    for group in groups:
        if (not isinstance(group, dict) or set(group) != {'field', 'terms'}
                or not isinstance(group['field'], dict) or 'alias' in group['field']
                or not isinstance(group['terms'], list) or len(group['terms']) not in (1, 2)):
            raise ValueError('invalid Iceberg filter group')
        fields.append(group['field'])
    # Resolve all dependencies against one native schema before building a predicate.
    resolved = _projection(metadata, dict(lease, explicit_projection=True, field_selection=fields))
    predicates, applied = [], []
    for (name, _, field), group in zip(resolved, groups):
        ops = []
        for op, expr in _comparisons(column(name), field['type'], group['terms'], lit):
            predicates.append(expr)
            ops.append(op)
        applied.append({'field_id': field['field_id'], 'ops': ops})
    # Keep the JVM expression tree shallow even for wide tables.
    while len(predicates) > 1:
        predicates = [a & b for a, b in zip(predicates[::2], predicates[1::2])] + (
            predicates[-1:] if len(predicates) % 2 else [])
    return frame.filter(predicates[0]), applied


def _comparisons(col, kind, terms, lit):
    # NULL predicates do not coerce a value and remain valid for frozen
    # Decimal fields. Value comparisons keep the primitive-only contract.
    if len(terms) == 1 and terms[0].get('op') in ('is_null', 'not_null'):
        term = terms[0]
        if set(term) != {'op'}:
            raise ValueError('invalid null predicate')
        yield term['op'], col.isNull() if term['op'] == 'is_null' else col.isNotNull()
        return
    if kind not in ('string', 'int', 'bigint', 'bool'):
        raise ValueError('unsupported Iceberg filter type')
    ops = {'eq': operator.eq, 'ne': operator.ne, 'lt': operator.lt, 'le': operator.le,
           'gt': operator.gt, 'ge': operator.ge}
    bounds = set()
    for term in terms:
        op = term['op']
        if op in ('is_null', 'not_null'):
            if len(terms) != 1 or set(term) != {'op'}:
                raise ValueError('invalid null predicate')
            yield op, col.isNull() if op == 'is_null' else col.isNotNull()
            return
        if op not in ops or set(term) != {'op', 'value'}:
            raise ValueError('invalid comparison')
        if op in ('eq', 'ne'):
            if len(terms) != 1:
                raise ValueError('unexpected equality in range')
        else:
            side = op[0]
            if side in bounds or kind not in ('int', 'bigint'):
                raise ValueError('invalid interval')
            bounds.add(side)
        value = term['value']
        text = value['text']
        if (value != {'type': kind, 'text': text} or not isinstance(text, str)
                or '\\' in text or '\x00' in text):
            raise ValueError('invalid literal')
        if kind in ('int', 'bigint'):
            bound = 1 << (31 if kind == 'int' else 63)
            if not re.fullmatch(r'0|-?[1-9][0-9]{0,18}', text) or not -bound <= int(text) < bound:
                raise ValueError('invalid integer')
            text = int(text)
        elif kind == 'bool':
            if text not in ('true', 'false'):
                raise ValueError('invalid boolean')
            text = text == 'true'
        yield op, ops[op](col, lit(text).cast('boolean' if kind == 'bool' else kind))


def _pinned_frame(spark, iceberg, ops):
    from pyspark.sql import DataFrame
    from pyspark.sql.types import StructType

    table = iceberg.BaseTable(ops, 'selected')
    if table.currentSnapshot() is None:
        schema = iceberg.spark.SparkSchemaUtil.convert(table.schema())
        return spark.createDataFrame([], StructType.fromJson(json.loads(schema.json())))
    # The static metadata file already pins the snapshot. SparkTableUtil.loadTable
    # with a snapshot ID would roll back schema-only commits such as a rename.
    sql = spark._jvm.org.apache.spark.sql
    empty = spark._jvm.scala.Option.empty()
    relation = sql.execution.datasources.v2.DataSourceV2Relation.create(
        iceberg.spark.source.SparkTable(table, False), empty, empty)
    return DataFrame(sql.Dataset.ofRows(spark._jsparkSession, relation), spark)


def lease_keys(lease, limit):
    plan = lease['aggregate']
    if 'keys' not in plan:
        if limit != 1 or 'group_limit' in lease:
            raise ValueError('invalid global aggregate page')
        return []
    if type(lease.get('group_limit')) is not int or limit != lease['group_limit'] or not 1 <= limit <= 2000:
        raise ValueError('invalid Iceberg group limit')
    keys = lease_fields(dict(lease, field_selection=plan['keys'], explicit_projection=False))
    if any('alias' in key or key['type'] not in ('string', 'int', 'bigint', 'bool') for key in keys):
        raise ValueError('invalid Iceberg group key')
    return keys


INTEGER_STATS = "integer-stats/v1"


def add_manifest_rows(bound, n):
    if type(n) is not int or not 0 <= n <= 2**63 - 1 - bound:
        raise ValueError("unproven input size")
    return bound + n


def integer_mean(total, n, bound, kind):
    from decimal import Decimal

    if type(n) is not int or not 0 <= n <= bound or (total is None) != (n == 0):
        raise ValueError("inconsistent non-null count")
    if n == 0:
        return None
    if not isinstance(total, Decimal) or not total.is_finite() or total.as_tuple().exponent != 0:
        raise ValueError("inexact sum")
    s = int(total)
    half = {'int': 2**31, 'bigint': 2**63}[kind]
    if not -half*n <= s <= (half-1)*n:
        raise ValueError("integer accumulator out of range")
    q, r = divmod(abs(s) * 10**18, n)
    if 2*r >= n:
        q += 1
    whole, fraction = divmod(q, 10**18)
    sign = "-" if s < 0 and q else ""
    return f"{sign}{whole}.{fraction:018d}"


def decimal_mean(total, n, bound, scale):
    from decimal import Decimal
    if (type(n) is not int or not 0 <= n <= bound or type(scale) is not int
            or not 0 <= scale <= 18 or (total is None) != (n == 0)):
        raise ValueError("inconsistent non-null count")
    if n == 0:
        return None
    # Spark's cast is part of the frozen source contract. Reject a value whose
    # exponent does not retain that exact Decimal scale instead of letting
    # int(total.scaleb(scale)) truncate hidden fractional digits.
    if (not isinstance(total, Decimal) or not total.is_finite()
            or total.as_tuple().exponent != -scale):
        raise ValueError("inexact Decimal sum")
    coefficient = int(total.scaleb(scale))
    q, r = divmod(abs(coefficient) * 10 ** (18 - scale), n)
    if 2 * r >= n:
        q += 1
    whole, fraction = divmod(q, 10 ** 18)
    sign = "-" if coefficient < 0 and q else ""
    return f"{sign}{whole}.{fraction:018d}"


def snapshot_upper(metadata, io):
    snapshot = metadata.currentSnapshot()
    if snapshot is None:
        return 0
    bound = 0
    for manifest in snapshot.dataManifests(io):
        for n in (manifest.addedRowsCount(), manifest.existingRowsCount()):
            bound = add_manifest_rows(bound, n)
    return bound


def lease_measures(lease):
    plan = lease['aggregate']
    if (lease.get('field_selection') is not None or lease.get('explicit_projection', False) is not False
            or not isinstance(plan, dict) or (set(plan) - {'integer_stats', 'decimal_stats'}) not in ({'measures'}, {'measures', 'keys'})
            or not isinstance(plan['measures'], list) or not plan['measures']):
        raise ValueError('invalid Iceberg aggregate')
    aliases, args = set(), {}
    for m in plan['measures']:
        alias = _name(m['alias']).casefold()
        if alias in aliases:
            raise ValueError('ambiguous aggregate alias')
        aliases.add(alias)
        if m['op'] == 'count_rows' and set(m) == {'op', 'alias'}:
            continue
        if set(m) != {'op', 'field', 'alias'}:
            raise ValueError('invalid aggregate argument')
        field = m['field']
        if ('alias' in field or m['op'] not in ('min', 'max', 'count_value', 'sum', 'avg')
                or field['type'] not in ('int', 'bigint', 'decimal') and not (
                    m['op'] == 'count_value' and field['type'] in ('bool', 'string'))
                or field['type'] == 'decimal' and (field.get('decimal', {}).get('precision', 0) > 19 or field.get('decimal', {}).get('scale', 99) > 18)
                or args.setdefault(field['field_id'], field) != field):
            raise ValueError('invalid aggregate function or field')
    numeric = [m for m in plan['measures'] if m['op'] in ('sum', 'avg')]
    decimal = [m for m in numeric if m.get('field', {}).get('type') == 'decimal']
    integer = [m for m in numeric if m.get('field', {}).get('type') != 'decimal']
    if decimal and integer:
        raise ValueError('mixed integer and Decimal statistics')
    if decimal and (plan.get('decimal_stats') != DECIMAL_STATS or 'integer_stats' in plan):
        raise ValueError('unsupported Decimal stats rule')
    if integer and (plan.get('integer_stats') != INTEGER_STATS or 'decimal_stats' in plan):
        raise ValueError('unsupported integer stats rule')
    if not numeric and ('integer_stats' in plan or 'decimal_stats' in plan):
        raise ValueError('unexpected integer stats rule')
    return plan['measures'], list(args.values())


def _aggregate_page(frame, metadata, lease, column, keys, bound):
    from pyspark.sql import functions as F
    from query_driver import result_schema, result_value

    measures, args = lease_measures(lease)
    physical, native = _native_schema(metadata, lease)
    if bound is not None and 'integer_stats' in lease.get('aggregate', {}) and any(f.type().typeId().name() == 'DECIMAL' for f in physical.values()):
        raise ValueError('integer statistics exclude Decimal schemas')
    names = {name.casefold() for name in native}
    resolved = _projection(metadata, dict(lease, explicit_projection=True, field_selection=args)) if args else []
    sources = {f['field_id']: source for source, _, f in resolved}
    expressions, receipts = [], []
    for measure in measures:
        alias = measure['alias']
        if alias.lower().casefold() in names:
            raise ValueError('aggregate shadows native field')
        if measure['op'] == 'count_rows':
            expr, receipt = F.count(F.lit(1)), {'op': 'count_rows'}
        else:
            field_id = measure['field']['field_id']
            op = measure['op']
            source = column(sources[field_id])
            receipt = {'op': op, 'field_id': field_id}
            if op in ('sum', 'avg'):
                field = measure['field']
                scale = field.get('decimal', {}).get('scale', 0) if field['type'] == 'decimal' else 0
                expr = F.struct(F.sum(source.cast(f'decimal(38,{scale})')).alias('total'), F.count(source).alias('n'))
                receipt['decimal_stats' if field['type'] == 'decimal' else 'integer_stats'] = DECIMAL_STATS if field['type'] == 'decimal' else INTEGER_STATS
            else:
                expr = {'count_value': F.count, 'min': F.min, 'max': F.max}[op](source)
        expressions.append(expr.alias(alias))
        receipts.append(dict(receipt, alias=alias))
    key_columns, key_ids = [], []
    if keys:
        for name, _, field in _projection(metadata, dict(lease, explicit_projection=True, field_selection=keys)):
            if name != field['name']:
                raise ValueError('Iceberg grouping column changed')
            key_columns.append(column(name))
            key_ids.append(field['field_id'])
        result = frame.groupBy(*key_columns).agg(*expressions)
        # Limit the final sorted groups, never the source rows.
        result = result.orderBy(*(c.asc_nulls_last() for c in key_columns)).limit(lease['group_limit'] + 1)
    else:
        result = frame.agg(*expressions)
    columns, fields = result_schema(result.schema)
    if columns != [k['name'] for k in keys] + [m['alias'] for m in measures]:
        raise ValueError('unexpected aggregate columns')
    for field, key in zip(fields, keys):
        if field['type'] != key['type']:
            raise ValueError('unexpected grouping column type')
        field.update(nullable=key['nullable'], iceberg={'table_uuid': lease['table_uuid'], 'field_id': key['field_id']})
    numeric = {}
    for i, m in enumerate(measures, len(keys)):
        if m['op'] in ('sum', 'avg'):
            expected_scale = m['field'].get('decimal', {}).get('scale', 0) if m['field']['type'] == 'decimal' else 0
            if result.schema[i].dataType.simpleString() != f'struct<total:decimal(38,{expected_scale}),n:bigint>':
                raise ValueError('unexpected accumulator type')
            scale = 18 if m['op'] == 'avg' else expected_scale
            fields[i] = dict(name=m['alias'], type='decimal', precision=38, scale=scale,
                             ordinal_position=i+1, nullable=True, native_type=f'decimal(38,{scale})')
            numeric[i] = bound
    rows = result.collect()
    if (not keys and len(rows) != 1) or (keys and len(rows) > lease['group_limit']):
        raise ValueError('unexpected aggregate row count')
    values = []
    for row in rows:
        output = {}
        for i, field in enumerate(fields):
            if i in numeric:
                total, count = row[i]
                measure = measures[i-len(keys)]
                if measure['field']['type'] == 'decimal':
                    mean = decimal_mean(total, count, numeric[i], measure['field']['decimal']['scale'])
                else:
                    mean = integer_mean(total, count, numeric[i], measure['field']['type'])
                numeric[i] -= count
                value = mean if measure['op'] == 'avg' or total is None else (format(total, f".{measure['field']['decimal']['scale']}f") if measure['field']['type'] == 'decimal' else str(int(total)))
            else:
                value = result_value(field, row[i])
            output[field['name']] = value
        values.append(output)
    return {'applied_measures': receipts, 'has_more': False,
            **({'applied_keys': key_ids} if keys else {}),
            'query': {'fields': fields, 'columns': columns, 'rows': values}}


def snapshot_page(spark, lease, offset, limit):
    from pyspark.sql.functions import col
    from query_driver import result_schema, result_value

    iceberg = spark._jvm.org.apache.iceberg
    io = iceberg.aws.s3.S3FileIO()
    scheme = 'https://' if lease['tls'] else 'http://'
    io.initialize({'client.region': lease['region'], 's3.endpoint': scheme + lease['endpoint'],
                   's3.path-style-access': 'true', 's3.access-key-id': lease['access_key'],
                   's3.secret-access-key': lease['secret_key'], 's3.session-token': lease['session_token']})
    try:
        ops = iceberg.StaticTableOperations(lease['version']['metadata_location'], io)
        metadata = ops.current()
        bound = None
        if 'aggregate' in lease:
            lease_measures(lease)
            if 'integer_stats' in lease['aggregate'] or 'decimal_stats' in lease['aggregate']:
                _native_schema(metadata, lease)
                bound = snapshot_upper(metadata, io)
                spark = spark.newSession()
                spark.conf.set('spark.sql.ansi.enabled', 'true')
                if spark.conf.get('spark.sql.ansi.enabled') != 'true':
                    raise ValueError('ANSI arithmetic required')
            keys = lease_keys(lease, limit)
            if offset != 0:
                raise ValueError('invalid aggregate page')
        else:
            projection = _projection(metadata, lease)
        frame = _pinned_frame(spark, iceberg, ops)

        def column(name):
            return col('`' + name.replace('`', '``') + '`')

        applied = []
        if 'filter' in lease:
            frame, applied = _filtered_frame(frame, metadata, lease, column)

        if 'aggregate' in lease:
            return {'table_uuid': lease['table_uuid'], 'version': lease['version'],
                    **({'applied_groups': applied} if applied else {}),
                    **_aggregate_page(frame, metadata, lease, column, keys, bound)}

        # Select before sorting or collecting. Both column references and
        # aliases are literal identifiers, never SQL or nested-field expressions.
        frame = frame.select(*(column(source).alias(output) for source, output, _ in projection))
        columns, fields = result_schema(frame.schema)
        if columns != [output for _, output, _ in projection]:
            raise ValueError('unexpected Spark projection')
        for result, (_, _, field) in zip(fields, projection):
            if result['type'] != ('string' if field['type'] == 'uuid' else field['type']):
                raise ValueError('unexpected Spark field type')
            # Spark may widen nullability while resolving a DataSourceV2Relation.
            result.update(type=field['type'], nullable=field['nullable'],
                          iceberg={'table_uuid': lease['table_uuid'], 'field_id': field['field_id']})
        order = [column(name).asc_nulls_last() for name in columns]
        rows = frame.orderBy(*order).offset(offset).limit(limit + 1).collect()
        values = [{field['name']: result_value(field, row[i]) for i, field in enumerate(fields)}
                  for row in rows[:limit]]
        return {**({'applied_groups': applied} if applied else {}),
                'table_uuid': lease['table_uuid'], 'version': lease['version'], 'has_more': len(rows) > limit,
                'query': {'fields': fields, 'columns': columns, 'rows': values}}
    finally:
        io.close()


def main():
    from pyspark.sql import SparkSession
    from spark_dependencies import ensure_iceberg_jars

    body = json.load(sys.stdin)
    os.environ['TZ'] = 'UTC'
    time.tzset()
    os.environ['PYSPARK_SUBMIT_ARGS'] = shlex.join(['--jars', ','.join(map(str, ensure_iceberg_jars())), 'pyspark-shell'])
    spark = (SparkSession.builder.appName('ADDP Iceberg table read').master(body['master'])
             .config('spark.driver.host', body['driver_host']).config('spark.driver.bindAddress', '0.0.0.0')
             .config('spark.ui.enabled', 'false').config('spark.eventLog.enabled', 'false')
             .config('spark.sql.caseSensitive', 'true').config('spark.sql.session.timeZone', 'UTC')
             .config('spark.driver.maxResultSize', '4m').config('spark.cores.max', '2').getOrCreate())
    try:
        result = snapshot_page(spark, body['lease'], body['offset'], body['limit'])
        Path(sys.argv[1]).write_text(json.dumps(result, allow_nan=False), encoding='utf-8')
    finally:
        spark.stop()


if __name__ == '__main__':
    main()
