package io.trino.plugin.jdbc;

import java.sql.Connection;
import java.sql.SQLException;
import java.sql.Statement;
import java.util.TreeSet;
import java.util.regex.Pattern;
import java.util.stream.Collectors;

public final class StarRocksRead {
    private static final Pattern TRUST = Pattern.compile(
            ".*[?&]trustCertificateKeyStoreUrl=file:/etc/trino/catalog/([a-z][a-z0-9_]*)[.]p12&trustCertificateKeyStorePassword=");

    static String dorisPrefix(Connection connection) throws SQLException {
        var matcher = TRUST.matcher(connection.getMetaData().getURL());
        if (!matcher.matches()) {
            return null;
        }
        String prefix = "addp.doris." + matcher.group(1) + ".";
        return System.getProperty(prefix + "database") == null ? null : prefix;
    }

    private StarRocksRead() {}

    public static String prefix(Connection connection) throws SQLException {
        var matcher = TRUST.matcher(connection.getMetaData().getURL());
        if (!matcher.matches()) {
            return null;
        }
        String catalog = matcher.group(1);
        if (System.getProperty("addp.doris." + catalog + ".database") != null) {
            return null;
        }
        return "addp.starrocks." + catalog + ".";
    }

    public static String tablets(String prefix, RemoteTableName remote) throws SQLException {
        String database = System.getProperty(prefix + "database");
        String ids = System.getProperty(prefix + "table." + remote.getTableName());
        if (database == null || !database.equals(remote.getCatalogName().orElse(null)) ||
                ids == null || !remote.getTableName().matches("[a-zA-Z_][a-zA-Z_0-9]*")) {
            throw new SQLException("unapproved StarRocks table");
        }
        return ids;
    }

    static void check(Statement statement, RemoteTableName remote) throws SQLException {
        String prefix = prefix(statement.getConnection());
        String expected = tablets(prefix, remote);
        String database = remote.getCatalogName().orElseThrow();
        String table = remote.getTableName();
        String user;
        try (var rows = statement.executeQuery("SELECT current_version(), catalog(), current_role(), current_user()")) {
            if (!rows.next() || !rows.getString(1).matches("3[.]5[.]21-[0-9a-f]+") ||
                    !"default_catalog".equals(rows.getString(2)) || !"NONE".equals(rows.getString(3))) {
                throw new SQLException("unverified StarRocks session");
            }
            user = rows.getString(4);
        }
        // TABLET restricts physical tables, but does not restrict an intervening view.
        try (var rows = statement.executeQuery("SHOW GRANTS")) {
            String grant = "GRANT SELECT ON ALL TABLES IN DATABASE " + database + " TO USER " + user;
            if (!rows.next() || !"default_catalog".equals(rows.getString(2)) ||
                    !grant.equals(rows.getString(3)) || rows.next()) {
                throw new SQLException("unverified StarRocks grants");
            }
        }
        statement.execute("SET enable_materialized_view_rewrite=false");
        var ids = new TreeSet<Long>();
        try (var rows = statement.executeQuery("SHOW TABLET FROM `" + database + "`.`" + table + "`")) {
            while (rows.next()) {
                if (!"NORMAL".equals(rows.getString("State"))) {
                    throw new SQLException("unavailable StarRocks tablet");
                }
                ids.add(rows.getLong("TabletId"));
            }
        }
        if (!expected.equals(ids.stream().map(String::valueOf).collect(Collectors.joining(",")))) {
            throw new SQLException("StarRocks tablets changed");
        }
    }
}
