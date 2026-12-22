package io.trino.plugin.jdbc;

import java.sql.SQLException;
import java.sql.Statement;
import java.util.TreeSet;

// Only compiled into the isolated test Worker. The test has one known table per snapshot.
final class DorisObservation {
    private DorisObservation() {}

    static void check(Statement statement, RemoteTableName remote) throws SQLException {
        if (!"customers".equals(remote.getTableName()) || !"business".equals(remote.getCatalogName().orElse(null))) {
            throw new SQLException("unexpected relation");
        }
        String host = java.net.URI.create(statement.getConnection().getMetaData().getURL().substring("jdbc:".length())).getHost();
        String[] expected = binding(host);
        try (var rows = statement.executeQuery("SELECT Name, ClusterId, Alive, IsMaster FROM frontends()")) {
            if (!rows.next() || !rows.getString(1).equals(expected[1])
                    || !rows.getString(2).equals(expected[2])
                    || !rows.getBoolean(3) || !rows.getBoolean(4) || rows.next()) {
                throw new SQLException("Doris FE changed");
            }
        }
        try (var rows = statement.executeQuery("SELECT current_user(), current_catalog(), @@version_comment")) {
            if (!rows.next() || !"'reader'@'%'".equals(rows.getString(1)) || !"internal".equals(rows.getString(2))
                    || !"Doris version doris-2.1.0-rc11-91efb6a43d".equals(rows.getString(3)) || rows.next()) {
                throw new SQLException("unexpected Doris session");
            }
        }
        try (var rows = statement.executeQuery("""
                SELECT TABLE_TYPE, ENGINE FROM information_schema.tables
                WHERE TABLE_SCHEMA='business' AND TABLE_NAME='customers'
                """)) {
            if (!rows.next() || !"BASE TABLE".equals(rows.getString(1)) || !"Doris".equals(rows.getString(2)) || rows.next()) {
                throw new SQLException("not a Doris table");
            }
        }
        try (var rows = statement.executeQuery("SHOW PARTITIONS FROM business.customers")) {
            var ids = new TreeSet<String>();
            while (rows.next()) {
                if (!"NORMAL".equals(rows.getString("State")) || !ids.add(rows.getString("PartitionId"))) {
                    throw new SQLException("unexpected Doris partition");
                }
            }
            if (ids.isEmpty() || !String.join(",", ids).equals(expected[3])) {
                throw new SQLException("Doris partition changed");
            }
        }
        if (host.equals(System.getenv("HOLD_HOST"))) {
            OrdinaryReadObservation.afterLock("Doris");
        }
    }

    private static String[] binding(String host) throws SQLException {
        for (int i = 0; System.getenv("FIXTURE_" + i) != null; i++) {
            String[] fields = System.getenv("FIXTURE_" + i).split("[|]");
            if (fields.length == 4 && fields[0].equals(host)) {
                return fields;
            }
        }
        throw new SQLException("unexpected Doris endpoint");
    }
}
