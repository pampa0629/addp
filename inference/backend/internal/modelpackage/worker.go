package modelpackage

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"time"
)

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

func ValidDigest(digest string) bool { return digestPattern.MatchString(digest) }

var ErrWindow = errors.New("invalid CPU inference window")
var ErrUnavailable = errors.New("local CPU inference unavailable")

// InstanceSpec describes the second probability plane, never the model's tensor indices.
type InstanceSpec struct {
	Marker    string  `json:"marker"`
	Threshold float64 `json:"threshold"`
	MinPixels int     `json:"min_pixels"`
}

type ModelInfo struct {
	Instance  *InstanceSpec `json:"instance,omitempty"`
	Digest    string        `json:"digest"`
	Revision  string        `json:"revision"`
	Label     string        `json:"label"`
	Width     int           `json:"width"`
	Height    int           `json:"height"`
	Threshold float64       `json:"threshold"`
	Step      int           `json:"step"`
	Reused    bool          `json:"reused"`
}

type Window struct {
	Width, Height int
	RGB           []byte
}

// CPU owns one process and serializes the framed input/output stream. The
// process follows the service context, not the first HTTP request's lifetime.
type CPU struct {
	lifetime context.Context
	python   string
	open     func(context.Context) (packageArea, error)
	slot     chan struct{}
	active   *worker
}

func NewCPU(lifetime context.Context, python string) *CPU {
	return &CPU{lifetime: lifetime, python: python, open: openPlatformArea, slot: make(chan struct{}, 1)}
}

type worker struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.ReadCloser
	done chan struct{}
	info workerInfo
}

type workerInfo struct {
	ModelInfo
	Targets []string `json:"targets,omitempty"`
}

func (w *worker) stop() {
	_ = w.cmd.Process.Kill()
	<-w.done
}

func (c *CPU) drop() {
	if c.active != nil {
		c.active.stop()
		c.active = nil
	}
}

// exchange uses a zero-length request for an explicit smoke test. A cancelled
// exchange discards the entire stream so a late result cannot reach another call.
func (w *worker) exchange(ctx context.Context, data []byte, limit uint32) ([]byte, error) {
	stop := context.AfterFunc(ctx, func() { _ = w.cmd.Process.Kill() })
	result, err := w.transfer(data, limit)
	if !stop() || ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	return result, err
}

func (w *worker) transfer(data []byte, limit uint32) ([]byte, error) {
	if err := binary.Write(w.in, binary.BigEndian, uint32(len(data))); err != nil {
		return nil, err
	}
	if len(data) > 0 {
		if _, err := w.in.Write(data); err != nil {
			return nil, err
		}
	}
	var size uint32
	if err := binary.Read(w.out, binary.BigEndian, &size); err != nil {
		return nil, err
	}
	if size == 0 || size > limit {
		return nil, ErrUnavailable
	}
	result := make([]byte, size)
	if _, err := io.ReadFull(w.out, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *CPU) start(ctx context.Context, digest string) error {
	area, err := c.open(ctx)
	if err != nil {
		return err
	}
	if err = area.RequireNoBucketPolicy(ctx); err != nil {
		return err
	}
	reader, err := area.Open(ctx, platformKey(digest))
	if err != nil {
		return err
	}
	data, err := readApproved(reader, digest)
	closeErr := reader.Close()
	if err != nil || closeErr != nil {
		return ErrUnavailable
	}
	cmd, err := probeCommand(c.lifetime, c.python, "serve")
	if err != nil {
		return err
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	output, writer, err := os.Pipe()
	if err != nil {
		input.Close()
		return err
	}
	cmd.Stdout = writer
	err = cmd.Start()
	writer.Close()
	if err != nil {
		output.Close()
		input.Close()
		return err
	}
	w := &worker{cmd: cmd, in: input, out: output, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		output.Close()
		close(w.done)
	}()
	meta, err := w.exchange(ctx, data, 8192)
	if err != nil || json.Unmarshal(meta, &w.info) != nil || w.info.Width <= 0 || w.info.Width > 1024 || w.info.Height <= 0 || w.info.Height > 1024 {
		w.stop()
		return ErrUnavailable
	}
	w.info.Digest = digest
	c.active = w
	return nil
}

func (c *CPU) Run(ctx context.Context, digest string, window *Window, authorize func(context.Context) error) (ModelInfo, []float32, error) {
	info, result, err := c.run(ctx, digest, window, authorize, false)
	return info.ModelInfo, result.scores, err
}

type windowResult struct {
	scores []float32
	boxes  []Box
}

func decodeScores(data []byte) ([]float32, error) {
	scores := make([]float32, len(data)/4)
	for i := range scores {
		value := math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:]))
		if !(value >= 0 && value <= 1) {
			return nil, ErrUnavailable
		}
		scores[i] = value
	}
	return scores, nil
}

