FROM quay.io/debezium/connect:3.6.0.Final@sha256:698f0559e667a242f962221079e75917b2b7a3ad4de62661e977628da0e33b45 AS debezium
FROM eclipse-temurin:21-jdk@sha256:c861c938f5ca89b5f2c22ac53d1dc270a1b029bace4fbccb6aa7966d569656d0 AS compiler
COPY --from=debezium /kafka/libs /kafka-libs
COPY control /source/control
COPY src /source/src
RUN mkdir -p /classes/META-INF/services \
    && javac --release 17 -cp '/kafka-libs/*' -d /classes /source/control/io/addp/cdc/*.java /source/src/io/addp/cdc/*.java \
    && printf '%s\n' io.addp.cdc.ConnectManagementAccess >/classes/META-INF/services/org.apache.kafka.connect.rest.ConnectRestExtension \
    && jar cf /addp-connect.jar -C /classes .

FROM debezium
COPY --from=compiler /addp-connect.jar /kafka/libs/addp-connect.jar
COPY --chmod=0755 entrypoint.sh /addp-connect-entrypoint.sh
ENTRYPOINT ["/addp-connect-entrypoint.sh"]
CMD ["start"]
