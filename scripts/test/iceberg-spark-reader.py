import uuid
import json
import os
import sys
from pathlib import Path
from pyspark.sql import SparkSession


def verify_decimal_stats(spark, lease):
    from decimal import Decimal, localcontext, ROUND_HALF_UP
    from iceberg_driver import _pinned_frame, _projection, snapshot_page, snapshot_upper
    from pyspark.sql import functions as f

    session = spark.newSession()
    session.conf.set("spark.sql.ansi.enabled", "true")
    assert session.conf.get("spark.sql.ansi.enabled") == "true"
    page = snapshot_page(session, lease, 0, 6)
    assert len(page["query"]["rows"]) == 6 and not page["has_more"]
    iceberg = session._jvm.org.apache.iceberg
    io = iceberg.aws.s3.S3FileIO()
    io.initialize({"client.region": lease["region"], "s3.endpoint": "http://" + lease["endpoint"],
                   "s3.path-style-access": "true", "s3.access-key-id": lease["access_key"],
                   "s3.secret-access-key": lease["secret_key"], "s3.session-token": lease["session_token"]})
    try:
        ops = iceberg.StaticTableOperations(lease["version"]["metadata_location"], io)
        assert snapshot_upper(ops.current(), io) == 6
        for key, value in (("precision", 20), ("scale", 3)):
            changed = list(lease["field_selection"])
            changed[1] = dict(changed[1], decimal=dict(changed[1]["decimal"], **{key: value}))
            try:
                _projection(ops.current(), dict(lease, field_selection=changed))
            except ValueError:
                continue
            raise AssertionError("accepted changed Decimal")
        frame = _pinned_frame(session, iceberg, ops)
        measures = []
        for name, scale in (("amount", 2), ("whole", 0), ("tiny", 18)):
            measures.extend([f.sum(f.col(name).cast(f"decimal(38,{scale})")), f.count(name)])
        grouped = frame.groupBy("kind").agg(*measures)
        assert [col.dataType.simpleString() for col in grouped.schema.fields[1::2]] == [
            "decimal(38,2)", "decimal(38,0)", "decimal(38,18)"]
        groups = grouped.collect()
        assert len(groups) == 4
        rows = {r[0]: r[1:] for r in groups}
        assert set(rows) == {"plus", "minus", "nulls", None}
        assert rows["nulls"] == (None, 0) * 3 and rows[None] == (None, 0) * 3
        assert tuple(frame.where("kind = 'later'").agg(*measures).first()) == (None, 0) * 3
        with localcontext() as ctx:
            ctx.prec = 80
            for key, sign in (("plus", 1), ("minus", -1)):
                row = rows[key]
                assert row[1::2] == (2, 2, 2)
                assert row[::2] == tuple(sign * Decimal(x) for x in
                                         ("2.03", "19999999999999999998", "1e-18"))
                means = [(v / n).quantize(Decimal("1e-18"), rounding=ROUND_HALF_UP)
                         for v, n in zip(row[::2], row[1::2])]
                assert means == [sign * Decimal(x) for x in ("1.015", "9999999999999999999", "1e-18")]
    finally:
        io.close()
    print("Verified Spark pinned Decimal prototype and precision identity", flush=True)


