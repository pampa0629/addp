package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	mysqlprovider "github.com/addp/common/engine/plugins/mysql"
)

// RegisterMySQLCDCTarget records the approval projected by Transfer. The worker
// connection contributes the endpoint only; registration uses a System-only secret.
func RegisterMySQLCDCTarget(ctx context.Context, directory string, connection plugin.ConnectionInfo, target *client.ApprovedCDCTarget) error {
	return syncMySQLCDCTarget(ctx, directory, connection, target, true)
}

// RefreshMySQLCDCTarget only reconciles a binding already registered by target
// preparation. A new execution may never recreate a missing registration.
func RefreshMySQLCDCTarget(ctx context.Context, directory string, connection plugin.ConnectionInfo, target *client.ApprovedCDCTarget) error {
	return syncMySQLCDCTarget(ctx, directory, connection, target, false)
}

func syncMySQLCDCTarget(ctx context.Context, directory string, connection plugin.ConnectionInfo, target *client.ApprovedCDCTarget, allowInsert bool) error {
	db, err := mysqlprovider.OpenCDCIdentity(directory, target.TenantID, target.EngineID, target.EngineVersion, target.Namespace, connection)
	if err != nil {
		return err
	}
	defer db.Close()
	return recordMySQLCDCApproval(ctx, db, target, allowInsert)
}

func recordMySQLCDCApproval(ctx context.Context, db *sql.DB, target *client.ApprovedCDCTarget, allowInsert bool) error {
	switch strings.ToLower(target.Table) {
	case "_addp_transfer_apply_positions", "_addp_transfer_cdc_approvals":
		return errors.New("reserved CDC facility name")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if allowInsert {
		// The duplicate-key path locks the same row as a concurrent first registration.
		_, err = tx.ExecContext(ctx, `INSERT INTO _addp_transfer_cdc_approvals
		(apply_identity, tenant_id, task_id, engine_id, target_name, server_uuid, engine_version, definition_hash, revision, expires_at)
		VALUES (?, ?, ?, ?, ?, @@server_uuid, ?, ?, ?, ?) ON DUPLICATE KEY UPDATE revision=revision`,
			target.ApplyIdentity, target.TenantID, target.TaskID, target.EngineID, target.Table, target.EngineVersion, target.DefinitionHash, target.Revision, target.ExpiresAt.UTC())
		if err != nil {
			return err
		}
	}
	var revision uint64
	var version int64
	var digest string
	var expires time.Time
	err = tx.QueryRowContext(ctx, `SELECT revision,engine_version,definition_hash,expires_at FROM _addp_transfer_cdc_approvals
		WHERE apply_identity=? AND tenant_id=? AND task_id=? AND engine_id=? AND target_name=? AND server_uuid=@@server_uuid AND UTC_TIMESTAMP(6) < ? FOR UPDATE`,
		target.ApplyIdentity, target.TenantID, target.TaskID, target.EngineID, target.Table, target.ExpiresAt.UTC()).Scan(&revision, &version, &digest, &expires)
	if err != nil {
		return err
	}
	if revision > target.Revision || (revision == target.Revision && (version != target.EngineVersion || digest != target.DefinitionHash || !expires.Equal(target.ExpiresAt))) {
		return errors.New("MySQL CDC approval revision conflicts with an existing registration")
	}
	if revision < target.Revision {
		_, err = tx.ExecContext(ctx, `UPDATE _addp_transfer_cdc_approvals SET revision=?, engine_version=?, definition_hash=?, expires_at=? WHERE apply_identity=?`,
			target.Revision, target.EngineVersion, target.DefinitionHash, target.ExpiresAt.UTC(), target.ApplyIdentity)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
