package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ci "github.com/addp/common/inference"
	"github.com/addp/inference/internal/modelpackage"
	"github.com/google/uuid"
)

func TestPromptWindow(t *testing.T) {
	for _, mode := range []string{"success", "instances", "revoked", "badPNG", "invalidGray", "wrongSize", "empty", "releaseFailure"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			target, text := "tree", "tree"
			if mode == "instances" {
				target, text = ci.PromptBuildingInstances, "building"
			}
			owner := &testSemanticOwner{}
			var actions []string
			var scope string
			sid := strings.Repeat("x", 43)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req ci.SegmentRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				actions = append(actions, req.Action)
				if r.URL.Path != "/segment" || r.Header.Get("Authorization") != "Bearer segment-test-key" || len(req.Scope) != 64 {
					t.Error("wrong endpoint, credential or scope")
				}
				if req.Action != "prepare" && (req.Scope != scope || req.SessionID != sid || req.Image != "") {
					t.Error("unexpected session")
				}
				response := ci.SegmentResponse{SessionID: sid, Width: 1024, Height: 1024}
				switch req.Action {
				case "prepare":
					scope = req.Scope
					data, err := base64.StdEncoding.DecodeString(req.Image)
					if err != nil {
						t.Error(err)
						return
					}
					im, err := png.Decode(bytes.NewReader(data))
					if err != nil || im.Bounds() != image.Rect(0, 0, 1024, 1024) || req.Prompt != nil {
						t.Error("invalid preparation")
						return
					}
					red, green, blue, _ := im.At(0, 0).RGBA()
					if red != 65535 || green != 0 || blue != 0 {
						t.Error("RGB changed")
					}
					if mode == "wrongSize" {
						response.Width--
					}
				case "prompt":
					if req.Prompt == nil || req.Prompt.Text != text || req.Prompt.Labels != nil || req.Prompt.Points != nil {
						t.Error("wrong prompt")
					}
					if mode == "revoked" {
						owner.binding.Attempt++
					}
					g := image.NewGray(image.Rect(0, 0, 3, 1))
					g.Pix[0], g.Pix[2] = 1, 255
					if mode == "invalidGray" {
						g.Pix[1] = 17
					}
					var b bytes.Buffer
					if err := png.Encode(&b, g); err != nil {
						t.Error(err)
					}
					m := ci.InstanceMask{X: 1021, Y: 1023, Width: 3, Height: 1, Score: .81, PNG: base64.StdEncoding.EncodeToString(b.Bytes())}
					if mode == "badPNG" {
						m.PNG = "invalid"
					}
					if mode != "empty" {
						response.Masks = append(response.Masks, m)
						if mode == "instances" {
							m.X -= 2
							m.Score = .65
						} else {
							m.X--
						}
						response.Masks = append(response.Masks, m)
					}
				case "release":
					if req.Prompt != nil {
						t.Error("unexpected prompt")
					}
					if mode == "releaseFailure" {
						w.WriteHeader(500)
						return
					}
				default:
					t.Error(req.Action)
				}
				json.NewEncoder(w).Encode(response)
			}))
			defer provider.Close()
			rt, control, id := segmentFixture(t, 8, provider.URL)
			actor := Actor{ContextType: "tenant", PrincipalID: 1, TenantID: 8}
			labels, err := control.ListPromptProfileLabels(ctx, actor)
			if err != nil || len(labels) != 1 || labels[0].ID != id {
				t.Fatal(labels, err)
			}
			actor.TenantID++
			if other, err := control.ListPromptProfileLabels(ctx, actor); err != nil || len(other) > 0 {
				t.Fatal(other, err)
			}
			profile, err := rt.ResolveProfile(ctx, ci.ResolveProfileRequest{SchemaVersion: ci.SchemaVersion, TenantID: 8, ModelProfileID: id, Operation: ci.OperationPromptSegment, Modality: ci.ModalityImage})
			if err != nil {
				t.Fatal(err)
			}
			rt.ConfigureSemanticExecutions(owner)
			e := ci.SemanticExecution{PromptTarget: target, DispatchSHA256: strings.Repeat("a", 64), TenantID: 8, ExecutionID: uuid.NewString(), Attempt: 1, AuthorizationID: 10, EngineID: 5, ConnectionVersion: 2, Profile: *profile}
			owner.binding = e
			if result, err := rt.PromptWindow(ctx, e, nil); err != nil || result != nil {
				t.Fatal(err)
			}
			for _, mutate := range []func(*ci.SemanticExecution){
				func(c *ci.SemanticExecution) { c.PromptTarget = "road" },
				func(c *ci.SemanticExecution) { c.PromptTarget = "free form" },
				func(c *ci.SemanticExecution) { c.TenantID++ },
				func(c *ci.SemanticExecution) { c.Instance = true },
				func(c *ci.SemanticExecution) { c.Detection = true },
				func(c *ci.SemanticExecution) { c.Profile.ProfileVersion++ },
			} {
				bad := e
				mutate(&bad)
				if _, err := rt.PromptWindow(ctx, bad, nil); err == nil {
					t.Fatal("accepted forged execution")
				}
			}
			if _, err := rt.PromptWindow(ctx, e, &modelpackage.Window{Width: 1, Height: 1, RGB: []byte{1, 2, 3}}); err == nil || len(actions) > 0 {
				t.Fatal("unexpected model call")
			}
			pixels := make([]byte, 3*1024*1024)
			pixels[0] = 255
			result, err := rt.PromptWindow(ctx, e, &modelpackage.Window{Width: 1024, Height: 1024, RGB: pixels})
			want := "prepare,prompt,release"
			if mode == "wrongSize" {
				want = "prepare,release"
			}
			if strings.Join(actions, ",") != want {
				t.Fatal(actions)
			}
			if mode == "instances" {
				expected := make([]byte, 1024*1024)
				copy(expected[len(expected)-5:], []byte{1, 0, 2, 0, 2})
				if err != nil || result == nil || !bytes.Equal(result.Mask, expected) || len(result.Scores) != 2 || result.Scores[0] != .65 || result.Scores[1] != .81 {
					t.Fatal("wrong local IDs or scores", err)
				}
			} else if mode == "success" || mode == "empty" {
				expected := make([]byte, 1024*1024)
				if mode == "success" {
					copy(expected[len(expected)-4:], []byte{1, 1, 1, 1})
				}
				if err != nil || result == nil || len(result.Scores) > 0 || !bytes.Equal(result.Mask, expected) {
					t.Fatal("wrong binary mask", err)
				}
			} else if err == nil || result != nil {
				t.Fatal("published invalid result")
			}
		})
	}
}
