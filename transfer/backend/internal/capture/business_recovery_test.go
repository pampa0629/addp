package capture

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/client"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
)

func TestBusinessRecoveryOnlyRestartsAuthorizedFailedTask(t *testing.T) {
	const trace = "com.mysql.cj.jdbc.exceptions.CommunicationsException: Communications link failure\nCaused by: java.net.UnknownHostException: business-mysql"
	r := models.CaptureResource{ID: 4, TaskID: 3, TenantID: 2, Generation: 1, ResourceVersion: 8, SourceType: models.CaptureSourceMySQL, Status: models.CaptureStatusFailed,
		ConnectorCreated: true, TopicCreated: true, ConnectorName: "orders", TopicName: "events", MySQL: &models.MySQLCaptureResource{ConnectorServerID: 2, SchemaHistoryTopicName: "history"}}
	cfg := SupervisorConfig{TopicRetention: time.Hour, TopicReplication: 1, ProvisioningTimeout: time.Second, StatusPollInterval: time.Millisecond, MonitorInterval: time.Second, ConnectBootstrapServers: "broker:9092", ConnectKafkaSecurityProtocol: "plaintext"}
	plan := &CapturePlan{SourceType: r.SourceType, SourceConnInfo: engineplugin.ConnectionInfo{"host": "business-mysql", "user": "capture"}, SourceDatabase: "business", SourceTable: "orders"}
	expected, err := buildMySQLConnectorConfig(plan, &r, cfg)
	if err != nil {
		t.Fatal(err)
	}
	expected["name"] = r.ConnectorName
	status := &ConnectorStatus{Name: "orders", ConnectorState: "RUNNING", TaskStates: []string{"FAILED"}, Error: trace}
	for _, test := range []string{"eligible", "standalone", "other-host", "expired", "denied", "offline", "drift", "stopped", "replaced", "other-failure", "paused", "already-running", "wrong-name"} {
		t.Run(test, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				switch q.Method + " " + q.URL.Path {
				case "GET /connectors/orders/config":
					actual := map[string]string{}
					for k, v := range expected {
						actual[k] = v
					}
					if test == "drift" {
						actual["table.include.list"] = "wrong"
					}
					json.NewEncoder(w).Encode(actual)
				case "GET /connectors/orders/status":
					state := "FAILED"
					if test == "already-running" {
						state = "RUNNING"
					}
					json.NewEncoder(w).Encode(map[string]any{"name": "orders", "connector": map[string]string{"state": "RUNNING"}, "tasks": []map[string]string{{"state": state, "trace": trace}}})
				case "POST /connectors/orders/restart":
					if q.URL.RawQuery != "includeTasks=true&onlyFailed=true" {
						t.Error("unexpected restart scope")
					}
					calls.Add(1)
					w.WriteHeader(http.StatusAccepted)
				default:
					t.Errorf("unexpected operation %s", q.URL.Path)
					http.NotFound(w, q)
				}
			}))
			defer server.Close()
			c, err := NewConnectClient(server.URL, "", "", "", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			current, st, p, config := r, *status, *plan, cfg
			source := &fakeSourceResources{}
			if test != "standalone" {
				config.AuthorizeBusinessRecovery = func(context.Context, *models.CaptureResource) (repository.CDCSourceAdmission, error) {
					if test == "denied" {
						return repository.CDCSourceAdmission{}, errors.New("revoked")
					}
					conn := &client.CDCCaptureSourceConnection{}
					if test == "expired" {
						v := time.Now().Add(-time.Second)
						conn.ExpiresAt = &v
					}
					return repository.CDCSourceAdmission{Connection: conn, CaptureID: r.ID, Generation: r.Generation}, nil
				}
			}
			switch test {
			case "other-host":
				p.SourceConnInfo = engineplugin.ConnectionInfo{"host": "external", "user": "capture"}
			case "offline":
				source.probeErr = errors.New("not ready")
			case "stopped":
				current.Status = models.CaptureStatusCleaning
			case "replaced":
				current.Generation++
			case "other-failure":
				st.Error = "Access denied"
			case "paused":
				st.TaskStates = []string{"PAUSED"}
			case "wrong-name":
				st.Name = "foreign"
			}
			s, err := NewSupervisor(&fakeCaptureStore{resource: &current}, fakePlanResolver{plan: &p}, c, &fakeTopicControl{}, source, config, nil)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				s.recoverBusinessSource(t.Context(), &r, &st)
			}
			want := int32(0)
			if test == "eligible" {
				want = 1
			}
			if calls.Load() != want {
				t.Fatalf("restart calls %d, want %d", calls.Load(), want)
			}
		})
	}
}