def verify_integer_stats(spark, leases):
    from decimal import Decimal
    from iceberg_driver import add_manifest_rows, integer_mean, snapshot_page, snapshot_upper
    from py4j.protocol import Py4JJavaError

    assert add_manifest_rows(2**63-2, 1) == 2**63-1
    for n in (None, -1, 1):
        try:
            add_manifest_rows(2**63-1, n)
        except ValueError:
            continue
        raise AssertionError("accepted invalid manifest count")
    for value, count in [(None, 1), (Decimal(1), 0), (Decimal(2**63), 1),
                         (Decimal(-(2**63)-1), 1), (Decimal(10**38), 2**63-1)]:
        try:
            integer_mean(value, count, 2**63-1, "bigint")
        except ValueError:
            continue
        raise AssertionError("accepted invalid accumulator")
    session = spark.newSession()
    session.conf.set("spark.sql.ansi.enabled", "true")
    assert session.conf.get("spark.sql.ansi.enabled") == "true"
    # Force a real overflow separately from the proven integer range.
    try:
        session.sql("""SELECT SUM(CAST(x AS DECIMAL(38,0))) FROM VALUES
            ('99999999999999999999999999999999999999'),('1') AS t(x)""").collect()
    except Py4JJavaError as exc:
        if "SparkArithmeticException: [NUMERIC_VALUE_OUT_OF_RANGE] " + str(10**38) not in str(exc):
            raise
    else:
        raise AssertionError("ANSI accepted decimal overflow")
    iceberg = session._jvm.org.apache.iceberg
    for key, expected_bound, expected in (
            ("stats_large", 10001, {"large": ("50005000", "5000.000000000000000000")}),
            ("stats", 1048587, {
                "positive": ("1", "0.000001907348632813"), "negative": ("-1", "-0.000001907348632813"),
                "wide": ("9223372036854775808", "4611686018427387904.000000000000000000"),
                "low": ("-9223372036854775809", "-4611686018427387904.500000000000000000"),
                "cancel": ("0", "0.000000000000000000"), "third": ("-1", "-0.333333333333333333"),
                "missing": (None, None)})):
        lease = leases[key]
        io = iceberg.aws.s3.S3FileIO()
        try:
            scheme = "https://" if lease["tls"] else "http://"
            io.initialize({"client.region": lease["region"], "s3.endpoint": scheme + lease["endpoint"],
                           "s3.path-style-access": "true", "s3.access-key-id": lease["access_key"],
                           "s3.secret-access-key": lease["secret_key"], "s3.session-token": lease["session_token"]})
            ops = iceberg.StaticTableOperations(lease["version"]["metadata_location"], io)
            metadata = ops.current()
            assert snapshot_upper(metadata, io) == expected_bound
        finally:
            io.close()
        page = snapshot_page(spark,lease,0,lease["group_limit"])
        assert page["version"] == lease["version"] and page["applied_keys"] == [1] and not page["has_more"]
        assert page["applied_measures"] == [
            dict(op=op, field_id=4, alias=alias, integer_stats="integer-stats/v1")
            for op,alias in (("sum","total"),("avg","mean"))]
        assert page["query"]["columns"] == ["station","total","mean"]
        for row in page["query"]["rows"]:
            assert len(row) == 3 and expected.pop(row["station"]) == (row["total"],row["mean"])
        assert not expected
    for key, expected in (
            ("aggregate_and", [["18014398509481987", "9007199254740993.500000000000000000", "2"]]),
            ("aggregate_empty", [[None, None, "0"]]), ("aggregate_null", [[None, None, "0"]]),
            ("group_and", [["low", "B", "9007199254740993", "9007199254740993.000000000000000000", "1"],
                           [None, "C", "9007199254740994", "9007199254740994.000000000000000000", "1"]]),
            ("group_empty", [])):
        lease = leases["numeric_" + key]
        page = snapshot_page(spark, lease, 0, lease.get("group_limit", 1))
        assert [x["op"] for x in page["applied_measures"]] == ["sum", "avg", "count_value"]
        assert page.get("applied_keys", []) == [f["field_id"] for f in lease["aggregate"].get("keys", [])]
        assert [g["field_id"] for g in page["applied_groups"]] == [g["field"]["field_id"] for g in lease["filter"]["groups"]]
        query = page["query"]
        assert query["columns"][-3:] == ["total", "mean", "observed"]
        assert query["rows"] == [dict(zip(query["columns"], row)) for row in expected], key
    try:
        snapshot_page(spark, leases["numeric_group_overflow"], 0, 2)
    except ValueError as exc:
        assert "aggregate row count" in str(exc)
    else:
        raise AssertionError("partial numeric groups")
    print("Verified Spark integer stats on pinned snapshots, composite filters, empty and overflow", flush=True)


