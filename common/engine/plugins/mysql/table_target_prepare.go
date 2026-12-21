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
	w := plugin.CurrentBoundedWrite(ctx)
	if w != nil {
		if !w.Match(path, w.Version) || existed != (w.OriginalDigest != "") || opts.RecreateExisting != (w.Mode == "replace") || w.CreatedDigest != "" {
			return result, plugin.ErrBoundedTargetChanged
		}
		if !w.Creates() {
			result.Disposition = plugin.TableTargetReused
			return result, nil
		}
	}
	if existed {
		if !opts.RecreateExisting {
			result.Disposition = plugin.TableTargetReused
			return result, p.PrepareTableWrite(ctx, info, path, def)
		}
		if w != nil {
			if err := dropBoundedMySQL(ctx, db, database, table, w); err != nil {
				return result, err
			}
		} else if err := p.DeleteResource(ctx, info, path); err != nil {
			return result, err
		}
		result.Disposition = plugin.TableTargetRecreated
	} else {
		result.Disposition = plugin.TableTargetCreated
	}
	// Strict CREATE cannot adopt a concurrent creator's table. MySQL commits
	// DDL before the first observation, so that short interval is not locked.
	if err := plugin.CheckBoundedWrite(ctx); err != nil {
		return result, err
	}
	if err := createMySQLTable(ctx, db, database, table, def.Fields, def.SpatialInfo, shared.MySQLUpsertTargetPolicy{RequireTargetAbsent: true, ExistingDatabase: w != nil}, false); err != nil {
		return plugin.TableTargetPreparation{}, err
	}
	digest := creationDigest(ctx, db, database, table)
	if !existed {
		result.CreationWitness = creationWitness(path, digest)
	}
	if w != nil {
		if digest == "" {
			return result, plugin.ErrBoundedTargetChanged
		}
		w.CreatedDigest = digest
		return result, nil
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

// MySQL DDL implicitly commits. Keep the explicit lock on the same dedicated
// connection through DROP. Losing the connection also releases the lock.
func dropBoundedMySQL(ctx context.Context, db *sql.DB, database, table string, w *plugin.BoundedWrite) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	name := mysqlDialect().QualifiedTable(database, table)
	if _, err = conn.ExecContext(ctx, "LOCK TABLES "+name+" WRITE"); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, "UNLOCK TABLES")
	if creationDigest(ctx, conn, database, table) != w.OriginalDigest {
		return plugin.ErrBoundedTargetChanged
	}
	if err := plugin.CheckBoundedWrite(ctx); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "DROP TABLE "+name)
	return err
}

func lockBoundedMySQL(ctx context.Context, tx *sql.Tx, path plugin.EngineCatalogPath, database, table string) error {
	if w := plugin.CurrentBoundedWrite(ctx); w != nil {
		if _, err := tx.ExecContext(ctx, "SELECT 1 FROM "+mysqlDialect().QualifiedTable(database, table)+" LIMIT 0"); err != nil {
			return err
		}
		if !w.MatchDigest(path, creationDigest(ctx, tx, database, table)) {
			return plugin.ErrBoundedTargetChanged
		}
	}
	return nil
}
