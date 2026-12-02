package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/addp/common/httptrace"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/models"
)

// MetaClient Meta 服务客户端
type MetaClient struct {
	baseURL            string
	httpClient         *http.Client
	serviceTokenSource ServiceTokenProvider
	tenantID           *uint
}

// MetaScanProducedTarget is an Owner receipt for a generated Manager product.
// ManifestRef identifies a mosaic; a vector tile set has no manifest.
// It carries no identity, authorization, credential or runtime access plan.
type MetaScanProducedTarget struct {
	EngineID    uint   `json:"engine_id"`
	CatalogPath string `json:"catalog_path"`
	ManifestRef string `json:"manifest_ref"`
	Attempt     int    `json:"attempt"`
}

type MetaScanOptions struct {
	SchemaChangeSource *commonExecution.SchemaChangeScanSource
	Encoding           string
	HasHeader          *bool
	ParentExecutionID  string
	EngineID           uint
	NodeID             uint
	ItemID             uint
	Targets            []string

	CatalogPaths []string
	RefGroups    []MetaScanRefGroup
	ScanDepth    string
	Force        bool
	TriggerType  string
	Source       string
}

const (
	MetaScanDepthBasic = "basic"
	MetaScanDepthDeep  = "deep"
)

type MetaInspectRequest struct {
	Locator   string             `json:"locator"`
	RefGroups []MetaScanRefGroup `json:"ref_groups,omitempty"`
	ScanDepth string             `json:"scan_depth,omitempty"`
}

type MetaInspectResult struct {
	Attributes map[string]interface{} `json:"attributes"`
	FullName   string                 `json:"full_name,omitempty"`
	Name       string                 `json:"name,omitempty"`
	DataType   string                 `json:"data_type,omitempty"`
	Format     string                 `json:"format,omitempty"`
	Layout     string                 `json:"layout,omitempty"`
}

type MetaScanRefGroup struct {
	Primary string        `json:"primary"`
	Refs    []MetaScanRef `json:"refs"`
}

type MetaScanRef struct {
	Path     string `json:"path"`
	Role     string `json:"role"`
	Required bool   `json:"required"`
	Primary  bool   `json:"primary,omitempty"`
}

type MetaLineageServiceDependency struct {
	SourceItemID     uint                   `json:"source_item_id"`
	DependencyKind   string                 `json:"dependency_kind"`
	Granularity      string                 `json:"granularity,omitempty"`
	DependencyFields map[string]interface{} `json:"dependency_fields,omitempty"`
}

type MetaLineageServicePublication struct {
	ServiceName       string                         `json:"service_name"`
	ServiceUpdatedAt  time.Time                      `json:"service_updated_at"`
	ServiceID         uint                           `json:"service_id"`
	PublishedRevision string                         `json:"published_revision"`
	DependencyHash    string                         `json:"dependency_hash,omitempty"`
	Dependencies      []MetaLineageServiceDependency `json:"dependencies"`
}

type MetaLineageCollectionResult struct {
	Observed int `json:"observed"`
	Skipped  int `json:"skipped"`
}

type MetaDataItemChange struct {
	ChangeID       string                 `json:"change_id"`
	Operation      string                 `json:"operation"`
	SourceIdentity string                 `json:"source_identity"`
	SourceVersion  string                 `json:"source_version"`
	ObservedAt     time.Time              `json:"observed_at"`
	Snapshot       map[string]interface{} `json:"snapshot"`
}

type MetaDataItemChangesResponse struct {
	SchemaVersion string               `json:"schema_version"`
	Changes       []MetaDataItemChange `json:"changes"`
	NextCursor    string               `json:"next_cursor"`
	HasMore       bool                 `json:"has_more"`
}

// GetDataItemSecurityFacts reads the value-free technical facts for exactly
// one explicitly enrolled Meta DataItem.
func (c *MetaClient) GetDataItemSecurityFacts(ctx context.Context, fingerprint string) (*dataprotection.DataItemSecurityFacts, error) {
	if c == nil || c.baseURL == "" || c.tenantID == nil || *c.tenantID == 0 {
		return nil, errors.New("Meta DataItem security facts require a tenant context")
	}
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		return nil, errors.New("Meta DataItem security facts require a fingerprint")
	}
	requestURL := c.baseURL + "/api/v1/meta/runtime/data-items/" + url.PathEscape(fingerprint) + "/security-facts"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create Meta DataItem security facts request: %w", err)
	}
	response, err := c.do(request)
	if err != nil {
		return nil, fmt.Errorf("send Meta DataItem security facts request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		return nil, fmt.Errorf("Meta DataItem security facts returned status %d: %s", response.StatusCode, strings.TrimSpace(string(payload)))
	}
	var result dataprotection.DataItemSecurityFacts
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Meta DataItem security facts response: %w", err)
	}
	if err := result.Validate(); err != nil {
		return nil, fmt.Errorf("validate Meta DataItem security facts response: %w", err)
	}
	return &result, nil
}

