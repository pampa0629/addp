"""Spark submission dependencies shared by native startup, builds and gates."""
import hashlib
import os
from pathlib import Path
import shlex
import sys
import tempfile
import threading
from urllib.request import urlopen

MAVEN_CENTRAL = "https://maven-central.storage-download.googleapis.com/maven2"
ES_JAR_NAME = "elasticsearch-spark-30_2.12-9.5.4.jar"
ES_JAR_URL = f"{MAVEN_CENTRAL}/org/elasticsearch/elasticsearch-spark-30_2.12/9.5.4/{ES_JAR_NAME}"
ES_JAR_SHA256 = "ba21a7a39cc5133b150087a9d283f2b18ae14a76ffb2fec7c31e26d04d8d8641"
DORIS_JAR_NAME = "spark-doris-connector-spark-3.5-25.2.0.jar"
DORIS_JAR_URL = f"{MAVEN_CENTRAL}/org/apache/doris/spark-doris-connector-spark-3.5/25.2.0/{DORIS_JAR_NAME}"
DORIS_JAR_SHA256 = "beb3834e7d8ae224bdb447ba36b3213c2405fe92842aa7baea1bd76742591cf8"
_lock = threading.Lock()

JDBC_MAVEN_PACKAGES = (
    "org.postgresql:postgresql:42.7.4",
    "com.mysql:mysql-connector-j:8.4.0",
)

SPARK_MAVEN_PACKAGES = ",".join([
    "org.apache.sedona:sedona-spark-shaded-3.5_2.12:1.5.3",
    "org.datasyslab:geotools-wrapper:1.5.3-28.2",
    *JDBC_MAVEN_PACKAGES,
    "org.apache.spark:spark-hadoop-cloud_2.12:3.5.0",
])


def configure_spark_dependencies(builder, directory=None):
    """Merge local JARs at submit time, preserving Spark's resolved Maven JARs.

    Setting spark.jars on the Python builder overwrites the full list resolved
    by SparkSubmit: Driver classes remain available but Executors lose them.
    Normalize inherited submit JAR declarations into one --jars argument.
    """
    connectors = [str(ensure_elasticsearch_jar(directory)), str(ensure_doris_jar(directory))]
    with _lock:
        arguments = shlex.split(os.environ.get('PYSPARK_SUBMIT_ARGS', 'pyspark-shell'))
        if not arguments or arguments[-1] != 'pyspark-shell':
            raise ValueError('PYSPARK_SUBMIT_ARGS must end with pyspark-shell')
        remaining, jars = [], []
        position = 0
        while position < len(arguments) - 1:
            argument = arguments[position]
            value = None
            if argument in ('--jars', '--conf'):
                if position + 1 >= len(arguments) - 1:
                    raise ValueError('Spark submit option is missing its value')
                next_argument = arguments[position + 1]
                if argument == '--jars':
                    value = next_argument
                elif next_argument.startswith('spark.jars='):
                    value = next_argument.removeprefix('spark.jars=')
                else:
                    remaining.extend((argument, next_argument))
                position += 2
            else:
                if argument.startswith('--jars='):
                    value = argument.removeprefix('--jars=')
                elif argument.startswith('--conf=spark.jars='):
                    value = argument.removeprefix('--conf=spark.jars=')
                else:
                    remaining.append(argument)
                position += 1
            if value is not None:
                jars.extend(value.split(','))
        jars = list(dict.fromkeys([*jars, *connectors]))
        os.environ['PYSPARK_SUBMIT_ARGS'] = shlex.join([
            *remaining, '--jars', ','.join(jars), 'pyspark-shell',
        ])
    # Ivy resolves the package graph separately from the pinned connector JARs.
    return (builder.config('spark.jars.packages', SPARK_MAVEN_PACKAGES)
            .config('spark.jars.repositories', MAVEN_CENTRAL)
            .config('spark.jars.excludes', 'com.google.cloud.bigdataoss:gcs-connector,org.apache.hadoop:hadoop-azure,org.apache.hadoop:hadoop-cloud-storage')
            .config('spark.sql.sources.commitProtocolClass', 'org.apache.spark.internal.io.cloud.PathOutputCommitProtocol')
            .config('spark.sql.parquet.output.committer.class', 'org.apache.spark.internal.io.cloud.BindingParquetOutputCommitter')
            .config('spark.sql.extensions', 'org.apache.sedona.sql.SedonaSqlExtensions')
            .config('spark.serializer', 'org.apache.spark.serializer.KryoSerializer')
            .config('spark.kryo.registrator', 'org.apache.sedona.core.serde.SedonaKryoRegistrator'))


def ensure_elasticsearch_jar(directory=None):
    return _ensure_jar(ES_JAR_NAME, ES_JAR_URL, ES_JAR_SHA256, directory)


def ensure_doris_jar(directory=None):
    return _ensure_jar(DORIS_JAR_NAME, DORIS_JAR_URL, DORIS_JAR_SHA256, directory)


def ensure_iceberg_jars(directory=None):
    # Spark 3.5 / Scala 2.12 / Java 11 uses the 1.10 Iceberg release line.
    artifacts = {
        "iceberg-spark-runtime-3.5_2.12": "c562d482dcd16b666e808b755469fbc4b2604284b41622c9d87e2c02b7cc6c5f",
        "iceberg-aws-bundle": "a2395ab49bf87e971e5588db644194ac18e9c0e0b44a7ad5a422a97648a38415",
    }
    jars = []
    for artifact, checksum in artifacts.items():
        name = f"{artifact}-1.10.2.jar"
        url = f"{MAVEN_CENTRAL}/org/apache/iceberg/{artifact}/1.10.2/{name}"
        jars.append(_ensure_jar(name, url, checksum, directory))
    return jars


def _ensure_jar(name, url, checksum, directory):
    directory = Path(directory) if directory is not None else Path(sys.prefix) / "share" / "addp-spark"
    with _lock:
        directory.mkdir(parents=True, exist_ok=True)
        target = directory / name
        if target.exists():
            if hashlib.sha256(target.read_bytes()).hexdigest() != checksum:
                raise ValueError(f"Connector JAR checksum mismatch: {name}")
            return target.resolve()
        with urlopen(url, timeout=30) as response:
            data = response.read(64 * 1024 * 1024 + 1)
        if hashlib.sha256(data).hexdigest() != checksum:
            raise ValueError(f"Connector JAR checksum mismatch: {name}")
        with tempfile.NamedTemporaryFile(dir=directory, suffix=".jar", delete=False) as temporary:
            temporary.write(data)
            temporary_path = Path(temporary.name)
        try:
            temporary_path.replace(target)
        finally:
            temporary_path.unlink(missing_ok=True)
        return target.resolve()
