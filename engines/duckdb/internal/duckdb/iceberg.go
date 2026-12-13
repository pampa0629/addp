package duckdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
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

// ReadIcebergPage keeps storage credentials in a fresh database. Both reads use
// the same immutable metadata file selected and authenticated by System.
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
	location := lease.Version.MetadataLocation
	if strings.ContainsAny(location, "*?[") { // read_blob accepts glob patterns.
		return nil, client.ErrIcebergReadChanged
	}
	var metadata []byte
	if err := conn.QueryRowContext(ctx, "SELECT content FROM read_blob(?)", location).Scan(&metadata); err != nil {
		return nil, errors.New("could not load the authorized Iceberg metadata")
	}
	fields, err := icebergrest.PinnedFields(metadata, lease.TableUUID, lease.Version.SnapshotID)
	if err != nil {
		return nil, client.ErrIcebergReadChanged
	}
	// PinnedFields verified this file's current snapshot. snapshot_from_id
	// would use its original schema, ignoring subsequent schema-only commits.
	result, err := ExecuteQuery(ctx, conn, "SELECT * FROM iceberg_scan(?) ORDER BY ALL LIMIT ? OFFSET ?", location, limit+1, offset)
	if err != nil {
		return nil, errors.New("could not read the authorized Iceberg snapshot")
	}
	if err := bindIcebergFields(result.Fields, fields); err != nil {
		return nil, err
	}
	page := &client.IcebergPage{TableUUID: lease.TableUUID, Version: lease.Version, HasMore: len(result.Rows) > limit, Query: plugin.QueryResult{Columns: result.Columns, Fields: result.Fields, Rows: result.Rows}}
	if page.HasMore {
		page.Query.Rows = page.Query.Rows[:limit]
	}
	return page, nil
}

// Bind by exact output name, never position. Keep DuckDB's result descriptors
// for serializing nested values, but use the source's required/optional flag.
func bindIcebergFields(output, pinned []datatype.FieldInfo) error {
	if len(output) != len(pinned) {
		return client.ErrIcebergReadChanged
	}
	byName := make(map[string]datatype.FieldInfo, len(pinned))
	for _, field := range pinned {
		byName[field.Name] = field
	}
	for i, column := range output {
		field, ok := byName[column.Name]
		if !ok || field.Type != column.Type {
			return client.ErrIcebergReadChanged
		}
		output[i].Iceberg = field.Iceberg
		output[i].Nullable = field.Nullable
		delete(byName, column.Name)
	}
	return nil
}
