package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/addp/common/httptrace"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/addp/common/buildinfo"
	"github.com/addp/common/config"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
	"github.com/addp/common/processmetrics"
	"github.com/google/uuid"
)

// SystemServiceClient is the Bearer-only client used by ADDP service
// principals. Tenant and platform requests are explicit and immutable.
type SystemServiceClient struct {
	baseURL        string
	httpClient     *http.Client
	tenantTokens   ServiceTokenProvider
	platformTokens PlatformServiceTokenProvider
	tenantID       *uint
}

type SystemAPIError struct {
	Method       string
	Path         string
	StatusCode   int
	ErrorCode    string
	ErrorMessage string
	ResponseBody string
}

type SystemCatalogTenant struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Initialized bool   `json:"initialized"`
}

func (e *SystemAPIError) Error() string {
	message := fmt.Sprintf("System API %s %s returned HTTP %d", e.Method, e.Path, e.StatusCode)
	if e.ErrorCode != "" {
		message += fmt.Sprintf(" error_code=%q", e.ErrorCode)
	}
	if e.ErrorMessage != "" {
		message += fmt.Sprintf(" error=%q", e.ErrorMessage)
	}
	if e.ResponseBody != "" {
		message += fmt.Sprintf(" response_body=%q", e.ResponseBody)
	}
	return message
}

func SystemAPIStatusCode(err error) (int, bool) {
	var apiError *SystemAPIError
	if errors.As(err, &apiError) {
		return apiError.StatusCode, true
	}
	return 0, false
}

func SystemAPIErrorCode(err error) (string, bool) {
	var apiError *SystemAPIError
	if errors.As(err, &apiError) && apiError.ErrorCode != "" {
		return apiError.ErrorCode, true
	}
	return "", false
}

type ServiceTokenSource interface {
	ServiceTokenProvider
	PlatformServiceTokenProvider
}

func NewSystemServiceClient(baseURL string, tokenSource ServiceTokenSource, httpClient *http.Client) *SystemServiceClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &SystemServiceClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"), httpClient: httpClient,
		tenantTokens: tokenSource, platformTokens: tokenSource,
	}
}

func (c *SystemServiceClient) WithTenantID(tenantID uint) *SystemServiceClient {
	return &SystemServiceClient{
		baseURL: c.baseURL, httpClient: c.httpClient,
		tenantTokens: c.tenantTokens, platformTokens: c.platformTokens, tenantID: &tenantID,
	}
}

func (c *SystemServiceClient) TenantServiceAccessToken(ctx context.Context, tenantID uint) (string, error) {
	if c == nil || c.tenantTokens == nil || tenantID == 0 {
		return "", errors.New("tenant service access token requires a tenant context")
	}
	return c.tenantTokens.Token(ctx, tenantID)
}

// ListRuntimeTenantIDs returns initialized active tenant identities for a
// platform runtime that must schedule tenant-scoped background work.
func (c *SystemServiceClient) ListRuntimeTenantIDs(ctx context.Context) ([]uint, error) {
	const pageSize = 100
	result := make([]uint, 0, pageSize)
	for page := 1; ; page++ {
		var response struct {
			Data     []SystemCatalogTenant `json:"data"`
			Total    int64                 `json:"total"`
			Page     int                   `json:"page"`
			PageSize int                   `json:"page_size"`
		}
		path := fmt.Sprintf("/api/v1/system/runtime/tenants?page=%d&page_size=%d&status=active", page, pageSize)
		if err := c.doPlatformJSON(ctx, http.MethodGet, path, nil, &response); err != nil {
			return nil, err
		}
		if response.Total < 0 || response.Page != page || response.PageSize != pageSize || len(response.Data) > pageSize {
			return nil, errors.New("System tenant list returned an invalid pagination response")
		}
		for _, tenant := range response.Data {
			if tenant.Status != "active" || !tenant.Initialized {
				continue
			}
			id, err := strconv.ParseUint(tenant.ID, 10, 64)
			if err != nil || id == 0 {
				return nil, errors.New("System tenant list returned an invalid tenant ID")
			}
			result = append(result, uint(id))
		}
		if int64(page*pageSize) >= response.Total {
			return result, nil
		}
		if len(response.Data) == 0 {
			return nil, errors.New("System tenant pagination ended before the declared total")
		}
	}
}

