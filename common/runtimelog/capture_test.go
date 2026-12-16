package runtimelog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func options(t *testing.T) Options {
	t.Helper()
	return Options{Root: t.TempDir(), Module: "manager", Role: "backend", InstanceID: "test-instance", SegmentBytes: MaxEventBytes, InstanceBytes: 2 * MaxEventBytes, NodeBytes: 4 * MaxEventBytes, SourceAge: time.Hour}
}
func TestCaptureIdentitySecretsAndBoundedInput(t *testing.T) {
	o := options(t)
	t.Setenv("CLIENT_SECRET", "private-value")
	source := `{"level":"error","msg":"failed private-value","password":"unsafe","instance_id":"other","stack":"line1\nline2"}` + "\n" + strings.Repeat("x", 4*MaxEventBytes) + "\n"
	if e := Capture(o, strings.NewReader(source), strings.NewReader("Bearer forbidden\n")); e != nil {
		t.Fatal(e)
	}
	files, _ := filepath.Glob(filepath.Join(o.Root, o.Module, o.InstanceID, "*.jsonl"))
	var count int
	var truncated, stack bool
	for _, file := range files {
		body, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(string(body), "private-value") || strings.Contains(string(body), "unsafe") || strings.Contains(string(body), "forbidden") {
			t.Fatal("credential reached source file")
		}
		for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
			var entry Entry
			if e = json.Unmarshal([]byte(line), &entry); e != nil {
				t.Fatal(e)
			}
			if entry.InstanceID != o.InstanceID || entry.Module != o.Module || len(line) > MaxEventBytes {
				t.Fatal("identity or size violation")
			}
			if entry.Channel == "stderr" && entry.Level != "unknown" {
				t.Fatal("stderr must not imply error")
			}
			count++
			truncated = truncated || entry.Truncated
			stack = stack || entry.Stack != ""
		}
	}
	if count != 3 || !truncated || !stack {
		t.Fatalf("entries=%d truncated=%v stack=%v", count, truncated, stack)
	}
}

func TestNormalizeRedactsNestedValuesAndReadsCurrentEnvironmentPerEvent(t *testing.T) {
	o := options(t)
	t.Setenv("RUNTIME_CLIENT_SECRET", "first-live-value")
	t.Setenv("RUNTIME_PASSWORD", "another-private-value")
	t.Setenv("RUNTIME_TOKEN", "short")
	input := map[string]any{
		"level": "info",
		"msg":   "first-live-value next-live-value short",
		"nested": map[string]any{
			"values":   []any{"another-private-value", map[string]any{"text": "first-live-value"}},
			"password": "hidden-field",
		},
		"body": "hidden-body",
		"url":  "https://user:pass@example.test/path?query=private",
	}
	line, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	first := Normalize(o, "stdout", line, 1, false)
	var got map[string]any
	if err := json.Unmarshal([]byte(first.Message), &got); err != nil {
		t.Fatal(err)
	}
	if got["msg"] != "[REDACTED] next-live-value short" || got["body"] != "[REDACTED]" ||
		got["url"] != "https://[REDACTED]@example.test/path?[REDACTED]" {
		t.Fatal("event redaction changed visible values or retained protected fields")
	}
	nested := got["nested"].(map[string]any)
	values := nested["values"].([]any)
	if nested["password"] != "[REDACTED]" || values[0] != "[REDACTED]" ||
		values[1].(map[string]any)["text"] != "[REDACTED]" {
		t.Fatal("nested map or array retained an environment secret")
	}
	if input["msg"] != "first-live-value next-live-value short" {
		t.Fatal("normalization modified the caller's source")
	}
	t.Setenv("RUNTIME_CLIENT_SECRET", "next-live-value")
	second := Normalize(o, "stdout", line, 2, false)
	if err := json.Unmarshal([]byte(second.Message), &got); err != nil {
		t.Fatal(err)
	}
	if got["msg"] != "first-live-value [REDACTED] short" ||
		Redact("first-live-value next-live-value short") != "first-live-value [REDACTED] short" {
		t.Fatal("a later event or text call reused stale environment secrets")
	}
}

