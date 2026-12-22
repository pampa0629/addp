import uuid
import json
import os
import sys
from pathlib import Path
from pyspark.sql import SparkSession

if sys.argv[1:] == ["verify-runtime"]:
    from iceberg_driver import snapshot_page
    leases = json.loads(Path("/tmp/lease.json").read_text())
    # Exercise serialization of the authorized table and FileIO into a separate executor JVM.
    spark = (SparkSession.builder.master("local-cluster[1,1,768]")
             .config("spark.executor.memory", "512m")
             .config("spark.rpc.netty.dispatcher.numThreads", "2")
             .config("spark.ui.enabled", "false").getOrCreate())
    try:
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
receipt = {"large_version": large_version, "projection_uuid": projection_uuid, "first_metadata": first_metadata, "renamed_metadata": renamed_metadata, "first": first, "last": native.currentSnapshot().snapshotId(),
           "metadata": native.operations().current().metadataFileLocation()}
print("ADDP_ICEBERG_READ_RECEIPT=" + json.dumps(receipt), flush=True)
print("Verified Spark read of renamed field, position/equality deletes and original snapshot")
spark.stop()
