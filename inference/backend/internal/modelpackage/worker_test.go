package modelpackage

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func allow(context.Context) error { return nil }

func TestInstanceChannelDeclaration(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the embedded parser without optional model weights or ONNX.
	code := "import sys\n" + "__name__='probe'\n" + cpuProbe + `
out = dict(used_channel=0)
assert instance_spec(out, 4) is None
for channel, marker, n in [(1, "distance", 3), (3, "center", 4)]:
    spec = dict(channel=channel, marker=marker, threshold=0.4, min_pixels=30)
    assert instance_spec(dict(out, instance=spec), n) == spec
    for change in (dict(channel=0), dict(channel=n), dict(channel=True), dict(marker="other"),
                   dict(threshold=1), dict(threshold=float("nan")), dict(min_pixels=0),
                   dict(min_pixels=1.5), dict(url="unsupported")):
        try:
            instance_spec(dict(out, instance={**spec, **change}), n)
        except ValueError:
            continue
        raise AssertionError(change)
`
	if b, err := exec.Command(py, "-I", "-B", "-c", code).CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
}

func TestResidentStream(t *testing.T) {
	// Stand in for the optional ONNX environment while exercising real pipes,
	// process lifetime, protocol framing and cancellation in the normal gate.
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	python := filepath.Join(t.TempDir(), "fixture")
	script := `#!` + py + `
import sys,struct,time
def read():
    s=sys.stdin.buffer
    return s.read(struct.unpack(">I", s.read(4))[0])
def send(data):
    sys.stdout.buffer.write(struct.pack(">I",len(data))+data)
    sys.stdout.buffer.flush()
read()
send(b'{"width":1,"height":1}')
while True:
    p=read()
    if p and p[0]==255: time.sleep(30)
    send(struct.pack("<f",p[0]/128) if p else b"ok")
`
	if err = os.WriteFile(python, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	life, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := context.Background()
	cpu := NewCPU(life, python)
	area := &fixtureArea{data: []byte("test media")}
	opens := 0
	cpu.open = func(context.Context) (packageArea, error) { opens++; return area, nil }
	digest := fmt.Sprintf("%x", sha256.Sum256(area.data))
	first, _, err := cpu.Run(ctx, digest, nil, allow)
	if err != nil || first.Reused {
		t.Fatalf("%+v %v", first, err)
	}
	old := cpu.active
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			info, scores, err := cpu.Run(ctx, digest, &Window{1, 1, []byte{byte(i), 0, 0}}, allow)
			if err != nil || !info.Reused || !slices.Equal(scores, []float32{float32(i) / 128}) {
				t.Errorf("%+v %v %v", info, scores, err)
			}
		}()
	}
	wg.Wait()
	if opens != 1 || old != cpu.active {
		t.Fatal("unexpected reload")
	}
	revoked := errors.New("revoked")
	checks := 0
	_, scores, err := cpu.Run(ctx, digest, &Window{1, 1, []byte{1, 0, 0}}, func(context.Context) error {
		checks++
		if checks == 2 {
			return revoked
		}
		return nil
	})
	if err != revoked || scores != nil {
		t.Fatal("result returned after revocation")
	}
	if _, _, err := cpu.Run(ctx, digest, &Window{}, allow); err != ErrWindow {
		t.Fatal(err)
	}
	area.data = []byte("another model")
	digest = fmt.Sprintf("%x", sha256.Sum256(area.data))
	if info, _, err := cpu.Run(ctx, digest, nil, allow); err != nil || info.Reused || opens != 2 {
		t.Fatal("version change did not replace process", err)
	}
	select {
	case <-old.done:
	default:
		t.Fatal("previous process still running")
	}
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if _, _, err := cpu.Run(short, digest, &Window{1, 1, []byte{255, 0, 0}}, allow); !errors.Is(err, context.DeadlineExceeded) || cpu.active != nil {
		t.Fatal("timed out exchange kept stream", err)
	}
	area.corrupt = true
	if _, _, err := cpu.Run(ctx, digest, nil, allow); err != ErrUnavailable {
		t.Fatal("accepted corruption")
	}
	area.corrupt = false
	if _, _, err := cpu.Run(ctx, digest, nil, allow); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-cpu.active.done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker outlived service")
	}
}

func TestOfflineResidentCPU(t *testing.T) {
	path := os.Getenv("ADDP_TEST_MODEL_ARCHIVE")
	if path == "" {
		t.Skip("requires local ONNX media")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	life, cancel := context.WithCancel(context.Background())
	defer cancel()
	cpu := NewCPU(life, os.Getenv("ADDP_TEST_MODEL_PYTHON"))
	opens := 0
	cpu.open = func(context.Context) (packageArea, error) { opens++; return &fixtureArea{data: data}, nil }
	digest := os.Getenv("ADDP_TEST_MODEL_SHA256")
	switch os.Getenv("ADDP_TEST_MODEL_OPERATION") {
	case "oriented_detection":
		var previous []Box
		for i := range 2 {
			model, _, err := cpu.Detect(life, digest, nil, allow)
			if err != nil || model.Reused != (i == 1) || model.Digest != digest || opens != 1 || len(model.Targets) == 0 {
				t.Fatal(model, err)
			}
			window := &Window{model.Width, model.Height, make([]byte, 3*model.Width*model.Height)}
			info, boxes, err := cpu.Detect(life, digest, window, allow)
			if err != nil || !info.Reused || boxes == nil || i == 1 && !slices.Equal(previous, boxes) {
				t.Fatal(info, err)
			}
			previous = boxes
		}
		return
	case "", "semantic_segment":
	default:
		t.Fatal("unknown offline model operation")
	}
	var previous []float32
	for i := range 2 {
		start := time.Now()
		info, _, err := cpu.Run(life, digest, nil, allow)
		if err != nil || info.Reused != (i == 1) || info.Digest != digest || opens != 1 {
			t.Fatal(info, err)
		}
		t.Logf("sample %+v duration %s", info, time.Since(start))
		window := &Window{info.Width, info.Height, make([]byte, info.Width*info.Height*3)}
		result, scores, err := cpu.Run(life, digest, window, allow)
		planes := 1
		if info.Instance != nil {
			planes++
		}
		if err != nil || !result.Reused || len(scores) != planes*window.Width*window.Height || i == 1 && !slices.Equal(previous, scores) {
			t.Fatal(result, err)
		}
		previous = scores
	}
}

// An expired queued call must not start authorization or touch the worker.
func TestQueuedTimeout(t *testing.T) {
	cpu := NewCPU(context.Background(), "/unused")
	cpu.slot <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _, err := cpu.Run(ctx, fmt.Sprintf("%x", sha256.Sum256(nil)), nil, func(context.Context) error {
		t.Fatal("checked access before acquiring slot")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