func (c *MetaClient) GetDataItemSecuritySample(ctx context.Context, fingerprint string) (*dataprotection.DataItemSecuritySample, error) {
	if c == nil || c.baseURL == "" || c.tenantID == nil || *c.tenantID == 0 {
		return nil, errors.New("Meta DataItem security sample requires a tenant context")
	}
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		return nil, errors.New("Meta DataItem security sample requires a fingerprint")
	}
	requestURL := c.baseURL + "/api/v1/meta/runtime/data-items/" + url.PathEscape(fingerprint) + "/security-sample"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create Meta DataItem security sample request: %w", err)
	}
	response, err := c.do(request)
	if err != nil {
		return nil, fmt.Errorf("send Meta DataItem security sample request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Meta DataItem security sample returned status %d", response.StatusCode)
	}
	var result dataprotection.DataItemSecuritySample
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Meta DataItem security sample response: %w", err)
	}
	if err := result.Validate(); err != nil {
		return nil, fmt.Errorf("validate Meta DataItem security sample response: %w", err)
	}
	return &result, nil
}

func normalizeManualMetaTriggerType(triggerType string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(triggerType))
	if normalized == "" || normalized == commonExecution.TriggerTypeManual {
		return commonExecution.TriggerTypeManual, nil
	}
	return "", fmt.Errorf("unsupported trigger_type %q: use manual", triggerType)
}

// MetaScanResponse 元数据扫描响应
type MetaScanResponse struct {
	Status              string                   `json:"status"`
	Message             string                   `json:"message"`
	CatalogNodesScanned int                      `json:"catalog_nodes_scanned"`
	ItemsScanned        int                      `json:"items_scanned"`
	FieldsScanned       int                      `json:"fields_scanned"`
	DurationMs          int64                    `json:"duration_ms"`
	StartedAt           string                   `json:"started_at"`
	Extraction          *MetaExtractionScanStats `json:"extraction,omitempty"`
}

type MetaExtractionScanStats struct {
	Documents   int `json:"documents"`
	Extracted   int `json:"extracted"`
	Unsupported int `json:"unsupported"`
	Failed      int `json:"failed"`
	Indexed     int `json:"indexed"`
	IndexFailed int `json:"index_failed"`
}

func NewMetaClient(baseURL string, tokenSource ServiceTokenProvider) *MetaClient {
	return &MetaClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 60 * time.Second, // Meta 查询可能较慢，使用 60 秒超时
		},
		serviceTokenSource: tokenSource,
	}
}

func (c *MetaClient) WithTenantID(tenantID uint) *MetaClient {
	return &MetaClient{
		baseURL: c.baseURL, httpClient: c.httpClient,
		serviceTokenSource: c.serviceTokenSource, tenantID: &tenantID,
	}
}

