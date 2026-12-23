package service

import (
	"context"
	"errors"
	"testing"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/doris"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
)

func dorisTestRequest(host string) *models.EngineCreateRequest {
	return &models.EngineCreateRequest{Name: host, EngineType: "doris", ConnectionInfo: models.ConnectionInfo{"host": host, "database": "business", "user": "reader", "password": "test-only"}}
}
func dorisPair() *models.EngineCreateRequest {
	req := dorisTestRequest("source")
	replica := dorisTestRequest("replica")
	req.DorisReplica = &models.DorisReplicaRegistration{Name: replica.Name, ConnectionInfo: replica.ConnectionInfo}
	return req
}

func TestDorisReplicaAtomicAndImmutable(t *testing.T) {
	db := newEngineServiceTestDB(t)
	repo := repository.NewEngineRepository(db)
	s := NewEngineService(repo, []byte("addp-dev-encryption-key-2025!!!!"), nil)
	src, created, err := s.Create(dorisPair(), 42, 7)
	if err != nil || !created {
		t.Fatalf("create pair %v", err)
	}
	again, created, err := s.Create(dorisPair(), 42, 7)
	if err != nil || created || src.ID != again.ID {
		t.Fatalf("replay %v", err)
	}
	rows, err := repo.ListAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("registrations %d: %v", len(rows), err)
	}
	r, err := repo.FindByNameAndTenant("replica", 7)
	if err != nil || r.ID == src.ID || !matchesReplica(r, &src.ID) || r.ConnectionInfo["password"] == "test-only" {
		t.Fatal("invalid persisted binding", err)
	}
	public, err := s.GetByID(r.ID, 7)
	if err != nil || public.ConnectionInfo["password"] != "******" {
		t.Fatal("replica credential not masked")
	}
	check := func(e *models.Engine) {
		t.Helper()
		caps, err := plugin.ParseEngineCapabilities(string(*e.Capabilities))
		if err != nil || caps.Compute != nil || caps.Storage.Store.Delete || caps.Storage.Store.TableWritePrepare || caps.Storage.Store.BatchWrite || caps.Storage.Store.TableWriteSession || !caps.Storage.Store.TableReadSession || !matchesReplica(e, &src.ID) {
			t.Fatalf("invalid replica capabilities %v", err)
		}
	}
	check(r)
	if err := s.refreshEngineCapabilities(r, true); err != nil {
		t.Fatal(err)
	}
	for _, info := range []models.ConnectionInfo{{"user": "root"}, {"database": "changed"}, {"port": 70000}, {doris.ReplicaSourceKey: "0"}} {
		if _, err := s.Update(r.ID, 7, &models.EngineUpdateRequest{Version: r.Version, ConnectionInfo: &info}); !errors.Is(err, ErrDorisReplica) {
			t.Fatalf("unsafe edit %v", err)
		}
	}
	edit := models.ConnectionInfo{"user": "another_reader", "password": "******"}
	updated, err := s.Update(r.ID, 7, &models.EngineUpdateRequest{Version: r.Version, ConnectionInfo: &edit, Capabilities: src.Capabilities})
	if err != nil {
		t.Fatal(err)
	}
	check(updated)
	if err := db.Model(&models.Engine{}).Where("id = ?", r.ID).Update("connection_status", "online").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetForConnection(r.ID, 7); !errors.Is(err, ErrResourceForbidden) {
		t.Fatal("raw replica connection", err)
	}
	if _, err := s.BuildConnectionTestEngine(r.ID, 7, nil); err != nil {
		t.Fatal("probe", err)
	}
	if _, err := s.BuildConnectionTestEngine(r.ID, 7, &models.ConnectionInfo{"host": "other"}); !errors.Is(err, ErrDorisReplica) {
		t.Fatal("probe relocation", err)
	}
	if _, err := s.GetForExecution(r.ID, 7); !errors.Is(err, ErrResourceForbidden) {
		t.Fatal("execution", err)
	}
	if _, err := s.GetForServiceDetail(context.Background(), r.ID, 7, "addp-transfer"); !errors.Is(err, ErrResourceForbidden) {
		t.Fatal("credential", err)
	}
	if _, err := s.GetByIDInternal(r.ID); !errors.Is(err, ErrResourceForbidden) {
		t.Fatal(err)
	}
	if list, err := s.ListInternal("doris", 7); err != nil || len(list) != 1 || list[0].ID != src.ID {
		t.Fatal("internal list", err)
	}
	if _, _, err := s.Create(dorisTestRequest("replica"), 42, 7); !errors.Is(err, ErrDorisReplica) {
		t.Fatal("role changed", err)
	}
	if err := db.Model(&models.Engine{}).Where("id = ?", r.ID).Update("lifecycle_state", "deleted").Error; err != nil {
		t.Fatal(err)
	}
	restored, err := s.Restore(r.ID, 7, 42, &models.EngineRestoreRequest{Version: updated.Version, Name: "restored", ConnectionInfo: dorisTestRequest("replica").ConnectionInfo})
	if err != nil {
		t.Fatal(err)
	}
	check(restored)
}

