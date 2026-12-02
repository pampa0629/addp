package duckdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
)

// The caller owns a fresh in-memory database for this execution. Credentials
// are scoped to the table there and disappear when the database is closed.
func mountIcebergReadLease(ctx context.Context, conn *sql.Conn, lease *client.IcebergRuntimeRead) error {
	if lease == nil || !lease.ExpiresAt.After(time.Now()) {
		return errors.New("Iceberg read lease is missing or expired")
	}
	for _, ext := range []string{"httpfs", "avro", "iceberg"} {
		if err := ensureDuckDBExtension(ctx, conn, ext, ext); err != nil {
			return err
		}
	}
	stmt := fmt.Sprintf("CREATE TEMPORARY SECRET addp_iceberg (TYPE s3, KEY_ID %s, SECRET %s, SESSION_TOKEN %s, REGION %s, ENDPOINT %s, URL_STYLE 'path', USE_SSL %t, SCOPE %s)", duckDBString(lease.AccessKey), duckDBString(lease.SecretKey), duckDBString(lease.SessionToken), duckDBString(lease.Region), duckDBString(lease.Endpoint), lease.TLS, duckDBString(lease.Location+"/"))
	if _, err := conn.ExecContext(ctx, stmt); err != nil {
		return errors.New("could not install table-scoped Iceberg session credentials")
	}
	return nil
}

// ReadIcebergPage keeps storage credentials in a fresh database. The only statement
// accepted by this connection reads the version selected and authenticated by System.
func ReadIcebergPage(ctx context.Context, lease *client.IcebergRuntimeRead, offset, limit int, options FederatedSessionOptions) (*client.IcebergPage, error) {
	if lease == nil || limit < 1 || limit > 2000 || offset < 0 {
		return nil, errors.New("invalid Iceberg page")
	}
	// DuckDB 1.4.5 with one scan thread drops surviving rows when the same
	// snapshot contains position and equality deletes. Respect the instance budget.
	if options.Threads < 2 {
		return nil, errors.New("Iceberg snapshot reads require at least two DuckDB threads")
	}
	ctx, cancel := context.WithDeadline(ctx, lease.ExpiresAt)
	defer cancel()
	db, conn, err := openQueryConnection(ctx, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	defer conn.Close()
	if err := configureFederatedSession(ctx, conn, options); err != nil {
		return nil, err
	}
	if err := mountIcebergReadLease(ctx, conn, lease); err != nil {
		return nil, err
	}
	scan := "iceberg_scan(?)"
	args := []any{lease.Version.MetadataLocation}
	if lease.Version.SnapshotID != -1 {
		scan = "iceberg_scan(?,snapshot_from_id=?)"
		args = append(args, lease.Version.SnapshotID)
	}
	result, err := ExecuteQuery(ctx, conn, "SELECT * FROM "+scan+" ORDER BY ALL LIMIT ? OFFSET ?", append(args, limit+1, offset)...)
	if err != nil {
		return nil, errors.New("could not read the authorized Iceberg snapshot")
	}
	page := &client.IcebergPage{TableUUID: lease.TableUUID, Version: lease.Version, HasMore: len(result.Rows) > limit, Query: plugin.QueryResult{Columns: result.Columns, Fields: result.Fields, Rows: result.Rows}}
	if page.HasMore {
		page.Query.Rows = page.Query.Rows[:limit]
	}
	return page, nil
}
