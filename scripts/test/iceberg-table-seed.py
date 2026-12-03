"""Create the 41 known rows in the disposable warehouse before granting any user access."""
import os
from pyspark.sql import SparkSession

catalog = "spark.sql.catalog.lake"
spark = (SparkSession.builder.master("local[2]").appName("Iceberg table fixture")
         .config(catalog, "org.apache.iceberg.spark.SparkCatalog")
         .config(catalog + ".type", "rest")
         .config(catalog + ".uri", os.environ["POLARIS_TEST_URI"] + "/api/catalog")
         .config(catalog + ".warehouse", "lake-fixture")
         .config(catalog + ".credential", "root:" + os.environ["POLARIS_BOOTSTRAP_SECRET"])
         .config(catalog + ".scope", "PRINCIPAL_ROLE:ALL")
         .config(catalog + ".header.X-Iceberg-Access-Delegation", "vended-credentials")
         .config(catalog + ".io-impl", "org.apache.iceberg.aws.s3.S3FileIO")
         .config(catalog + ".s3.endpoint", os.environ["POLARIS_TEST_STORAGE_ENDPOINT"])
         .config(catalog + ".s3.path-style-access", "true").getOrCreate())
try:
    spark.sql("INSERT INTO lake.science.observations SELECT concat('station-', lpad(cast(id AS STRING), 3, '0')) FROM range(1, 42, 1, 1)")
    assert spark.table("lake.science.observations").count() == 41
finally:
    spark.stop()
