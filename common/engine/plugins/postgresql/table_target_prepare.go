package postgresql

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/addp/common/engine/plugin"
)

var _ plugin.TableTargetPreparer = (*PostgreSQLPlugin)(nil)

func (p *PostgreSQLPlugin) PrepareTableTarget(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.TableTargetPrepareOptions) (plugin.TableTargetPreparation, error) {
	if err := p.CheckTableWriteDefinition(plugin.TableWriteDefinitionFromOptions(opts.Definition)).UnsupportedError(); err != nil {
		return plugin.TableTargetPreparation{}, err
	}
	schema, table, err := tablePathParts(path)
	if err != nil {
		return plugin.TableTargetPreparation{}, err
	}
	if w := plugin.CurrentBoundedWrite(ctx); w != nil && p.identity == nil {
		// Pin the registered connection through observation and DDL, then
		// return it before opening the independently owned COPY session.
		if path.EngineID == 0 || w.Version <= 0 || !w.Match(path, w.Version) {
			return plugin.TableTargetPreparation{}, plugin.ErrBoundedTargetChanged
		}
		pool, err := p.registeredDB(connInfo, path.EngineID, w.Version)
		if err != nil {
			return plugin.TableTargetPreparation{}, fmt.Errorf("borrow postgresql target pool: %w", err)
		}
		conn, err := plugin.AcquireSQLConnection(ctx, pool)
		if err != nil {
			return plugin.TableTargetPreparation{}, err
		}
		defer conn.Close()
		result, err := p.prepareTableTarget(ctx, conn, path, opts, schema, table)
		if err != nil {
			return result, plugin.SQLExecutionError(errors.Join(err, ctx.Err()))
		}
		return result, nil
	}
	dsn, err := p.BuildDSN(connInfo)
	if err != nil {
		return plugin.TableTargetPreparation{}, fmt.Errorf("build postgresql target dsn: %w", err)
	}
	db, err := sql.Open(p.sqlDriverName(), dsn)
	if err != nil {
		return plugin.TableTargetPreparation{}, fmt.Errorf("open postgresql target connection: %w", err)
	}
	defer db.Close()
	return p.prepareTableTarget(ctx, db, path, opts, schema, table)
}

type postgresPreparationDB interface {
	postgresCatalogQuerier
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

func (p *PostgreSQLPlugin) prepareTableTarget(ctx context.Context, db postgresPreparationDB, path plugin.EngineCatalogPath, opts plugin.TableTargetPrepareOptions, schema, table string) (plugin.TableTargetPreparation, error) {
	// Catalog presence is not filtered by information_schema privileges. Absence
	// is only an observation; the strict CREATE below must win the actual name.
	var existed bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
		WHERE n.nspname=$1 AND c.relname=$2
	)`, schema, table).Scan(&existed)
	if err != nil {
		return plugin.TableTargetPreparation{}, fmt.Errorf("observe postgresql target: %w", err)
	}
	if w := plugin.CurrentBoundedWrite(ctx); w != nil {
		if !w.Match(path, w.Version) || existed != (w.OriginalDigest != "") || opts.RecreateExisting != (w.Mode == "replace") || w.CreatedDigest != "" {
			return plugin.TableTargetPreparation{}, plugin.ErrBoundedTargetChanged
		}
		if !w.Creates() {
			return plugin.TableTargetPreparation{Disposition: plugin.TableTargetReused}, nil
		}
	}
	result, err := prepareObservedPostgresTableTarget(ctx, db, schema, table, opts, existed)
	if witness := decodePostgresCreationWitness(result.CreationWitness); err == nil && p.Type() == "postgresql" && path.EngineID != 0 && witness != nil {
		if w := plugin.CurrentBoundedWrite(ctx); w != nil {
			w.CreatedDigest = postgresWriteDigest(witness)
		}
		witness.EngineID = uint64(path.EngineID)
		result.CreationWitness = postgresCreationWitnessJSON(witness)
	} else {
		if plugin.CurrentBoundedWrite(ctx) != nil && err == nil {
			return plugin.TableTargetPreparation{}, plugin.ErrBoundedTargetChanged
		}
		result.CreationWitness = ""
	}
	return result, err
}

func prepareObservedPostgresTableTarget(ctx context.Context, db postgresPreparationDB, schema, table string, opts plugin.TableTargetPrepareOptions, existed bool) (plugin.TableTargetPreparation, error) {
	disposition := plugin.TableTargetCreated
	if existed {
		disposition = plugin.TableTargetReused
		if opts.RecreateExisting {
			if plugin.CurrentBoundedWrite(ctx) == nil {
				if err := dropPostgresTable(ctx, db, schema, table); err != nil {
					return plugin.TableTargetPreparation{}, err
				}
			}
			disposition = plugin.TableTargetRecreated
		}
	}
	// Never delete after an absent observation. IF NOT EXISTS would silently
	// adopt a concurrent creator's table and falsely report our own creation.
	witness, err := createPostgresTableWithPolicy(ctx, db, schema, table, opts.Definition.Fields, opts.Definition.SpatialInfo, plugin.CurrentBoundedWrite(ctx) == nil, existed && plugin.CurrentBoundedWrite(ctx) == nil)
	if err != nil {
		return plugin.TableTargetPreparation{}, err
	}
	return plugin.TableTargetPreparation{Disposition: disposition, CreationWitness: witness}, nil
}

func postgresWriteDigest(w *postgresCreationWitness) string {
	if w == nil {
		return ""
	}
	native := fmt.Sprintf("%s/%d/%d/%d", w.Cluster, w.Database, w.Namespace, w.Relation)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(native)))
}

func lockBoundedPostgres(ctx context.Context, tx *sql.Tx, path plugin.EngineCatalogPath, schema, table string) error {
	if w := plugin.CurrentBoundedWrite(ctx); w != nil {
		if !w.MatchDigest(path, postgresWriteDigest(observePostgresCreationWitness(ctx, tx, schema, table, true))) {
			return plugin.ErrBoundedTargetChanged
		}
	}
	return nil
}