// run checks the caller's current binding after waiting and again before
// using a newly loaded model. A nil window runs the built-in sample.
func (c *CPU) run(ctx context.Context, digest string, window *Window, authorize func(context.Context) error, detection bool) (workerInfo, windowResult, error) {
	var result windowResult
	var empty workerInfo
	if !ValidDigest(digest) || c.python == "" || authorize == nil {
		return empty, windowResult{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	stopOnExit := context.AfterFunc(c.lifetime, cancel)
	defer stopOnExit()
	select {
	case c.slot <- struct{}{}:
		defer func() { <-c.slot }()
	case <-ctx.Done():
		return empty, windowResult{}, ctx.Err()
	case <-c.lifetime.Done():
		return empty, windowResult{}, ErrUnavailable
	}
	if c.lifetime.Err() != nil {
		return empty, windowResult{}, ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return empty, windowResult{}, err
	}
	if err := authorize(ctx); err != nil {
		return empty, windowResult{}, err
	}
	if c.active != nil {
		select {
		case <-c.active.done:
			c.drop()
		default:
		}
	}
	reused := c.active != nil && c.active.info.Digest == digest
	if !reused {
		c.drop()
		if err := c.start(ctx, digest); err != nil {
			if ctx.Err() != nil {
				return empty, windowResult{}, ctx.Err()
			}
			return empty, windowResult{}, ErrUnavailable
		}
		if err := authorize(ctx); err != nil {
			c.drop()
			return empty, windowResult{}, err
		}
	}
	info := c.active.info
	info.Reused = reused
	// Refuse a different operation before any caller pixels enter the process,
	// including on a cached model and during a metadata-only check.
	if detection != (len(info.Targets) != 0) {
		return empty, windowResult{}, ErrUnavailable
	}
	// A new process produces metadata only after its sample has passed.
	if !reused && window == nil {
		return info, result, nil
	}
	var pixels []byte
	expected := 2
	if window != nil {
		if window.Width != info.Width || window.Height != info.Height || len(window.RGB) != 3*info.Width*info.Height {
			return empty, windowResult{}, ErrWindow
		}
		pixels = window.RGB
		expected = info.Width * info.Height * 4
		if detection {
			expected = 4 + 4096*28
		} else if info.Instance != nil {
			expected *= 2
		}
	}
	data, err := c.active.exchange(ctx, pixels, uint32(expected))
	if err != nil || (window == nil && string(data) != "ok") || (window != nil && !detection && len(data) != expected) {
		c.drop()
		if ctx.Err() != nil {
			return empty, windowResult{}, ctx.Err()
		}
		return empty, windowResult{}, ErrUnavailable
	}
	if window != nil {
		if detection {
			result.boxes, err = decodeBoxes(data, info.Targets)
		} else {
			result.scores, err = decodeScores(data)
		}
		if err != nil {
			c.drop()
			return empty, windowResult{}, err
		}
	}
	if err := authorize(ctx); err != nil {
		return empty, windowResult{}, err
	}
	return info, result, nil
}
