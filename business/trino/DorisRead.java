package io.trino.plugin.jdbc;

import java.sql.Connection;
import java.sql.SQLException;
import java.sql.Statement;
import java.util.Properties;
import java.util.TreeMap;
import java.util.stream.Collectors;

// Only a sealed snapshot can be published. Doris does not provide a JDBC DDL
// lock here. Maintenance must drain the catalog and publish a new snapshot.
public final class DorisRead {
    private DorisRead() {}

    public static void verify(Connection connection, Properties values, String key) throws SQLException {
        try (var statement = connection.createStatement()) {
            verify(statement, values, key);
        }
    }

    static void check(Statement statement, RemoteTableName remote, String key) throws SQLException {
        if (!remote.getTableName().equals(System.getProperty(key + "table")) ||
                !remote.getCatalogName().orElseThrow().equals(System.getProperty(key + "database"))) {
            throw new SQLException("unapproved Doris relation");
        }
        verify(statement, System.getProperties(), key);
    }

    private static void verify(Statement statement, Properties values, String key) throws SQLException {
        String database = values.getProperty(key + "database");
        String table = values.getProperty(key + "table");
        String account = "'" + values.getProperty(key + "user") + "'@'%'";
        if (!database.matches("[a-z_][a-z0-9_]*") || !table.matches("[a-z_][a-z0-9_]*")) {
            throw new SQLException("unsupported Doris identifier");
        }
        try (var rows = statement.executeQuery("SELECT Name, ClusterId, Alive, IsMaster FROM frontends()")) {
            if (!rows.next() || !values.getProperty(key + "fe").equals(rows.getString(1)) ||
                    !values.getProperty(key + "cluster").equals(rows.getString(2)) ||
                    !rows.getBoolean(3) || !rows.getBoolean(4) || rows.next()) {
                throw new SQLException("Doris FE changed");
            }
        }
        try (var rows = statement.executeQuery("SELECT current_user(), current_catalog(), @@version_comment")) {
            if (!rows.next() || !account.equals(rows.getString(1)) || !"internal".equals(rows.getString(2)) ||
                    !"Doris version doris-2.1.0-rc11-91efb6a43d".equals(rows.getString(3)) || rows.next()) {
                throw new SQLException("unverified Doris session");
            }
        }
        try (var rows = statement.executeQuery("SHOW GRANTS")) {
            if (rows.getMetaData().getColumnCount() != 10 || !rows.next() || !account.equals(rows.getString(1)) || !"Yes".equals(rows.getString(2)) ||
                    !"".equals(rows.getString(3)) || !absent(rows.getString(4)) || !absent(rows.getString(5)) ||
                    !"internal.information_schema: Select_priv ; internal.mysql: Select_priv".equals(String.valueOf(rows.getString(6)).trim()) ||
                    !("internal." + database + "." + table + ": Select_priv").equals(String.valueOf(rows.getString(7)).trim()) ||
                    !absent(rows.getString(8)) || !absent(rows.getString(9)) || !"normal: Usage_priv".equals(String.valueOf(rows.getString(10)).trim()) || rows.next()) {
                throw new SQLException("unverified Doris grants");
            }
        }
        try (var rows = statement.executeQuery("SELECT TABLE_TYPE, ENGINE FROM information_schema.tables WHERE TABLE_SCHEMA='" +
                database + "' AND TABLE_NAME='" + table + "'")) {
            if (!rows.next() || !"BASE TABLE".equals(rows.getString(1)) || !"Doris".equals(rows.getString(2)) || rows.next()) {
                throw new SQLException("not a Doris table");
            }
        }
        var versions = new TreeMap<Long, Long>();
        try (var rows = statement.executeQuery("SHOW PARTITIONS FROM `" + database + "`.`" + table + "`")) {
            while (rows.next()) {
                long id = rows.getLong("PartitionId");
                long version = rows.getLong("VisibleVersion");
                if (id <= 0 || version <= 0 || !"NORMAL".equals(rows.getString("State")) || versions.put(id, version) != null) {
                    throw new SQLException("unexpected Doris partition");
                }
            }
        }
        String actual = versions.entrySet().stream().map(entry -> entry.getKey() + ":" + entry.getValue()).collect(Collectors.joining(","));
        if (versions.isEmpty() || !actual.equals(values.getProperty(key + "partitions"))) {
            throw new SQLException("Doris snapshot changed");
        }
    }

    private static boolean absent(String value) {
        return value == null || value.equals("NULL");
    }
}
