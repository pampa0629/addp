package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/opaquetoken"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/preview"
	managerprotection "github.com/addp/manager/internal/protection"
	"github.com/google/uuid"
)

type icebergPreviewTokens struct{}

func (icebergPreviewTokens) Token(context.Context, uint) (string, error) {
	return "manager-service", nil
}
func (icebergPreviewTokens) PlatformToken(context.Context) (string, error) {
	return "", errors.New("tenant required")
}

func TestIcebergPreviewPinsVersionAndRechecksEachPage(t *testing.T) {
	table := uuid.NewString()
	version := plugin.IcebergReadVersion{MetadataLocation: "s3://warehouse/table/metadata/v1.json", SnapshotID: 9007199254740993}
	var intent client.IcebergReadIntent
	issues, pages := 0, 0
	denied := false
	var applied []client.IcebergAppliedGroup
	var drift bool
	var port int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer manager-service" {
			t.Error("wrong service identity")
		}
		encode := json.NewEncoder(w)
		switch r.URL.Path {
		case "/api/v1/system/runtime/engine-descriptors":
			encode.Encode(map[string]any{"page": 1, "page_size": 100, "total": 1, "data": []any{map[string]any{"id": 9, "engine_type": "duckdb", "lifecycle_state": "active", "is_builtin": true, "runtime_endpoint": map[string]any{"protocol": "http", "host": "127.0.0.1", "port": port}}}})
		case "/api/v1/system/engine-access/iceberg-reads/issue":
			issues++
			intent = client.IcebergReadIntent{}
			if json.NewDecoder(r.Body).Decode(&intent) != nil || intent.TableUUID != table || intent.RuntimeEngineID != 9 || intent.UserCredential != "original" || intent.EngineVersion != 3 {
				t.Error("wrong original operation")
			}
			if len(intent.FieldSelection) != 1 || intent.FieldSelection[0].FieldID != 9 || intent.FieldSelection[0].TableUUID != table || intent.Protection.ItemFingerprint != "table-fingerprint" {
				t.Error("lost field/owner binding")
			}
			if denied {
				w.WriteHeader(403)
				return
			}
			encode.Encode(client.IcebergReadReference{ExecutionID: intent.ExecutionID, Reference: "runtime-reference"})
		case "/api/v1/iceberg/pages":
			var req client.IcebergPageRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.ExecutionID != intent.ExecutionID || req.Reference != "runtime-reference" || req.Offset != pages {
				t.Error("runtime received wrong page")
			}
			pages++
			field := intent.FieldSelection[0]
			if drift {
				field.Decimal.Precision++
			}
			encode.Encode(client.IcebergPage{AppliedGroups: applied, TableUUID: table, Version: version, HasMore: true, Query: plugin.QueryResult{Columns: []string{field.Name}, Fields: []datatype.FieldInfo{field.SourceInfo()}, Rows: []map[string]any{{field.Name: nil}}}})
		default:
			t.Error("unexpected endpoint", r.URL.Path)
		}
	}))
	defer server.Close()
	endpoint, _ := url.Parse(server.URL)
	port, _ = strconv.Atoi(endpoint.Port())
	handler := ExplorerHandler{tableReadSystem: client.NewSystemServiceClient(server.URL, icebergPreviewTokens{}, server.Client()), tableCursors: opaquetoken.New([]byte("test-only-key"), "manager.preview")}
	req := &preview.PreviewRequest{Engine: &models.Engine{ID: 11, Version: 3}, Page: 1, PageSize: 1, ItemFingerprint: "table-fingerprint", Attributes: map[string]any{"type_info": map[string]any{"table": map[string]any{"native": map[string]any{"table_uuid": table}}}}}
	fields := []datatype.FieldInfo{{Name: "phone", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: table, FieldID: 9}}}
	payload := req.Attributes["type_info"].(map[string]any)["table"].(map[string]any)
	payload["fields"] = datatype.FieldInfoPayload(fields)
	var projections []dataprotection.Projection
	call := func(who, cursor string) (*models.TablePreview, error) {
		return handler.icebergPreview(7, who, "original", cursor, projections)(t.Context(), req)
	}
	first, err := call("alice", "")
	if err != nil || first.NextPageCursor == "" || intent.Version != nil || intent.Protection.State != client.IcebergUnmanaged {
		t.Fatalf("first page %v", err)
	}
	req.Page = 2
	if _, err = call("bob", first.NextPageCursor); !errors.Is(err, preview.ErrTablePageCursor) || issues != 1 {
		t.Fatal("subject accepted", err)
	}
	fields[0].Iceberg.FieldID++
	payload["fields"] = datatype.FieldInfoPayload(fields)
	if _, err = call("alice", first.NextPageCursor); !errors.Is(err, preview.ErrTablePageCursor) || issues != 1 {
		t.Fatalf("cursor survived column replacement: %v", err)
	}
	fields[0].Iceberg.FieldID--
	payload["fields"] = datatype.FieldInfoPayload(fields)
	hash, err := dataprotection.TableSchemaSnapshotHash(fields)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().UTC().Add(time.Minute)
	projections = []dataprotection.Projection{{TargetEngineID: 11, State: dataprotection.ProjectionStateActive, Target: managerprotection.DataItemTarget(req.ItemFingerprint), SourceSnapshotHash: hash, ExpiresAt: &expiry}}
	second, err := call("alice", first.NextPageCursor)
	if err != nil || intent.Version == nil || *intent.Version != version || intent.Protection.State != dataprotection.ProjectionStateActive || intent.Protection.SourceSnapshotHash != hash || intent.Protection.ExpiresAt == nil || !intent.Protection.ExpiresAt.Equal(expiry) {
		t.Fatalf("lost pinned snapshot: %v", err)
	}
	if !errors.Is(icebergPreviewError(client.ErrIcebergReadChanged, intent.Protection), managerprotection.ErrRequired) {
		t.Fatal("managed identity conflict lost Security refusal")
	}
	req.Page = 3
	denied = true
	if _, err = call("alice", second.NextPageCursor); !errors.Is(err, client.ErrManagerPreviewReadDenied) || pages != 2 {
		t.Fatal("revoked page delivered", err)
	}
	denied = false
	applied = []client.IcebergAppliedGroup{{FieldID: 9, Ops: []string{"not_null"}}}
	if got, err := call("alice", second.NextPageCursor); got != nil || !errors.Is(err, preview.ErrTablePageCursor) || pages != 3 {
		t.Fatal("Manager received an unrequested filter", err)
	}
	req.Page, pages, applied, projections = 1, 0, nil, nil
	fields[0].Type, fields[0].Precision, fields[0].NativeType = datatype.FieldTypeDecimal, 19, "decimal(19,0)"
	payload["fields"] = datatype.FieldInfoPayload(fields)
	drift = true
	if got, err := call("alice", ""); got != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
		t.Fatal("delivered changed Decimal precision", err)
	}
}