// RecordServicePublication records a published Service revision in Meta lineage.
func (c *MetaClient) RecordServicePublication(ctx context.Context, publication MetaLineageServicePublication) error {
	if c == nil || c.baseURL == "" || c.tenantID == nil || *c.tenantID == 0 {
		return errors.New("Meta lineage publication requires a tenant context")
	}
	body, err := json.Marshal(publication)
	if err != nil {
		return fmt.Errorf("marshal Meta lineage publication: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/meta/lineage/services", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Meta lineage publication request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.do(request)
	if err != nil {
		return fmt.Errorf("send Meta lineage publication request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		return fmt.Errorf("Meta lineage publication returned status %d: %s", response.StatusCode, strings.TrimSpace(string(payload)))
	}
	return nil
}

// CollectExecutionLineage asks Meta to consume one persisted execution fact immediately.
func (c *MetaClient) CollectExecutionLineage(ctx context.Context, executionID string) (*MetaLineageCollectionResult, error) {
	if c == nil || c.baseURL == "" || c.tenantID == nil || *c.tenantID == 0 {
		return nil, errors.New("Meta lineage collection requires a tenant context")
	}
	executionID = strings.TrimSpace(executionID)
	if executionID == "" {
		return nil, errors.New("Meta lineage collection requires an execution ID")
	}
	requestURL := c.baseURL + "/api/v1/meta/lineage/executions/" + url.PathEscape(executionID) + "/collect"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create Meta lineage collection request: %w", err)
	}
	response, err := c.do(request)
	if err != nil {
		return nil, fmt.Errorf("send Meta lineage collection request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		return nil, fmt.Errorf("Meta lineage collection returned status %d: %s", response.StatusCode, strings.TrimSpace(string(payload)))
	}
	var result MetaLineageCollectionResult
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Meta lineage collection response: %w", err)
	}
	return &result, nil
}

// ListDataItemChanges pulls one ordered, replayable change batch for the current tenant.
func (c *MetaClient) ListDataItemChanges(ctx context.Context, afterCursor string, limit int) (*MetaDataItemChangesResponse, error) {
	if c == nil || c.baseURL == "" || c.tenantID == nil || *c.tenantID == 0 {
		return nil, errors.New("Meta DataItem changes require a tenant context")
	}
	query := url.Values{}
	if afterCursor = strings.TrimSpace(afterCursor); afterCursor != "" {
		query.Set("after_cursor", afterCursor)
	}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	requestURL := c.baseURL + "/api/v1/meta/data-items/changes"
	if encoded := query.Encode(); encoded != "" {
		requestURL += "?" + encoded
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create Meta DataItem changes request: %w", err)
	}
	response, err := c.do(request)
	if err != nil {
		return nil, fmt.Errorf("send Meta DataItem changes request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		return nil, fmt.Errorf("Meta DataItem changes returned status %d: %s", response.StatusCode, strings.TrimSpace(string(payload)))
	}
	var result MetaDataItemChangesResponse
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Meta DataItem changes response: %w", err)
	}
	return &result, nil
}

func (c *MetaClient) GetItemByIDForTenant(ctx context.Context, tenantID, itemID uint) (*models.MetaItem, error) {
	return c.WithTenantID(tenantID).GetItemByID(ctx, itemID)
}

func (c *MetaClient) addAuth(req *http.Request) error {
	if c == nil || c.serviceTokenSource == nil {
		return errors.New("Meta request has no service token provider")
	}
	if c.tenantID == nil || *c.tenantID == 0 {
		return errors.New("Meta service request requires a tenant context")
	}
	token, err := c.serviceTokenSource.Token(req.Context(), *c.tenantID)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return nil
}

func (c *MetaClient) do(req *http.Request) (*http.Response, error) {
	if c == nil || c.httpClient == nil || req == nil {
		return nil, errors.New("Meta request is required")
	}
	token := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		if err := c.addAuth(req); err != nil {
			return nil, err
		}
		token = strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
	}
	response, err := httptrace.Do(c.httpClient, req, c.baseURL)
	if err != nil || response.StatusCode != http.StatusUnauthorized {
		return response, err
	}
	invalidator, ok := c.serviceTokenSource.(ServiceTokenInvalidator)
	if !ok || c.tenantID == nil || *c.tenantID == 0 || token == "" || (req.Body != nil && req.GetBody == nil) {
		return response, nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	_ = response.Body.Close()
	invalidator.InvalidateToken(*c.tenantID, token)
	newToken, err := c.serviceTokenSource.Token(req.Context(), *c.tenantID)
	if err != nil {
		return nil, err
	}
	if req.GetBody != nil {
		req.Body, err = req.GetBody()
		if err != nil {
			return nil, fmt.Errorf("recreate Meta request body: %w", err)
		}
	}
	req.Header.Set("Authorization", "Bearer "+newToken)
	return httptrace.Do(c.httpClient, req, c.baseURL)
}

// GetMetadataTree 获取引擎的完整元数据树
func (c *MetaClient) GetMetadataTree(ctx context.Context, engineID uint) (*models.MetadataTree, error) {
	url := fmt.Sprintf("%s/api/v1/meta/engines/%d/tree", c.baseURL, engineID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(body))
	}

	var result models.MetadataTree
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &result, nil
}

// GetNodeByCatalogPath 按 catalog path 查询节点。
func (c *MetaClient) GetNodeByCatalogPath(ctx context.Context, engineID uint, catalogPath string) (*models.MetaNode, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/nodes/by-catalog-path?engine_id=%d&catalog_path=%s",
		c.baseURL, engineID, url.QueryEscape(catalogPath))

	req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &TenantAPIError{Method: req.Method, Path: req.URL.Path, StatusCode: resp.StatusCode}
	}

	var result models.MetaNode
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &result, nil
}

