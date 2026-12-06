package capture

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addp/transfer/internal/models"
)

func TestIntegrationPostgresCDCResumeSourceOffset(t *testing.T) {
	container := os.Getenv("ADDP_TEST_CDC_RESUME_CONNECT_CONTAINER")
	if container == "" {
		t.Skip("run make test-transfer-connect-management")
	}
	name := os.Getenv("ADDP_TEST_CDC_RESUME_CONNECTOR")
	connect, err := NewConnectClient("https://localhost:8083", "", "", "", 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// Run the HTTPS request inside the isolated Connect network. Keep the real
	// client request, response decoding and status handling in the test.
	connect.client.Transport = dockerConnectTransport{container: container}
	next := int64(1)
	resource := &models.CaptureResource{
		ID: 9, TaskID: 3, TenantID: 2, Generation: 1, ResourceVersion: 1,
		SourceType: models.CaptureSourcePostgreSQL, Status: models.CaptureStatusFailed, ConnectorName: name,
	}
	store := &fakeCaptureStore{resource: resource, committed: &next, snapshotCompleted: true}
	source := &fakeSourceResources{}
	s, err := NewSupervisor(store, fakePlanResolver{plan: &CapturePlan{SourceType: models.CaptureSourcePostgreSQL}},
		connect, &fakeTopicControl{}, source, SupervisorConfig{
			TopicRetention: time.Hour, TopicReplication: 1, ProvisioningTimeout: 25 * time.Second,
			StatusPollInterval: time.Second, MonitorInterval: time.Second,
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	task := &models.TransferTask{ID: resource.TaskID, TenantID: resource.TenantID}
	t.Run("original_offset", func(t *testing.T) {
		if err := s.Resume(t.Context(), task); err != nil {
			t.Fatal(err)
		}
		if source.probeCalls != 1 {
			t.Fatalf("source probes = %d, want 1", source.probeCalls)
		}
	})
	t.Run("missing_offset", func(t *testing.T) {
		if err := s.Resume(t.Context(), task); !errors.Is(err, ErrPostgresResumeOffsetInvalid) {
			t.Fatalf("Resume error = %v, want missing usable offset", err)
		}
		if source.probeCalls != 0 {
			t.Fatalf("source probes after refusal = %d", source.probeCalls)
		}
		status, err := connect.Status(t.Context(), name)
		if err != nil || status.ConnectorState != "STOPPED" {
			t.Fatalf("connector after refusal: status=%+v err=%v", status, err)
		}
	})
}

type dockerConnectTransport struct {
	container string
}

func (transport dockerConnectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		return nil, fmt.Errorf("fixture does not send bodies to Connect")
	}
	out, err := exec.CommandContext(req.Context(), "docker", "exec", transport.container, "curl", "-sS",
		"--max-time", "15", "--cacert", "/run/addp-connect/ca.pem", "--netrc-file", "/run/addp-connect/health.netrc",
		"-w", "\n%{http_code}", "-X", req.Method, req.URL.String()).Output()
	if err != nil {
		return nil, err
	}
	response := string(out)
	separator := strings.LastIndexByte(response, '\n')
	if separator < 0 {
		return nil, fmt.Errorf("Connect fixture response has no HTTP status")
	}
	status, err := strconv.Atoi(response[separator+1:])
	if err != nil {
		return nil, fmt.Errorf("decode Connect fixture HTTP status: %w", err)
	}
	if req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/resume") && status != http.StatusAccepted {
		return nil, fmt.Errorf("Connect fixture resume returned HTTP %d, want %d", status, http.StatusAccepted)
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response[:separator]))}, nil
}
