package mysql

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/shared"
)

// TableIdentitySQL is shared with the System verifier. Require an exact
// native name. Do not guess the server's filename encoding or a partition.
const TableIdentitySQL = `SELECT CONCAT(@@server_uuid,'/',i.table_id)
 FROM information_schema.tables t JOIN information_schema.innodb_tables i
 ON BINARY i.name=BINARY CONCAT(t.table_schema,'/',t.table_name)
 WHERE BINARY t.table_schema=BINARY ? AND BINARY t.table_name=BINARY ?
 AND t.table_type='BASE TABLE' AND t.engine='InnoDB'`

func creationDigest(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, database, table string) string {
	if strings.ContainsAny(database+table, "/@#") {
		return ""
	}
	var native string
	if err := q.QueryRowContext(ctx, TableIdentitySQL, database, table).Scan(&native); err != nil || native == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(native)))
}

func creationWitness(path plugin.EngineCatalogPath, digest string) string {
	if digest == "" || path.EngineID == 0 || len(path.Segments) != 3 || path.Segments[1].Term != plugin.EngineCatalogTermDatabase {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("mysql/v1/%d/%q/%q/%s", path.EngineID, path.Segments[1].Name, path.Segments[2].Name, digest))))
}

func (p *MySQLPlugin) PrepareTableTarget(ctx context.Context, info plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.TableTargetPrepareOptions) (plugin.TableTargetPreparation, error) {
	var result plugin.TableTargetPreparation
	def := opts.Definition
	if err := p.CheckTableWriteDefinition(plugin.TableWriteDefinitionFromOptions(def)).UnsupportedError(); err != nil {
		return result, err
	}
	database, table, err := mysqlTablePathParts(path)
	if err != nil {
		return result, err
	}
	dsn, err := p.serverDSN(info)
	if err != nil {
		return result, err
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return result, err
	}
	defer db.Close()
	existed, err := mysqlBaseTableExists(ctx, db, database, table)
	if err != nil {
		return result, err
	}
	if existed {
		if !opts.RecreateExisting {
			result.Disposition = plugin.TableTargetReused
			return result, p.PrepareTableWrite(ctx, info, path, def)
		}
		if err := p.DeleteResource(ctx, info, path); err != nil {
			return result, err
		}
		result.Disposition = plugin.TableTargetRecreated
	} else {
		result.Disposition = plugin.TableTargetCreated
	}
	// Strict CREATE cannot adopt a concurrent creator's table. MySQL commits
	// DDL before the first observation, so that short interval is not locked.
	if err := createMySQLTable(ctx, db, database, table, def.Fields, def.SpatialInfo, shared.MySQLUpsertTargetPolicy{RequireTargetAbsent: true}, false); err != nil {
		return plugin.TableTargetPreparation{}, err
	}
	if !existed {
		result.CreationWitness = creationWitness(path, creationDigest(ctx, db, database, table))
	}
	if err := finishMySQLTable(ctx, db, database, table, mysqlWriteFields(def.Fields), def.SpatialInfo); err != nil {
		return plugin.TableTargetPreparation{}, err
	}
	return result, nil
}

// Referencing the table acquires a metadata lock for the transaction,
// including an empty load. Verify before writing, not after COMMIT.
func checkCreation(ctx context.Context, tx *sql.Tx, path plugin.EngineCatalogPath, prep plugin.TableTargetPreparation, database, table string) (string, error) {
	if prep.CreationWitness == "" {
		return "", nil
	}
	if prep.Disposition != plugin.TableTargetCreated {
		return "", fmt.Errorf("unexpected mysql table creation witness")
	}
	if _, err := tx.ExecContext(ctx, "SELECT 1 FROM "+mysqlDialect().QualifiedTable(database, table)+" LIMIT 0"); err != nil {
		return "", fmt.Errorf("lock created mysql table: %w", err)
	}
	digest := creationDigest(ctx, tx, database, table)
	if digest == "" || creationWitness(path, digest) != prep.CreationWitness {
		return "", fmt.Errorf("created mysql table identity unavailable or changed")
	}
	return digest, nil
}
