package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addp/monitor/internal/frontendprobe"
)

func TestNativeFrontendRequiresListenerOwnedByLauncher(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".dev-pids"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".dev-pids", "console-frontend.pid"), []byte("90\n"), 0600); err != nil {
		t.Fatal(err)
	}
	owner := "90"
	run := func(_ context.Context, name string, args ...string) (string, error) {
		switch {
		case name == "netstat":
			return "0/0/128 ::1.5170 0 0 131072 131072 node:91 00100", nil
		case name == "lsof" && args[0] == "-nP":
			return "p91\nf5\nn[::1]:5170", nil
		case name == "lsof" && args[0] == "-a":
			return "p91\nfcwd\nn" + filepath.Join(root, "console", "frontend"), nil
		case name == "ps" && args[0] == "-A":
			return "91 " + owner, nil
		case name == "ps":
			return "91 node 1:12.50 2048 Fri Nov 20 12:00:00 2026", nil
		default:
			t.Fatalf("unexpected %s %v", name, args)
			return "", nil
		}
	}
	got := nativeResources(context.Background(), run, root, []frontend{{module: "console", port: 5170}})["console"]
	if got == nil || got.cpuSeconds != 72.5 || got.memoryBytes != 2<<20 || got.restarts != nil {
		t.Fatal(got)
	}
	owner = "1"
	if got := nativeResources(context.Background(), run, root, []frontend{{module: "console", port: 5170}})["console"]; got != nil {
		t.Fatal("foreign listener admitted", got)
	}
}

func TestComposeFrontendRejectsRecreatedOrForeignContainer(t *testing.T) {
	const root = "/owned/workspace"
	cid := strings.Repeat("a", 64)
	dir, err := os.MkdirTemp("/tmp", "fe-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "engine.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/"+cid+"/stats" || r.URL.Query().Get("one-shot") != "true" {
			t.Errorf("unexpected stats URL %s", r.URL)
		}
		w.Write([]byte(`{"cpu_stats":{"cpu_usage":{"total_usage":3200000000}},"memory_stats":{"usage":46137344,"stats":{"inactive_file":4194304}}}`))
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	workingDir, changed := root, false
	count := 0
	run := func(_ context.Context, name string, args ...string) (string, error) {
		if name != "docker" || args[0] != "--host" || args[1] != "unix://"+socket {
			t.Fatal(name, args)
		}
		switch args[2] {
		case "ps":
			return cid, nil
		case "inspect":
			count++
			restarts := 2
			if changed && count%2 == 0 {
				restarts++
			}
			row := map[string]any{"ID": cid, "RestartCount": restarts, "State": map[string]any{"Running": true, "StartedAt": "2026-11-19T00:00:00Z"},
				"Config": map[string]any{"Labels": map[string]string{"com.docker.compose.project": "addp-platform", "com.docker.compose.project.working_dir": workingDir, "com.docker.compose.service": "monitor-frontend"}}}
			body, err := json.Marshal(row)
			return string(body), err
		default:
			t.Fatal(args)
			return "", nil
		}
	}
	cfg := configuration{Workspace: root, DockerSocket: socket}
	f := frontend{service: "monitor-frontend"}
	got := composeResource(context.Background(), run, cfg, f)
	if got == nil || got.cpuSeconds != 3.2 || got.memoryBytes != 40<<20 || *got.restarts != 2 {
		t.Fatal(got)
	}
	changed = true
	if got := composeResource(context.Background(), run, cfg, f); got != nil {
		t.Fatal("changed identity was accepted", got)
	}
	workingDir = "/another/deployment"
	if got := composeResource(context.Background(), run, cfg, f); got != nil {
		t.Fatal("foreign identity was accepted", got)
	}
}

