package modelpackage

import (
	"context"
	"encoding/binary"
	"math"
	"slices"
)

// DetectionInfo projects only the classes selected by the approved package.
type DetectionInfo struct {
	ModelInfo
	Targets []string `json:"targets"`
}

// Box is in window pixels, with positive angles clockwise in image space.
type Box struct {
	X      float32 `json:"x"`
	Y      float32 `json:"y"`
	Width  float32 `json:"width"`
	Height float32 `json:"height"`
	Angle  float32 `json:"angle"`
	Score  float32 `json:"score"`
	Label  string  `json:"label"`
}

func (c *CPU) Detect(ctx context.Context, digest string, window *Window, authorize func(context.Context) error) (DetectionInfo, []Box, error) {
	info, result, err := c.run(ctx, digest, window, authorize, true)
	return DetectionInfo{info.ModelInfo, slices.Clone(info.Targets)}, result.boxes, err
}

func decodeBoxes(data []byte, targets []string) ([]Box, error) {
	// A count prefix distinguishes an empty window from a truncated frame.
	if len(data) < 4 {
		return nil, ErrUnavailable
	}
	n := binary.LittleEndian.Uint32(data)
	if n > 4096 || len(data) != 4+28*int(n) {
		return nil, ErrUnavailable
	}
	data = data[4:]
	result := make([]Box, n)
	for i := range result {
		var values [6]float32
		for j := range values {
			v := math.Float32frombits(binary.LittleEndian.Uint32(data))
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return nil, ErrUnavailable
			}
			values[j] = v
			data = data[4:]
		}
		k := binary.LittleEndian.Uint32(data)
		data = data[4:]
		if k >= uint32(len(targets)) || values[2] <= 0 || values[3] <= 0 || values[5] < 0 || values[5] > 1 {
			return nil, ErrUnavailable
		}
		result[i] = Box{values[0], values[1], values[2], values[3], values[4], values[5], targets[k]}
	}
	return result, nil
}
