package resourcequery

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestIntegrationMetricsCollectionHealthSource(t *testing.T) {
	origin := os.Getenv("MONITOR_PROMETHEUS_URL")
	if os.Getenv("ADDP_METRICS_QUERY_INTEGRATION") != "1" || origin == "" {
		t.Skip("requires the owned live metrics fixture")
	}
	cert, err := tls.LoadX509KeyPair(os.Getenv("MONITOR_PROMETHEUS_CLIENT_CERT_FILE"), os.Getenv("MONITOR_PROMETHEUS_CLIENT_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(os.Getenv("MONITOR_PROMETHEUS_CA_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	prometheus, err := NewClient(origin, ca, cert)
	if err != nil {
		t.Fatal(err)
	}
	defer prometheus.Close()
	health, err := prometheus.CollectionHealth(context.Background(), time.Now().UTC().Truncate(time.Second), DefaultBudget())
	if err != nil {
		t.Fatal(err)
	}
	observed, _ := json.Marshal(health)
	t.Logf("collection health: %s", observed)
	if health.Discovered != 1 || health.Online == nil || *health.Online != 1 ||
		health.Failed == nil || *health.Failed != 0 || health.RetentionBytes != 10*1024*1024*1024 || health.TSDBBytes <= 0 {
		t.Fatal("unexpected collection health")
	}
}

func TestCollectionPulseRejectsIncompleteAndInconsistentSnapshots(t *testing.T) {
	at := time.Unix(1800000000, 0)
	values := map[string]float64{"sampled_at": 1799999999.125, "refreshes": 20, "failures": 2, "timeout": 1, "discovered": 4, "online": 2, "failed": 1}
	got, err := parseCollectionPulse(values, at)
	if err != nil || got.Discovered-got.Online-got.Failed != 1 || got.TimedOut != 1 || got.SampledAt.Nanosecond() != 125000000 {
		t.Fatalf("%+v %v", got, err)
	}
	for key, bad := range map[string]float64{"sampled_at": 1799999983, "refreshes": 1, "timeout": 2, "online": 4, "failed": 1.1} {
		original := values[key]
		values[key] = bad
		if _, err := parseCollectionPulse(values, at); err == nil {
			t.Fatal("accepted", key)
		}
		delete(values, key)
		if _, err := parseCollectionPulse(values, at); err == nil {
			t.Fatal("missing", key)
		}
		values[key] = original
	}
}