func TestIndependentRetentionProtectsActiveSegments(t *testing.T) {
	o := options(t)
	dir := filepath.Join(o.Root, o.Module, o.InstanceID)
	os.MkdirAll(dir, 0700)
	old := filepath.Join(dir, "old.jsonl")
	active := filepath.Join(dir, "active.jsonl")
	os.WriteFile(old, []byte("old"), 0600)
	os.WriteFile(active, []byte("active"), 0600)
	past := time.Now().Add(-2 * time.Hour)
	os.Chtimes(old, past, past)
	os.Chtimes(active, past, past)
	f, e := os.OpenFile(active, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		t.Fatal(e)
	}
	if e = Prune(o); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(old); !os.IsNotExist(e) {
		t.Fatal("expired segment kept")
	}
	if _, e = os.Stat(active); e != nil {
		t.Fatal("active segment deleted")
	}
}
func TestCaptureDiskFailureDrainsAndCounts(t *testing.T) {
	o := options(t)
	os.WriteFile(filepath.Join(o.Root, o.Module), []byte("not a directory"), 0600)
	done := make(chan error, 1)
	go func() { done <- Capture(o, strings.NewReader(strings.Repeat("output\n", 1000)), strings.NewReader("")) }()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disk failure blocked output consumer")
	}
}

func TestNodeQuotaDoesNotDeleteActiveSegmentOrOvershoot(t *testing.T) {
	o := options(t)
	o.SegmentBytes = 400
	o.InstanceBytes = 700
	o.NodeBytes = 700
	first := &segmentWriter{o: o, metrics: &Metrics{}}
	defer first.close()
	if err := first.write([]byte(strings.Repeat("a", 350))); err != nil {
		t.Fatal(err)
	}
	other := o
	other.InstanceID = "second-instance"
	second := &segmentWriter{o: other, metrics: &Metrics{}}
	defer second.close()
	if err := second.write([]byte(strings.Repeat("b", 350))); err != nil {
		t.Fatal(err)
	}
	if err := second.write([]byte("overflow")); err == nil {
		t.Fatal("active segments exceeded shared node quota")
	}
	first.close()
	if err := second.write([]byte("replacement")); err != nil {
		t.Fatal(err)
	}
	var total int64
	filepath.WalkDir(o.Root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".jsonl") {
			st, _ := d.Info()
			total += st.Size()
		}
		return nil
	})
	if total > o.NodeBytes {
		t.Fatalf("quota %d exceeded by %d", o.NodeBytes, total)
	}
}

func TestIndependentPruneEnforcesEachInactiveInstanceQuota(t *testing.T) {
	o := options(t)
	for _, id := range []string{"one", "two"} {
		dir := filepath.Join(o.Root, o.Module, id)
		os.MkdirAll(dir, 0700)
		for _, name := range []string{"a.jsonl", "b.jsonl", "c.jsonl"} {
			os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("x", MaxEventBytes)), 0600)
		}
	}
	o.NodeBytes = 10 * MaxEventBytes
	if err := Prune(o); err != nil {
		t.Fatal(err)
	}
	var status struct {
		EarlyCleaned uint64 `json:"source_files_early_cleaned"`
	}
	body, err := os.ReadFile(filepath.Join(o.Root, "housekeeping-status.json"))
	if err != nil || json.Unmarshal(body, &status) != nil || status.EarlyCleaned != 2 {
		t.Fatalf("early cleanup not reported: %s, %v", body, err)
	}
	for _, id := range []string{"one", "two"} {
		files, _ := filepath.Glob(filepath.Join(o.Root, o.Module, id, "*.jsonl"))
		if len(files) != 2 {
			t.Fatalf("instance %s retained %d segments", id, len(files))
		}
	}
}