// GetItemByCatalogPath 按 catalog path 查询数据项。
func (c *MetaClient) GetItemByCatalogPath(ctx context.Context, engineID uint, catalogPath string) (*models.MetaItem, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/items/by-catalog-path?engine_id=%d&catalog_path=%s",
		c.baseURL, engineID, url.QueryEscape(catalogPath))

	req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &TenantAPIError{Method: req.Method, Path: req.URL.Path, StatusCode: resp.StatusCode}
	}

	var result models.MetaItem
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &result, nil
}

// GetNodeChildren 获取节点的子节点
func (c *MetaClient) GetNodeChildren(ctx context.Context, nodeID uint) ([]models.MetaNode, error) {
	url := fmt.Sprintf("%s/api/v1/meta/nodes/%d/children", c.baseURL, nodeID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(body))
	}

	var result []models.MetaNode
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return result, nil
}

// GetNodeItems 获取节点下的项目
func (c *MetaClient) GetNodeItems(ctx context.Context, nodeID uint) ([]models.MetaItem, error) {
	url := fmt.Sprintf("%s/api/v1/meta/nodes/%d/items", c.baseURL, nodeID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(body))
	}

	var result []models.MetaItem
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return result, nil
}

// GetNodeByID 获取单个节点详情。
func (c *MetaClient) GetNodeByID(ctx context.Context, nodeID uint) (*models.MetaNode, error) {
	url := fmt.Sprintf("%s/api/v1/meta/nodes/%d", c.baseURL, nodeID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &TenantAPIError{Method: req.Method, Path: req.URL.Path, StatusCode: resp.StatusCode}
	}

	var result models.MetaNode
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &result, nil
}

// GetNodeAncestors 获取 root 到目标 node 的祖先链，包含目标 node 自身。
func (c *MetaClient) GetNodeAncestors(ctx context.Context, nodeID uint) ([]models.MetaNode, error) {
	url := fmt.Sprintf("%s/api/v1/meta/nodes/%d/ancestors", c.baseURL, nodeID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(body))
	}

	var result []models.MetaNode
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return result, nil
}

// GetItemByID 获取单个数据项详情。
func (c *MetaClient) GetItemByID(ctx context.Context, itemID uint) (*models.MetaItem, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/items/%d", c.baseURL, itemID)

	req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &TenantAPIError{Method: req.Method, Path: req.URL.Path, StatusCode: resp.StatusCode}
	}

	var result models.MetaItem
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &result, nil
}

// GetItemAncestors 获取 item 及 root 到 item 父节点的祖先链。
func (c *MetaClient) GetItemAncestors(ctx context.Context, itemID uint) (*models.MetaItemAncestors, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/items/%d/ancestors", c.baseURL, itemID)

	req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(body))
	}

	var result models.MetaItemAncestors
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &result, nil
}

func manualMetaScanBody(opts MetaScanOptions) ([]byte, error) {
	scanReq := map[string]interface{}{}
	if opts.SchemaChangeSource != nil {
		if opts.ParentExecutionID != "" {
			return nil, fmt.Errorf("schema approval and parent scan sources are mutually exclusive")
		}
		scanReq["schema_change_source"] = opts.SchemaChangeSource
	}
	if opts.ParentExecutionID != "" {
		scanReq["parent_execution_id"] = opts.ParentExecutionID
	}
	if opts.EngineID > 0 {
		scanReq["engine_id"] = opts.EngineID
	}
	if opts.NodeID > 0 {
		scanReq["node_id"] = opts.NodeID
	}
	if opts.ItemID > 0 {
		scanReq["item_id"] = opts.ItemID
	}
	if len(opts.Targets) > 0 {
		scanReq["targets"] = opts.Targets
	}
	if len(opts.CatalogPaths) > 0 {
		scanReq["catalog_paths"] = opts.CatalogPaths
	}
	if len(opts.RefGroups) > 0 {
		scanReq["ref_groups"] = opts.RefGroups
	}
	if depth := strings.TrimSpace(opts.ScanDepth); depth != "" {
		scanReq["scan_depth"] = depth
	} else {
		scanReq["scan_depth"] = "deep"
	}
	if opts.Encoding != "" {
		scanReq["encoding"] = opts.Encoding
	}
	if opts.HasHeader != nil {
		scanReq["has_header"] = *opts.HasHeader
	}
	if opts.Force {
		scanReq["force"] = true
	}
	triggerType, err := normalizeManualMetaTriggerType(opts.TriggerType)
	if err != nil {
		return nil, err
	}
	scanReq["trigger_type"] = triggerType
	if source := strings.TrimSpace(opts.Source); source != "" {
		scanReq["source"] = source
	}

	return json.Marshal(scanReq)
}

