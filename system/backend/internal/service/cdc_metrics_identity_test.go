package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	commonmodels "github.com/addp/common/models"
	"github.com/addp/system/internal/models"
)

func TestInfrastructureComponentPrivateFactsDoNotCreateEnginesOrExposeEndpoints(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	base := discoveryTestValue(now)
	c := base.Services[0].Containers[0]
	// Keep the observation fresh while reproducing a valid fingerprint containing 19443.
	c.StartedAt = "2026-12-11T07:31:49Z"
	base.Services = []models.DiscoveredDeploymentService{{Service: "redpanda", EngineType: "unclassified", Containers: []models.DiscoveredDeploymentContainer{c}}}
	started, _ := time.Parse(time.RFC3339Nano, c.StartedAt)
	metrics := commonmodels.EngineMetricsSource{State: "available", Endpoint: "https://127.0.0.1:19443/metrics", ContainerID: c.ContainerID, StartedAt: &started}
	meili := c
	meili.ContainerID = strings.Repeat("e", 64)
	base.Services = append(base.Services, models.DiscoveredDeploymentService{Service: "meilisearch", EngineType: "unclassified", Containers: []models.DiscoveredDeploymentContainer{meili}})
	raw, _ := json.Marshal(base)
	document := map[string]any{}
	json.Unmarshal(raw, &document)
	document["cdc_metrics"] = map[string]any{"redpanda": metrics}
	searchMetrics := metrics
	searchMetrics.ContainerID = meili.ContainerID
	searchMetrics.Endpoint = "https://127.0.0.1:19444/metrics"
	document["meilisearch_metrics"] = searchMetrics
	raw, _ = json.Marshal(document)
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	os.WriteFile(filepath.Join(dir, "infra.json"), raw, 0600)
	discovery := &DeploymentDiscoveryService{Directory: dir}
	service := &ModuleRegistryService{deploymentDiscovery: discovery}
	snapshot := &commonmodels.ObservabilityIdentitySnapshot{ObservedAt: now}
	service.enrichInfrastructureComponents(context.Background(), snapshot)
	p := snapshot.InfrastructureComponents
	if p.State != "available" || len(p.Items) != 2 || p.Items[0].Metrics.State != "available" || p.Items[1].Metrics.State != "available" || p.Items[1].IsCDC() || len(snapshot.EngineDeployments) != 0 {
		t.Fatal(p)
	}
	public := discovery.Read(context.Background())
	if len(public.Scopes) != 2 || !reflect.DeepEqual(public.Scopes[0], base) {
		t.Fatal("public infra scope differs from the inventory without private metrics")
	}
	if len(public.Candidates) != 2 || public.Candidates[0].Fingerprint != "2bcd62fe1315d7ad0b4e6e09b13af0cc417b49681c19443186635fde5ed26fb5" {
		t.Fatal("private-port collision fixture changed")
	}
	wire, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	var projection struct {
		Scopes []map[string]json.RawMessage `json:"scopes"`
	}
	if err := json.Unmarshal(wire, &projection); err != nil {
		t.Fatal(err)
	}
	for _, scope := range projection.Scopes {
		if scope["cdc_metrics"] != nil || scope["meilisearch_metrics"] != nil {
			t.Fatal("private metrics field exposed")
		}
	}
	if strings.Contains(string(wire), metrics.Endpoint) || strings.Contains(string(wire), searchMetrics.Endpoint) {
		t.Fatal("private endpoint exposed")
	}
	metrics.ContainerID = strings.Repeat("f", 64)
	document["cdc_metrics"] = map[string]any{"redpanda": metrics}
	raw, _ = json.Marshal(document)
	os.WriteFile(filepath.Join(dir, "infra.json"), raw, 0600)
	service.enrichInfrastructureComponents(context.Background(), snapshot)
	if snapshot.InfrastructureComponents.Items[0].Metrics.State != "unavailable" || snapshot.InfrastructureComponents.Items[1].Metrics.State != "available" {
		t.Fatal("stale container source admitted")
	}
	os.Remove(filepath.Join(dir, "infra.json"))
	service.enrichInfrastructureComponents(context.Background(), snapshot)
	if snapshot.InfrastructureComponents.State != "unavailable" || len(snapshot.InfrastructureComponents.Items) != 0 {
		t.Fatal("discovery outage disguised as empty success")
	}
}