func (c *SystemServiceClient) GetEngine(ctx context.Context, engineID uint) (*models.Engine, error) {
	var engine models.Engine
	err := c.doTenantJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v1/system/engines/%d", engineID), nil, &engine)
	return &engine, err
}

// ListEngineCatalogChildren lists live catalog entries using the tenant service
// access token. The System catalog endpoint is also used by service modules
// when they need to validate a user-selected resource before persisting it.
func (c *SystemServiceClient) ListEngineCatalogChildren(ctx context.Context, engineID uint, req EngineCatalogListChildrenRequest) ([]EngineCatalogEntry, error) {
	var response EngineCatalogListChildrenResponse
	if err := c.doTenantJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v1/system/engines/%d/catalog/children", engineID), req, &response); err != nil {
		return nil, err
	}
	return response.Nodes, nil
}

// DescribeEngineCatalogFacts reads the live structural facts for one catalog leaf.
func (c *SystemServiceClient) DescribeEngineCatalogFacts(ctx context.Context, engineID uint, req EngineCatalogDescribeFactsRequest) (*plugin.EngineCatalogFacts, error) {
	var facts plugin.EngineCatalogFacts
	if err := c.doTenantJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v1/system/engines/%d/catalog/facts", engineID), req, &facts); err != nil {
		return nil, err
	}
	return &facts, nil
}

func (c *SystemServiceClient) ListEngines(ctx context.Context) ([]models.Engine, error) {
	var engines []models.Engine
	err := c.doTenantJSON(ctx, http.MethodGet, "/api/v1/system/engines", nil, &engines)
	return engines, err
}

func (c *SystemServiceClient) GetEngineRuntimeDescriptor(
	ctx context.Context,
	engineID uint,
) (*models.EngineRuntimeDescriptor, error) {
	var descriptor models.EngineRuntimeDescriptor
	err := c.doTenantJSON(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/api/v1/system/runtime/engine-descriptors/%d", engineID),
		nil,
		&descriptor,
	)
	return &descriptor, err
}

func (c *SystemServiceClient) ListEngineRuntimeDescriptors(
	ctx context.Context,
) ([]models.EngineRuntimeDescriptor, error) {
	const pageSize = 100
	descriptors := make([]models.EngineRuntimeDescriptor, 0, pageSize)
	for page := 1; ; page++ {
		var response struct {
			Data     []models.EngineRuntimeDescriptor `json:"data"`
			Total    int64                            `json:"total"`
			Page     int                              `json:"page"`
			PageSize int                              `json:"page_size"`
		}
		path := fmt.Sprintf("/api/v1/system/runtime/engine-descriptors?page=%d&page_size=%d", page, pageSize)
		if err := c.doTenantJSON(ctx, http.MethodGet, path, nil, &response); err != nil {
			return nil, err
		}
		if response.Total < 0 || response.Page != page || response.PageSize != pageSize || len(response.Data) > pageSize {
			return nil, errors.New("System engine descriptor list returned an invalid pagination response")
		}
		descriptors = append(descriptors, response.Data...)
		if int64(len(descriptors)) >= response.Total {
			if int64(len(descriptors)) != response.Total {
				return nil, errors.New("System engine descriptor pagination exceeded the declared total")
			}
			return descriptors, nil
		}
		if len(response.Data) == 0 {
			return nil, errors.New("System engine descriptor pagination ended before the declared total")
		}
	}
}

// AppendPlatformAuditEvent records a trusted platform service operation without a Tenant identity.
func (c *SystemServiceClient) AppendPlatformAuditEvent(ctx context.Context, request *models.AuditLogCreateRequest) error {
	return c.doPlatformJSON(ctx, http.MethodPost, "/api/v1/system/platform/audit/events", request, nil)
}

func (c *SystemServiceClient) AppendTenantAuditEvent(ctx context.Context, request *models.AuditLogCreateRequest) error {
	return c.doTenantJSON(ctx, http.MethodPost, "/api/v1/system/tenant/audit/events", request, nil)
}

const moduleDeclarationsPath = "/api/v1/system/deployment/module_declarations"