if sys.argv[1:] == ["verify-runtime"]:
    from iceberg_driver import snapshot_page
    leases = json.loads(Path("/tmp/lease.json").read_text())
    # Exercise serialization of the authorized table and FileIO into a separate executor JVM.
    spark = (SparkSession.builder.master("local-cluster[1,1,768]")
             .config("spark.executor.memory", "512m")
             .config("spark.rpc.netty.dispatcher.numThreads", "2")
             .config("spark.ui.enabled", "false").getOrCreate())
    try:
        verify_integer_stats(spark, leases)
        verify_decimal_stats(spark, leases["decimal"])
        group_lease = leases["decimal-group"]
        grouped = snapshot_page(spark, group_lease, 0, group_lease["group_limit"])
        assert grouped["version"] == group_lease["version"] and not grouped["has_more"]
        assert grouped["applied_keys"] == [1]
        assert grouped["applied_measures"] == [
            {"op": "sum", "field_id": 2, "alias": "total", "decimal_stats": "decimal-stats/v1"},
            {"op": "avg", "field_id": 2, "alias": "mean", "decimal_stats": "decimal-stats/v1"},
        ]
        assert grouped["query"]["columns"] == ["kind", "total", "mean"]
        assert grouped["query"]["rows"] == [
            {"kind": "minus", "total": "-2.03", "mean": "-1.015000000000000000"},
            {"kind": "nulls", "total": None, "mean": None},
            {"kind": "plus", "total": "2.03", "mean": "1.015000000000000000"},
            {"kind": None, "total": None, "mean": None},
        ]
        assert [field["iceberg"]["field_id"] for field in grouped["query"]["fields"][:1]] == [1]
        print("Verified Spark native Decimal GROUP BY identity, NULL ordering and exact measures", flush=True)
        page = snapshot_page(spark, leases["current"], 0, 1)
        assert page["query"]["rows"] == [{"name": "A"}] and not page["has_more"]
        assert snapshot_page(spark, leases["current"], 1, 1)["query"]["rows"] == []
        first = snapshot_page(spark, leases["first"], 0, 1)
        assert first["has_more"] and first["query"]["rows"] == [{"station": "A"}]
        assert snapshot_page(spark, leases["first"], 1, 1)["query"]["rows"] == [{"station": "B"}]
        empty = snapshot_page(spark, leases["empty"], 0, 1)
        assert not empty["has_more"] and not empty["query"]["rows"] and empty["query"]["columns"] == ["station"]
        for key in ("alias_first", "alias_renamed", "alias_empty"):
            result = snapshot_page(spark, leases[key], 0, 1)
            assert result["version"] == leases[key]["version"]
            assert result["query"]["columns"] == ["key"]
            assert result["query"]["rows"] == ([] if key == "alias_empty" else [{"key": "A"}])
        lease = leases["projection"]
        expected = [{"metric": "high", "site": "A"}, {"metric": "high", "site": None},
                    {"metric": "low", "site": "B"}, {"metric": None, "site": "C"}]
        expected.extend({"metric": None, "site": name} for name in "EFG")
        for offset in range(len(expected) + 1):
            rows = expected[offset:offset + 1]
            result = snapshot_page(spark, lease, offset, 1)
            assert result["version"] == lease["version"] and result["has_more"] == (offset + 1 < len(expected))
            assert result["query"]["rows"] == rows and result["query"]["columns"] == ["metric", "site"]
            fields = result["query"]["fields"]
            assert [f["iceberg"] for f in fields] == [{"table_uuid": lease["table_uuid"], "field_id": n} for n in (2, 1)]
            assert all(f["nullable"] and f["type"] == "string" for f in fields)
        interval = {"field_id": 4, "ops": ["ge", "lt"]}
        other = {"field_id": 3, "ops": ["ne"]}
        for key, applied in (("filtered", [interval]), ("and", [interval, other]), ("reversed", [other, interval])):
            for offset in range(3):
                result = snapshot_page(spark, leases[key], offset, 1)
                assert result["applied_groups"] == applied and result["version"] == lease["version"]
                assert result["query"]["columns"] == ["metric", "site"]
                assert result["has_more"] == (offset == 0)
                assert result["query"]["rows"] == expected[2:4][offset:offset + 1]
        measures = [{"op": "count_rows", "alias": "n"}] + [
            {"op": op, "alias": alias, "field_id": 4}
            for op, alias in (("count_value", "observed"), ("min", "lo"), ("max", "hi"))]
        for key, counts, groups in (
                ("and", ["2", "2", "9007199254740993", "9007199254740994"], [other, interval]),
                ("large", ["10001", "10001", "0", "10000"], None),
                ("all", ["7", "6", "9007199254740991", "9007199254740996"], None),
                ("null", ["1", "0", None, None], [{"field_id": 4, "ops": ["is_null"]}]),
                ("empty", ["0", "0", None, None], [{"field_id": 4, "ops": ["eq"]}])):
            aggregate = leases["aggregate_" + key]
            result = snapshot_page(spark, aggregate, 0, 1)
            assert result["applied_measures"] == measures and result.get("applied_groups") == groups
            assert not result["has_more"] and result["version"] == aggregate["version"]
            assert (result["version"] != lease["version"]) == (key == "large")
            query = result["query"]
            assert query["columns"] == ["n", "observed", "lo", "hi"]
            assert query["rows"] == [dict(zip(query["columns"], counts))]
            assert [f["nullable"] for f in query["fields"]] == [False, False, True, True]
            assert all(f["type"] == "bigint" and "iceberg" not in f for f in query["fields"])
        for key, count in (("current", "1"), ("first", "2"), ("empty", "0")):
            counted = dict(leases[key], field_selection=None, aggregate={"measures": measures[:1]})
            assert snapshot_page(spark, counted, 0, 1)["query"]["rows"] == [{"n": count}]
        print("Verified Spark native aggregates, snapshot deletes and empty inputs", flush=True)
        base = 9007199254740991
        pairs = [("high", "A", 1), ("high", None, None), ("low", "B", 2),
                 (None, "C", 3), (None, "E", 4), (None, "F", 5), (None, "G", 0)]

        def summary(i):
            return ["1", "0", None, None] if i is None else ["1", "1", str(base+i), str(base+i)]

        for key, ids, rows in (
                ("single", [2], [["high", "2", "1", str(base+1), str(base+1)],
                                 ["low", *summary(2)], [None, "4", "4", str(base), str(base+5)]]),
                ("multi", [2, 1], [[q, s, *summary(i)] for q, s, i in pairs]),
                ("and", [2, 1], [[q, s, *summary(i)] for q, s, i in pairs[2:4]]),
                ("empty", [2, 1], []),
                ("integer", [4], [[str(base+i), *summary(i)] for i in range(6)] + [[None, *summary(None)]]),
                ("large", [1, 2], [["large", None, "10001", "10001", "0", "10000"]])):
            grouped = leases["group_" + key]
            result = snapshot_page(spark, grouped, 0, grouped["group_limit"])
            assert result["version"] == grouped["version"] and not result["has_more"]
            assert result["applied_keys"] == ids and result["applied_measures"] == measures
            assert result.get("applied_groups") == {"and": [other, interval], "empty": [{"field_id": 4, "ops": ["eq"]}]}.get(key)
            query = result["query"]
            assert [f["iceberg"]["field_id"] for f in query["fields"][:len(ids)]] == ids
            assert query["columns"] == [k["name"] for k in grouped["aggregate"]["keys"]] + ["n", "observed", "lo", "hi"]
            assert query["rows"] == [dict(zip(query["columns"], row)) for row in rows], key
        try:
            snapshot_page(spark, leases["group_overflow"], 0, 2)
        except ValueError as exc:
            assert "aggregate row count" in str(exc)
        else:
            raise AssertionError("Spark delivered partial groups")
        print("Verified Spark ordered keys, multi-file groups, hidden filters, NULL, empty, bigint and overflow denial", flush=True)
        filtered = leases["filtered"]
        group, = filtered["filter"]["groups"]
        wrong_field = dict(group["field"], field_id=3)
        first_group, hidden = leases["and"]["filter"]["groups"]
        stale = dict(hidden, field=dict(hidden["field"], field_id=5))
        for invalid in (dict(filtered, filter=dict(groups=[dict(group, field=wrong_field)])),
                        dict(leases["and"], filter=dict(groups=[first_group, stale])),
                        dict(lease, field_selection=[dict(lease["field_selection"][0], field_id=3)]),
                        dict(lease, version=dict(lease["version"], snapshot_id="-1"))):
            try:
                snapshot_page(spark, invalid, 0, 1)
            except ValueError:
                continue
            raise AssertionError("unexpected projection with changed identity")
        print("Verified fixed Spark runtime reads using only System lease fields", flush=True)
    finally:
        spark.stop()
    sys.exit(0)

