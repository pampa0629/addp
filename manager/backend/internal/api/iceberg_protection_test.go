package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	d "github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	cm "github.com/addp/common/models"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/preview"
	p "github.com/addp/manager/internal/protection"
)

func TestIcebergPreviewRequiresOriginalColumnIdentity(t *testing.T) {
	ctx := context.Background()
	plug := &icebergrest.Plugin{}
	path := plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: 45, Segments: []plugin.EngineCatalogSegment{{Term: "server", Kind: "server"}, {Term: "namespace", Kind: "namespace", Name: "science"}, {Term: "table", Kind: "table", Name: "observations"}}}
	type col struct {
		id   int
		name string
	}
	facts := func(sid int, cols ...col) []datatype.FieldInfo {
		fields := []map[string]any{}
		for _, c := range cols {
			fields = append(fields, map[string]any{"id": c.id, "name": c.name, "type": "string", "required": false})
		}
		meta := map[string]any{"format-version": 2, "table-uuid": "01234567-0000-4000-8000-111111111111", "location": "s3://lake/science/observations", "current-schema-id": sid, "schemas": []any{map[string]any{"type": "struct", "schema-id": sid, "fields": fields}}, "default-spec-id": 0, "partition-specs": []any{map[string]any{"spec-id": 0, "fields": []any{}}}}
		raw, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		live, err := icebergrest.PinnedFields(raw, meta["table-uuid"].(string), -1)
		if err != nil {
			t.Fatal(err)
		}
		info := &datatype.TableInfo{Name: "observations", Fields: live}
		attrs := cm.JSONMap{"type_info": map[string]any{"table": datatype.TableInfoPayload(info)}}
		req := preview.PreviewResolverRequest{ItemName: "observations", Metadata: &cm.MetaNode{Attributes: attrs}}
		got := req.TableFields()
		if len(got) != len(cols) {
			t.Fatalf("unexpected fields count %d", len(got))
		}
		return got
	}
	a, b := col{1, "station"}, col{2, "phone"}
	original := facts(0, a, b)
	snapshot, err := d.TableSchemaSnapshotHash(original)
	if err != nil {
		t.Fatal(err)
	}
	component := d.Component{Key: "phone", Path: []d.PathSegment{{Name: "phone", Container: "scalar"}}, ValueType: "string"}
	component.SchemaFingerprint, err = d.ComponentSchemaFingerprint(original, component)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	subject := d.SubjectReference{Type: "user", ID: "91"}
	rule := d.Rule{Action: "preview", Component: component, Decision: d.Decision{Effect: d.EffectMask, Algorithm: d.AlgorithmKeepPrefixSuffixV2, Parameters: map[string]any{"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}, InvalidValueEffect: d.EffectSuppress}, Authorizations: []d.TemporaryAuthorization{{Subject: subject, Effect: d.EffectAllow, ValidFrom: now.Add(-time.Minute), ValidUntil: now.Add(time.Minute)}}}
	proj := d.Projection{TargetEngineID: 45, SchemaVersion: d.ProjectionSchemaV5, ProjectionID: "audit", Revision: "00000000000000000001", ConsumerOwner: "manager", State: d.ProjectionStateActive, Target: p.DataItemTarget("sha256:audit"), SourceSnapshotHash: snapshot, Rules: []d.Rule{rule}, ValidFrom: now.Add(-time.Hour), ExpiresAt: d.ProjectionDeadline(now.Add(time.Hour))}
	if err = proj.Seal(); err != nil {
		t.Fatal(err)
	}
	gate := projectionstore.GateResult{Managed: true, State: d.ProjectionStateActive, Projections: []d.Projection{proj}}
	provider := preview.NewDatabaseTablePreviewProvider(nil, nil)
	rebuilt := datatype.CloneFieldInfos(original)
	for i := range rebuilt {
		rebuilt[i].Iceberg.TableUUID = "01234567-0000-4000-8000-111111111112"
	}
	legacy := datatype.CloneFieldInfos(original)
	for i := range legacy {
		legacy[i].Iceberg = nil
	}
	rules, err := p.TableRules("sha256:audit", original, gate, p.ActionPreview, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		name    string
		fields  []datatype.FieldInfo
		allowed bool
	}{
		{"same", original, true},
		{"reordered", facts(1, b, a), true},
		{"renamed", facts(2, a, col{2, "mobile"}), false},
		{"dropped", facts(3, a), false},
		{"recreated", facts(4, a, col{3, "phone"}), false},
		{"swapped names", facts(5, col{2, "station"}, col{1, "phone"}), false},
		{"replaced table", rebuilt, false},
		{"missing identity", legacy, false},
	} {
		t.Run(v.name, func(t *testing.T) {
			_, metaErr := p.TableRules("sha256:audit", v.fields, gate, p.ActionPreview, now)
			if (metaErr == nil) != v.allowed {
				t.Fatalf("unexpected Meta decision: %v", metaErr)
			}
			fp, _ := d.ComponentSchemaFingerprint(v.fields, component)
			if (fp == component.SchemaFingerprint) != v.allowed {
				t.Fatal("incorrect component identity")
			}
			// Even when Meta still carries the old fields, the live page must match.
			for _, user := range []d.SubjectReference{{Type: "user", ID: "92"}, subject} {
				row := map[string]any{}
				var columns []string
				for _, f := range v.fields {
					columns = append(columns, f.Name)
					row[f.Name] = "11122223333"
				}
				req := &preview.PreviewRequest{EnginePlugin: plug, ProviderPath: path,
					IcebergPage: func(context.Context, *preview.PreviewRequest) (*models.TablePreview, error) {
						return &models.TablePreview{Mode: "table", Fields: v.fields, Columns: columns, Rows: []map[string]any{row}}, nil
					},
					CheckNativeTableRead: func(context.Context, plugin.EngineCatalogPath) error { return nil },
					CheckTableSchema: func(live []datatype.FieldInfo) error {
						_, e := p.TableRules("sha256:audit", live, gate, p.ActionPreview, time.Now().UTC())
						return e
					}}
				page, err := provider.Preview(ctx, req)
				if !v.allowed {
					if err != p.ErrRequired || page != nil {
						t.Fatalf("expected refusal without data, got %v, %v", page, err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if err = applyPreviewProtection(&preview.PreviewResult{Data: page}, rules, user); err != nil {
					t.Fatal(err)
				}
				value := fmt.Sprint(page.Rows[0]["phone"])
				if user == subject && value != "11122223333" || user != subject && !strings.Contains(value, "*") {
					t.Fatalf("unexpected protected result for %v", user)
				}
			}
		})
	}
}
