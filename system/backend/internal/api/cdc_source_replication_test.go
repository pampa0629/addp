package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/client"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/gin-gonic/gin"
)

func TestCDCSourceLeaseStopsPostgresReplication(t *testing.T) {
	connectContainer := os.Getenv("ADDP_TEST_CDC_GUARD_CONNECT_CONTAINER")
	postgresContainer := os.Getenv("ADDP_TEST_CDC_GUARD_POSTGRES_CONTAINER")
	if connectContainer == "" || postgresContainer == "" {
		t.Skip("run make test-transfer-connect-management")
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("isolated fixture command failed: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	postgres := func(query string) string {
		return run("exec", "-e", "PGPASSWORD=source-fixture", postgresContainer, "psql", "-XAtq", "-h", "127.0.0.1", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-c", query)
	}
	connect := func(method, path string, body any, expected string) []byte {
		t.Helper()
		args := []string{"exec", connectContainer, "curl", "-sS", "--max-time", "15", "--cacert", "/run/addp-connect/ca.pem",
			"--netrc-file", "/run/addp-connect/health.netrc", "-w", "\n%{http_code}", "-X", method, "https://localhost:8083" + path}
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			args = append(args, "-H", "Content-Type: application/json", "--data", string(data))
		}
		payload, code, _ := strings.Cut(run(args...), "\n")
		if payload == expected && code == "" { // No response body on 204.
			return nil
		}
		if code != expected {
			t.Fatalf("Connect %s %s returned %s, want %s", method, path, code, expected)
		}
		return []byte(payload)
	}
	signer, err := loadCDCSourceSigner(os.Getenv("ADDP_TEST_CDC_GUARD_SIGNING_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	const applyIdentity = "83741fe2-d0e3-4317-a5e3-9d1e190a283f"
	const connectorName = "addp-cdc-83741fe2d0e34317a5e39d1e190a283f-g1"
	const timestamp = "2006-01-02T15:04:05.999999999Z07:00"
	const slot = "lease_signed_slot"
	const streamingSession = "SELECT active_pid::text || '|' || backend_start::text FROM pg_replication_slots " +
		"JOIN pg_stat_replication ON pid=active_pid WHERE slot_name='" + slot + "' AND state='streaming'"
	subject := client.CDCCaptureSubject{PrincipalID: 63, MembershipID: 42, DefinitionHash: strings.Repeat("a", 64)}
	binding := client.CDCSourceBinding{TenantID: 3, TaskID: 17, ApplyIdentity: applyIdentity, DefinitionHash: subject.DefinitionHash,
		Source: client.CDCCaptureSource{Locator: "addp://engine/4/path/public/orders?type=table", CaptureID: 32, Generation: 1,
			Provider: "postgresql", Database: "postgres", Fingerprint: "isolated-source", Subject: subject}}
	digest, err := binding.Digest()
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/addp/cdc-source/" + digest
	var challenge struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(connect("POST", endpoint+"/activate", nil, "200"), &challenge); err != nil || challenge.Challenge == "" {
		t.Fatalf("missing Connect challenge: %v", err)
	}
	epoch := postgres("SELECT to_char(clock_timestamp() AT TIME ZONE 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS.US\"Z\"')")
	checked, err := time.Parse(timestamp, epoch)
	if err != nil {
		t.Fatal(err)
	}
	facts := &runningCDCSourceFixture{binding: binding, deadline: checked.Add(20 * time.Second)}
	h := &EngineHandler{cdcSources: facts, cdcSourceAuth: facts, cdcSigner: signer}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("tenant", "addp-transfer")); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	r.POST("/tasks/:id", h.RenewCDCSourceLease)
	request := client.CDCSourceLeaseRequest{Challenge: challenge.Challenge, ApplyIdentity: binding.ApplyIdentity, DefinitionHash: binding.DefinitionHash,
		CaptureID: binding.Source.CaptureID, Generation: binding.Source.Generation, PrincipalID: subject.PrincipalID, MembershipID: subject.MembershipID}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/tasks/17", bytes.NewReader(data)))
	var signed client.CDCSourceLease
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &signed) != nil || signed.Assertion == "" || facts.checks != 1 {
		t.Fatalf("System did not issue the bound assertion: %d", response.Code)
	}
	connect("POST", endpoint+"/assertion", signed, "204")
	connect("PUT", "/connectors/"+connectorName+"/config", map[string]string{
		"connector.class":   "io.debezium.connector.postgresql.PostgresConnector",
		"database.hostname": "cdc-source", "database.port": "5432", "database.user": "postgres", "database.password": "source-fixture",
		"database.dbname": "postgres", "topic.prefix": "signed_lease_events", "plugin.name": "pgoutput",
		"slot.name": slot, "publication.name": "signed_lease_pub", "publication.autocreate.mode": "filtered",
		"table.include.list": "public.orders", "tasks.max": "1", "slot.drop.on.stop": "false",
		"driver.socketFactory": "io.addp.cdc.PostgresSourceSocketFactory", "driver.socketFactoryArg": digest,
	}, "201")
	// Slot creation can briefly claim active_pid before Debezium starts streaming WAL.
	var session string
	for time.Now().Before(facts.deadline) {
		session = postgres(streamingSession)
		if session != "" {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if session == "" {
		t.Fatalf("PostgreSQL slot %s did not enter streaming before signed cutoff %s", slot, facts.deadline)
	}
	pid, _, _ := strings.Cut(session, "|")
	t.Logf("PostgreSQL slot %s streaming with original session %s; signed cutoff %s", slot, session, facts.deadline)

	// Observe the full signed window. Allow three seconds to collect the
	// PostgreSQL log, but judge the disconnect using the timestamp in it.
	time.Sleep(time.Until(facts.deadline))
	var disconnected time.Time
	for {
		for _, line := range strings.Split(run("logs", postgresContainer), "\n") {
			if strings.Contains(line, " ["+pid+"] ") && strings.Contains(line, "disconnection:") && len(line) > 27 {
				disconnected, err = time.Parse("2006-01-02 15:04:05.000 MST", line[:27])
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if !disconnected.IsZero() || !time.Now().Before(facts.deadline.Add(3*time.Second)) {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if disconnected.IsZero() || disconnected.After(facts.deadline) {
		t.Fatalf("PostgreSQL did not log the original replication session ending by the signed cutoff: session=%s ended=%s cutoff=%s", session, disconnected, facts.deadline)
	}
	connect("POST", endpoint+"/challenge", nil, "409")
	if active := postgres("SELECT active FROM pg_replication_slots WHERE slot_name='" + slot + "'"); active != "f" {
		t.Fatalf("PostgreSQL slot %s should still exist and be inactive after cutoff; active=%q", slot, active)
	}
	t.Logf("original PostgreSQL session %s disconnected at %s before System cutoff %s; slot %s retained and inactive", session, disconnected.Format(time.RFC3339Nano), facts.deadline.Format(time.RFC3339Nano), slot)
	connect("DELETE", "/connectors/"+connectorName, nil, "204")
}