func (c *SystemServiceClient) GetModuleDeclaration(ctx context.Context, module string, result any) error {
	return c.doPlatformJSON(ctx, http.MethodGet, moduleDeclarationsPath+"/"+url.PathEscape(module), nil, result)
}

func (c *SystemServiceClient) CreateModuleDeclaration(ctx context.Context, declaration any) error {
	return c.doPlatformJSON(ctx, http.MethodPost, moduleDeclarationsPath, declaration, nil)
}

func (c *SystemServiceClient) UpdateModuleDeclaration(ctx context.Context, module string, declaration any) error {
	return c.doPlatformJSON(ctx, http.MethodPut, moduleDeclarationsPath+"/"+url.PathEscape(module), declaration, nil)
}

func (c *SystemServiceClient) RegisterModule(ctx context.Context, request *ModuleRegistrationRequest) error {
	return c.doPlatformJSON(ctx, http.MethodPost, "/api/v1/system/runtime/modules", request, nil)
}

func (c *SystemServiceClient) DeregisterModule(ctx context.Context, moduleName, instanceID string) error {
	path := fmt.Sprintf("/api/v1/system/runtime/modules/%s/instances/%s", url.PathEscape(moduleName), url.PathEscape(instanceID))
	return c.doPlatformJSON(ctx, http.MethodDelete, path, nil, nil)
}

// RegisterRuntimeEngine registers or updates one platform runtime Engine Instance.
// Runtime processes call this only after their own HTTP server is ready to accept probes.
func (c *SystemServiceClient) RegisterRuntimeEngine(ctx context.Context, request *models.CapabilityRegistrationRequest) (uint, error) {
	if request == nil {
		return 0, errors.New("runtime engine registration request is required")
	}
	var result struct {
		EngineID uint `json:"engine_id"`
	}
	if err := c.doPlatformJSON(ctx, http.MethodPost, "/api/v1/system/runtime/engines", request, &result); err != nil {
		return 0, err
	}
	if result.EngineID == 0 {
		return 0, errors.New("missing registered engine ID")
	}
	return result.EngineID, nil
}

// RegisterRuntimeEngineWithRetry starts a non-blocking registration loop and stops after
// the first successful idempotent registration or when ctx is cancelled. The buffered
// channel returns the registered instance ID once, then closes.
func (c *SystemServiceClient) RegisterRuntimeEngineWithRetry(
	ctx context.Context,
	request *models.CapabilityRegistrationRequest,
	initialRetryInterval time.Duration,
	maxRetryInterval time.Duration,
) <-chan uint {
	registered := make(chan uint, 1)
	started := time.Now().UTC()
	go func() {
		defer close(registered)
		if request == nil {
			return
		}
		if initialRetryInterval <= 0 {
			initialRetryInterval = time.Second
		}
		if maxRetryInterval < initialRetryInterval {
			maxRetryInterval = initialRetryInterval
		}
		retryInterval := initialRetryInterval
		for {
			if engineID, err := c.RegisterRuntimeEngine(ctx, request); err == nil {
				registered <- engineID
				log.Printf("%s runtime engine registration succeeded", request.EngineType)
				kind := strings.TrimSuffix(request.EngineType, "_runtime")
				if kind == "inference" || kind == "duckdb" {
					c.renewComputeMetrics(ctx, engineID, kind, started)
				}
				return
			} else {
				log.Printf("%s runtime engine registration failed: %v", request.EngineType, err)
			}

			timer := time.NewTimer(retryInterval)
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return
			case <-timer.C:
			}
			if retryInterval < maxRetryInterval {
				retryInterval *= 2
				if retryInterval > maxRetryInterval {
					retryInterval = maxRetryInterval
				}
			}
		}
	}()
	return registered
}

