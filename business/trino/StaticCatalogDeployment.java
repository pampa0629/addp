import io.airlift.json.JsonCodec;

import java.net.URI;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.security.KeyStore;
import java.security.cert.X509Certificate;
import java.sql.DriverManager;
import java.sql.SQLException;
import java.util.HashSet;
import java.util.HexFormat;
import java.util.List;
import java.util.Map;
import java.util.Properties;
import java.util.Set;

import static io.airlift.configuration.ConfigurationLoader.loadPropertiesFrom;

// The launcher consumes the private snapshot checked here. The callback URI
// identifies these exact System bindings even after a same-name redeployment.
public final class StaticCatalogDeployment {
    public record Replica(long engine_id, long version, String host, int port, String user,
                          String fe, long cluster_id, String table, String partitions, boolean sealed) {}

    public record Source(String catalog, long engine_id, long version, String engine_type,
                         String host, int port, String database, String user, String jdbc_host, String jdbc_user,
                         Integer jdbc_port, String server_uuid, String server_certificate_sha256, Replica replica) {}

    public static void main(String[] args) {
        try {
            if (args.length == 1 && args[0].equals("--check-sources")) {
                for (Source source : readSources(Files.readAllBytes(Path.of("/etc/addp-trino/sources.json")))) {
                    var path = Path.of("/etc/trino/catalog", source.catalog() + ".properties");
                    validateCatalog(source, loadPropertiesFrom(path.toString()));
                }
                return;
            }
            require(args.length == 0, "invalid deployment action");
            prepare();
        }
        catch (Exception error) {
            // Native parser errors may contain a credential-bearing URL.
            System.err.println(error instanceof BindingMismatch ? error.getMessage() : "invalid static Trino deployment");
            System.exit(1);
        }
    }

