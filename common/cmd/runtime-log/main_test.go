package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/addp/common/client"
	_ "github.com/addp/common/logger"
	"github.com/addp/common/runtimelog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fixtureSecret = "fixture-only-continuous-worker-credential"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "business-output-probe" {
		fmt.Fprintln(os.Stdout, "ready")
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(os.Getenv("ADDP_TEST_RELEASE_PATH")); err == nil {
				fmt.Fprintln(os.Stdout, "receiver already gone")
				fmt.Fprintln(os.Stderr, "receiver already gone")
				os.Exit(0)
			}
			time.Sleep(10 * time.Millisecond)
		}
		os.Exit(9)
	}

	if len(os.Args) > 1 && os.Args[1] == "business-auth-probe" {
		source, err := client.NewOAuthServiceTokenSource(os.Getenv("SYSTEM_URL"), "addp-transfer-continuous-worker", os.Getenv("TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET"), nil)
		if err != nil {
			os.Exit(10)
		}
		token, err := source.Token(context.Background(), 7)
		if err != nil || token != "addp_at_fixture_access" {
			os.Exit(11)
		}
		fmt.Fprintln(os.Stdout, os.Getenv("ADDP_PROCESS_INSTANCE_ID"), fixtureSecret)
		fmt.Fprintln(os.Stderr, `{"msg":["authenticated",{"nested":"observer-fixture-value"}]}`)
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "capture" && os.Getenv("ADDP_HOST_NODE_NAME") == "isolation-node" {
		// Check the actual child after exec, before the receiver opens any files.
		for _, key := range []string{"TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET", "LOG_OBSERVER_SERVICE_CLIENT_SECRET", "ADDP_RUNTIME_LOG_TEST_PRIVATE", "SYSTEM_URL", "BUSINESS_ONLY"} {
			if _, inherited := os.LookupEnv(key); inherited {
				fmt.Fprintln(os.Stderr, "unexpected receiver environment key:", key)
				os.Exit(12)
			}
		}
		opts, err := runtimelog.FromEnvironment("transfer", "worker", os.Getenv("ADDP_PROCESS_INSTANCE_ID"))
		if err != nil || opts.SegmentBytes != 131072 || opts.InstanceBytes != 262144 || opts.NodeBytes != 524288 || opts.SourceAge != 3*time.Hour {
			os.Exit(13)
		}
	}
	if len(os.Args) > 1 && (os.Args[1] == "launch" || os.Args[1] == "capture") {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func TestLaunchPreservesPIDExitAndCapturesBeforeRegistration(t *testing.T) {
	root := t.TempDir()
	self, _ := os.Executable()
	cmd := exec.Command(self, "launch", "--module", "manager", "--role", "backend", "--", "sh", "-c", `echo "$ADDP_PROCESS_INSTANCE_ID $$"; echo "startup failed" >&2; exit 17`)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "ADDP_RUNTIME_LOG_ROOT=" + root}
	e := cmd.Start()
	if e != nil {
		t.Fatal(e)
	}
	pid := cmd.Process.Pid
	e = cmd.Wait()
	if exit, ok := e.(*exec.ExitError); !ok || exit.ExitCode() != 17 {
		t.Fatalf("exit: %v", e)
	}
	for _, line := range waitForStartupEntries(t, root, "manager") {
		if line.Channel == "stdout" && line.Message != fmt.Sprintf("%s %s", line.InstanceID, strconv.Itoa(pid)) {
			t.Fatal("business PID or identity changed")
		}
	}
}

func TestLaunchIsolatesCaptureAndPreservesBusinessAuthentication(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, value, ok := r.BasicAuth()
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/system/oauth/token" ||
			!ok || id != "addp-transfer-continuous-worker" || value != fixtureSecret ||
			r.PostFormValue("grant_type") != "client_credentials" || r.PostFormValue("tenant_id") != "7" {
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"addp_at_fixture_access","token_type":"bearer","expires_in":300,"scope":"addp.api"}`)
	}))
	defer server.Close()
	root := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "launch", "--module", "transfer", "--role", "worker", "--", self, "business-auth-probe")
	cmd.Env = []string{
		"SYSTEM_URL=" + server.URL, "TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET=" + fixtureSecret,
		"LOG_OBSERVER_SERVICE_CLIENT_SECRET=observer-fixture-value", "ADDP_RUNTIME_LOG_TEST_PRIVATE=fixture", "BUSINESS_ONLY=fixture",
		"ADDP_RUNTIME_LOG_ROOT=" + root, "ADDP_HOST_NODE_NAME=isolation-node",
		"ADDP_RUNTIME_LOG_SEGMENT_BYTES=131072", "ADDP_RUNTIME_LOG_INSTANCE_BYTES=262144",
		"ADDP_RUNTIME_LOG_NODE_BYTES=524288", "ADDP_RUNTIME_LOG_SOURCE_HOURS=3",
	}
	if output, err := cmd.CombinedOutput(); err != nil || len(output) != 0 {
		t.Fatalf("launch: %v, receiver diagnostics: %s", err, output)
	}
	channels := map[string]string{}
	var instance string
	for _, entry := range waitForStartupEntries(t, root, "transfer") {
		if entry.Node != "isolation-node" || entry.Role != "worker" || entry.InstanceID == "" || (instance != "" && entry.InstanceID != instance) {
			t.Fatal("receiver lost business identity")
		}
		instance = entry.InstanceID
		channels[entry.Channel] = entry.Message
	}
	if channels["stdout"] != instance+" [REDACTED]" || channels["stderr"] != `{"msg":["authenticated",{"nested":"[REDACTED]"}]}` {
		t.Fatal("business output, authentication confirmation or redaction mismatch")
	}
}

func waitForStartupEntries(t *testing.T, root, module string) []runtimelog.Entry {
	t.Helper()
	var e error
	var lines []runtimelog.Entry
	receiverReleased := false
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		files, _ := filepath.Glob(filepath.Join(root, module, "*", "*.jsonl"))
		lines = nil
		for _, file := range files {
			body, _ := os.ReadFile(file)
			for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
				var entry runtimelog.Entry
				if json.Unmarshal([]byte(line), &entry) == nil {
					lines = append(lines, entry)
				}
			}
		}
		if len(lines) == 2 {
			receiverReleased, e = startupCaptureReleased(files)
			if e != nil {
				t.Fatal(e)
			}
			if receiverReleased {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(lines) != 2 {
		t.Fatalf("startup entries: %d", len(lines))
	}
	if !receiverReleased {
		t.Fatal("startup receiver has not released its log files")
	}
	return lines
}

func startupCaptureReleased(files []string) (bool, error) {
	if len(files) == 0 {
		return false, nil
	}
	for _, path := range files {
		file, err := os.Open(path)
		if err != nil {
			return false, err
		}
		// Capture keeps this lock through its final status write. Readable
		// entries alone do not mean that TempDir cleanup can safely begin.
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		closeErr := file.Close()
		if err == syscall.EWOULDBLOCK {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if closeErr != nil {
			return false, closeErr
		}
	}
	return true, nil
}

func TestStartupCaptureWaitsForReceiverRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "startup.jsonl")
	writer, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.WriteString("startup output is already readable\n"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(writer.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if released, err := startupCaptureReleased([]string{path}); err != nil || released {
		t.Fatalf("readable output accepted while receiver still owns the file: released=%v error=%v", released, err)
	}
	if err := syscall.Flock(int(writer.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if released, err := startupCaptureReleased([]string{path}); err != nil || !released {
		t.Fatalf("finished receiver rejected: released=%v error=%v", released, err)
	}
}

func TestReceiverCredentialUsesControlledSourceOwner(t *testing.T) {
	root := t.TempDir()
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	owner := info.Sys().(*syscall.Stat_t)
	credential, err := receiverCredential(root, 0)
	if err != nil || credential == nil || credential.Uid != owner.Uid || credential.Gid != owner.Gid {
		t.Fatalf("receiver credential = %+v, error = %v", credential, err)
	}
	if len(credential.Groups) != 0 || credential.NoSetGroups {
		t.Fatal("receiver retained privileged supplementary groups")
	}
	missing := filepath.Join(root, "not-created")
	credential, err = receiverCredential(missing, 1001)
	if err != nil || credential != nil {
		t.Fatalf("non-root receiver credential = %+v, error = %v", credential, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("non-root credential selection changed filesystem: %v", err)
	}
	file := filepath.Join(root, "invalid-source")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := receiverCredential(file, 0); err == nil {
		t.Fatal("file accepted as source directory")
	}
}

func TestLaunchSignalReachesBusinessAndReceiverClosesAfterEOF(t *testing.T) {
	root := t.TempDir()
	self, _ := os.Executable()
	cmd := exec.Command(self, "launch", "--module", "manager", "--role", "backend", "--", "sh", "-c", `trap 'echo terminated; exit 23' TERM; echo ready; while :; do sleep 0.1; done`)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "ADDP_RUNTIME_LOG_ROOT=" + root}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var files []string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		files, _ = filepath.Glob(filepath.Join(root, "manager", "*", "*.jsonl"))
		if len(files) > 0 {
			body, _ := os.ReadFile(files[0])
			if strings.Contains(string(body), "ready") {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(files) == 0 {
		t.Fatal("receiver did not capture readiness")
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 23 {
			t.Fatalf("signal exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("business ignored termination")
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		file, err := os.OpenFile(files[0], os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		locked := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
		body, _ := os.ReadFile(files[0])
		file.Close()
		if locked && strings.Contains(string(body), "terminated") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("receiver retained its segment lock after business EOF")
}

func TestReceiverFailureDoesNotKillBusinessThroughSIGPIPE(t *testing.T) {
	root := t.TempDir()
	release := filepath.Join(root, "release")
	self, _ := os.Executable()
	cmd := exec.Command(self, "launch", "--module", "manager", "--role", "backend", "--", self, "business-output-probe")
	cmd.Env = []string{"ADDP_RUNTIME_LOG_ROOT=" + root, "ADDP_TEST_RELEASE_PATH=" + release}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	receiver := 0
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		output, err := exec.Command("ps", "-axo", "pid=,ppid=,args=").Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(output), "\n") {
			fields := strings.Fields(line)
			if len(fields) > 2 && fields[1] == strconv.Itoa(cmd.Process.Pid) && strings.Contains(line, " capture --module manager") {
				receiver, _ = strconv.Atoi(fields[0])
			}
		}
		files, _ := filepath.Glob(filepath.Join(root, "manager", "*", "*.jsonl"))
		if receiver != 0 && len(files) > 0 {
			body, _ := os.ReadFile(files[0])
			if strings.Contains(string(body), "ready") {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if receiver == 0 {
		t.Fatal("receiver child not found")
	}
	if err := syscall.Kill(receiver, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	// Wait until its segment lock is released, so the next writes really see EPIPE.
	files, _ := filepath.Glob(filepath.Join(root, "manager", "*", "*.jsonl"))
	if len(files) == 0 {
		t.Fatal("readiness source missing")
	}
	deadline = time.Now().Add(5 * time.Second)
	unlocked := false
	for time.Now().Before(deadline) {
		file, err := os.OpenFile(files[0], os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		unlocked = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
		file.Close()
		if unlocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !unlocked {
		t.Fatal("receiver did not terminate")
	}
	if err := os.WriteFile(release, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("receiver fault killed business: %v", err)
	}
}
