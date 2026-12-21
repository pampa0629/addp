package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	mysqlprovider "github.com/addp/common/engine/plugins/mysql"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/models"
)

// The catalog binding alone is name-based. Include the live native identity
// in the write boundary, without exposing connection details to the client.
func (v *IndependentGrantTargetVerifier) VerifyTableWriteTarget(ctx context.Context, tenant int64, path plugin.EngineCatalogPath, boundary string) (int64, string, error) {
	return v.verifyTable(ctx, tenant, path, boundary, "")
}

func (v *IndependentGrantTargetVerifier) VerifyCreatedTable(ctx context.Context, tenant int64, path plugin.EngineCatalogPath, boundary, createdDigest string) (int64, string, error) {
	if createdDigest == "" {
		return 0, "", commonapi.ErrBadRequest
	}
	return v.verifyTable(ctx, tenant, path, boundary, createdDigest)
}

func (v *IndependentGrantTargetVerifier) verifyTable(ctx context.Context, tenant int64, path plugin.EngineCatalogPath, boundary, createdDigest string) (int64, string, error) {
	vno, proof, digest, err := v.ObserveTransferTable(ctx, tenant, path, boundary)
	if err != nil {
		return 0, "", err
	}
	if digest == "" {
		return 0, "", engineaccess.ErrIndependentGrantSourceUnavailable
	}
	if createdDigest != "" && createdDigest != digest {
		return 0, "", engineaccess.ErrAuthorizationBoundaryChanged
	}
	return vno, proof, nil
}

// ObserveTransferTable returns an empty identity only for a missing candidate.
// Even then, the provider must use strict CREATE and must never adopt an existing object.
func (v *IndependentGrantTargetVerifier) ObserveTransferTable(ctx context.Context, tenant int64, path plugin.EngineCatalogPath, boundary string) (int64, string, string, error) {
	if len(path.Segments) != 3 || path.Segments[2].Term != "table" {
		return 0, "", "", commonapi.ErrBadRequest
	}
	engine, err := v.engines.GetForConnection(path.EngineID, uint(tenant))
	if err != nil || engine == nil {
		return 0, "", "", engineaccess.ErrIndependentGrantSourceUnavailable
	}
	if engine.ID != path.EngineID || engine.TenantID == nil || int64(*engine.TenantID) != tenant || engine.LifecycleState != models.EngineLifecycleActive || engine.Version <= 0 {
		return 0, "", "", commonapi.ErrForbidden
	}
	ns, table := path.Segments[1], path.Segments[2].Name
	var query string
	switch engine.EngineType {
	case "postgresql":
		if ns.Term != "schema" {
			return 0, "", "", commonapi.ErrBadRequest
		}
		query = `SELECT concat_ws('/',(pg_catalog.pg_control_system()).system_identifier,d.oid,n.oid,c.oid)
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_database d ON d.datname=current_database()
 WHERE n.nspname::text=? AND c.relname::text=? AND c.relkind='r' AND c.relpersistence='p'
 AND NOT c.relispartition AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=c.oid)`
	case "mysql":
		if ns.Term != "database" || strings.ContainsAny(ns.Name+table, "/@#") {
			return 0, "", "", commonapi.ErrBadRequest
		}
		query = mysqlprovider.TableIdentitySQL
	default:
		return 0, "", "", commonapi.ErrBadRequest
	}
	pool, err := dbbridge.GetOrCreatePool(engine, dbbridge.DefaultPoolConfig())
	if err != nil {
		return 0, "", "", engineaccess.ErrIndependentGrantSourceUnavailable
	}
	var native string
	if err := pool.WithContext(ctx).Raw(query, ns.Name, table).Row().Scan(&native); errors.Is(err, sql.ErrNoRows) {
		return engine.Version, "", "", nil
	} else if err != nil || native == "" {
		return 0, "", "", engineaccess.ErrIndependentGrantSourceUnavailable
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("write/v1:%d:%d:%s:%d:%s:%s", tenant, engine.ID, engine.EngineType, engine.ConnectionVersion, boundary, native)))
	return engine.Version, fmt.Sprintf("%x", digest), fmt.Sprintf("%x", sha256.Sum256([]byte(native))), nil
}
