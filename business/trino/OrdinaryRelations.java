package io.trino.plugin.jdbc;

import java.sql.Connection;
import java.sql.SQLException;
import java.sql.Statement;

// Called with the JDBC connection that JdbcPageSource uses for its content query.
final class OrdinaryRelations {
    private final JdbcTableHandle handle;
    private Statement active;
    private boolean canceled;

    OrdinaryRelations(JdbcTableHandle handle) {
        this.handle = handle;
    }

    // JdbcPageSource.close may run while the guard waits for a source lock.
    synchronized void cancel() {
        canceled = true;
        if (active != null) {
            try {
                active.cancel();
            }
            catch (SQLException ignored) {
                // The worker can have already finished and closed this statement.
            }
        }
    }

    private synchronized void checking(Statement statement) throws SQLException {
        if (canceled) {
            throw new SQLException("read canceled");
        }
        active = statement;
    }

    void check(Connection connection) throws SQLException {
        if (!handle.isNamedRelation() || handle.getOtherReferencedTables().isEmpty()
                || !handle.getOtherReferencedTables().get().isEmpty()) {
            throw new SQLException("uncertified JDBC relation handle");
        }
        String product = connection.getMetaData().getDatabaseProductName();
        boolean postgres = product.equals("PostgreSQL");
        var remote = handle.getRequiredNamedRelation().getRemoteTableName();
        String name = remote.getTableName();
        if (product.equalsIgnoreCase("ClickHouse")) {
            if (!fixedClickHouseTable(connection, remote.getCatalogName().orElseThrow(), name)) {
                throw new SQLException("uncertified ordinary table");
            }
        }
        else if (product.equals("MySQL") && StarRocksRead.dorisPrefix(connection) != null) {
            try (var statement = connection.createStatement()) {
                checking(statement);
                DorisRead.check(statement, remote, StarRocksRead.dorisPrefix(connection));
            }
        }
        else if (product.equals("MySQL") && StarRocksRead.prefix(connection) != null) {
            try (var statement = connection.createStatement()) {
                checking(statement);
                StarRocksRead.check(statement, remote);
            }
        }
        else {
            if (!postgres && !product.equals("MySQL")) {
                throw new SQLException("unsupported JDBC source");
            }
            String namespace = (postgres ? remote.getSchemaName() : remote.getCatalogName()).orElseThrow();
            connection.setAutoCommit(false);
            if (!lockOrdinary(connection, postgres, namespace, name)) {
                throw new SQLException("uncertified ordinary table");
            }
        }
        synchronized (this) {
            active = null;
        }
    }

    // Atomic exchanges do not wait for readers. Require a deployment with no
    // SQL principal capable of DDL, including via a role. The deployment owns
    // the immutable XML, fixed single-server endpoint and maintenance window.
    private boolean fixedClickHouseTable(Connection c, String database, String table) throws SQLException {
        String url = c.getMetaData().getURL();
        String expected = System.getProperty("addp." + url.split("[?]", 2)[0]);
        if (expected == null) {
            return false;
        }
        String query = """
                SELECT toString(serverUUID()), currentDatabase(), currentUser()
                FROM system.tables AS t
                INNER JOIN system.databases AS d ON t.database = d.name
                WHERE t.database = ? AND t.name = ? AND t.is_temporary = 0
                  AND d.engine = 'Atomic' AND t.engine = 'MergeTree'
                  AND getSetting('readonly') = 1
                  AND (SELECT groupArray(type) FROM system.user_directories) = ['users_xml']
                  AND (SELECT count() FROM system.row_policies) = 0
                  AND (SELECT count() FROM system.grants) > 0
                  AND (SELECT count() FROM system.grants
                       WHERE access_type NOT IN ('SELECT', 'INSERT') OR grant_option) = 0
                  AND (SELECT count() FROM system.columns WHERE database = ? AND table = ?
                       AND default_kind != '') = 0
                """;
        try (var statement = c.prepareStatement(query)) {
            checking(statement);
            statement.setString(1, database);
            statement.setString(2, table);
            statement.setString(3, database);
            statement.setString(4, table);
            try (var rows = statement.executeQuery()) {
                return rows.next() && expected.equals(rows.getString(1)) && database.equals(rows.getString(2))
                        && c.getMetaData().getUserName().equals(rows.getString(3)) && !rows.next();
            }
        }
    }

    private static String qualified(boolean pg, String schema, String table) {
        String quote = pg ? "\"" : "`";
        return quote + schema.replace(quote, quote + quote) + quote + "." + quote + table.replace(quote, quote + quote) + quote;
    }

    private boolean lockOrdinary(Connection c, boolean pg, String schema, String table) throws SQLException {
        // Reject a view before sending any SQL that would expand it. Recheck the
        // kind once DDL is excluded for the lifetime of the physical read.
        if (!"BASE TABLE".equals(relationKind(c, pg, schema, table))) {
            return false;
        }
        String target = qualified(pg, schema, table);
        try (var s = c.createStatement()) {
            checking(s);
            if (pg) {
                s.execute("LOCK TABLE ONLY " + target + " IN ACCESS SHARE MODE");
            }
            else {
                try (var empty = s.executeQuery("SELECT 1 FROM " + target + " LIMIT 0")) {
                    if (empty.next()) {
                        throw new SQLException("metadata lock returned a row");
                    }
                }
                try (var rows = s.executeQuery("SHOW CREATE TABLE " + target)) {
                    if (!rows.next() || !rows.getString(2).startsWith("CREATE TABLE ")) {
                        return false;
                    }
                }
            }
        }
        return "BASE TABLE".equals(relationKind(c, pg, schema, table));
    }

    private String relationKind(Connection c, boolean pg, String schema, String table) throws SQLException {
        String query = pg
                ? "SELECT CASE WHEN r.relkind='v' THEN 'VIEW' WHEN r.relkind='r' AND NOT r.relrowsecurity AND NOT r.relispartition THEN 'BASE TABLE' END FROM pg_catalog.pg_class r JOIN pg_catalog.pg_namespace n ON n.oid=r.relnamespace WHERE n.nspname=? AND r.relname=?"
                : "SELECT CASE WHEN TABLE_TYPE='VIEW' THEN 'VIEW' WHEN TABLE_TYPE='BASE TABLE' AND ENGINE='InnoDB' THEN 'BASE TABLE' END FROM information_schema.tables WHERE BINARY table_schema=? AND BINARY table_name=?";
        try (var statement = c.prepareStatement(query)) {
            checking(statement);
            statement.setString(1, schema);
            statement.setString(2, table);
            try (var rows = statement.executeQuery()) {
                if (!rows.next()) {
                    throw new SQLException("source relation was not found");
                }
                return rows.getString(1);
            }
        }
    }
}
