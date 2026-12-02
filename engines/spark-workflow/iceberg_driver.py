"""Fixed snapshot reader in the execution-owned Spark JVM."""
import json
import os
from pathlib import Path
import shlex
import sys
import time


def snapshot_page(spark, lease, offset, limit):
    from pyspark.sql import DataFrame
    from pyspark.sql.functions import col
    from pyspark.sql.types import StructType
    from query_driver import result_schema, result_value

    iceberg = spark._jvm.org.apache.iceberg
    io = iceberg.aws.s3.S3FileIO()
    scheme = 'https://' if lease['tls'] else 'http://'
    io.initialize({'client.region': lease['region'], 's3.endpoint': scheme + lease['endpoint'],
                   's3.path-style-access': 'true', 's3.access-key-id': lease['access_key'],
                   's3.secret-access-key': lease['secret_key'], 's3.session-token': lease['session_token']})
    try:
        ops = iceberg.StaticTableOperations(lease['version']['metadata_location'], io)
        if ops.current().uuid() != lease['table_uuid']:
            raise ValueError('table changed')
        table = iceberg.BaseTable(ops, 'selected')
        snapshot = int(lease['version']['snapshot_id'])
        if snapshot == -1:
            if table.currentSnapshot() is not None:
                raise ValueError('expected an empty table')
            schema = iceberg.spark.SparkSchemaUtil.convert(table.schema())
            frame = spark.createDataFrame([], StructType.fromJson(json.loads(schema.json())))
        else:
            data = iceberg.spark.SparkTableUtil.loadTable(spark._jsparkSession, table, snapshot)
            frame = DataFrame(data, spark)
        columns, fields = result_schema(frame.schema)
        order = [col('`' + name.replace('`', '``') + '`') for name in columns]
        rows = frame.orderBy(*order).offset(offset).limit(limit + 1).collect()
        values = [{field['name']: result_value(field, row[i]) for i, field in enumerate(fields)}
                  for row in rows[:limit]]
        return {'table_uuid': lease['table_uuid'], 'version': lease['version'], 'has_more': len(rows) > limit,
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