func TestDorisReplicaRollback(t *testing.T) {
	for _, tc := range []string{"same", "invalid", "name", "database", "tenant", "forged", "both"} {
		t.Run(tc, func(t *testing.T) {
			repo := newEngineServiceTestRepository(t)
			s := NewEngineService(repo, []byte("addp-dev-encryption-key-2025!!!!"), nil)
			req := dorisPair()
			switch tc {
			case "same":
				req.DorisReplica.ConnectionInfo["host"] = "source"
			case "invalid":
				req.DorisReplica.ConnectionInfo["user"] = "admin"
			case "name":
				req.DorisReplica.Name = "source"
			case "database":
				req.DorisReplica.ConnectionInfo["database"] = "other"
			case "tenant":
				other := dorisTestRequest("other")
				other.DorisReadOnly = true
				r, _, err := s.Create(other, 42, 8)
				if err != nil {
					t.Fatal(err)
				}
				req.DorisReplica = &models.DorisReplicaRegistration{EngineID: r.ID, Version: r.Version}
			case "forged":
				req.ConnectionInfo[doris.ReplicaSourceKey] = "7"
			case "both":
				req.DorisReadOnly = true
			}
			if _, _, err := s.Create(req, 42, 7); err == nil {
				t.Fatal("accepted")
			}
			if _, n, err := repo.ListByTenant(7, 0, 10, "doris"); err != nil || n != 0 {
				t.Fatal("partial commit", n, err)
			}
		})
	}
}

func TestDorisExistingReplicaBinding(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	s := NewEngineService(repo, []byte("addp-dev-encryption-key-2025!!!!"), nil)
	pending := dorisTestRequest("pending")
	pending.DorisReadOnly = true
	r, _, err := s.Create(pending, 42, 7)
	if err != nil || !matchesReplica(r, new(uint)) {
		t.Fatal(err)
	}
	src, _, err := s.Create(dorisTestRequest("primary"), 42, 7)
	if err != nil {
		t.Fatal(err)
	}
	name := "renamed"
	edit := &models.EngineUpdateRequest{Name: &name, Version: src.Version, DorisReplica: &models.DorisReplicaRegistration{EngineID: r.ID, Version: r.Version + 1}}
	if _, err := s.UpdateWithReplica(src.ID, 7, 42, edit); !errors.Is(err, ErrEngineVersionConflict) {
		t.Fatal(err)
	}
	unchanged, err := repo.GetByID(src.ID)
	if err != nil || unchanged.Name != "primary" || unchanged.Version != src.Version {
		t.Fatal("failed edit partially committed")
	}
	edit.DorisReplica.Version = r.Version
	if _, err := s.UpdateWithReplica(src.ID, 7, 42, edit); err != nil {
		t.Fatal(err)
	}
	paired, err := repo.GetByID(r.ID)
	if err != nil || !matchesReplica(paired, &src.ID) || paired.ConnectionVersion != r.ConnectionVersion {
		t.Fatal("link changed connection version")
	}
	for _, target := range []*models.Engine{paired, src} {
		another := dorisTestRequest("another")
		another.DorisReplica = &models.DorisReplicaRegistration{EngineID: target.ID, Version: target.Version}
		if _, _, err := s.Create(another, 42, 7); !errors.Is(err, ErrDorisReplica) {
			t.Fatal("rebound existing engine", err)
		}
	}
}
