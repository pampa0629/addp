package modelpackage

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestDetectionSpec(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	code := "__name__='probe'\n" + cpuProbe + `
out = dict(name="output", shape=[1, 8, 128], labels=["other","car","truck"],
           targets=["truck","car"], threshold=.25, decoder="cxcywh_scores_radians")
assert detection_spec(out) == [2,1]
for change in (dict(decoder="auto"),dict(targets=[]),dict(targets=["bus"]),
               dict(targets=["car","car"]),dict(instance={}),dict(shape=[1,8,65537]),
               dict(labels=["car","car","bus"]),dict(labels=["car","other"," "]),
               dict(shape=[True,8,128]),dict(shape=[1,9,128]),dict(shape=[1,8,0])):
    try:
        detection_spec({**out,**change})
    except ValueError:
        continue
    raise AssertionError(change)
`
	if b, err := exec.Command(py, "-I", "-B", "-c", code).CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
}

func TestDetectionFrames(t *testing.T) {
	labels := []string{"truck", "car"}
	b := make([]byte, 32)
	binary.LittleEndian.PutUint32(b, 1)
	for j, value := range []float32{7, 8, 2, 3, -.5, .875} {
		binary.LittleEndian.PutUint32(b[4+j*4:], math.Float32bits(value))
	}
	binary.LittleEndian.PutUint32(b[28:], 1)
	if got, err := decodeBoxes(b, labels); err != nil || !slices.Equal(got, []Box{{7, 8, 2, 3, -.5, .875, "car"}}) {
		t.Fatal(got, err)
	}
	if got, err := decodeBoxes(make([]byte, 4), labels); err != nil || got == nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	for _, bad := range [][]byte{nil, b[:31], append(slices.Clone(b), 0), {1, 16, 0, 0}} {
		if _, err := decodeBoxes(bad, labels); err != ErrUnavailable {
			t.Fatal("invalid frame")
		}
	}
	for offset, value := range map[int]uint32{4: math.Float32bits(float32(math.Inf(1))), 12: 0, 20: 0x7fc00000, 24: math.Float32bits(1.1), 28: 2} {
		bad := slices.Clone(b)
		binary.LittleEndian.PutUint32(bad[offset:], value)
		if _, err := decodeBoxes(bad, labels); err != ErrUnavailable {
			t.Fatal(offset)
		}
	}
}

func TestDetectionWorkerIsolation(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "fixture")
	script := `#!` + py + `
import struct,sys
def read():
    s=sys.stdin.buffer
    return s.read(struct.unpack(">I",s.read(4))[0])
def send(data):
    sys.stdout.buffer.write(struct.pack(">I",len(data))+data)
    sys.stdout.buffer.flush()
if read()==b"boxes":
    send(b'{"width":1,"height":1,"targets":["car"]}')
else:
    send(b'{"width":1,"height":1,"label":"building"}')
while True:
    rgb=read()
    if not rgb: send(b"ok")
    elif rgb[0]==1: send(struct.pack("<I6fI",1,0,0,1,1,0,.75,0))
    elif rgb[0]==0: send(bytes(4))
    else: sys.exit(1)
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	life, cancel := context.WithCancel(context.Background())
	defer cancel()
	cpu := NewCPU(life, path)
	area := &fixtureArea{data: []byte("boxes")}
	cpu.open = func(context.Context) (packageArea, error) { return area, nil }
	digest := fmt.Sprintf("%x", sha256.Sum256(area.data))
	if _, _, err := cpu.Run(life, digest, nil, allow); err != ErrUnavailable {
		t.Fatal("segmentation probe accepted detector")
	}
	window := &Window{1, 1, []byte{255, 0, 0}}
	if _, _, err := cpu.Run(life, digest, window, allow); err != ErrUnavailable {
		t.Fatal("segmentation accepted detector")
	}
	info, _, err := cpu.Detect(life, digest, nil, allow)
	if err != nil || !info.Reused || !slices.Equal(info.Targets, []string{"car"}) {
		t.Fatal(info, err)
	}
	info.Targets[0] = "changed"
	window.RGB[0] = 1
	_, boxes, err := cpu.Detect(life, digest, window, allow)
	if err != nil || !slices.Equal(boxes, []Box{{0, 0, 1, 1, 0, .75, "car"}}) {
		t.Fatal(boxes, err)
	}
	checks := 0
	revoked := errors.New("revoked")
	_, boxes, err = cpu.Detect(life, digest, window, func(context.Context) error {
		checks++
		if checks == 2 {
			return revoked
		}
		return nil
	})
	if err != revoked || boxes != nil {
		t.Fatal("result after revocation")
	}
	window.RGB[0] = 0
	if _, boxes, err := cpu.Detect(life, digest, window, allow); err != nil || boxes == nil || len(boxes) != 0 {
		t.Fatal(boxes, err)
	}
	area.data = []byte("segmentation")
	digest = fmt.Sprintf("%x", sha256.Sum256(area.data))
	if _, _, err := cpu.Detect(life, digest, window, allow); err != ErrUnavailable {
		t.Fatal("detector accepted segmentation")
	}
}
