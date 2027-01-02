package engineaccess

import (
	"context"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	commonauth "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	engineplugin "github.com/addp/common/engine/plugin"
	commonexecution "github.com/addp/common/execution"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
)

// Every fixed consumer uses this one credential and rule snapshot after Meta
// preparation. No caller-supplied AuthContext is accepted as identity evidence.
type sourceReadEngineVersion struct {
	history bool
	ID      uint
	Version int64
	PG      bool
	// Type binds an exact, versioned native source without file composition.
	Type string
	// Capture the versioned, still-encrypted source row for a single authorized table operation.
	captureTable func(*models.Engine)
	// Only publication commits a derivative grant inside the authoritative snapshot.
	publish func(*Repository, int64, *sourceReadRules, time.Time) error
}

func (r *Repository) observeSourceRules(ctx context.Context, credential, action string, targets []engineplugin.EngineCatalogPath, bindings []authorizationfacts.Binding, formats map[string]string, expectedTenantID int64, resolve func(*iam.AuthContextService) (*commonauth.AuthContext, error), qualify func(commonauth.AuthContext) error, expectedEngine *sourceReadEngineVersion) (*sourceReadRules, error) {
	paths, _, err := encodeSourceReadTargets(targets)
	if err != nil {
		return nil, err
	}
	if credential == "" {
		return nil, commonapi.ErrUnauthorized
	}
	if r == nil || r.db == nil {
		return nil, errSourceReadRules
	}
	batch, err := bindSourceReadTargets(paths, bindings, action, formats)
	if err != nil {
		return nil, errSourceReadRules
	}
	if expectedEngine != nil && expectedEngine.history {
		for i := range batch {
			batch[i].History = true
		}
	}
	return r.observePreparedSourceRules(ctx, action, paths, bindings, batch, expectedTenantID, resolve, qualify, expectedEngine)
}