verify_reader = sys.argv[1:] == ["verify-reader"]
builder = (SparkSession.builder.master("local[2]").appName("addp-iceberg-v2")
           .config("spark.ui.enabled", "false")
           .config("spark.sql.extensions", "org.apache.iceberg.spark.extensions.IcebergSparkSessionExtensions")
           .config("spark.sql.catalog.lake", "org.apache.iceberg.spark.SparkCatalog")
           .config("spark.sql.catalog.lake.type", "rest")
           .config("spark.sql.catalog.lake.uri", "http://polaris:8181/api/catalog")
           .config("spark.sql.catalog.lake.warehouse", "lake-fixture")
           .config("spark.sql.catalog.lake.io-impl", "org.apache.iceberg.aws.s3.S3FileIO"))
if verify_reader:
    reader = json.loads(Path("/tmp/reader.json").read_text())
    builder = (builder.config("spark.sql.catalog.lake.credential", reader["client_id"] + ":" + reader["client_secret"])
               .config("spark.sql.catalog.lake.scope", "PRINCIPAL_ROLE:table_reader")
               .config("spark.sql.catalog.lake.header.X-Iceberg-Access-Delegation", "vended-credentials"))
else:
    builder = (builder.config("spark.sql.catalog.lake.credential", "root:" + os.environ["POLARIS_BOOTSTRAP_SECRET"])
               .config("spark.sql.catalog.lake.scope", "PRINCIPAL_ROLE:ALL")
               .config("spark.sql.catalog.lake.s3.endpoint", "http://minio:9000")
               .config("spark.sql.catalog.lake.s3.path-style-access", "true"))
