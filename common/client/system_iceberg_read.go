package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/httptrace"
	"github.com/addp/common/models"
	"github.com/addp/common/query/plan"
)

// IcebergProtection is attested by the authenticated owner under its local
// Security read barrier. No exemption, subject or masking policy is delegated.
type IcebergProtection struct {
	ItemFingerprint    string     `json:"item_fingerprint"`
	State              string     `json:"state" enums:"unmanaged,active"`
	SourceSnapshotHash string     `json:"source_snapshot_hash,omitempty"`
	ExpiresAt          *time.Time `json:"expires_at,omitempty"`
}

const IcebergUnmanaged = "unmanaged"

// IcebergReadIntent is submitted by the owner after it has fixed its user operation.
// Only the Manager preview carries UserCredential. Develop carries its execution proof.
type IcebergReadIntent struct {
	Filter *IcebergFilter `json:"filter,omitempty"`
	// SourceFields proves membership against Meta's full digest for a direct selection.
	// It never goes to the runtime.
	SourceFields       []datatype.IcebergReadField `json:"source_fields,omitempty"`
	ExplicitProjection bool                        `json:"explicit_projection,omitempty"`
	FieldSelection     []datatype.IcebergReadField `json:"field_selection"`
	Protection         IcebergProtection           `json:"protection"`
	ExecutionID        string                      `json:"execution_id"`
	RuntimeEngineID    uint                        `json:"runtime_engine_id"`
	EngineVersion      int64                       `json:"engine_version"`
	Target             plugin.EngineCatalogPath    `json:"target"`
	TableUUID          string                      `json:"table_uuid"`
	Version            *plugin.IcebergReadVersion  `json:"version,omitempty"`
	UserCredential     string                      `json:"user_credential,omitempty"`
	Develop            *DevelopQueryReadRequest    `json:"develop,omitempty"`
}

// SourceSchema returns the full schema to compare with Meta and Polaris.
// A direct selection must already be resolved to current source names.
func (i IcebergReadIntent) SourceSchema() []datatype.IcebergReadField {
	source := i.sourceFields()
	if i.Filter != nil {
		if i.Develop == nil || i.Protection.State != IcebergUnmanaged || !i.Filter.Valid(i.TableUUID) || !slices.Contains(source, i.Filter.Field) {
			return nil
		}
		for _, output := range i.FieldSelection {
			if strings.EqualFold(output.Alias, i.Filter.Field.Name) {
				return nil
			}
		}
	}
	return source
}

func (i IcebergReadIntent) sourceFields() []datatype.IcebergReadField {
	if !i.ExplicitProjection {
		if i.SourceFields != nil {
			return nil
		}
		return i.FieldSelection
	}
	if i.Develop == nil {
		return nil
	}
	fields, ok := datatype.ResolveIcebergSelection(i.TableUUID, i.SourceFields, i.FieldSelection, true)
	if !ok || !slices.Equal(fields, i.FieldSelection) {
		return nil
	}
	return i.SourceFields
}

// IcebergReadReference is consumed once by the designated service in the same tenant.
type IcebergReadReference struct {
	ExecutionID string `json:"execution_id"`
	Reference   string `json:"reference"`
}

type IcebergReadRedemption struct {
	SupportsFilter         bool `json:"supports_filter"`
	SupportsFieldSelection bool `json:"supports_field_selection"`
	IcebergReadReference
	OwnerClientID string `json:"owner_client_id"`
}

var ErrIcebergReadChanged = errors.New("Iceberg table or authorization changed")

// IcebergRuntimeRead is used only on the service-authenticated redemption route.
type IcebergRuntimeRead struct {
	Filter             *IcebergFilter              `json:"filter,omitempty"`
	FieldSelection     []datatype.IcebergReadField `json:"field_selection"`
	ExplicitProjection bool                        `json:"explicit_projection"`
	TargetVersion      string                      `json:"target_version,omitempty"`
	TargetEngineID     string                      `json:"target_engine_id,omitempty"`
	AuthorizationID    string                      `json:"authorization_id,omitempty"`
	TableUUID          string                      `json:"table_uuid"`
	Version            plugin.IcebergReadVersion   `json:"version"`
	Location           string                      `json:"location"`
	Endpoint           string                      `json:"endpoint"`
	TLS                bool                        `json:"tls"`
	Region             string                      `json:"region"`
	ExpiresAt          time.Time                   `json:"expires_at"`
	AccessKey          string                      `json:"access_key"`
	SecretKey          string                      `json:"secret_key"`
	SessionToken       string                      `json:"session_token"`
}

func (c *SystemServiceClient) IssueIcebergRead(ctx context.Context, tenant uint, req IcebergReadIntent) (*IcebergReadReference, error) {
	var ref IcebergReadReference
	if err := c.icebergReadPost(ctx, tenant, "issue", req, &ref); err != nil {
		return nil, err
	}
	if ref.ExecutionID != req.ExecutionID || ref.Reference == "" {
		return nil, errors.New("invalid Iceberg read reference")
	}
	return &ref, nil
}

func (c *SystemServiceClient) RedeemIcebergRead(ctx context.Context, tenant uint, ref IcebergReadRedemption) (*IcebergRuntimeRead, error) {
	ref.SupportsFieldSelection = true
	var read IcebergRuntimeRead
	if err := c.icebergReadPost(ctx, tenant, "redeem", ref, &read); err != nil {
		return nil, err
	}
	if read.AccessKey == "" || read.SecretKey == "" || read.SessionToken == "" || !read.ExpiresAt.After(time.Now()) {
		return nil, errors.New("invalid Iceberg runtime lease")
	}
	return &read, nil
}

