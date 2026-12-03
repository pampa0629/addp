import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.Connection;
import java.sql.DriverManager;
import java.sql.SQLException;
import java.sql.Statement;
import java.util.Properties;

// Admission only. Runs with the coordinator image's JDBC driver and reader.
// The independent observer holds the DDL connection outside the coordinator.
public class OrdinaryTableProbe {
    public static void main(String[] args) throws Exception {
        boolean pg = switch (args[0]) {
            case "pg_source" -> true;
            case "mysql_source" -> false;
            default -> throw new IllegalArgumentException("unknown admission source");
        };
        Properties settings = new Properties();
        try (var file = Files.newBufferedReader(Path.of("/etc/trino/catalog", args[0] + ".properties"))) {
            settings.load(file);
        }
        Class.forName(pg ? "org.postgresql.Driver" : "com.mysql.cj.jdbc.Driver");
        try (Connection c = DriverManager.getConnection(settings.getProperty("connection-url"),
                settings.getProperty("connection-user"), settings.getProperty("connection-password"))) {
            c.setReadOnly(true);
            c.setAutoCommit(false);
            String schema = pg ? "public" : "addp_test";
            String table = pg ? "orders" : "customers";
            String viewSchema = pg ? "information_schema" : schema;
            String view = pg ? "tables" : "slow_read";
            String session = pg ? "SELECT pg_backend_pid()" : "SELECT CONNECTION_ID()";
            try (Statement s = c.createStatement()) {
                long sessionId = scalar(s, session);
                if (lockOrdinary(c, pg, viewSchema, view) || !lockOrdinary(c, pg, schema, table)) {
                    throw new SQLException("unexpected view or base table decision");
                }
                String target = (pg ? "ONLY " : "") + qualified(pg, schema, table);
                System.out.println("locked " + sessionId);
                System.out.flush();
                if (!"read".equals(new BufferedReader(new InputStreamReader(System.in)).readLine())) {
                    throw new SQLException("independent DDL check did not complete");
                }
                if (scalar(s, "SELECT count(*) FROM " + target) != 2 || scalar(s, session) != sessionId) {
                    throw new SQLException("source session or row count changed");
                }
                c.rollback();
                System.out.println("released " + sessionId);
            }
        }
    }

    private static String qualified(boolean pg, String schema, String table) {
        String quote = pg ? "\"" : "`";
        return quote + schema.replace(quote, quote + quote) + quote + "." + quote + table.replace(quote, quote + quote) + quote;
    }

    private static boolean lockOrdinary(Connection c, boolean pg, String schema, String table) throws SQLException {
        // Reject a view before sending any SQL that would expand it. Recheck the
        // kind once DDL is excluded for the lifetime of the physical read.
        if (!"BASE TABLE".equals(relationKind(c, pg, schema, table))) { return false; }
        String target = qualified(pg, schema, table);
        try (var s = c.createStatement()) {
            if (pg) {
                s.execute("LOCK TABLE ONLY " + target + " IN ACCESS SHARE MODE");
            } else {
                try (var empty = s.executeQuery("SELECT 1 FROM " + target + " LIMIT 0")) {
                    if (empty.next()) { throw new SQLException("metadata lock returned a row"); }
                }
                try (var rows = s.executeQuery("SHOW CREATE TABLE " + target)) {
                    if (!rows.next() || !rows.getString(2).startsWith("CREATE TABLE ")) { return false; }
                }
            }
        }
        return "BASE TABLE".equals(relationKind(c, pg, schema, table));
    }

    private static String relationKind(Connection c, boolean pg, String schema, String table) throws SQLException {
        String query = pg
                ? "SELECT CASE WHEN r.relkind='v' THEN 'VIEW' WHEN r.relkind='r' AND NOT r.relrowsecurity AND NOT r.relispartition THEN 'BASE TABLE' END FROM pg_catalog.pg_class r JOIN pg_catalog.pg_namespace n ON n.oid=r.relnamespace WHERE n.nspname=? AND r.relname=?"
                : "SELECT CASE WHEN TABLE_TYPE='VIEW' THEN 'VIEW' WHEN TABLE_TYPE='BASE TABLE' AND ENGINE='InnoDB' THEN 'BASE TABLE' END FROM information_schema.tables WHERE BINARY table_schema=? AND BINARY table_name=?";
        try (var statement = c.prepareStatement(query)) {
            statement.setString(1, schema);
            statement.setString(2, table);
            try (var rows = statement.executeQuery()) {
                if (!rows.next()) { throw new SQLException("fixture relation was not found"); }
                return rows.getString(1);
            }
        }
    }

    private static long scalar(Statement statement, String query) throws SQLException {
        try (var rows = statement.executeQuery(query)) {
            if (!rows.next()) { throw new SQLException("missing scalar"); }
            return rows.getLong(1);
        }
    }
}