spark = builder.getOrCreate()
spark.sparkContext.setLogLevel("ERROR")
table = "lake.science.observations"
def rows(sql):
    return [r[0] for r in spark.sql(sql).collect()]
def values(col, at=""):
    return rows(f"SELECT {col} FROM {table} {at} ORDER BY {col}")
if verify_reader:
    first = int(json.loads(os.environ["ADDP_ICEBERG_READ_RECEIPT"])["first"])
    assert values("name") == ["A"]
    assert values("station", f"VERSION AS OF {first}") == ["A", "B"]
    spark.stop()
    print("Verified Spark reads with catalog-vended table credentials", flush=True)
    sys.exit(0)
spark.sql("CREATE TABLE lake.science.projections (station STRING, quality STRING, private STRING, reading BIGINT) USING iceberg TBLPROPERTIES ('format-version'='2')")
# A retained input larger than a detail page, replaced before lease issuance.
for start, end in ((0, 5000), (5000, 10001)):
    spark.sql(f"INSERT INTO lake.science.projections SELECT 'large', NULL, NULL, id FROM range({start}, {end})")
assert spark.sql("SELECT count(*) FROM lake.science.projections.files").first()[0] >= 2
large = spark._jvm.org.apache.iceberg.spark.Spark3Util.loadIcebergTable(
    spark._jsparkSession, "lake.science.projections").operations().current()
large_version = {"snapshot_id": str(large.currentSnapshot().snapshotId()), "metadata_location": large.metadataFileLocation()}
# Half a unit in the 18th decimal place on both sides of zero, plus
# overflow of a signed 64-bit accumulator and a nonterminating quotient.
spark.sql("""INSERT OVERWRITE lake.science.projections
    SELECT IF(id < 524288, 'positive', 'negative'), NULL, NULL,
           CASE id WHEN 0 THEN 1L WHEN 524288 THEN -1L ELSE 0L END
      FROM range(1048576)
    UNION ALL SELECT station, NULL, NULL, reading FROM VALUES
      ('wide',9223372036854775807L), ('wide',1L), ('wide',NULL),
      ('low',-9223372036854775808L), ('low',-1L),
      ('third',-1L), ('third',0L), ('third',0L),
      ('cancel',9007199254740993L), ('cancel',-9007199254740993L), ('missing',NULL)
      AS t(station,reading)""")
stats = spark._jvm.org.apache.iceberg.spark.Spark3Util.loadIcebergTable(
    spark._jsparkSession, "lake.science.projections").operations().current()
stats_version = {"snapshot_id": str(stats.currentSnapshot().snapshotId()), "metadata_location": stats.metadataFileLocation()}
spark.sql("""INSERT OVERWRITE lake.science.projections SELECT /*+ COALESCE(1) */ * FROM VALUES
             ('C',NULL,'hidden-C',9007199254740994L), (NULL,'high','hidden-D',NULL), ('B','low','hidden-B',9007199254740993L),
             ('E',NULL,NULL,9007199254740995L), ('F',NULL,'hidden-F',9007199254740996L),
             ('G',NULL,'hidden-G',9007199254740991L), ('A','high','hidden-A',9007199254740992L) AS t(station,quality,private,reading)""")
projection_uuid = spark._jvm.org.apache.iceberg.spark.Spark3Util.loadIcebergTable(
    spark._jsparkSession, "lake.science.projections").operations().current().uuid()
