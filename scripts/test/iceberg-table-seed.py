"""Seed the disposable Iceberg table and real Parquet scan inputs."""
import os
import sys
from pathlib import Path
from tempfile import TemporaryDirectory
from pyspark.sql import SparkSession

catalog = "spark.sql.catalog.lake"
spark = (SparkSession.builder.master("local[2]").appName("Iceberg table fixture")
         .config(catalog, "org.apache.iceberg.spark.SparkCatalog")
         .config(catalog + ".type", "rest")
         .config(catalog + ".uri", os.environ["POLARIS_TEST_URI"] + "/api/catalog")
         .config(catalog + ".warehouse", "lake-fixture")
         .config(catalog + ".credential", "root:" + os.environ["POLARIS_BOOTSTRAP_SECRET"])
         .config(catalog + ".scope", "PRINCIPAL_ROLE:ALL")
         .config(catalog + ".io-impl", "org.apache.iceberg.aws.s3.S3FileIO")
         .config(catalog + ".s3.endpoint", os.environ["POLARIS_TEST_STORAGE_ENDPOINT"])
         .config(catalog + ".s3.path-style-access", "true").getOrCreate())
try:
    if sys.argv[1:] == ["append"]:
        spark.sql("INSERT INTO lake.science.observations SELECT concat('station-', lpad(cast(id AS STRING), 3, '0')) FROM range(42, 62, 1, 1)")
        assert spark.table("lake.science.observations").count() == 61
    elif sys.argv[1:] == ["lifecycle"]:
        spark.sql("INSERT OVERWRITE lake.science.observations SELECT concat('history-', CAST(id AS STRING)) FROM range(2001)")
        spark.sql("INSERT INTO lake.science.observations VALUES ('after-expiration')")
        spark.sql("CREATE TABLE lake.science.replacement (station STRING) USING iceberg TBLPROPERTIES ('format-version'='2')")
        spark.sql("INSERT INTO lake.science.replacement VALUES ('new-table-only')")
    elif sys.argv[1:] == ["fields-initial"]:
        spark.sql("CREATE TABLE lake.science.contacts (phone STRING, telephone STRING, reading BIGINT) USING iceberg TBLPROPERTIES ('format-version'='2')")
        spark.sql("INSERT INTO lake.science.contacts VALUES ('13812345678', '13987654321', 9007199254740993L)")
    elif sys.argv[1:] == ["decimal-stats"]:
        spark.sql("""CREATE TABLE lake.science.decimal_stats
                     (amount DECIMAL(19,2), whole DECIMAL(19,0), tiny DECIMAL(19,18))
                     USING iceberg TBLPROPERTIES ('format-version'='2')""")
        spark.sql("""INSERT INTO lake.science.decimal_stats VALUES
                     (CAST('1.01' AS DECIMAL(19,2)), CAST('9999999999999999999' AS DECIMAL(19,0)), CAST('0.000000000000000001' AS DECIMAL(19,18))),
                     (CAST('1.02' AS DECIMAL(19,2)), CAST('9999999999999999999' AS DECIMAL(19,0)), CAST('0' AS DECIMAL(19,18))),
                     (CAST('-1.01' AS DECIMAL(19,2)), CAST('-9999999999999999999' AS DECIMAL(19,0)), CAST('-0.000000000000000001' AS DECIMAL(19,18))),
                     (CAST('-1.02' AS DECIMAL(19,2)), CAST('-9999999999999999999' AS DECIMAL(19,0)), CAST('0' AS DECIMAL(19,18))),
                     (CAST(NULL AS DECIMAL(19,2)), CAST(NULL AS DECIMAL(19,0)), CAST(NULL AS DECIMAL(19,18)))""")
    elif sys.argv[1:] == ["fields-rename"]:
        spark.sql("ALTER TABLE lake.science.contacts RENAME COLUMN phone TO mobile")
    elif sys.argv[1:] == ["fields-recreate"]:
        spark.sql("ALTER TABLE lake.science.contacts DROP COLUMN mobile")
        spark.sql("ALTER TABLE lake.science.contacts ADD COLUMN mobile STRING FIRST")
        # A non-null replacement proves masking, which old files alone cannot show.
        spark.sql("INSERT OVERWRITE lake.science.contacts VALUES ('13711112222', '13987654321', 9007199254740993L)")
    elif sys.argv[1:] == ["fields-swap"]:
        for old, new in (("mobile", "staging"), ("telephone", "mobile"), ("staging", "telephone")):
            spark.sql(f"ALTER TABLE lake.science.contacts RENAME COLUMN {old} TO {new}")
    elif sys.argv[1:] in (["namespace-future"], ["root-future"]):
        if sys.argv[1] == "namespace-future":
            spark.sql("CREATE NAMESPACE lake.science.nested")
            spark.sql("CREATE NAMESPACE lake.outside")
            # A second page must exist when the recursive Grant is withdrawn.
            spark.sql("CREATE TABLE lake.science.nested.observations (station STRING, reading BIGINT, quality STRING) USING iceberg TBLPROPERTIES ('format-version'='2')")
            # Only 11 and 14 satisfy both groups. 9 and 15 test the two bounds,
            # 10 fails quality, and each hidden field can independently be null.
            spark.sql("""INSERT INTO lake.science.nested.observations
                         SELECT concat('nested-', lpad(cast(id AS STRING), 2, '0')),
                                CASE WHEN id = 12 THEN NULL ELSE id END,
                                CASE WHEN id = 13 THEN NULL WHEN id = 10 THEN 'skip' ELSE 'good AND checked' END
                         FROM range(1, 22, 1, 1)""")
            samples = {"science.later": "direct-new", "outside.observations": "outside-only"}
        else:
            samples = {"outside.later": "engine-new"}
        for name, station in samples.items():
            spark.sql(f"CREATE TABLE lake.{name} (station STRING) USING iceberg TBLPROPERTIES ('format-version'='2')")
            spark.sql(f"INSERT INTO lake.{name} VALUES ('{station}')")
    else:
        print("Fixture stage: write Iceberg samples", flush=True)
        spark.sql("INSERT INTO lake.science.observations SELECT concat('station-', lpad(cast(id AS STRING), 3, '0')) FROM range(1, 42, 1, 1)")
        assert spark.table("lake.science.observations").count() == 41
        spark.sql("""CREATE TABLE lake.science.decimal_stats
                     (amount DECIMAL(19,2), whole DECIMAL(19,0), tiny DECIMAL(19,18))
                     USING iceberg TBLPROPERTIES ('format-version'='2')""")
        spark.sql("""INSERT INTO lake.science.decimal_stats VALUES
                     (CAST('1.01' AS DECIMAL(19,2)), CAST('9999999999999999999' AS DECIMAL(19,0)), CAST('0.000000000000000001' AS DECIMAL(19,18))),
                     (CAST('1.02' AS DECIMAL(19,2)), CAST('9999999999999999999' AS DECIMAL(19,0)), CAST('0' AS DECIMAL(19,18))),
                     (CAST('-1.01' AS DECIMAL(19,2)), CAST('-9999999999999999999' AS DECIMAL(19,0)), CAST('-0.000000000000000001' AS DECIMAL(19,18))),
                     (CAST('-1.02' AS DECIMAL(19,2)), CAST('-9999999999999999999' AS DECIMAL(19,0)), CAST('0' AS DECIMAL(19,18))),
                     (CAST(NULL AS DECIMAL(19,2)), CAST(NULL AS DECIMAL(19,0)), CAST(NULL AS DECIMAL(19,18)))""")
        print("Fixture stage: write independent Parquet samples", flush=True)
        files = {"sales": "warehouse-neighbor/sales.parquet"}
        rows = [("sales", "sample-sales")]
        if sys.argv[1:] != ["warehouse-conflict"]:
            files.update({"customers": "parquet-dataset-neighbor.parquet",
                          "first": "parquet-dataset/day=2026-12-01/part-000.parquet",
                          "second": "parquet-dataset/day=2026-12-02/part-001.parquet"})
            rows.append(("customers", "sample-customers"))
            rows.extend((name, f"sample-{name}-{index:02d}") for name in ("first", "second") for index in range(1, 13))
        sample = spark.createDataFrame(rows, ["source", "station"])
        with TemporaryDirectory() as work:
            partitions = Path(work, "partitions")
            sample.coalesce(1).write.partitionBy("source").parquet(str(partitions))
            for name, key in files.items():
                source, = (partitions / f"source={name}").glob("*.parquet")
                target = Path("/tmp/addp-parquet-scan", key)
                target.parent.mkdir(parents=True, exist_ok=True)
                source.rename(target)
finally:
    spark.stop()
