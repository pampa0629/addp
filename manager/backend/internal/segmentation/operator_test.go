package segmentation

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"slices"
	"testing"

	"github.com/addp/common/inference"
)

type clientFunc func(context.Context, inference.SegmentRequest) (*inference.SegmentResponse, error)

func (f clientFunc) Segment(ctx context.Context, req inference.SegmentRequest) (*inference.SegmentResponse, error) {
	return f(ctx, req)
}

// Single uncompressed grayscale pixel at (114,22) with an EPSG:4326 area grid.
func onePixelGeoTIFF(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	write := func(v any) {
		if err := binary.Write(&buf, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	const tags = 12
	const start = 8 + 2 + tags*12 + 4
	buf.WriteString("II")
	write(uint16(42))
	write(uint32(8))
	write(uint16(tags))
	tag := func(id, kind uint16, count, value uint32) {
		write(id)
		write(kind)
		write(count)
		write(value)
	}
	tag(256, 4, 1, 1)
	tag(257, 4, 1, 1)
	tag(258, 3, 1, 8)
	tag(259, 3, 1, 1)
	tag(262, 3, 1, 1)
	tag(273, 4, 1, start+104)
	tag(277, 3, 1, 1)
	tag(278, 4, 1, 1)
	tag(279, 4, 1, 1)
	tag(33550, 12, 3, start)
	tag(33922, 12, 6, start+24)
	tag(34735, 3, 16, start+72)
	write(uint32(0))
	write([]float64{0.01, 0.01, 0, 0, 0, 0, 114, 22, 0})
	write([]uint16{1, 1, 0, 3, 1024, 0, 1, 2, 1025, 0, 1, 1, 2048, 0, 1, 4326})
	buf.WriteByte(255)
	return buf.Bytes()
}

func TestOperatorRunVerifiesBeforeInferenceAndReleasesSession(t *testing.T) {
	source := onePixelGeoTIFF(t)
	var mask bytes.Buffer
	im := image.NewGray(image.Rect(0, 0, 1, 1))
	im.Pix[0] = 255
	if err := png.Encode(&mask, im); err != nil {
		t.Fatal(err)
	}
	denied := errors.New("access revoked")
	for _, tc := range []struct {
		name string
		want error
	}{
		{"success", nil}, {"revoked", denied}, {"changed deployment", ErrUpstream}, {"cancelled", ErrUpstream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var actions []string
			op := New(clientFunc(func(callCtx context.Context, req inference.SegmentRequest) (*inference.SegmentResponse, error) {
				actions = append(actions, req.Action)
				if req.TenantID != 3 || req.ModelProfileID != "profile" || req.Scope != "scope" {
					t.Fatal("lost inference scope")
				}
				reply := &inference.SegmentResponse{SessionID: "session", Width: 1, Height: 1, DeploymentID: "deployment", ProfileVersion: 5}
				switch req.Action {
				case "prepare":
					if req.Image == "" || req.Prompt != nil || req.SessionID != "" {
						t.Fatal("invalid prepare")
					}
				case "prompt":
					if req.Image != "" || req.Prompt == nil || req.Prompt.Text != "building" || req.SessionID != "session" {
						t.Fatal("invalid prompt")
					}
					if tc.name == "cancelled" {
						cancel()
						return nil, ctx.Err()
					}
					if tc.name == "changed deployment" {
						reply.DeploymentID = "new"
					}
					reply.Masks = []inference.InstanceMask{{Width: 1, Height: 1, PNG: base64.StdEncoding.EncodeToString(mask.Bytes())}}
				case "release":
					if callCtx.Err() != nil || req.SessionID != "session" || req.Image != "" || req.Prompt != nil {
						t.Fatal("invalid release")
					}
				}
				return reply, nil
			}))
			result, err := op.Run(ctx, 3, "profile", "scope", "building", source, func() error {
				actions = append(actions, "verify")
				if tc.want == denied {
					return denied
				}
				return nil
			})
			wantActions := []string{"verify", "prepare", "prompt", "release"}
			if tc.want == denied {
				wantActions = wantActions[:1]
			}
			if !slices.Equal(actions, wantActions) || !errors.Is(err, tc.want) {
				t.Fatalf("actions=%v err=%v", actions, err)
			}
			if err == nil && (result.Count != 1 || result.EPSG != 4326 || result.Affine[0] != 114 || result.ProfileVersion != 5 || !bytes.Contains(result.GeoJSON, []byte("[114,22]"))) {
				t.Fatal(result)
			}
		})
	}
}