assert values("station")==[]
spark.sql(f"ALTER TABLE {table} SET TBLPROPERTIES ('write.delete.mode'='merge-on-read')")
spark.sql(f"INSERT INTO {table} SELECT /*+ COALESCE(1) */ * FROM VALUES ('A'), ('B') AS t(station)")
first=rows(f"SELECT snapshot_id FROM {table}.snapshots")[0]
first_metadata = spark._jvm.org.apache.iceberg.spark.Spark3Util.loadIcebergTable(
    spark._jsparkSession, table).operations().current().metadataFileLocation()
spark.sql(f"ALTER TABLE {table} RENAME COLUMN station TO name")
renamed_metadata = spark._jvm.org.apache.iceberg.spark.Spark3Util.loadIcebergTable(
    spark._jsparkSession, table).operations().current().metadataFileLocation()
spark.sql(f"INSERT INTO {table} VALUES ('C')")
spark.sql(f"DELETE FROM {table} WHERE name='B'")
assert values("name")==["A","C"]
assert values("station",f"VERSION AS OF {first}")==["A","B"]
assert rows(f"SELECT DISTINCT content FROM {table}.delete_files")==[1]
# Spark SQL normally writes position deletes. Produce a real equality delete with
# Iceberg's native Java API against the same table, keyed by the stable field ID.
iceberg = spark._jvm.org.apache.iceberg
native = iceberg.spark.Spark3Util.loadIcebergTable(spark._jsparkSession, table)
schema = native.schema()
field_ids = spark.sparkContext._gateway.new_array(spark._jvm.int, 1)
field_ids[0] = schema.findField("name").fieldId()
factory = iceberg.data.GenericAppenderFactory(schema, native.spec(), field_ids, schema, None)
path = native.locationProvider().newDataLocation(str(uuid.uuid4()) + ".parquet")
output = iceberg.encryption.EncryptedFiles.plainAsEncryptedOutput(native.io().newOutputFile(path))
writer = factory.newEqDeleteWriter(output, iceberg.FileFormat.PARQUET, None)
record = iceberg.data.GenericRecord.create(schema)
record.setField("name", "C")
writer.write(record)
writer.close()
native.newRowDelta().addDeletes(writer.toDeleteFile()).commit()
spark.catalog.refreshTable(table)
assert values("name") == ["A"]
assert sorted(rows(f"SELECT DISTINCT content FROM {table}.delete_files")) == [1, 2]
assert values("station", f"VERSION AS OF {first}") == ["A", "B"]
native.refresh()
# Test-only inputs. Neither runtime receives a Decimal aggregate intent.
spark.sql("""CREATE TABLE lake.science.decimal_stats
    (kind STRING, amount DECIMAL(19,2), whole DECIMAL(19,0), tiny DECIMAL(19,18))
    USING iceberg TBLPROPERTIES ('format-version'='2')""")
spark.sql("""INSERT INTO lake.science.decimal_stats VALUES
    ('plus',1.01,9999999999999999999,0.000000000000000001),
    ('minus',-1.01,-9999999999999999999,-0.000000000000000001),
    ('nulls',NULL,NULL,NULL),
    (CAST(NULL AS STRING),NULL,NULL,NULL)""")
spark.sql("""INSERT INTO lake.science.decimal_stats VALUES
    ('plus',1.02,9999999999999999999,0),
    ('minus',-1.02,-9999999999999999999,0)""")
assert spark.sql("SELECT count(*) FROM lake.science.decimal_stats.files").first()[0] >= 2
numeric = iceberg.spark.Spark3Util.loadIcebergTable(
    spark._jsparkSession, "lake.science.decimal_stats").operations().current()
decimal_version = {"snapshot_id": str(numeric.currentSnapshot().snapshotId()),
                   "metadata_location": numeric.metadataFileLocation()}
spark.sql("INSERT INTO lake.science.decimal_stats VALUES ('later',9,9,9)")
receipt = {"decimal_version": decimal_version, "decimal_uuid": numeric.uuid(), "stats_version": stats_version, "large_version": large_version, "projection_uuid": projection_uuid, "first_metadata": first_metadata, "renamed_metadata": renamed_metadata, "first": first, "last": native.currentSnapshot().snapshotId(),
           "metadata": native.operations().current().metadataFileLocation()}
print("ADDP_ICEBERG_READ_RECEIPT=" + json.dumps(receipt), flush=True)
print("Verified Spark read of renamed field, position/equality deletes and original snapshot")
spark.stop()