func TestOversizeStructuredMetadataCannotEscapeEventBudget(t *testing.T) {
	o := options(t)
	value := map[string]string{"time": strings.Repeat("x", 15000), "request_id": strings.Repeat("中", 10000), "message": strings.Repeat("z", 15000)}
	line, _ := json.Marshal(value)
	entry := Normalize(o, "stdout", line, 1, false)
	encoded, _ := json.Marshal(entry)
	if len(encoded) > MaxEventBytes || len(entry.RequestID) > 256 || entry.EventTime != "" || !entry.Truncated {
		t.Fatal("event metadata escaped bounds")
	}
}

func TestReceiverReportsParsingTruncationAndWriteCounts(t *testing.T) {
	o := options(t)
	if err := Capture(o, strings.NewReader("{broken-json}\n"+strings.Repeat("x", MaxEventBytes*2)+"\n"), strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(o.Root, o.Module, o.InstanceID, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]uint64
	var raw map[string]json.RawMessage
	if err = json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	value = map[string]uint64{}
	for _, key := range []string{"received", "written", "parse_failures", "truncated", "dropped"} {
		var count uint64
		json.Unmarshal(raw[key], &count)
		value[key] = count
	}
	if value["received"] != 2 || value["written"] != 2 || value["parse_failures"] != 1 || value["truncated"] != 1 || value["dropped"] != 0 {
		t.Fatal(value)
	}
}

func TestPruneRemovesExpiredMetadataWithoutRemovingFreshOrActiveInstances(t *testing.T) {
	o := options(t)
	old := time.Now().Add(-2 * o.SourceAge)
	for _, id := range []string{"expired", "fresh", "with-segment"} {
		dir := filepath.Join(o.Root, o.Module, id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "status.json")
		if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if id != "fresh" {
			os.Chtimes(file, old, old)
		}
		if id == "with-segment" {
			os.WriteFile(filepath.Join(dir, "active.jsonl"), []byte("event"), 0600)
		}
	}
	if err := Prune(o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(o.Root, o.Module, "expired")); !os.IsNotExist(err) {
		t.Fatal("expired metadata retained")
	}
	for _, id := range []string{"fresh", "with-segment"} {
		if _, err := os.Stat(filepath.Join(o.Root, o.Module, id)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCaptureQueueBoundsActualBuffersAndEntryCount(t *testing.T) {
	q := newCaptureQueue()
	item := sourceLine{line: make([]byte, MaxEventBytes)}
	for i := 0; i < captureQueueBytes/MaxEventBytes; i++ {
		if !q.enqueue(item) {
			t.Fatal("byte budget rejected available capacity")
		}
	}
	if q.enqueue(item) || q.pending.Load() != captureQueueBytes {
		t.Fatal("queue exceeded memory budget")
	}
	value := <-q.entries
	q.pending.Add(-int64(cap(value.line)))
	if !q.enqueue(item) {
		t.Fatal("released capacity not reused")
	}
	small := newCaptureQueue()
	for i := 0; i < cap(small.entries); i++ {
		if !small.enqueue(sourceLine{line: []byte("a")}) {
			t.Fatal("small entries did not use available budget")
		}
	}
	if small.enqueue(sourceLine{line: []byte("b")}) {
		t.Fatal("entry count unbounded")
	}
}

func TestStartupBurstUsesByteBudgetAndFlushesEveryAcceptedEntry(t *testing.T) {
	o := options(t)
	o.InstanceBytes = 10 << 20
	o.NodeBytes = 10 << 20
	if err := Capture(o, strings.NewReader(strings.Repeat("startup burst\n", 4000)), strings.NewReader("[GIN] ordinary text\n")); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(o.Root, o.Module, o.InstanceID, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var status struct{ Received, Written, Dropped, ParseFailures uint64 }
	var raw map[string]uint64
	var value map[string]json.RawMessage
	json.Unmarshal(body, &value)
	raw = map[string]uint64{}
	for _, key := range []string{"received", "written", "dropped", "parse_failures"} {
		var n uint64
		json.Unmarshal(value[key], &n)
		raw[key] = n
	}
	status.Received = raw["received"]
	status.Written = raw["written"]
	status.Dropped = raw["dropped"]
	status.ParseFailures = raw["parse_failures"]
	if status.Received != 4001 || status.Written != 4001 || status.Dropped != 0 || status.ParseFailures != 0 {
		t.Fatalf("startup burst: %+v", status)
	}
	files, _ := filepath.Glob(filepath.Join(o.Root, o.Module, o.InstanceID, "*.jsonl"))
	lines := 0
	for _, file := range files {
		body, _ := os.ReadFile(file)
		for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
			if !json.Valid([]byte(line)) {
				t.Fatal("batch corrupted entry boundary")
			}
			lines++
		}
	}
	if lines != 4001 {
		t.Fatalf("written lines %d", lines)
	}
}

func TestTechnicalProbeRetentionPreservesBusinessAndActiveSources(t *testing.T) {
	o := options(t)
	o.SourceAge = 48 * time.Hour
	past := time.Now().Add(-2 * time.Hour)
	paths := map[string]string{}
	for _, name := range []string{"runtime-probe/closed", "runtime-probe/active", "runtime-probe/recent", "manager/business"} {
		dir := filepath.Join(o.Root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "source.jsonl")
		paths[name] = path
		for _, file := range []string{path, filepath.Join(dir, "status.json")} {
			if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			if name != "runtime-probe/recent" {
				if err := os.Chtimes(file, past, past); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	active, err := os.OpenFile(paths["runtime-probe/active"], os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	if err := syscall.Flock(int(active.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := Prune(o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(paths["runtime-probe/closed"])); !os.IsNotExist(err) {
		t.Fatal("expired technical directory retained")
	}
	for _, name := range []string{"runtime-probe/active", "runtime-probe/recent", "manager/business"} {
		if _, err := os.Stat(paths[name]); err != nil {
			t.Fatalf("protected source %s removed: %v", name, err)
		}
	}
	var status struct {
		EarlyCleaned uint64 `json:"source_files_early_cleaned"`
	}
	body, _ := os.ReadFile(filepath.Join(o.Root, "housekeeping-status.json"))
	if err := json.Unmarshal(body, &status); err != nil || status.EarlyCleaned != 0 {
		t.Fatal("normal technical retention reported as early business loss")
	}
}

func TestTechnicalProbeSegmentsRotateByTime(t *testing.T) {
	for _, module := range []string{"runtime-probe", "manager"} {
		t.Run(module, func(t *testing.T) {
			o := options(t)
			o.Module = module
			w := &segmentWriter{o: o, metrics: &Metrics{}}
			defer w.close()
			if err := w.write([]byte("first\n")); err != nil {
				t.Fatal(err)
			}
			first := w.file.Name()
			w.segmentOpenedAt = time.Now().Add(-2 * time.Hour)
			if err := w.write([]byte("second\n")); err != nil {
				t.Fatal(err)
			}
			if (w.file.Name() != first) != (module == "runtime-probe") {
				t.Fatal("technical rotation changed business segmentation or kept stale probe segment")
			}
			if sourceRetention(o, module) > o.SourceAge {
				t.Fatal("technical retention exceeds configured source retention")
			}
		})
	}
}

func TestExpiredProbeAccumulationRecoversSourceScanBudget(t *testing.T) {
	o := options(t)
	o.Node = "source-node"
	o.SourceAge = 48 * time.Hour
	if err := Capture(o, strings.NewReader("business history\n"), strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	for i := 0; i < MaxSourceScanEntries/3+1; i++ {
		dir := filepath.Join(o.Root, "runtime-probe", fmt.Sprintf("past-%d", i))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"status.json", "source.jsonl"} {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, past, past); err != nil {
				t.Fatal(err)
			}
		}
	}
	before := DiscoverSources(o, o.Node, "probe-test-boot", 1)
	if before.Complete {
		t.Fatal("oversized historical probe tree did not exercise scan limit")
	}
	if err := Prune(o); err != nil {
		t.Fatal(err)
	}
	after := DiscoverSources(o, o.Node, "probe-test-boot", 2)
	if !after.Complete || len(after.Sources) != 1 || after.Sources[0].InstanceID != o.InstanceID {
		t.Fatalf("technical cleanup did not recover authoritative business discovery: %#v", after)
	}
	if files, _ := filepath.Glob(filepath.Join(o.Root, o.Module, o.InstanceID, "*.jsonl")); len(files) != 1 {
		t.Fatal("business history was deleted")
	}
	if _, err := os.Stat(filepath.Join(o.Root, "runtime-probe")); !os.IsNotExist(err) {
		t.Fatal("closed historical probe directories retained")
	}
}

func TestProbeDirectoryCleanupConcurrentWithBusinessCapture(t *testing.T) {
	o := options(t)
	o.SourceAge = 48 * time.Hour
	o.InstanceBytes = 8 << 20
	o.NodeBytes = 16 << 20
	past := time.Now().Add(-2 * time.Hour)
	for i := 0; i < 1500; i++ {
		dir := filepath.Join(o.Root, "runtime-probe", fmt.Sprintf("closed-%d", i))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "status.json")
		if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, past, past); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		results <- Capture(o, strings.NewReader(strings.Repeat("business during technical cleanup\n", 2000)), strings.NewReader(""))
	}()
	go func() { <-start; results <- Prune(o) }()
	close(start)
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	var status struct {
		Written       uint64 `json:"written"`
		Dropped       uint64 `json:"dropped"`
		WriteFailures uint64 `json:"write_failures"`
	}
	body, err := os.ReadFile(filepath.Join(o.Root, o.Module, o.InstanceID, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &status); err != nil {
		t.Fatal(err)
	}
	if status.Written != 2000 || status.Dropped != 0 || status.WriteFailures != 0 {
		t.Fatalf("technical directory cleanup lost business writes: %s", body)
	}
	if dirs, _ := os.ReadDir(filepath.Join(o.Root, "runtime-probe")); len(dirs) != 0 {
		t.Fatalf("expired technical directories retained: %d", len(dirs))
	}
}

func TestReceiverRulesPreserveEmbeddedSecretRedaction(t *testing.T) {
	const secret = "假凭据=abc"
	t.Setenv("RECEIVER_TEST_SECRET", secret)
	t.Setenv("RECEIVER_TEST_PASSWORD", secret+"-long")
	var pipe strings.Builder
	if err := WriteReceiverRules(&pipe); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pipe.String(), secret) || strings.Contains(pipe.String(), "RECEIVER_TEST") {
		t.Fatal("launcher sent cleartext environment data")
	}
	// The receiver has neither the business environment nor access to its files.
	t.Setenv("RECEIVER_TEST_SECRET", "")
	t.Setenv("RECEIVER_TEST_PASSWORD", "")
	o := options(t)
	for _, raw := range []string{"", "null", "{}", pipe.String()[:pipe.Len()-2]} {
		if o.LoadReceiverRules(strings.NewReader(raw)) == nil {
			t.Fatal("invalid receiver rules accepted")
		}
	}
	if err := o.LoadReceiverRules(strings.NewReader(pipe.String())); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{"x" + secret + "-long" + secret + "y", "x[REDACTED][REDACTED]y"},
		{"假凭据=xyz", "假凭据=xyz"},
		{`{"msg":["假凭据=abc","visible"],"password":"hidden"}`, `{"msg":["[REDACTED]","visible"],"password":"[REDACTED]"}`},
	} {
		if got := Normalize(o, "stdout", []byte(tc.input), 1, false); got.Message != tc.want {
			t.Fatal("receiver redaction mismatch")
		}
	}
}
