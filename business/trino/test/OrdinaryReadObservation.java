package io.trino.plugin.jdbc;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.SQLException;
import java.time.Instant;

final class OrdinaryReadObservation {
    private OrdinaryReadObservation() {}

    // The fixture creates this file only for its concurrent DDL test. The
    // worker retains the physical read transaction while the other session runs.
    static void afterLock(String product) throws SQLException {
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
}
