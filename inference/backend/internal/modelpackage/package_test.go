package modelpackage

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/addp/common/contentio"
)

type fixtureArea struct {
	data                              []byte
	writes                            int
	policyErr, statErr, errorOnCreate error
	corrupt                           bool
}

func (a *fixtureArea) RequireNoBucketPolicy(context.Context) error { return a.policyErr }

func (a *fixtureArea) Stat(_ context.Context, key string) (*contentio.Stat, error) {
	if a.statErr != nil {
		return nil, a.statErr
	}
	if a.data == nil {
		return nil, contentio.ErrContentNotFound
	}
	return &contentio.Stat{Size: int64(len(a.data))}, nil
}
func (a *fixtureArea) Create(_ context.Context, key string, body io.Reader, size int64, media string) error {
	a.writes++
	if a.errorOnCreate != nil {
		return a.errorOnCreate
	}
	b, err := io.ReadAll(body)
	if err != nil || key != fmt.Sprintf("platform/models/%x.zip", sha256.Sum256(b)) || size != int64(len(b)) || media != "application/zip" {
		return errors.New("unexpected model write")
	}
	a.data = b
	return nil
}
func (a *fixtureArea) Open(_ context.Context, key string) (io.ReadCloser, error) {
	b := a.data
	if a.corrupt {
		b = []byte("corrupt")
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func TestStageReadbackAndNoReplacement(t *testing.T) {
	b := []byte("fixture")
	pkg := checkedPackage{content: b, digest: fmt.Sprintf("%x", sha256.Sum256(b))}
	ctx := context.Background()
	area := &fixtureArea{}
	for range 2 {
		if err := pkg.stagePlatform(ctx, area); err != nil {
			t.Fatal(err)
		}
	}
	if area.writes != 1 {
		t.Fatal("repeated staging overwrote the package")
	}
	failed := errors.New("rejected")
	for _, c := range []struct {
		name   string
		area   fixtureArea
		writes int
	}{
		{"wrong bytes", fixtureArea{data: []byte("another")}, 0},
		{"wrong size", fixtureArea{data: []byte("short")}, 0},
		{"unverified policy", fixtureArea{policyErr: failed}, 0},
		{"denied", fixtureArea{statErr: failed}, 0},
		{"conflict", fixtureArea{errorOnCreate: failed}, 1},
		{"failed verification", fixtureArea{corrupt: true}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := pkg.stagePlatform(ctx, &c.area); err == nil || c.area.writes != c.writes {
				t.Fatalf("err=%v writes=%d", err, c.area.writes)
			}
		})
	}
}

func TestRejectUnapprovedBytesBeforeProbe(t *testing.T) {
	if _, err := verify(context.Background(), strings.NewReader("unapproved"), strings.Repeat("0", 64), "/absent"); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("unexpected result %v", err)
	}
	if err := Run(context.Background(), []string{"stage-tenant", "file", "hash", "/path"}, io.Discard); err == nil {
		t.Fatal("accepted caller scope")
	}
}

func TestRejectUnknownArchiveMember(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range []string{"manifest.json", "SHA256SUMS", "model.onnx", "LICENSE.txt", "MODEL_CARD.md", "NOTICE.txt", "smoke.json", "smoke.rgb", "../README.md"} {
		entry, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = entry.Write([]byte("fixture")); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = verify(context.Background(), bytes.NewReader(b.Bytes()), fmt.Sprintf("%x", sha256.Sum256(b.Bytes())), python)
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("unexpected result %v", err)
	}
}

// Run the exact entry point on separately supplied, approved offline media.
// CI has neither model weights nor the optional CPU environment.
func TestOfflineMedia(t *testing.T) {
	path := os.Getenv("ADDP_TEST_MODEL_ARCHIVE")
	if path == "" {
		t.Skip("requires local ONNX media")
	}
	digest, python := os.Getenv("ADDP_TEST_MODEL_SHA256"), os.Getenv("ADDP_TEST_MODEL_PYTHON")
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"verify", path, digest, python}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "verify OK sha256="+digest+" bytes=") {
		t.Fatalf("unexpected result %s", out.String())
	}
	t.Log(strings.TrimSpace(out.String()))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	checked, err := verify(context.Background(), f, digest, python)
	if err != nil {
		t.Fatal(err)
	}
	area := &fixtureArea{}
	for range 2 {
		if err := checked.stagePlatform(context.Background(), area); err != nil {
			t.Fatal(err)
		}
	}
	if area.writes != 1 || !bytes.Equal(area.data, checked.content) {
		t.Fatal("model package round trip failed")
	}
	area.data[0] ^= 1
	if err := checked.stagePlatform(context.Background(), area); err == nil || area.writes != 1 {
		t.Fatal("accepted or replaced damaged package")
	}
	t.Log("offline package staged and verified against the isolated in-memory area, including reuse and corruption rejection")
}
