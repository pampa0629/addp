package duckdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/addp/common/engine/plugins/icebergrest"
)

// The caller owns a fresh in-memory database for this execution. Credentials
// are scoped to the table there and disappear when the database is closed.
func mountIcebergReadLease(ctx context.Context, conn *sql.Conn, lease *icebergrest.ReadLease, endpoint, region string, tls bool) error {
	if lease == nil || lease.Table == nil || !lease.ExpiresAt.After(time.Now()) {
		return errors.New("Iceberg read lease is missing or expired")
	}
	for _, ext := range []string{"httpfs", "avro", "iceberg"} {
		if err := ensureDuckDBExtension(ctx, conn, ext, ext); err != nil {
			return err
		}
	}
	key, secret, token := lease.S3Credentials()
	stmt := fmt.Sprintf("CREATE TEMPORARY SECRET addp_iceberg (TYPE s3, KEY_ID %s, SECRET %s, SESSION_TOKEN %s, REGION %s, ENDPOINT %s, URL_STYLE 'path', USE_SSL %t, SCOPE %s)",
		duckDBString(key), duckDBString(secret), duckDBString(token), duckDBString(region), duckDBString(endpoint), tls, duckDBString(lease.Table.Metadata.Location+"/"))
	if _, err := conn.ExecContext(ctx, stmt); err != nil {
		return errors.New("could not install table-scoped Iceberg session credentials")
	}
	return nil
}
