// Package modelpackage checks separately approved offline model media. Staging
// a package never publishes a deployment or grants access to a model profile.
package modelpackage

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/addp/common/contentio"
	"github.com/addp/common/infra/objectstore"
	"github.com/addp/common/infra/objectstore/bootstrap"
)

//go:embed probe.py
var cpuProbe string

const maxPackage = 128 << 20

type checkedPackage struct {
	content []byte
	digest  string
}

func readApproved(input io.Reader, approved string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(input, maxPackage+1))
	if err != nil || len(data) == 0 || len(data) > maxPackage {
		return nil, errors.New("invalid offline package size or read failure")
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != approved {
		return nil, errors.New("offline package does not match the approved SHA-256")
	}
	return data, nil
}

func probeCommand(ctx context.Context, python string, args ...string) (*exec.Cmd, error) {
	if !filepath.IsAbs(python) {
		return nil, errors.New("an absolute path to the isolated CPU interpreter is required")
	}
	// Only the verified bytes and fixed probe code cross the process boundary.
	// No inherited deployment variables, module search path or storage credentials.
	cmd := exec.CommandContext(ctx, python, append([]string{"-I", "-B", "-c", cpuProbe}, args...)...)
	cmd.Env = []string{"OMP_NUM_THREADS=1", "OPENBLAS_NUM_THREADS=1"}
	return cmd, nil
}

func verify(ctx context.Context, input io.Reader, approved string, python string) (*checkedPackage, error) {
	data, err := readApproved(input, approved)
	if err != nil {
		return nil, err
	}
	cmd, err := probeCommand(ctx, python)
	if err != nil {
		return nil, err
	}
	cmd.Stdin = bytes.NewReader(data)
	result, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() == 2 {
			return nil, errors.New("offline CPU probe or its dependencies are unavailable")
		}
		return nil, errors.New("offline model archive, graph or CPU sample rejected")
	}
	if string(result) != "verified\n" {
		return nil, errors.New("unexpected offline CPU probe response")
	}
	return &checkedPackage{content: data, digest: approved}, nil
}

// Keep conditional creation optional for existing providers. Never emulate it
// with an unconditional Put after Stat.
type packageArea interface {
	RequireNoBucketPolicy(context.Context) error
	Stat(context.Context, string) (*contentio.Stat, error)
	Create(context.Context, string, io.Reader, int64, string) error
	Open(context.Context, string) (io.ReadCloser, error)
}

func (p *checkedPackage) stagePlatform(ctx context.Context, area packageArea) error {
	if err := area.RequireNoBucketPolicy(ctx); err != nil {
		return err
	}
	key := platformKey(p.digest)
	size := int64(len(p.content))
	info, err := area.Stat(ctx, key)
	switch {
	case errors.Is(err, contentio.ErrContentNotFound):
		if err := area.Create(ctx, key, bytes.NewReader(p.content), size, "application/zip"); err != nil {
			return fmt.Errorf("conditional package creation failed: %w", err)
		}
	case err != nil:
		return fmt.Errorf("check model package: %w", err)
	case info == nil || info.Size != size:
		return errors.New("existing package size mismatch")
	}
	reader, err := area.Open(ctx, key)
	if err != nil {
		return fmt.Errorf("open staged model package: %w", err)
	}
	h := sha256.New()
	n, readErr := io.Copy(h, io.LimitReader(reader, size+1))
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || n != size || hex.EncodeToString(h.Sum(nil)) != p.digest {
		return errors.New("staged package verification failed")
	}
	return nil
}

// Run is an offline installer entry point for the platform operator. There is
// deliberately no tenant, bucket, destination key, URL or activation parameter.
func Run(ctx context.Context, args []string, output io.Writer) error {
	if len(args) != 4 || (args[0] != "verify" && args[0] != "stage-platform") {
		return errors.New("usage: model-package verify|stage-platform PACKAGE APPROVED_SHA256 ABSOLUTE_PYTHON_PATH")
	}
	f, err := os.Open(args[1])
	if err != nil {
		return errors.New("cannot open offline package")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPackage {
		return errors.New("expected a regular offline package up to 128 MiB")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pkg, err := verify(ctx, f, args[2], args[3])
	if err != nil {
		return err
	}
	if args[0] == "stage-platform" {
		area, err := openPlatformArea(ctx)
		if err != nil {
			return err
		}
		if err := pkg.stagePlatform(ctx, area); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(output, "%s OK sha256=%s bytes=%d\n", args[0], pkg.digest, len(pkg.content))
	return err
}

func openPlatformArea(ctx context.Context) (packageArea, error) {
	for _, name := range []string{"MINIO_ENDPOINT", "MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD"} {
		if os.Getenv(name) == "" {
			return nil, fmt.Errorf("explicit deployment setting %s required", name)
		}
	}
	store, err := bootstrap.OpenObjectArea(ctx, objectstore.Inference)
	if err != nil {
		return nil, err
	}
	area, ok := store.(packageArea)
	if !ok {
		return nil, errors.New("object provider lacks required private package operations")
	}
	return area, nil
}

func platformKey(digest string) string { return "platform/models/" + digest + ".zip" }
