package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
)

func TestFormatRuntimeRegistrationAndObservation(t *testing.T) {
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	svc := &EngineService{repo: repo}
	data := `{"format_plugins":[{"plugin_id":"field.sample","version":"1","protocol":"addp.format.table/v1","manifest_digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","manifest":{"protocol":"addp.format.table/v1","descriptor":{"id":"field.sample","version":"1","format":"field_sample","data_type":"table","layouts":["single"],"identification":{"extensions":[".field"]}}}}],"endpoint":"hidden"}`
	svc.formatDiscovery = func(_ context.Context, origin string) (*http.Response, error) {
		if origin != "https://format.example.org:443" {
			t.Fatal(origin)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
	}
	e, err := svc.PrepareFormatRuntime(t.Context(), "Field", "https://format.example.org")
	if err != nil || e.IsBuiltin || e.TenantID != nil || strings.Contains(string(*e.Capabilities), "hidden") {
		t.Fatal(e, err)
	}
	if _, _, err := svc.CreateEngine(e); !errors.Is(err, ErrResourceForbidden) {
		t.Fatal("generic registration", err)
	}
	if _, _, err := svc.Create(&models.EngineCreateRequest{EngineType: "format_runtime"}, 1, 2); !errors.Is(err, ErrResourceForbidden) {
		t.Fatal("tenant registration", err)
	}
	if err = RegisterFormatRuntime(db, e); err != nil {
		t.Fatal(err)
	}
	if err = RegisterFormatRuntime(db, e); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatal("duplicate", err)
	}
	desc, err := svc.buildRuntimeDescriptor(e)
	if err != nil || desc.RuntimeEndpoint == nil || desc.RuntimeEndpoint.Port != 443 || desc.Capabilities != nil {
		t.Fatal("descriptor", desc, err)
	}
	check := func(want bool) {
		t.Helper()
		got := svc.CheckAndUpdateConnectionStatus(e.ID)
		current, err := repo.GetByID(e.ID)
		if err != nil || got != want || (current.ConnectionStatus == "online") != want {
			t.Fatal(current, got, err)
		}
	}
	check(true)
	initial := data
	data = "{}"
	check(false)
	data = strings.ReplaceAll(initial, `"version":"1"`, `"version":"2"`)
	check(true)
	current, err := repo.GetByID(e.ID)
	if err != nil || !strings.Contains(string(*current.Capabilities), `"version":"2"`) {
		t.Fatal("stale release", err)
	}
}