func (r *Repository) observePreparedSourceRules(ctx context.Context, action string, paths []engineplugin.EngineCatalogPath, bindings []authorizationfacts.Binding, batch []sourceRuleTarget, expectedTenantID int64, resolve func(*iam.AuthContextService) (*commonauth.AuthContext, error), qualify func(commonauth.AuthContext) error, expectedEngine *sourceReadEngineVersion) (*sourceReadRules, error) {
	if expectedTenantID <= 0 {
		return nil, errSourceReadRules
	}
	timing := managerSearchTiming(ctx)
	diagnostics := metadataTiming(ctx)
	var begin time.Time
	if diagnostics != nil {
		begin = time.Now()
	}
	var result *sourceReadRules
	publishing := expectedEngine != nil && expectedEngine.publish != nil
	err := r.sourceSnapshot(ctx, !publishing, func(tx *Repository) error {
		if diagnostics != nil {
			diagnostics.final.transactionBegin = time.Since(begin)
		}
		auth, err := iam.NewAuthContextService(tx.identity())
		if err != nil {
			return err
		}
		// IAM's nested read-only projection shares the outer Repeatable Read
		// transaction and its committed snapshot, rather than opening another pool.
		started := time.Now()
		current, err := resolve(auth)
		if timing != nil {
			timing.observedCredential = time.Since(started)
		}
		if diagnostics != nil {
			diagnostics.final.wall = time.Since(begin)
		}
		if err != nil {
			return err
		}
		if current.Principal.Type != "user" || current.Context.Type != "tenant" ||
			current.Context.TenantID == nil || current.Context.TenantMembershipID == nil {
			return commonapi.ErrForbidden
		}
		if qualify != nil {
			if err := qualify(*current); err != nil {
				return err
			}
		}
		parse := func(value string) (int64, error) {
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil || id <= 0 || strconv.FormatInt(id, 10) != value {
				return 0, errSourceReadRules
			}
			return id, nil
		}
		tenantID, err := parse(*current.Context.TenantID)
		if err != nil {
			return err
		}
		if tenantID != expectedTenantID {
			return commonapi.ErrForbidden
		}
		var table *models.Engine
		if expectedEngine != nil {
			engine, err := tx.engine(ctx, tenantID, int64(expectedEngine.ID), false)
			if err != nil {
				return err
			}
			if expectedEngine.captureTable != nil {
				if engine.Version != expectedEngine.Version || engine.LifecycleState != "active" || engine.DeletedAt != nil {
					return commonapi.ErrForbidden
				}
				table = engine
			} else if expectedEngine.PG {
				if engine.EngineType != "postgresql" || engine.LifecycleState != "active" || engine.DeletedAt != nil {
					return commonapi.ErrForbidden
				}
			} else if expectedEngine.Type != "" {
				if engine.EngineType != expectedEngine.Type || engine.Version != expectedEngine.Version || engine.LifecycleState != "active" || engine.DeletedAt != nil {
					return commonapi.ErrForbidden
				}
			} else {
				for _, binding := range bindings {
					if !commonexecution.ManagerCurrentFileSourceComposition(engine.EngineType, binding.FileComposition) {
						return commonapi.ErrForbidden
					}
				}
				if !commonexecution.ManagerFileSourceEngineType(engine.EngineType) || engine.LifecycleState != "active" || engine.Version != expectedEngine.Version || engine.DeletedAt != nil {
					return commonapi.ErrForbidden
				}
			}
		}
		principalID, err := parse(current.Principal.ID)
		if err != nil {
			return err
		}
		membershipID, err := parse(*current.Context.TenantMembershipID)
		if err != nil {
			return err
		}
		version, err := parse(current.Authorization.AuthorizationVersion)
		if err != nil {
			return err
		}
		started = time.Now()
		observation, err := tx.queryCurrentSourceRules(ctx, sourceReadRequest{Action: action, TenantID: tenantID, NodeFirst: expectedEngine != nil && expectedEngine.PG,
			Source: userProvenance{PrincipalID: principalID, MembershipID: membershipID, AuthorizationVersion: version}}, paths, batch)
		if timing != nil {
			timing.ruleQueries++
			timing.ruleQuery = time.Since(started)
		}
		if err != nil {
			return err
		}
		// Transaction-start time must not prolong a naturally expiring credential
		// after waiting for a query/connection. Failure to read this clock denies.
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if !current.Token.ExpiresAt.After(now) {
			return commonapi.ErrUnauthorized
		}
		if err := tx.captureSearchObservation(ctx, current, observation.ObservedAt); err != nil {
			return err
		}
		if table != nil && observation.Covered {
			if observation.ExpiresAt != nil && !observation.ExpiresAt.After(now) {
				return commonapi.ErrForbidden
			}
			expectedEngine.captureTable(table)
		}
		if publishing {
			if !observation.Covered || (observation.ExpiresAt != nil && !observation.ExpiresAt.After(now)) {
				return commonapi.ErrForbidden
			}
			if err := expectedEngine.publish(tx, principalID, observation, now); err != nil {
				return err
			}
		}
		result = observation
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Resolve before Meta IO, then observeSourceRules re-resolves the exact same
// credential with current rules. Never hold an IAM transaction across owner IO.
func (r *Repository) resolveSourceCredentialTenant(ctx context.Context, resolve func(*iam.AuthContextService) (*commonauth.AuthContext, error), qualify func(commonauth.AuthContext) error) (int64, error) {
	var tenantID int64
	diagnostics := metadataTiming(ctx)
	var begin time.Time
	if diagnostics != nil {
		begin = time.Now()
	}
	err := r.readCommitted(ctx, func(tx *Repository) error {
		if diagnostics != nil {
			diagnostics.activeAuth.transactionBegin = time.Since(begin)
		}
		auth, err := iam.NewAuthContextService(tx.identity())
		if err != nil {
			return err
		}
		current, err := resolve(auth)
		if err != nil {
			return err
		}
		if current == nil || current.Context.TenantID == nil {
			return commonapi.ErrForbidden
		}
		if err := qualify(*current); err != nil {
			return err
		}
		if capture, _ := ctx.Value(searchObservationCaptureKey{}).(*searchObservationCapture); capture != nil {
			now, clockErr := tx.wallClock(ctx)
			if clockErr != nil {
				return clockErr
			}
			if err := tx.captureSearchObservation(ctx, current, now); err != nil {
				return err
			}
		}
		tenantID, err = strconv.ParseInt(*current.Context.TenantID, 10, 64)
		if err != nil || tenantID <= 0 || strconv.FormatInt(tenantID, 10) != *current.Context.TenantID {
			return commonapi.ErrForbidden
		}
		return nil
	})
	if diagnostics != nil {
		diagnostics.activeAuth.wall = time.Since(begin)
	}
	return tenantID, err
}
