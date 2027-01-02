//go:build git_scope_integration

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	_ "github.com/addp/common/engine/plugins/git"
	_ "github.com/addp/common/format/builtin"
	"github.com/addp/common/models"
	metaModels "github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanruntime"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The IAM gate owns stdin. Keep one catalog alive across successive Git revisions.
func TestGitScopeMeta(t *testing.T) {
	var engine models.Engine
	if err := json.NewDecoder(os.Stdin).Decode(&engine); err != nil {
		t.Fatal(err)
	}
	serveGitScope(t, engine, openObjectCatalogScanTestDB(t).Session(&gorm.Session{Logger: logger.Discard}), nil)
}

func TestGitScopeKnowledge(t *testing.T) {
	var setup struct {
		Engine models.Engine
		DSN    string
	}
	if err := json.NewDecoder(os.Stdin).Decode(&setup); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(setup.DSN), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.PreparePostgres(db, func(tx *gorm.DB) error {
		return RetireCollectionApproval(t.Context(), tx, func(context.Context, uint, uint) (*models.Engine, error) {
			return nil, errors.New("expected empty Meta schema")
		})
	}); err != nil {
		t.Fatal(err)
	}
	engines := NewEngineService(db, nil)
	serveGitScope(t, setup.Engine, db, NewScanExecutionService(db, nil, engines, nil))
}

func serveGitScope(t *testing.T, engine models.Engine, db *gorm.DB, runs *ScanExecutionService) {
	tenant := *engine.TenantID
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if runs == nil {
		sqlDB.SetMaxOpenConns(1) // SQLite ATTACH is per connection.
	}
	scan := scanruntime.NewFilesystemCatalogRuntime(db, slog.Default(), repository.NewScanRepository(db), nil)
	owner := NewMetadataQueryService(db)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var result any
		var err error
		switch r.URL.Path {
		case "/scan":
			if runs != nil {
				// The fixture owns the engine, with no System discovery client.
				// Supply it per scan, including after the five-minute sweep.
				runs.engineService.cacheEngine(tenant, &engine)
				err = runGitScopeScan(r.Context(), runs, &engine)
			} else if r.ContentLength == 0 {
				_, err = scan.ScanPaths(r.Context(), &engine, tenant, nil, "basic", true, nil)
			} else {
				var paths []plugin.EngineCatalogPath
				if err = json.NewDecoder(r.Body).Decode(&paths); err == nil {
					_, err = scan.ScanCatalogPaths(r.Context(), &engine, tenant, paths, "basic", true, nil)
				}
			}
			if err == nil {
				result, err = owner.ListItemsByEngine(engine.ID, tenant)
			}
		case "/api/v1/meta/runtime/node-identities/resolve":
			var q authorizationfacts.NodeIdentityQuery
			if err = json.NewDecoder(r.Body).Decode(&q); err == nil {
				result, err = owner.ResolveNodeIdentity(r.Context(), tenant, q)
			}
		case "/api/v1/meta/runtime/data-items/authorization-facts/query":
			var q authorizationfacts.AuthorizationFactsQuery
			if err = json.NewDecoder(r.Body).Decode(&q); err == nil {
				result, err = owner.QueryDataItemAuthorizationFacts(r.Context(), tenant, q)
			}
		default:
			id, parseErr := strconv.ParseUint(strings.TrimPrefix(r.URL.Path, "/api/v1/meta/items/"), 10, 32)
			if parseErr != nil {
				http.NotFound(w, r)
				return
			}
			result, err = owner.GetItemByID(tenant, uint(id))
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			t.Errorf("%s: %v", r.URL.Path, err)
			w.WriteHeader(500)
			return
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	if err := json.NewEncoder(os.NewFile(3, "ready")).Encode(server.URL); err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, os.Stdin)
}

// Use the manual admission and Worker entry points so a broken dispatch or
// missing terminal notification cannot be hidden by a synthetic success.
func runGitScopeScan(ctx context.Context, runs *ScanExecutionService, engine *models.Engine) error {
	tenant := *engine.TenantID
	user := *engine.CreatedBy
	job, err := runs.CreateManualRun(withMetaTestUserOrigin(ctx, tenant, user), tenant, user, &metaModels.ScanRequest{
		EngineID:  engine.ID,
		ScanDepth: "basic",
		Force:     true,
		Source:    "meta",
	})
	if err != nil {
		return err
	}
	run, lease, err := runs.ClaimNextBoundedExecution(ctx, "git-sync-test", time.Now(), time.Minute)
	if err != nil {
		return err
	}
	if run == nil || lease == nil || run.ExecutionID != job.ExecutionID {
		return errors.New("missing Meta lease")
	}
	runs.BindBoundedLease(run.ExecutionID, *lease)
	defer runs.UnbindBoundedLease(*lease)
	return runs.ExecuteScanRun(ctx, run.ExecutionID)
}
