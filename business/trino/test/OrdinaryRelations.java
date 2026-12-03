package io.trino.plugin.jdbc;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.Connection;
import java.sql.SQLException;
import java.sql.Statement;
import java.time.Instant;

// Installed only in the disposable native admission worker.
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
        if (!postgres && !product.equals("MySQL")) {
            throw new SQLException("unsupported JDBC source");
        }
        var remote = handle.getRequiredNamedRelation().getRemoteTableName();
        String namespace = (postgres ? remote.getSchemaName() : remote.getCatalogName()).orElseThrow();
        String name = remote.getTableName();
        connection.setAutoCommit(false);
        if (!lockOrdinary(connection, postgres, namespace, name)) {
            System.err.println("ADDP ordinary probe refused " + product + " " + namespace + " " + name);
            throw new SQLException("uncertified ordinary table");
        }
        synchronized (this) {
            active = null;
        }
        waitForDDLObserver(product);
    }

    // The fixture creates this file only for its concurrent DDL test. The
    // worker retains the physical read transaction while the other session runs.
    private static void waitForDDLObserver(String product) throws SQLException {
        Path hold = Path.of("/tmp/addp-hold-ordinary");
        if (!Files.exists(hold)) {
            return;
        }
        try {
            Files.writeString(Path.of("/tmp/addp-locked-" + product), "locked");
            Instant deadline = Instant.now().plusSeconds(35);
            while (Files.exists(hold)) {
                if (Instant.now().isAfter(deadline)) {
                    throw new SQLException("DDL observer timed out");
                }
                Thread.sleep(40);
            }
        }
        catch (InterruptedException error) {
            Thread.currentThread().interrupt();
            throw new SQLException("interrupted during fixture observation", error);
        }
        catch (IOException error) {
            throw new SQLException("fixture observation failed", error);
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
                    throw new SQLException("fixture relation was not found");
                }
                return rows.getString(1);
            }
        }
    }
}
