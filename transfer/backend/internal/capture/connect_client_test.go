package capture

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConnectClientLifecycle(t *testing.T) {
	var config map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "control" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "PUT /connectors/cdc/config":
			_ = json.NewDecoder(r.Body).Decode(&config)
			w.WriteHeader(http.StatusCreated)
		case "GET /connectors/cdc/status":
			_, _ = w.Write([]byte(`{"name":"cdc","connector":{"state":"RUNNING","worker_id":"worker-1"},"tasks":[{"state":"RUNNING"}]}`))
		case "GET /connectors/cdc/offsets":
			_, _ = w.Write([]byte(`{"offsets":[{"partition":{"server":"cdc"},"offset":{"scn":"123"}}]}`))
		case "PUT /connectors/cdc/pause", "PUT /connectors/cdc/resume":
			w.WriteHeader(http.StatusAccepted)
		case "DELETE /connectors/cdc":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewConnectClient(server.URL, "", "control", "secret", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := client.PutConfig(ctx, "cdc", map[string]string{"connector.class": "postgres"}); err != nil {
		t.Fatal(err)
	}
	if config["connector.class"] != "postgres" {
		t.Fatalf("config = %#v", config)
	}
	status, err := client.Status(ctx, "cdc")
	if err != nil || status.ConnectorState != "RUNNING" || len(status.TaskStates) != 1 {
		t.Fatalf("status = %#v, err = %v", status, err)
	}
	if err := client.Pause(ctx, "cdc"); err != nil {
		t.Fatal(err)
	}
	offsets, err := client.Offsets(ctx, "cdc")
	if err != nil || len(offsets.Offsets) != 1 || string(offsets.Offsets[0].Offset["scn"]) != `"123"` {
		t.Fatalf("offsets = %#v, err = %v", offsets, err)
	}
	if err := client.Resume(ctx, "cdc"); err != nil {
		t.Fatal(err)
	}
	if err := client.Delete(ctx, "cdc"); err != nil {
		t.Fatal(err)
	}
}

func TestConnectClientDeleteIsIdempotent(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	client, _ := NewConnectClient(server.URL, "", "", "", time.Second)
	if err := client.Delete(context.Background(), "missing"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
}

func TestOracleCaptureSCNRequiresOneStringOffset(t *testing.T) {
	valid := &ConnectorOffsets{Offsets: []ConnectorOffset{{Offset: map[string]json.RawMessage{"scn": json.RawMessage(`"12345678901234567890"`)}}}}
	scn, err := oracleCaptureSCN(valid)
	if err != nil || scn.String() != "12345678901234567890" {
		t.Fatalf("Oracle capture SCN = %v, err = %v", scn, err)
	}
	for _, invalid := range []*ConnectorOffsets{
		nil,
		{},
		{Offsets: []ConnectorOffset{{Offset: map[string]json.RawMessage{}}}},
		{Offsets: []ConnectorOffset{{Offset: map[string]json.RawMessage{"scn": json.RawMessage(`123`)}}}},
		{Offsets: []ConnectorOffset{{Offset: map[string]json.RawMessage{"scn": json.RawMessage(`"-1"`)}}}},
	} {
		if _, err := oracleCaptureSCN(invalid); err == nil {
			t.Fatalf("oracleCaptureSCN(%#v) succeeded", invalid)
		}
	}
}

func TestConnectDeploymentTrustUsesOnlyItsDedicatedIdentity(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, secret, ok := r.BasicAuth()
		if !ok || user != "addp-transfer" || secret != "control-fixture" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"connector":{"state":"STOPPED"}}`))
	}))
	defer server.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	password := filepath.Join(dir, "password")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(password, []byte("control-fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	connect, err := NewConnectClient(server.URL, "", "addp-transfer", "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := connect.ConfigureDeploymentTrust(ca, password); err != nil {
		t.Fatal(err)
	}
	if status, err := connect.Status(t.Context(), "capture"); err != nil || status.ConnectorState != "STOPPED" {
		t.Fatalf("trusted Connect status: %+v, %v", status, err)
	}
}