    private static void prepare() throws Exception {
        Path etc = Path.of("/etc/trino");
        byte[] manifest = Files.readAllBytes(Path.of("/etc/addp-trino/sources.json"));
        var sources = readSources(manifest);
        Path snapshot = Files.createTempDirectory(Path.of("/dev/shm"), "addp-trino-");
        Path catalogs = Files.createDirectory(snapshot.resolve("catalog"));
        var bindings = new Properties();
        for (Source source : sources) {
            String file = source.catalog() + ".properties";
            Path copy = Files.copy(etc.resolve("catalog").resolve(file), catalogs.resolve(file));
            var settings = loadPropertiesFrom(copy.toString());
            String url = validateCatalog(source, settings);
            verifyServerCertificate(source, url);
            verifyLogin(source, url, settings.get("connection-password"), bindings);
            if ("clickhouse".equals(source.engine_type())) {
                String key = "jdbc:clickhouse:http://" + source.jdbc_host() + ":" + source.jdbc_port() + "/" + source.database();
                require(bindings.put(key, source.server_uuid()) == null, "duplicate ClickHouse endpoint");
            }
            var connector = new Properties();
            connector.putAll(settings);
            if (source.replica() != null) {
                connector.setProperty("mysql.auto-reconnect", "false");
                connector.setProperty("mysql.connection-timeout", "1s");
                // Doris 2.1 reports no DATETIME column size via information_schema.
                // Driver metadata reports a fixed 65535 limit for unbounded text.
                connector.setProperty("mysql.jdbc.use-information-schema", "false");
                connector.setProperty("jdbc-types-mapped-to-varchar", "STRING,TEXT,LONGTEXT,MEDIUMTEXT");
            }
            connector.setProperty("aggregation-pushdown.enabled", "false");
            connector.setProperty("join-pushdown.enabled", "false");
            connector.setProperty("topn-pushdown.enabled", "false");
            try (var out = Files.newOutputStream(copy)) {
                connector.store(out, null);
            }
        }
        // Only verified catalogs are present in the directory handed to Trino.
        try (var entries = Files.list(etc)) {
            for (Path file : entries.toList()) {
                if (!Set.of("catalog", "config.properties", "access-control.properties").contains(file.getFileName().toString())) {
                    Files.createSymbolicLink(snapshot.resolve(file.getFileName()), file);
                }
            }
        }
        if (!bindings.isEmpty()) {
            Path jvm = snapshot.resolve("jvm.config");
            StringBuilder options = new StringBuilder(Files.readString(jvm));
            Files.delete(jvm); // replace only the private snapshot symlink
            bindings.forEach((key, value) -> options.append("\n-Daddp.").append(key).append("=").append(value).append("\n"));
            Files.writeString(jvm, options);
        }
        var config = new Properties();
        config.putAll(loadPropertiesFrom(etc.resolve("config.properties").toString()));
        require("static".equals(config.getProperty("catalog.management", "static")), "static catalogs required");
        config.setProperty("catalog.config-dir", catalogs.toString());
        Path opa = snapshot.resolve("access-control.properties");
        Path readonly = etc.resolve("readonly.properties");
        require("read-only".equals(loadPropertiesFrom(readonly.toString()).get("access-control.name")), "read-only control required");
        config.setProperty("access-control.config-files", opa + "," + readonly);
        var policy = new Properties();
        policy.putAll(loadPropertiesFrom(etc.resolve("access-control.properties").toString()));
        require("opa".equals(policy.getProperty("access-control.name")), "OPA control required");
        URI base = URI.create(policy.getProperty("opa.policy.uri"));
        require(base.isAbsolute() && base.getHost() != null && base.getUserInfo() == null &&
                base.getQuery() == null && base.getFragment() == null, "invalid callback URI");
        String digest = HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(manifest));
        policy.setProperty("opa.policy.uri", base + "/" + digest);
        try (var out = Files.newOutputStream(opa)) { policy.store(out, null); }
        try (var out = Files.newOutputStream(snapshot.resolve("config.properties"))) { config.store(out, null); }
        System.out.println(snapshot);
    }

    private static List<Source> readSources(byte[] manifest) throws BindingMismatch {
        var sources = JsonCodec.listJsonCodec(Source.class).fromJson(manifest);
        require(!sources.isEmpty(), "empty deployment");
        var ids = new HashSet<Long>();
        var aliases = new HashSet<String>();
        for (Source source : sources) {
            require("doris".equals(source.engine_type()) == (source.replica() != null), "invalid replica role");
            if (source.replica() != null) {
                Replica r = source.replica();
                require(r.engine_id() > 0 && ids.add(r.engine_id()) && r.version() > 0 && r.sealed() &&
                        r.host().matches("[a-zA-Z0-9.-]+") && r.port() > 0 && r.port() <= 65535 &&
                        (!validJdbcHost(source.host(), r.host()) && !validJdbcHost(r.host(), source.host()) || source.port() != r.port()) &&
                        r.user().matches("[a-zA-Z_][a-zA-Z_0-9]*") && r.user().equals(source.jdbc_user()) &&
                        !Set.of("root","admin").contains(r.user().toLowerCase(java.util.Locale.ROOT)) &&
                        r.fe().matches("[a-zA-Z0-9_-]+") && r.cluster_id() > 0 &&
                        source.database().matches("[a-z_][a-z0-9_]*") && r.table().matches("[a-z_][a-z0-9_]*") &&
                        validPartitions(r.partitions()), "invalid sealed Doris deployment");
            }
            require(source.engine_id() > 0 && source.version() > 0 && ids.add(source.engine_id()) &&
                    source.catalog().matches("[a-z][a-z0-9_]*") && aliases.add(source.catalog()), "invalid source registration");
        }
        return sources;
    }

    private static boolean validPartitions(String partitions) {
        if (partitions == null || partitions.length() > 8192) {
            return false;
        }
        long previous = 0;
        for (String pair : partitions.split(",", -1)) {
            if (!pair.matches("[1-9][0-9]*:[1-9][0-9]*")) {
                return false;
            }
            int separator = pair.indexOf(':');
            long id = Long.parseLong(pair.substring(0, separator));
            if (id <= previous || Long.parseLong(pair.substring(separator + 1)) <= 0) {
                return false;
            }
            previous = id;
        }
        return true;
    }

    private static String validateCatalog(Source source, Map<String, String> settings) throws Exception {
        String kind = source.engine_type();
        String label = source.catalog() + ": ";
        boolean clickHouse = "clickhouse".equals(kind);
        boolean pinned = "starrocks".equals(kind) || source.replica() != null;
        boolean mysql = "mysql".equals(kind) || pinned;
        if (clickHouse) {
            require(source.jdbc_port() != null && source.jdbc_port() > 0 && source.jdbc_port() <= 65535 &&
                    source.jdbc_port() != source.port() && source.server_uuid() != null &&
                    source.server_certificate_sha256() == null &&
                    source.server_uuid().matches("[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}") &&
                    !source.server_uuid().equals("00000000-0000-0000-0000-000000000000") &&
                    source.database().matches("[a-z_][a-z0-9_]*") && source.jdbc_host().matches("[a-z0-9.-]+"),
                    label + "unverified connector configuration");
        }
        else if (pinned) {
            require(source.jdbc_port() == null && source.server_uuid() == null &&
                    source.server_certificate_sha256() != null &&
                    source.server_certificate_sha256().matches("[a-fA-F0-9]{64}") &&
                    source.jdbc_host().matches("[a-z0-9.-]+"),
                    label + "unverified FE identity");
            require(Files.isRegularFile(Path.of("/etc/trino/catalog", source.catalog() + ".p12")),
                    label + "FE truststore is missing");
        }
        else {
            require(source.jdbc_port() == null && source.server_uuid() == null && source.server_certificate_sha256() == null,
                    label + "unverified connector configuration");
        }
        String connector = clickHouse ? "clickhouse" : (mysql ? "mysql" : kind);
        require(("postgresql".equals(kind) || mysql || clickHouse) && connector.equals(settings.get("connector.name")) &&
                source.port() > 0 && source.port() <= 65535 && !source.database().isEmpty() &&
                source.user() != null && !source.user().isEmpty() &&
                source.jdbc_user() != null && !source.jdbc_user().isEmpty() && !source.jdbc_user().contains("${") &&
                source.jdbc_user().equals(settings.get("connection-user")) &&
                Set.of("connector.name", "connection-user", "connection-password", "connection-url").containsAll(settings.keySet()),
                label + "unverified connector configuration");
        String url = settings.get("connection-url");
        require(url != null && url.startsWith("jdbc:" + (mysql ? "mysql" : kind) + "://"), label + "catalog endpoint differs from registered source");
        URI uri = new URI(url.substring("jdbc:".length()));
        // Both MySQL protocol sources select the database via setCatalog after login.
        String expectedPath = mysql ? "" : "/" + source.database();
        String query = uri.getRawQuery();
        boolean validQuery = pinned ? starRocksQuery(source.catalog()).equals(query)
                : query == null || !clickHouse && (mysql ? "sslMode=VERIFY_IDENTITY" : "sslmode=verify-full").equals(query);
        require(uri.getHost() != null && uri.getHost().equalsIgnoreCase(source.jdbc_host()) &&
                validJdbcHost(source.replica() == null ? source.host() : source.replica().host(), source.jdbc_host()) &&
                uri.getPort() == (source.replica() != null ? source.replica().port() : clickHouse ? source.jdbc_port() : source.port()) &&
                uri.getUserInfo() == null && uri.getFragment() == null && expectedPath.equals(uri.getRawPath()) &&
                !source.database().matches(".*[/;%?#].*") && validQuery,
                label + "catalog endpoint differs from registered source");
        return url;
    }

    private static String starRocksQuery(String catalog) {
        return "sslMode=VERIFY_IDENTITY&trustCertificateKeyStoreUrl=file:/etc/trino/catalog/" + catalog + ".p12&trustCertificateKeyStorePassword=";
    }

    private static boolean validJdbcHost(String registered, String jdbc) {
        return jdbc.equalsIgnoreCase(registered) || (jdbc.equalsIgnoreCase("host.docker.internal") &&
                ("localhost".equalsIgnoreCase(registered) || "127.0.0.1".equals(registered)));
    }

    // Run the identity check on the same JDBC URL and with the same source
    // account as the connector. It reads no business table.
    private static void verifyLogin(Source source, String url, String password, Properties bindings) throws Exception {
        boolean postgres = source.engine_type().equals("postgresql");
        boolean clickHouse = source.engine_type().equals("clickhouse");
        var driverClass = Class.forName(clickHouse ? "com.clickhouse.jdbc.DriverV1" : postgres ? "org.postgresql.Driver" : "com.mysql.cj.jdbc.Driver");
        var credentials = new Properties();
        credentials.setProperty("user", source.jdbc_user());
        if (password != null) {
            if (password.startsWith("${ENV:") && password.endsWith("}")) {
                password = System.getenv(password.substring(6, password.length() - 1));
                require(password != null, "source credential unavailable");
            }
            credentials.setProperty("password", password);
        }
        credentials.setProperty("connectTimeout", postgres ? "5" : "5000");
        credentials.setProperty("socketTimeout", postgres ? "5" : "5000");
        if (source.replica() != null) {
            credentials.setProperty("connectTimeout", "1000");
            credentials.setProperty("autoReconnect", "false");
        }
        if (clickHouse) {
            var driver = (java.sql.Driver) driverClass.getConstructor().newInstance();
            try (var connection = driver.connect(url, credentials);
                 var statement = connection.createStatement();
                 var rows = statement.executeQuery("SELECT currentDatabase(), currentUser(), toString(serverUUID()), getSetting('readonly')")) {
                require(rows.next() && source.database().equals(rows.getString(1)) && source.jdbc_user().equals(rows.getString(2))
                        && source.server_uuid().equals(rows.getString(3)) && rows.getInt(4) == 1, "ClickHouse identity differs");
            }
            catch (SQLException failure) {
                throw new BindingMismatch("source database login could not be verified");
            }
            return;
        }
        try (var connection = DriverManager.getConnection(url, credentials)) {
            if (!postgres) {
                connection.setCatalog(source.database());
            }
            try (var statement = connection.createStatement();
                 var rows = statement.executeQuery(postgres ? "SELECT current_database(), session_user" : "SELECT DATABASE(), CURRENT_USER()")) {
                require(rows.next() && source.database().equals(rows.getString(1)), "source database identity differs");
                String account = rows.getString(2);
                if (!postgres) {
                    account = normalizeMysqlAccount(account);
                }
                require(source.jdbc_user().equals(account), "source account identity differs");
            }
            if (source.replica() != null) {
                Replica r = source.replica();
                String key = "doris." + source.catalog() + ".";
                bindings.setProperty(key + "database", source.database());
                bindings.setProperty(key + "user", r.user());
                bindings.setProperty(key + "table", r.table());
                bindings.setProperty(key + "fe", r.fe());
                bindings.setProperty(key + "cluster", Long.toString(r.cluster_id()));
                bindings.setProperty(key + "partitions", r.partitions());
                // The same verifier runs again on the actual worker connection.
                var verifier = Class.forName("io.trino.plugin.jdbc.DorisRead");
                try {
                    verifier.getMethod("verify", java.sql.Connection.class, Properties.class, String.class)
                            .invoke(null, connection, bindings, key);
                }
                catch (java.lang.reflect.InvocationTargetException failure) {
                    String reason = failure.getCause().getMessage();
                    if ("Doris FE changed".equals(reason) || "Doris snapshot changed".equals(reason)) {
                        throw new BindingMismatch(reason);
                    }
                    throw new BindingMismatch("Doris snapshot identity differs");
                }
            }
            if ("starrocks".equals(source.engine_type())) {
                var tables = new java.util.ArrayList<String>();
                try (var statement = connection.prepareStatement(
                        "SELECT TABLE_NAME FROM information_schema.tables WHERE TABLE_SCHEMA=? AND TABLE_TYPE='BASE TABLE' AND ENGINE='StarRocks'")) {
                    statement.setString(1, source.database());
                    try (var rows = statement.executeQuery()) {
                        while (rows.next()) {
                            String table = rows.getString(1);
                            if (table.matches("[a-zA-Z_][a-zA-Z_0-9]*")) {
                                tables.add(table);
                            }
                        }
                    }
                }
                String prefix = "starrocks." + source.catalog() + ".";
                require(source.database().matches("[a-zA-Z_][a-zA-Z_0-9]*"), "unsupported StarRocks database");
                bindings.setProperty(prefix + "database", source.database());
                for (String table : tables) {
                    var ids = new java.util.TreeSet<Long>();
                    try (var statement = connection.createStatement();
                         var rows = statement.executeQuery("SHOW TABLET FROM `" + source.database() + "`.`" + table + "`")) {
                        while (rows.next()) {
                            long id = rows.getLong("TabletId");
                            require(id > 0 && "NORMAL".equals(rows.getString("State")), "invalid StarRocks tablet");
                            ids.add(id);
                        }
                    }
                    require(!ids.isEmpty(), "missing StarRocks tablets");
                    bindings.setProperty(prefix + "table." + table,
                            ids.stream().map(String::valueOf).collect(java.util.stream.Collectors.joining(",")));
                }
            }
        }
        catch (SQLException failure) {
            throw new BindingMismatch("source database login could not be verified");
        }
    }

    private static String normalizeMysqlAccount(String account) {
        if (account == null) {
            return null;
        }
        if (account.startsWith("'") && account.contains("'@")) {
            return account.substring(1, account.indexOf("'@"));
        }
        int at = account.lastIndexOf('@');
        return at >= 0 ? account.substring(0, at) : account;
    }

    private static void verifyServerCertificate(Source source, String url) throws Exception {
        if (!"starrocks".equals(source.engine_type()) && source.replica() == null) {
            return;
        }
        var store = KeyStore.getInstance("PKCS12");
        try (var input = Files.newInputStream(Path.of("/etc/trino/catalog", source.catalog() + ".p12"))) {
            store.load(input, new char[0]);
        }
        var aliases = store.aliases();
        require(aliases.hasMoreElements(), source.catalog() + ": FE truststore is empty");
        String alias = aliases.nextElement();
        require(!aliases.hasMoreElements(), source.catalog() + ": FE truststore must pin one FE certificate");
        var certificate = store.getCertificate(alias);
        require(certificate instanceof X509Certificate, source.catalog() + ": FE truststore entry is not an X509 certificate");
        if (source.replica() != null) {
            var fe = (X509Certificate) certificate;
            require(fe.getSubjectX500Principal().equals(fe.getIssuerX500Principal()), "dedicated Doris FE certificate required");
            fe.verify(fe.getPublicKey());
            fe.checkValidity();
        }
        String actual = HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(certificate.getEncoded()));
        require(actual.equalsIgnoreCase(source.server_certificate_sha256()), source.catalog() + ": FE certificate differs");
    }

    private static final class BindingMismatch extends Exception {
        BindingMismatch(String message) { super(message); }
    }

    private static void require(boolean condition, String message) throws BindingMismatch {
        if (!condition) { throw new BindingMismatch(message); }
    }
}