func (c *SystemServiceClient) renewComputeMetrics(ctx context.Context, engineID uint, kind string, started time.Time) {
	source, err := processmetrics.StartCompute(kind, started)
	if err != nil {
		log.Printf("%s metrics source unavailable", kind)
		return
	}
	if source == nil {
		return
	}
	defer source.Close()
	claim := models.RuntimeMetricsDeclaration{InstanceID: uuid.NewString(), StartedAt: started, Endpoint: source.Declaration().Endpoint}
	path := fmt.Sprintf("/api/v1/system/runtime/engines/%d/metrics", engineID)
	ticker := time.NewTicker(models.RuntimeMetricsLeaseDuration / 3)
	defer ticker.Stop()
	for {
		renew, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.doPlatformJSON(renew, http.MethodPut, path, claim, nil)
		cancel()
		if err != nil {
			log.Printf("%s metrics lease unavailable", kind)
		}
		select {
		case <-ctx.Done():
			return
		case <-source.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *SystemServiceClient) SendModuleHeartbeat(ctx context.Context, moduleName, instanceID string) error {
	return c.doPlatformJSON(ctx, http.MethodPost, "/api/v1/system/runtime/modules/heartbeat", map[string]string{
		"module_name": moduleName, "instance_id": instanceID,
	}, nil)
}

func (c *SystemServiceClient) ListTaskProviders(ctx context.Context) ([]*models.TaskProvider, error) {
	var providers []*models.TaskProvider
	if err := c.doPlatformJSON(ctx, http.MethodGet, "/api/v1/system/runtime/task-providers", nil, &providers); err != nil {
		return nil, err
	}
	return providers, nil
}

func (c *SystemServiceClient) GetTaskProvider(ctx context.Context, moduleName string) (*models.TaskProvider, error) {
	moduleName = strings.TrimSpace(moduleName)
	if moduleName == "" || url.PathEscape(moduleName) != moduleName {
		return nil, errors.New("task provider module name is invalid")
	}
	var provider models.TaskProvider
	path := "/api/v1/system/runtime/task-providers/" + moduleName
	if err := c.doPlatformJSON(ctx, http.MethodGet, path, nil, &provider); err != nil {
		return nil, err
	}
	return &provider, nil
}

func (c *SystemServiceClient) ListModules(ctx context.Context) ([]*ModuleInfo, error) {
	return c.listModules(ctx, "/api/v1/system/runtime/modules")
}

func (c *SystemServiceClient) ListModuleEndpoints(ctx context.Context, module string) ([]models.ModuleRoutingEndpoint, error) {
	if !ownerModulePattern.MatchString(module) {
		return nil, errors.New("invalid endpoint owner")
	}
	var endpoints []models.ModuleRoutingEndpoint
	err := c.doPlatformJSON(ctx, http.MethodGet, "/api/v1/system/runtime/modules/"+module+"/endpoints", nil, &endpoints)
	return endpoints, err
}

func (c *SystemServiceClient) WatchActiveModules(ctx context.Context, revision int64, wait time.Duration) (*models.ModuleRoutingSnapshot, error) {
	waitSeconds := int(wait / time.Second)
	if wait > 0 && waitSeconds == 0 {
		waitSeconds = 1
	}
	path := fmt.Sprintf("/api/v1/system/runtime/modules/watch?revision=%d&wait_seconds=%d", revision, waitSeconds)
	var snapshot models.ModuleRoutingSnapshot
	if err := c.doPlatformJSON(ctx, http.MethodGet, path, nil, &snapshot); err != nil {
		return nil, err
	}
	if snapshot.Endpoints == nil {
		return nil, fmt.Errorf("System routing snapshot is missing endpoints")
	}
	return &snapshot, nil
}

func (c *SystemServiceClient) listModules(ctx context.Context, path string) ([]*ModuleInfo, error) {
	var response struct {
		Modules []*ModuleInfo `json:"modules"`
	}
	if err := c.doPlatformJSON(ctx, http.MethodGet, path, nil, &response); err != nil {
		return nil, err
	}
	return response.Modules, nil
}

type APIConsumerServiceReference struct {
	ServiceType string `json:"service_type"`
	ServiceID   uint   `json:"service_id"`
}

type APIConsumerCredentialValidationResponse struct {
	Valid              bool                          `json:"valid"`
	APIConsumerID      uint                          `json:"api_consumer_id"`
	APIConsumerName    string                        `json:"api_consumer_name"`
	TenantID           uint                          `json:"tenant_id"`
	ServiceGrants      []APIConsumerServiceReference `json:"service_grants"`
	RateLimitPerMinute int                           `json:"rate_limit_per_minute"`
	ExpiresAt          *time.Time                    `json:"expires_at,omitempty"`
	AllowedSourceCIDRs []string                      `json:"allowed_source_cidrs,omitempty"`
}

func (c *SystemServiceClient) ValidateAPIConsumerCredential(
	ctx context.Context,
	keyHash string,
	sourceIP ...string,
) (*APIConsumerCredentialValidationResponse, error) {
	if strings.TrimSpace(keyHash) == "" {
		return nil, errors.New("API consumer credential hash is required")
	}
	var response APIConsumerCredentialValidationResponse
	path := "/api/v1/system/runtime/api-consumer-credentials/validate?key_hash=" + url.QueryEscape(keyHash)
	if len(sourceIP) > 0 && strings.TrimSpace(sourceIP[0]) != "" {
		path += "&source_ip=" + url.QueryEscape(strings.TrimSpace(sourceIP[0]))
	}
	if err := c.doPlatformJSON(ctx, http.MethodGet, path, nil, &response); err != nil {
		return nil, err
	}
	return &response, nil
}

func (c *SystemServiceClient) RegisterAndHeartbeatWithMetadata(
	ctx context.Context,
	moduleName, moduleURL string,
	metadata map[string]interface{},
) *ModuleRegistrationLifecycle {
	return c.RegisterAndHeartbeat(ctx, &ModuleRegistrationRequest{
		ModuleName: moduleName, ModuleURL: moduleURL,
		HealthCheckURL: moduleURL + "/health/ready", Metadata: metadata,
	})
}

type ModuleRegistrationState string

const (
	ModuleRegistrationStarting   ModuleRegistrationState = "starting"
	ModuleRegistrationRegistered ModuleRegistrationState = "registered"
	ModuleRegistrationRecovering ModuleRegistrationState = "recovering"
	ModuleRegistrationFailed     ModuleRegistrationState = "failed"
	ModuleRegistrationStopped    ModuleRegistrationState = "stopped"
)

type ModuleRegistrationSnapshot struct {
	ModuleName string                  `json:"module_name"`
	InstanceID string                  `json:"instance_id"`
	Role       string                  `json:"role"`
	State      ModuleRegistrationState `json:"state"`
	ErrorCode  string                  `json:"error_code,omitempty"`
}

// ModuleRegistrationLifecycle is the process-local projection of the System
// module lease. It does not persist or publish a second registration fact.
type ModuleRegistrationLifecycle struct {
	mu       sync.RWMutex
	snapshot ModuleRegistrationSnapshot
	changed  chan struct{}
	done     chan struct{}
	fatal    chan error
}

func newModuleRegistrationLifecycle(request *ModuleRegistrationRequest) (*ModuleRegistrationLifecycle, ModuleRegistrationRequest) {
	lifecycle := &ModuleRegistrationLifecycle{
		changed: make(chan struct{}),
		done:    make(chan struct{}),
		fatal:   make(chan error, 1),
	}
	if request == nil {
		lifecycle.snapshot.State = ModuleRegistrationStopped
		close(lifecycle.changed)
		close(lifecycle.done)
		close(lifecycle.fatal)
		return lifecycle, ModuleRegistrationRequest{}
	}
	registration := *request
	registration.ProcessStartedAt = buildinfo.ProcessStartedAt()
	registration.HostNodeName, registration.RuntimeHostname = config.RuntimeNodeIdentity()
	registration.HostNodeIPs = config.RuntimeHostNodeIPs()
	registration.NodeID = config.RuntimeHostNodeID()
	if strings.TrimSpace(registration.InstanceID) == "" {
		registration.InstanceID = buildinfo.ProcessInstanceID()
	}
	if strings.TrimSpace(registration.Role) == "" {
		registration.Role = ModuleRuntimeRoleBackend
	}
	registration.Metadata = map[string]interface{}{"module": registration.ModuleName}
	for key, value := range request.Metadata {
		registration.Metadata[key] = value
	}
	lifecycle.snapshot = ModuleRegistrationSnapshot{
		ModuleName: registration.ModuleName,
		InstanceID: registration.InstanceID,
		Role:       registration.Role,
		State:      ModuleRegistrationStarting,
	}
	return lifecycle, registration
}

func (l *ModuleRegistrationLifecycle) Snapshot() ModuleRegistrationSnapshot {
	if l == nil {
		return ModuleRegistrationSnapshot{State: ModuleRegistrationStopped}
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.snapshot
}

func (l *ModuleRegistrationLifecycle) IsRegistered() bool {
	return l.Snapshot().State == ModuleRegistrationRegistered
}

func (l *ModuleRegistrationLifecycle) Done() <-chan struct{} {
	if l == nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	return l.done
}

// Fatal receives the deterministic registration rejection that requires the
// process owner to cancel its runtime context and perform normal cleanup.
func (l *ModuleRegistrationLifecycle) Fatal() <-chan error {
	if l == nil {
		fatal := make(chan error)
		close(fatal)
		return fatal
	}
	return l.fatal
}

func (l *ModuleRegistrationLifecycle) WaitUntilRegistered(ctx context.Context) error {
	for {
		l.mu.RLock()
		snapshot := l.snapshot
		changed := l.changed
		l.mu.RUnlock()
		switch snapshot.State {
		case ModuleRegistrationRegistered:
			return nil
		case ModuleRegistrationFailed:
			return fmt.Errorf("module registration failed: %s", snapshot.ErrorCode)
		case ModuleRegistrationStopped:
			return context.Canceled
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func (l *ModuleRegistrationLifecycle) transition(state ModuleRegistrationState, errorCode string) {
	l.mu.Lock()
	if l.snapshot.State == state && l.snapshot.ErrorCode == errorCode {
		l.mu.Unlock()
		return
	}
	previous := l.changed
	l.snapshot.State = state
	l.snapshot.ErrorCode = errorCode
	l.changed = make(chan struct{})
	close(previous)
	l.mu.Unlock()
}

// RegisterAndHeartbeat starts the module lease lifecycle. Process entrypoints
// must observe Fatal(), cancel through their normal shutdown path, and wait for
// Done() before exiting.
func (c *SystemServiceClient) RegisterAndHeartbeat(ctx context.Context, request *ModuleRegistrationRequest) *ModuleRegistrationLifecycle {
	return c.registerAndHeartbeat(ctx, request, time.Second, 10*time.Second, 10*time.Second)
}

func (c *SystemServiceClient) registerAndHeartbeat(
	ctx context.Context,
	request *ModuleRegistrationRequest,
	initialRetryInterval time.Duration,
	maxRetryInterval time.Duration,
	heartbeatInterval time.Duration,
) *ModuleRegistrationLifecycle {
	lifecycle, registration := newModuleRegistrationLifecycle(request)
	if request == nil {
		return lifecycle
	}
	go func() {
		defer close(lifecycle.done)
		defer close(lifecycle.fatal)
		stopTrace := httptrace.StartOptional(registration.ModuleName, registration.Role)
		defer stopTrace()
		// The SDK owns this deployment declaration; request metadata or module
		// URLs cannot manufacture a collection source. Start once per lease
		// lifecycle and keep it stable across retry/re-registration.
		registration.ProcessMetrics = nil
		if source := processmetrics.StartOptional(processmetrics.Identity{ModuleName: registration.ModuleName, Role: registration.Role, InstanceID: registration.InstanceID, StartedAt: registration.ProcessStartedAt}); source != nil {
			registration.ProcessMetrics = source.Declaration()
			defer source.Close()
		}
		if initialRetryInterval <= 0 {
			initialRetryInterval = time.Second
		}
		if maxRetryInterval < initialRetryInterval {
			maxRetryInterval = initialRetryInterval
		}
		if heartbeatInterval <= 0 {
			heartbeatInterval = 10 * time.Second
		}
		register := func() (bool, error) {
			if err := c.RegisterModule(ctx, &registration); err != nil {
				log.Print(moduleRegistryFailureLog("register", registration, err))
				return false, err
			}
			return true, nil
		}

		registered := false
		shouldDeregister := false
		defer func() {
			if !shouldDeregister {
				return
			}
			shutdownContext, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := c.DeregisterModule(shutdownContext, registration.ModuleName, registration.InstanceID); err != nil {
				log.Print(moduleRegistryFailureLog("deregister", registration, err))
			}
		}()
		retryInterval := initialRetryInterval
		for {
			if !registered {
				var err error
				registered, err = register()
				if registered {
					shouldDeregister = true
					retryInterval = initialRetryInterval
					lifecycle.transition(ModuleRegistrationRegistered, "")
					continue
				}
				if !moduleRegistryErrorRetryable(err, false) {
					errorCode, _ := SystemAPIErrorCode(err)
					if errorCode == "" {
						errorCode = "module_registration_failed"
					}
					lifecycle.transition(ModuleRegistrationFailed, errorCode)
					lifecycle.fatal <- err
					return
				}
				timer := time.NewTimer(retryInterval)
				select {
				case <-ctx.Done():
					if !timer.Stop() {
						<-timer.C
					}
					lifecycle.transition(ModuleRegistrationStopped, "")
					return
				case <-timer.C:
				}
				retryInterval *= 2
				if retryInterval > maxRetryInterval {
					retryInterval = maxRetryInterval
				}
				continue
			}

			timer := time.NewTimer(heartbeatInterval)
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					<-timer.C
				}
				lifecycle.transition(ModuleRegistrationStopped, "")
				return
			case <-timer.C:
			}
			if err := c.SendModuleHeartbeat(ctx, registration.ModuleName, registration.InstanceID); err != nil {
				if !moduleRegistryErrorRetryable(err, true) {
					errorCode, _ := SystemAPIErrorCode(err)
					if errorCode == "" {
						errorCode = "module_heartbeat_failed"
					}
					log.Print(moduleRegistryFailureLog("heartbeat", registration, err) + " next_action=terminate")
					lifecycle.transition(ModuleRegistrationFailed, errorCode)
					lifecycle.fatal <- err
					return
				}
				log.Print(moduleRegistryFailureLog("heartbeat", registration, err) + " next_action=reregister")
				lifecycle.transition(ModuleRegistrationRecovering, "system_registration_unavailable")
				registered = false
			}
		}
	}()
	return lifecycle
}

func moduleRegistryErrorRetryable(err error, heartbeat bool) bool {
	if err == nil {
		return false
	}
	statusCode, ok := SystemAPIStatusCode(err)
	if ok {
		if !heartbeat && statusCode == http.StatusConflict {
			code, _ := SystemAPIErrorCode(err)
			return code == "module_declaration_not_published"
		}
		if heartbeat && statusCode == http.StatusNotFound {
			return true
		}
		return statusCode == http.StatusTooManyRequests || statusCode >= http.StatusInternalServerError
	}
	var tokenError *ServiceTokenError
	if errors.As(err, &tokenError) {
		return tokenError.Retryable
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var networkError net.Error
	return errors.As(err, &networkError)
}

func moduleRegistryFailureLog(operation string, registration ModuleRegistrationRequest, err error) string {
	prefix := fmt.Sprintf(
		"module registry request failed: operation=%s module=%s instance_id=%s role=%s",
		operation,
		registration.ModuleName,
		registration.InstanceID,
		registration.Role,
	)
	var apiError *SystemAPIError
	if errors.As(err, &apiError) {
		return fmt.Sprintf(
			"%s status_code=%d error_code=%q error_message=%q response_body=%q",
			prefix,
			apiError.StatusCode,
			apiError.ErrorCode,
			apiError.ErrorMessage,
			apiError.ResponseBody,
		)
	}
	var tokenError *ServiceTokenError
	if errors.As(err, &tokenError) {
		return fmt.Sprintf(
			"%s status_code=%d error_code=%q retryable=%t response_reason=%q response_content_type=%q response_body_bytes=%d",
			prefix,
			tokenError.StatusCode,
			tokenError.Code,
			tokenError.Retryable,
			tokenError.ResponseReason,
			tokenError.ResponseContentType,
			tokenError.ResponseBodyBytes,
		)
	}
	return fmt.Sprintf("%s error=%q", prefix, err)
}

func (c *SystemServiceClient) doTenantJSON(ctx context.Context, method, path string, payload, result any, responseLimit ...int64) error {
	if c == nil || c.tenantTokens == nil || c.tenantID == nil || *c.tenantID == 0 {
		return errors.New("System service request requires a tenant context")
	}
	token, err := c.tenantTokens.Token(ctx, *c.tenantID)
	if err != nil {
		return err
	}
	status, err := c.doJSON(ctx, method, path, token, payload, result, responseLimit...)
	if status != http.StatusUnauthorized {
		return err
	}
	invalidator, ok := c.tenantTokens.(ServiceTokenInvalidator)
	if !ok {
		return err
	}
	invalidator.InvalidateToken(*c.tenantID, token)
	token, tokenErr := c.tenantTokens.Token(ctx, *c.tenantID)
	if tokenErr != nil {
		return tokenErr
	}
	_, err = c.doJSON(ctx, method, path, token, payload, result, responseLimit...)
	return err
}

func (c *SystemServiceClient) doPlatformJSON(ctx context.Context, method, path string, payload, result any) error {
	return c.doPlatformJSONBounded(ctx, method, path, payload, result, 0)
}

func (c *SystemServiceClient) doPlatformJSONBounded(ctx context.Context, method, path string, payload, result any, limit int64) error {
	if c == nil || c.platformTokens == nil || c.tenantID != nil {
		return errors.New("System service request requires a platform context")
	}
	token, err := c.platformTokens.PlatformToken(ctx)
	if err != nil {
		return err
	}
	status, err := c.doJSON(ctx, method, path, token, payload, result, limit)
	if status != http.StatusUnauthorized {
		return err
	}
	invalidator, ok := c.platformTokens.(PlatformServiceTokenInvalidator)
	if !ok {
		return err
	}
	invalidator.InvalidatePlatformToken(token)
	token, tokenErr := c.platformTokens.PlatformToken(ctx)
	if tokenErr != nil {
		return tokenErr
	}
	_, err = c.doJSON(ctx, method, path, token, payload, result, limit)
	return err
}

func (c *SystemServiceClient) doJSON(ctx context.Context, method, path, token string, payload, result any, responseLimit ...int64) (int, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, fmt.Errorf("encode System request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return 0, fmt.Errorf("create System request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := httptrace.Do(c.httpClient, request, c.baseURL)
	if err != nil {
		return 0, fmt.Errorf("send System request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		var errorResponse struct {
			ErrorCode string `json:"error_code"`
			Error     string `json:"error"`
		}
		encoded, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		_ = json.Unmarshal(encoded, &errorResponse)
		return response.StatusCode, &SystemAPIError{
			Method: method, Path: pathWithoutQuery(path), StatusCode: response.StatusCode,
			ErrorCode: errorResponse.ErrorCode, ErrorMessage: errorResponse.Error,
			ResponseBody: limitedDiagnosticBody(encoded),
		}
	}
	if result == nil || response.StatusCode == http.StatusNoContent {
		return response.StatusCode, nil
	}
	if len(responseLimit) > 0 && responseLimit[0] > 0 {
		limit := responseLimit[0]
		encoded, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		if err != nil {
			return response.StatusCode, fmt.Errorf("read System response: %w", err)
		}
		if int64(len(encoded)) > limit {
			return response.StatusCode, errors.New("System response exceeds byte budget")
		}
		if err := json.Unmarshal(encoded, result); err != nil {
			return response.StatusCode, fmt.Errorf("decode System response: %w", err)
		}
		return response.StatusCode, nil
	}
	decoder := json.NewDecoder(response.Body)
	if err := decoder.Decode(result); err != nil {
		return response.StatusCode, fmt.Errorf("decode System response: %w", err)
	}
	return response.StatusCode, nil
}

func limitedDiagnosticBody(encoded []byte) string {
	const maxDiagnosticBodyBytes = 8 << 10
	body := strings.TrimSpace(string(encoded))
	if len(body) <= maxDiagnosticBodyBytes {
		return body
	}
	return body[:maxDiagnosticBodyBytes] + "..."
}

func pathWithoutQuery(path string) string {
	if parsed, err := url.Parse(path); err == nil {
		return parsed.Path
	}
	return path
}

// ConfirmLogProbe returns only the delivery status for the observer's authenticated node.
func (c *SystemServiceClient) ConfirmLogProbe(ctx context.Context, instance, marker string) (bool, error) {
	var result struct {
		Delivered *bool `json:"delivered"`
	}
	err := c.doPlatformJSONBounded(ctx, http.MethodPost, "/api/v1/system/runtime/module-log-probes/confirm", map[string]string{"instance_id": instance, "marker": marker}, &result, 1024)
	if err != nil || result.Delivered == nil {
		return false, errors.New("System log probe confirmation unavailable")
	}
	return *result.Delivered, nil
}
