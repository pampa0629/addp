FROM trinodb/trino:484@sha256:0d22d9d4333a49dbb3194118d9a14e6726ed90f7eb76afdfe883df90a8b6ece1 AS compiler
COPY MySqlPlugin.java CollationAwareQueryBuilder.java JdbcPageSource.java OrdinaryRelations.java StarRocksRead.java DorisRead.java /tmp/
COPY StaticCatalogDeployment.java /tmp/StaticCatalogDeployment.java
RUN mkdir /tmp/classes && \
    javac --release 25 -proc:none -cp '/usr/lib/trino/plugin/postgresql/*:/usr/lib/trino/lib/*' \
        -d /tmp/classes /tmp/CollationAwareQueryBuilder.java /tmp/JdbcPageSource.java /tmp/OrdinaryRelations.java /tmp/StarRocksRead.java /tmp/DorisRead.java && \
    javac --release 25 -proc:none -cp '/usr/lib/trino/lib/*' -d /tmp/classes /tmp/StaticCatalogDeployment.java && \
    javac --release 25 -proc:none -cp '/tmp/classes:/usr/lib/trino/plugin/mysql/*:/usr/lib/trino/lib/*' \
        -d /tmp/classes /tmp/MySqlPlugin.java && \
    cp -L /usr/lib/trino/plugin/mysql/trino-mysql-484.jar /tmp/trino-mysql-484.jar && \
    jar --update --file /tmp/trino-mysql-484.jar --date=2026-01-01T00:00:00Z \
        -C /tmp/classes io/trino/plugin/mysql && \
    cp -L /usr/lib/trino/plugin/postgresql/trino-postgresql-484.jar /tmp/trino-postgresql-484.jar && \
    jar --update --file /tmp/trino-postgresql-484.jar --date=2026-01-01T00:00:00Z \
        -C /tmp/classes io/trino/plugin/postgresql/CollationAwareQueryBuilder.class && \
    cp -L /usr/lib/trino/plugin/postgresql/io.trino_trino-base-jdbc-484.jar /tmp/base-jdbc.jar && \
    jar --update --file /tmp/base-jdbc.jar --date=2026-01-01T00:00:00Z \
        -C /tmp/classes io/trino/plugin/jdbc

FROM trinodb/trino:484@sha256:0d22d9d4333a49dbb3194118d9a14e6726ed90f7eb76afdfe883df90a8b6ece1
COPY --from=compiler --chown=trino:trino /tmp/trino-mysql-484.jar /usr/lib/trino/plugin/mysql/trino-mysql-484.jar
COPY --from=compiler --chown=trino:trino /tmp/trino-postgresql-484.jar /usr/lib/trino/plugin/postgresql/trino-postgresql-484.jar
COPY --from=compiler --chown=trino:trino /tmp/base-jdbc.jar /usr/lib/trino/plugin/postgresql/io.trino_trino-base-jdbc-484.jar
COPY --from=compiler --chown=trino:trino /tmp/base-jdbc.jar /usr/lib/trino/plugin/mysql/io.trino_trino-base-jdbc-484.jar
COPY --from=compiler --chown=trino:trino /tmp/base-jdbc.jar /usr/lib/trino/plugin/clickhouse/io.trino_trino-base-jdbc-484.jar
COPY --from=compiler --chown=trino:trino /tmp/classes/StaticCatalogDeployment*.class /opt/addp-trino/
CMD ["/bin/bash", "-ec", "etc=$(java -cp '/opt/addp-trino:/usr/lib/trino/lib/*:/usr/lib/trino/plugin/postgresql/*:/usr/lib/trino/plugin/mysql/*:/usr/lib/trino/plugin/clickhouse/*' StaticCatalogDeployment); exec /usr/lib/trino/bin/launcher run --etc-dir \"$etc\""]