func TestViteInventoryUsesOnlyLaunchedModulePorts(t *testing.T) {
	workspace := t.TempDir()
	for _, dir := range []string{".dev-pids", ".dev-state"} {
		if err := os.Mkdir(filepath.Join(workspace, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(workspace, rel), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".dev-state/ports.env", "CONSOLE_FE_PORT=6000\nPORTAL_FE_PORT=6001\nMANAGER_FE_PORT=6002\nMETA_FE_PORT=6003\n")
	for _, module := range []string{"console", "manager", "portal", "unknown"} {
		write(".dev-pids/"+module+"-frontend.pid", "99")
	}
	cfg := configuration{Workspace: workspace, Mode: "vite"}
	got, err := deployedFrontends(cfg)
	if err != nil || len(got) != 3 {
		t.Fatalf("inventory %v: %v", got, err)
	}
	want := []frontend{{module: "console", entry: "/", port: 6000}, {module: "manager", entry: "/module-ui/manager/", port: 6002}, {module: "portal", entry: "/portal/", port: 6001}}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %+v, want %+v", got[i], want[i])
		}
	}
	write(".dev-state/ports.env", "PORTAL_FE_PORT=6001\n")
	if _, err := deployedFrontends(cfg); err == nil {
		t.Fatal("accepted missing launcher port")
	}
}

func TestBusinessNFSChecksExactHostExport(t *testing.T) {
	for _, tc := range []struct{ listing, expect string }{
		{"Exports list on localhost:\n/work/business/nfs/data Everyone", "addp_business_nfs_export_available 1\n"},
		{"Exports list on localhost:\n/work/business/nfs/data-old Everyone", "addp_business_nfs_export_available 0\n"},
		{"unexpected response", ""},
	} {
		got := businessNFS(context.Background(), "/work", func(ctx context.Context, command string, args ...string) (string, error) {
			if command != "/usr/bin/showmount" || strings.Join(args, " ") != "-e localhost" {
				t.Fatal(command, args)
			}
			return tc.listing, nil
		})
		if string(got) != tc.expect {
			t.Fatalf("export observation %q", got)
		}
	}
}

func TestDarwinListenersRejectAmbiguousAndUnrelatedProcesses(t *testing.T) {
	raw := `Listen Local Address
0/0/128 ::1.5170 0 0 131072 131072 node:91 00100
0/0/128 127.0.0.1.5170 0 0 131072 131072 node:91 00100
0/0/128 *.5171 0 0 131072 131072 node:92 00100
0/0/128 *.5171 0 0 131072 131072 node:93 00100
0/0/128 *.5172 0 0 131072 131072 Python:94 00100
0/0/128 *.5172 0 0 131072 131072 node:95 00100
0/0/128 *.5173 0 0 131072 131072 node:96 00100
0/0/128 *.5174 0 0 131072 131072 97 00100`
	got := darwinListeners(raw, []string{"5170", "5171", "5172", "5174"})
	if got["5170"] != "91" || got["5171"] != "" || got["5172"] != "" || got["5173"] != "" || got["5174"] != "" {
		t.Fatal(got)
	}
}

func TestViteSlowProcessLookupDoesNotSuppressEntryAndAsset(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{".dev-state", ".dev-pids"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{".dev-state/ports.env": "CONSOLE_FE_PORT=5170\n", ".dev-pids/console-frontend.pid": "90\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	asset := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<div id="app"></div><script type="module" src="/src/main.js"></script>`))
			return
		}
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte("export default 1"))
		close(asset)
	}))
	defer server.Close()
	origin, _ := url.Parse(server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	run := func(ctx context.Context, name string, args ...string) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-asset:
			return "", os.ErrNotExist
		}
	}
	data, err := collect(ctx, configuration{Mode: "vite", Workspace: root}, frontendprobe.New(origin), run)
	want := "addp_frontend_entry_up{frontend_module=\"console\",frontend_mode=\"vite\"} 1\naddp_frontend_asset_up{frontend_module=\"console\",frontend_mode=\"vite\"} 1\n"
	if err != nil || string(data) != want {
		t.Fatalf("missing independent health or fabricated resources: %s %v", data, err)
	}
}