func (c *SystemServiceClient) icebergReadPost(ctx context.Context, tenant uint, operation string, request, response any) error {
	token, err := c.TenantServiceAccessToken(ctx, tenant)
	if err != nil {
		return ErrManagerPreviewReadUnavailable
	}
	bound := *c
	transport := *c.httpClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	bound.httpClient = &transport
	status, err := bound.doJSON(ctx, http.MethodPost, "/api/v1/system/engine-access/iceberg-reads/"+operation, token, request, response)
	switch status {
	case http.StatusForbidden, http.StatusUnauthorized:
		return ErrManagerPreviewReadDenied
	case http.StatusConflict:
		return ErrIcebergReadChanged
	}
	if err != nil || status != http.StatusOK {
		return ErrManagerPreviewReadUnavailable
	}
	return nil
}

// IcebergPageRequest does not accept SQL, catalog configuration, credentials or object paths.
type IcebergPageRequest struct {
	IcebergReadReference
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

type IcebergPage struct {
	Filtered  bool                      `json:"filtered,omitempty"`
	TableUUID string                    `json:"table_uuid"`
	Version   plugin.IcebergReadVersion `json:"version"`
	Query     plugin.QueryResult        `json:"query"`
	HasMore   bool                      `json:"has_more"`
}

// FetchIcebergPage forwards only the short-lived reference to a registered runtime.
func (c *SystemServiceClient) FetchIcebergPage(ctx context.Context, tenant uint, runtime *models.EngineRuntimeDescriptor, request IcebergPageRequest) (*IcebergPage, error) {
	if runtime == nil || !runtime.IsBuiltin || runtime.LifecycleState != "active" || runtime.RuntimeEndpoint == nil || (runtime.EngineType != "duckdb" && runtime.EngineType != "spark_workflow") {
		return nil, ErrManagerPreviewReadUnavailable
	}
	base, err := plugin.RuntimeBaseURL(plugin.ConnectionInfo(runtime.AsEngine().ConnectionInfo))
	if err != nil {
		return nil, ErrManagerPreviewReadUnavailable
	}
	token, err := c.TenantServiceAccessToken(ctx, tenant)
	if err != nil {
		return nil, ErrManagerPreviewReadUnavailable
	}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/iceberg/pages", bytes.NewReader(body))
	if err != nil {
		return nil, ErrManagerPreviewReadUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	transport := *c.httpClient
	// The caller's query deadline includes Spark driver startup and paging.
	if deadline, ok := ctx.Deadline(); ok {
		transport.Timeout = time.Until(deadline)
	}
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := httptrace.Do(&transport, req, base)
	if err != nil {
		return nil, ErrManagerPreviewReadUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrManagerPreviewReadDenied
	}
	if resp.StatusCode == http.StatusConflict {
		return nil, ErrIcebergReadChanged
	}
	if resp.StatusCode != http.StatusOK {
		return nil, ErrManagerPreviewReadUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
	if err != nil || len(raw) > 16<<20 {
		return nil, ErrManagerPreviewReadUnavailable
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var page IcebergPage
	if decoder.Decode(&page) != nil || page.TableUUID == "" || page.Version.MetadataLocation == "" || len(page.Query.Rows) > request.Limit || len(page.Query.Fields) != len(page.Query.Columns) {
		return nil, ErrManagerPreviewReadUnavailable
	}
	return &page, nil
}

// IcebergFilter is one unaliased row dependency. Two terms are the lower
// and upper bounds of one interval, combined by AND.
type IcebergFilter struct {
	Field datatype.IcebergReadField `json:"field"`
	Terms []IcebergTerm             `json:"terms"`
}

type IcebergTerm struct {
	Op    string        `json:"op" enums:"eq,ne,lt,le,gt,ge,is_null,not_null"`
	Value *plan.Literal `json:"value,omitempty"`
}

func (f IcebergFilter) Valid(tableUUID string) bool {
	if !datatype.ValidIcebergFields(tableUUID, []datatype.IcebergReadField{f.Field}, false) || len(f.Terms) < 1 || len(f.Terms) > 2 {
		return false
	}
	kind := f.Field.Type
	numeric := kind == datatype.FieldTypeInt || kind == datatype.FieldTypeBigInt
	if !numeric && kind != datatype.FieldTypeBool && kind != datatype.FieldTypeString {
		return false
	}
	var lower, upper bool
	for _, term := range f.Terms {
		switch term.Op {
		case "is_null", "not_null":
			return len(f.Terms) == 1 && term.Value == nil
		case "eq", "ne":
			if len(f.Terms) != 1 {
				return false
			}
		case "lt", "le":
			if !numeric || upper {
				return false
			}
			upper = true
		case "gt", "ge":
			if !numeric || lower {
				return false
			}
			lower = true
		default:
			return false
		}
		v := term.Value
		if v == nil || v.Type != kind || v.Null || strings.ContainsAny(v.Text, "\\\x00") {
			return false
		}
		if canonical, err := v.Canonical(); err != nil || canonical != *v {
			return false
		}
	}
	return true
}

// Resolve follows an unambiguous rename by native ID. The caller must use
// the returned name with the same immutable source schema.
func (f IcebergFilter) Resolve(tableUUID string, source []datatype.IcebergReadField) (*IcebergFilter, bool) {
	if !f.Valid(tableUUID) {
		return nil, false
	}
	fields, ok := datatype.ResolveIcebergSelection(tableUUID, source, []datatype.IcebergReadField{f.Field}, true)
	if !ok {
		return nil, false
	}
	f.Field = fields[0]
	return &f, true
}