func (c *MetaClient) CreateManualScanRun(ctx context.Context, opts MetaScanOptions) (*commonExecution.TaskExecution, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/scan/run/manual", c.baseURL)

	body, err := manualMetaScanBody(opts)
	if err != nil {
		return nil, fmt.Errorf("encode manual scan request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", urlStr, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var result commonExecution.TaskExecution
	if len(bodyBytes) > 0 {
		if err := json.Unmarshal(bodyBytes, &result); err != nil {
			return nil, fmt.Errorf("failed to decode response: %w", err)
		}
	}

	return &result, nil
}

func (c *MetaClient) CreateManualScanRunForTenant(ctx context.Context, tenantID uint, opts MetaScanOptions) (*commonExecution.TaskExecution, error) {
	return c.WithTenantID(tenantID).CreateManualScanRun(ctx, opts)
}

func (c *MetaClient) InspectAttributes(ctx context.Context, req MetaInspectRequest) (*MetaInspectResult, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/inspect", c.baseURL)
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal inspect request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, "POST", urlStr, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create inspect request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to send inspect request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta inspect api returned status %d: %s", resp.StatusCode, string(respBody))
	}
	var result MetaInspectResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode inspect response: %w", err)
	}
	return &result, nil
}

// ListEngineItems 获取引擎的已扫描数据项列表，支持按 catalog 第一层业务分支过滤。
func (c *MetaClient) ListEngineItems(ctx context.Context, engineID uint, branch string) ([]models.MetaItem, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/engines/%d/items", c.baseURL, engineID)
	if branch != "" {
		urlStr += "?branch=" + url.QueryEscape(branch)
	}

	req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var result []models.MetaItem
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return result, nil
}

// GetItemFieldsByCatalogPath 获取指定 catalog path 数据项的字段列表。
func (c *MetaClient) GetItemFieldsByCatalogPath(ctx context.Context, engineID uint, catalogPath string, includeDetails bool) ([]datatype.FieldInfo, error) {
	item, err := c.GetItemByCatalogPath(ctx, engineID, catalogPath)
	if err != nil {
		return nil, err
	}
	return c.GetItemFieldsByID(ctx, item.ID, includeDetails)
}

// GetItemFieldsByID 获取指定 item_id 数据项的字段列表。
func (c *MetaClient) GetItemFieldsByID(ctx context.Context, itemID uint, includeDetails bool) ([]datatype.FieldInfo, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/items/%d/fields", c.baseURL, itemID)
	if includeDetails {
		urlStr += "?include_details=true"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var result []datatype.FieldInfo
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return result, nil
}

// GetItemSpatialMetadataByCatalogPath 获取指定 catalog path 数据项的空间元数据。
func (c *MetaClient) GetItemSpatialMetadataByCatalogPath(ctx context.Context, engineID uint, catalogPath string) (*models.SpatialMetadata, error) {
	item, err := c.GetItemByCatalogPath(ctx, engineID, catalogPath)
	if err != nil {
		return nil, err
	}
	return c.GetItemSpatialMetadataByID(ctx, item.ID)
}

// GetItemSpatialMetadataByID 获取指定 item_id 数据项的空间元数据。
func (c *MetaClient) GetItemSpatialMetadataByID(ctx context.Context, itemID uint) (*models.SpatialMetadata, error) {
	urlStr := fmt.Sprintf("%s/api/v1/meta/items/%d/spatial", c.baseURL, itemID)

	req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("meta api returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var result models.SpatialMetadata
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &result, nil
}

// ResolveProtectionItem is the Security enrollment owner's exact, tenant-bound lookup.
func (c *MetaClient) ResolveProtectionItem(ctx context.Context, raw string) (*dataprotection.SelectedItemIdentity, error) {
	if c == nil || c.tenantID == nil || *c.tenantID == 0 {
		return nil, errors.New("Meta protection identity requires a tenant context")
	}
	body, err := json.Marshal(dataprotection.SelectedItemRequest{Locator: raw})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/meta/runtime/data-items/security-identity", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusBadRequest:
		return nil, commonapi.ErrBadRequest
	case http.StatusNotFound:
		return nil, commonapi.ErrNotFound
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("Meta selected item identity returned HTTP %d", response.StatusCode)
	}
	var result dataprotection.SelectedItemIdentity
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return nil, err
	}
	return &result, nil
}
