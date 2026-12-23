package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/protection"
	"github.com/addp/service/internal/repository"
	"github.com/addp/service/internal/service"
	"gorm.io/gorm"
)

func TestInstalledMapPublicationTakeover(t *testing.T) {
	if os.Getenv("ADDP_TEST_SERVICE_DEPLOYMENT") != "1" {
		t.Skip("requires isolated Service deployment")
	}
	ctx, cancel := context.WithTimeout(repository.WithActor(t.Context(), models.ServiceActor{Tenant: 7, Principal: 1, Membership: 3}), 20*time.Second)
	defer cancel()
	upstream := newMapIServerFixture(t, nil, "EPSG:4326", "", `minx="114" miny="38" maxx="119" maxy="42"`, `<LatLonBoundingBox minx="114" miny="38" maxx="119" maxy="42"/>`, func() {})
	defer upstream.Close()
	var providers, components, activations, probes atomic.Int32
	restoring, resume := make(chan struct{}), make(chan struct{})
	entered, release := make(chan struct{}), make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/providers.rjson"):
			providers.Add(1)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/components.rjson"):
			// Upstream persisted the object but the first caller lost the response.
			upstream.Config.Handler.ServeHTTP(httptest.NewRecorder(), r)
			if components.Add(1) == 1 {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			w.WriteHeader(http.StatusBadGateway)
			return
		case strings.HasSuffix(r.URL.Path, "/wms111/China") && probes.Add(1) == 2:
			close(restoring)
			select {
			case <-resume:
			case <-ctx.Done():
			}
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/components/"):
			activations.Add(1)
		}
		upstream.Config.Handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	var personal, grant atomic.Bool
	grant.Store(true)
	var checks atomic.Int32
	personal.Store(true)
	system := mapAuthorityFixture(t, "supermap_iserver", plugin.ConnectionInfo{"base_url": proxy.URL + "/iserver", "user": "publisher", "password": "fixture", "publication_role": "private", "nfs_engine_id": "12", "workspace_root": "/readonly"}, &grant, &personal, &checks)
	defer system.Close()
	peer := func(name string) (*service.MapService, *gorm.DB) {
		db, err := bootstrap.OpenPlatformRuntime(database.Config{Host: os.Getenv("POSTGRES_HOST"), Port: os.Getenv("POSTGRES_PORT"), DBName: os.Getenv("POSTGRES_DB"), Schema: "service"}, "service", &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		store, err := projectionstore.Open(db, "service", "service", nil)
		if err != nil {
			t.Fatal(err)
		}
		if name == "a" {
			if err := store.ApplyBatch(ctx, 7, "", &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1}, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		return service.NewMapService(db, client.NewSystemServiceClient(system.URL, apiRoleTestTokens{}, system.Client()), client.NewMetaClient(system.URL, apiRoleTestTokens{}), protection.NewGate(store, db, name), "https://publish.example.test", nil, service.MapServerConfig{}), db
	}
	a, _ := peer("a")
	b, db := peer("b")
	draft, err := a.Create(ctx, 7, models.MapDefinition{Name: "replica-replay", Title: "China", ServingEngineID: 8, SourceItemID: 53, MapName: "China"})
	if err != nil {
		t.Fatal(err)
	}
	publish := func(peer *service.MapService, version int64) (*models.MapService, error) {
		return peer.Publish(ctx, 7, 1, draft.ID, version, "addp_at_publisher")
	}
	done := make(chan error, 1)
	go func() { _, err := publish(a, 1); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("first publisher exited early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var binding models.MapService
	readErr := db.First(&binding, draft.ID).Error
	_, conflict := publish(b, 1)
	close(release)
	if err := <-done; !errors.Is(err, service.ErrMapUnavailable) {
		t.Fatalf("lost reply: %v", err)
	}
	if readErr != nil || binding.Published || binding.RemoteName == "" || binding.SourceRevision == "" {
		t.Fatalf("missing durable draft: %v", readErr)
	}
	if !errors.Is(conflict, service.ErrMapInProgress) || activations.Load() != 0 {
		t.Fatalf("concurrent publish: err=%v enabled=%d", conflict, activations.Load())
	}
	// A peer cannot replace an absent source grant with a personal read.
	grant.Store(false)
	personal.Store(false)
	before := checks.Load()
	if _, err := publish(b, 1); !errors.Is(err, service.ErrMapDenied) || checks.Load() != before+1 {
		t.Fatalf("revoked source: %v", err)
	}
	grant.Store(true)
	for index, replica := range []*service.MapService{b, a} {
		row, err := publish(replica, int64(index+1))
		if err != nil || row.Version != 2 || !row.Published || row.Offline || row.RemoteName != binding.RemoteName || row.SourceRevision != binding.SourceRevision {
			t.Fatalf("takeover or replay: %v", err)
		}
	}
	if row, err := a.Offline(ctx, 7, 1, draft.ID, 2); err != nil || !row.Offline {
		t.Fatalf("offline: %v", err)
	}
	go func() { _, err := publish(b, 3); done <- err }()
	select {
	case <-restoring:
	case err := <-done:
		t.Fatalf("restore exited early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, conflict = a.Offline(ctx, 7, 1, draft.ID, 3)
	_, rename := a.UpdateTitle(ctx, 7, 1, draft.ID, 3, "conflicting title")
	close(resume)
	if !errors.Is(rename, service.ErrMapInProgress) {
		t.Errorf("concurrent edit: %v", rename)
	}
	if err := <-done; err != nil || !errors.Is(conflict, service.ErrMapInProgress) {
		t.Fatalf("restore=%v concurrent offline=%v", err, conflict)
	}
	var current models.MapService
	if err := db.First(&current, draft.ID).Error; err != nil || current.Version != 4 || current.Title != "China" || current.Offline || !current.Published || current.RemoteName != binding.RemoteName || current.SourceRevision != binding.SourceRevision {
		t.Fatalf("restore lost original binding: %v", err)
	}
	if providers.Load() != 1 || components.Load() != 1 || activations.Load() != 1 {
		t.Fatalf("providers=%d components=%d activations=%d", providers.Load(), components.Load(), activations.Load())
	}
}
