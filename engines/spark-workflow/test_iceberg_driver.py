"""Spark selection gates without JVM. The real static table reader is exercised in Iceberg T2."""
import unittest
from unittest.mock import Mock, call, patch
from decimal import Decimal

from pyspark.sql import types

from iceberg_driver import _filtered_frame, _projection, decimal_mean, snapshot_page


def native(field_id, name, kind='STRING'):
    column = Mock()
    column.fieldId.return_value = field_id
    column.name.return_value = name
    column.isOptional.return_value = True
    column.type.return_value.typeId.return_value.name.return_value = kind
    return column


class IcebergDriverTest(unittest.TestCase):
    def setUp(self):
        self.station = dict(table_uuid='table', field_id=1, name='station', type='string', nullable=True)
        self.quality = dict(self.station, field_id=2, name='quality')
        self.lease = dict(table_uuid='table', tls=True, endpoint='storage', region='test',
                          access_key='', secret_key='', session_token='',
                          version={'snapshot_id': '9007199254740993', 'metadata_location': 'fixed'},
                          explicit_projection=True,
                          field_selection=[dict(self.quality, alias='metric.x'), self.station])
        self.metadata = Mock()
        self.metadata.formatVersion.return_value = 2
        self.metadata.uuid.return_value = 'table'
        self.metadata.metadataFileLocation.return_value = 'fixed'
        self.metadata.currentSnapshot.return_value.snapshotId.return_value = 9007199254740993
        self.columns = self.metadata.schema.return_value.columns
        self.columns.return_value = [native(1, 'old.site'), native(2, 'quality'), native(3, 'private')]

    def test_filter_resolves_hidden_source_and_keeps_literal_separate(self):
        frame, column = Mock(), Mock()
        value = "x' OR TRUE --"
        field = dict(self.station, name='renamed')
        condition = dict(field=field, terms=[dict(op='eq', value=dict(type='string', text=value))])
        lease = dict(self.lease, filter={'groups': [condition]})
        for invalid in (condition, {}, {'groups': []}, {'groups': [condition, condition]}):
            with self.assertRaises(ValueError):
                _filtered_frame(frame, self.metadata, dict(lease, filter=invalid), column)
        frame.filter.assert_not_called()
        with patch('pyspark.sql.functions.lit') as lit:
            _filtered_frame(frame, self.metadata, lease, column)
            column.assert_called_once_with('old.site')
            lit.assert_called_once_with(value)
            frame.filter.assert_called_once()
        for bad in (dict(condition, field=dict(field, field_id=9)), dict(condition, field=dict(field, nullable=False)),
                    dict(condition, terms=[dict(op='lt', value=dict(type='string', text='x'))]),
                    dict(condition, terms=[dict(op='eq', value=dict(type='int', text='1'))]),
                    dict(condition, terms=[dict(op='not_null'), dict(op='is_null')])):
            with self.assertRaises(ValueError):
                _filtered_frame(frame, self.metadata, dict(lease, filter={'groups': [bad]}), column)
        frame.filter.assert_called_once()

    def test_decimal_mean_requires_the_frozen_scale(self):
        self.assertEqual(decimal_mean(Decimal('1.23'), 2, 5, 2), '0.615000000000000000')
        self.assertIsNone(decimal_mean(None, 0, 5, 2))
        for value, scale in ((Decimal('1.230'), 2), (Decimal('1.2'), 2),
                             (Decimal('NaN'), 2), (Decimal('Infinity'), 2)):
            with self.subTest(value=value, scale=scale), self.assertRaises(ValueError):
                decimal_mean(value, 1, 5, scale)
        for bad_scale in (-1, 19):
            with self.subTest(scale=bad_scale), self.assertRaises(ValueError):
                decimal_mean(Decimal('1.23'), 1, 5, bad_scale)

    def test_hidden_null_check_must_not_bypass_the_second_group(self):
        first = dict(field=self.quality, terms=[dict(op='not_null')])
        second = dict(field=dict(self.station, field_id=3, name='private'), terms=[dict(op='is_null')])
        frame, column = Mock(), Mock()
        for field in (dict(second['field'], field_id=4), dict(second['field'], nullable=False),
                      dict(second['field'], type='int'), dict(second['field'], table_uuid='other')):
            with self.assertRaises(ValueError):
                _filtered_frame(frame, self.metadata, dict(self.lease, filter={'groups': [first, dict(second, field=field)]}), column)
        frame.filter.assert_not_called()
        column.assert_not_called()

    def test_selection_before_sort_and_collect_including_empty_page(self):
        spark = Mock()
        ops = spark._jvm.org.apache.iceberg.StaticTableOperations.return_value
        ops.current.return_value = self.metadata
        with patch('iceberg_driver._pinned_frame') as load, patch('pyspark.sql.functions.col') as col:
            projected = load.return_value.select.return_value
            projected.schema = types.StructType([types.StructField(n, types.StringType())
                                                 for n in ('metric.x', 'station')])
            collect = projected.orderBy.return_value.offset.return_value.limit.return_value.collect
            collect.side_effect = [[('Q', 'A'), ('R', 'B')], []]
            page = snapshot_page(spark, self.lease, 0, 1)
            self.assertTrue(page['has_more'])
            self.assertEqual(page['query']['rows'], [{'metric.x': 'Q', 'station': 'A'}])
            self.assertEqual(col.call_args_list, [call('`quality`'), call('`old.site`'),
                                                  call('`metric.x`'), call('`station`')])
            self.assertEqual(col.return_value.asc_nulls_last.call_count, 2)
            projected.orderBy.assert_called_once_with(*[col.return_value.asc_nulls_last.return_value] * 2)
            self.assertEqual(col.return_value.alias.call_args_list, [call('metric.x'), call('station')])
            self.assertEqual([f['iceberg'] for f in page['query']['fields']],
                             [{'table_uuid': 'table', 'field_id': i} for i in (2, 1)])
            empty = snapshot_page(spark, self.lease, 2, 1)
            self.assertEqual(empty['query'], dict(page['query'], rows=[]))
            self.assertFalse(empty['has_more'])

    def test_empty_table_and_wildcard_use_pinned_schema(self):
        self.columns.return_value = [native(1, 'old.site'), native(2, 'quality')]
        self.metadata.currentSnapshot.return_value = None
        lease = dict(self.lease, explicit_projection=False, field_selection=[self.station, self.quality],
                     version=dict(self.lease['version'], snapshot_id='-1'))
        projection = _projection(self.metadata, lease)
        self.assertEqual([label for _, label, _ in projection], ['old.site', 'quality'])
        for selection in ([self.station], [self.quality, self.station], [self.station, dict(self.quality, alias='q')]):
            with self.assertRaises(ValueError):
                _projection(self.metadata, dict(lease, field_selection=selection))
        with self.assertRaises(ValueError):
            _projection(self.metadata, self.lease)

    def test_reject_stale_snapshot_or_identity_and_ambiguous_selections(self):
        for key, value in (('snapshot_id', '9007199254740992'), ('snapshot_id', '-1'), ('metadata_location', 'other')):
            with self.assertRaises(ValueError):
                _projection(self.metadata, dict(self.lease, version=dict(self.lease['version'], **{key: value})))
        with self.assertRaises(ValueError):
            _projection(self.metadata, dict(self.lease, table_uuid='other'))
        for change in (dict(table_uuid='other'), dict(field_id=99), dict(field_id=True),
                       dict(type='bigint'), dict(nullable=False), dict(name='PRIVATE'), dict(alias='   ')):
            with self.subTest(change=change), self.assertRaises(ValueError):
                bad = dict(self.station, **change)
                _projection(self.metadata, dict(self.lease, field_selection=[bad]))
        for selection in ([], [self.station] * 2, [self.station, dict(self.quality, alias='STATION')],
                          [self.station, dict(self.quality, name='STATION', alias='other')]):
            with self.assertRaises(ValueError):
                _projection(self.metadata, dict(self.lease, field_selection=selection))
        for schema in ([native(4, 'station'), native(2, 'quality')],
                       [native(1, 'quality'), native(2, 'station')],
                       [native(1, 'station'), native(2, 'quality'), native(3, 'STATION')]):
            self.columns.return_value = schema
            with self.assertRaises(ValueError):
                _projection(self.metadata, self.lease)

    def test_date_null_filter_is_safe_and_uses_frozen_identity(self):
        frame, column = Mock(), Mock()
        date = dict(self.station, field_id=4, name='day', type='date')
        self.columns.return_value = [native(1, 'old.site'), native(2, 'quality'), native(3, 'private'), native(4, 'day', 'DATE')]
        null_filter = dict(self.lease, filter={'groups': [dict(field=date, terms=[dict(op='is_null')])]})
        _filtered_frame(frame, self.metadata, null_filter, column)
        column.assert_called_once_with('day')
        column.return_value.isNull.assert_called_once_with()
        frame.filter.assert_called_once()

    def test_decimal_null_filter_is_safe_but_value_comparison_is_not(self):
        amount = native(4, 'amount', 'DECIMAL')
        amount.type.return_value.precision.return_value = 19
        amount.type.return_value.scale.return_value = 2
        self.columns.return_value.append(amount)
        field = dict(self.station, field_id=4, name='amount', type='decimal',
                     decimal={'precision': 19, 'scale': 2})

        def filtered(term, frozen=field):
            group = dict(field=frozen, terms=[term])
            return dict(self.lease, filter={'groups': [group]})

        for op, method in (('is_null', 'isNull'), ('not_null', 'isNotNull')):
            with self.subTest(op=op):
                frame, column = Mock(), Mock()
                with patch('pyspark.sql.functions.lit') as lit:
                    _, applied = _filtered_frame(frame, self.metadata, filtered(dict(op=op)), column)
                column.assert_called_once_with('amount')
                predicate = getattr(column.return_value, method)
                predicate.assert_called_once_with()
                frame.filter.assert_called_once_with(predicate.return_value)
                lit.assert_not_called()
                self.assertEqual(applied, [{'field_id': 4, 'ops': [op]}])

        frame, column = Mock(), Mock()
        comparison = filtered(dict(op='eq', value=dict(type='decimal', text='0')))
        with self.assertRaisesRegex(ValueError, 'unsupported Iceberg filter type'):
            _filtered_frame(frame, self.metadata, comparison, column)
        frame.filter.assert_not_called()

        for change in (dict(field_id=1, name='old.site'), dict(decimal={'precision': 20, 'scale': 2}),
                       dict(decimal={'precision': 19, 'scale': 3})):
            with self.subTest(change=change):
                column = Mock()
                stale = filtered(dict(op='is_null'), dict(field, **change))
                with self.assertRaisesRegex(ValueError, 'Iceberg field changed'):
                    _filtered_frame(frame, self.metadata, stale, column)
                column.assert_not_called()
                frame.filter.assert_not_called()
