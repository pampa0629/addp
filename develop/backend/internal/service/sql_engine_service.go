package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/config"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/google/uuid"
)

var (
	ErrControlledSQLExecutionUnsupported = errors.New("该引擎暂不支持受控 SQL 执行")
	ErrSQLExecutionUnclassifiable        = errors.New("SQL 效果无法可靠判定")
	ErrSQLConnectionTestFailed           = errors.New("数据源连接测试失败")
	ErrSampleQueryUnavailable            = dbbridge.ErrSampleQueryUnavailable
	ErrSampleQueryResourceEmpty          = dbbridge.ErrSampleQueryResourceEmpty
	ErrSampleQueryResourceInvalid        = errors.New("查询模板资源定位符无效")
)

// SQLEngineService executes SQL only through a User-derived Execution
// Authorization. It never accepts or retains a User Access Token outside the
// current method call and never reads engine connection details through the
// legacy internal-key client.
type SQLEngineService struct {
	cfg                     *config.Config
	systemService           *commonClient.SystemServiceClient
	executionAuthorizations *commonClient.SystemExecutionAuthorizationClient
	executionPolicy         interface {
		ResolveRuntime(context.Context, uint) (int, int, int, error)
	}
	protectionGate interface {
		BeginPreparedQuery(context.Context, uint, plugin.EnginePlugin, plugin.PreparedQuery) (func(*plugin.QueryResult) error, func(), error)
		BeginCatalogPath(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error)
		BeginUnresolvedRead(context.Context, uint) (func(), error)
		BeginPreparedGraphQuery(context.Context, uint, plugin.EnginePlugin, plugin.PreparedGraphQuery) (func(), error)
	}
}

func (s *SQLEngineService) SetProtectionGate(gate interface {
	BeginPreparedQuery(context.Context, uint, plugin.EnginePlugin, plugin.PreparedQuery) (func(*plugin.QueryResult) error, func(), error)
	BeginCatalogPath(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error)
	BeginUnresolvedRead(context.Context, uint) (func(), error)
	BeginPreparedGraphQuery(context.Context, uint, plugin.EnginePlugin, plugin.PreparedGraphQuery) (func(), error)
}) {
	s.protectionGate = gate
}

func NewSQLEngineService(
	cfg *config.Config,
	systemService *commonClient.SystemServiceClient,
	executionAuthorizations *commonClient.SystemExecutionAuthorizationClient,
	queryPolicies ...interface {
		ResolveRuntime(context.Context, uint) (int, int, int, error)
	},
) *SQLEngineService {
	var executionPolicy interface {
		ResolveRuntime(context.Context, uint) (int, int, int, error)
	}
	if len(queryPolicies) > 0 {
		executionPolicy = queryPolicies[0]
	}
	return &SQLEngineService{
		cfg: cfg, systemService: systemService,
		executionAuthorizations: executionAuthorizations, executionPolicy: executionPolicy,
	}
}

type SQLResult struct {
	Fields       []datatype.FieldInfo     `json:"fields"`
	Columns      []string                 `json:"columns"`
	Rows         []map[string]interface{} `json:"rows"`
	RowsAffected int64                    `json:"rows_affected"`
	Effect       SQLExecutionEffect       `json:"effect"`
}

type IssuedSQLExecutionAuthorization struct {
	standaloneSQL              bool
	AuthorizationID            int64
	Effects                    []SQLExecutionEffect
	EngineIDs                  []uint
	ActorPrincipalID           int64
	ActorTenantMembershipID    int64
	IssuedAuthorizationVersion int64
	ExpiresAt                  time.Time
}

func (s *SQLEngineService) IssueSQLExecutionAuthorization(
	ctx context.Context,
	tenantID uint,
	userAccessToken string,
	executionID uuid.UUID,
	engineID uint,
	sqlContent string,
	timeout int,
) (*IssuedSQLExecutionAuthorization, error) {
	if s == nil || s.cfg == nil || s.executionAuthorizations == nil || tenantID == 0 || engineID == 0 || executionID == uuid.Nil {
		return nil, fmt.Errorf("SQL 执行授权服务未正确初始化")
	}
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, timeout)
	if err != nil {
		return nil, err
	}
	effect, expiresIn, err := s.sqlExecutionAuthorizationRequest(sqlContent, timeout)
	if err != nil {
		return nil, err
	}
	return s.issueExecutionAuthorization(
		ctx, tenantID, userAccessToken, executionID, []uint{engineID}, []SQLExecutionEffect{effect}, expiresIn, "develop",
	)
}

func (s *SQLEngineService) IssueReadExecutionAuthorization(
	ctx context.Context,
	tenantID uint,
	userAccessToken string,
	executionID uuid.UUID,
	engineIDs []uint,
	timeout int,
) (*IssuedSQLExecutionAuthorization, error) {
	if s == nil || s.cfg == nil {
		return nil, fmt.Errorf("SQL 执行授权服务未正确初始化")
	}
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, timeout)
	if err != nil {
		return nil, err
	}
	return s.issueExecutionAuthorization(
		ctx, tenantID, userAccessToken, executionID, engineIDs, []SQLExecutionEffect{SQLExecutionEffectRead},
		int64(timeout+30), "develop",
	)
}

func (s *SQLEngineService) IssueFederatedReadExecutionAuthorization(
	ctx context.Context,
	tenantID uint,
	userAccessToken string,
	executionID uuid.UUID,
	binding *models.FederatedQueryBinding,
	timeout int,
) (*IssuedSQLExecutionAuthorization, error) {
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, timeout)
	if err != nil {
		return nil, err
	}
	engineIDs, err := federatedAuthorizationEngineIDs(binding)
	if err != nil {
		return nil, federatedBindingError(ctx)
	}
	return s.issueExecutionAuthorization(
		ctx, tenantID, userAccessToken, executionID, engineIDs, []SQLExecutionEffect{SQLExecutionEffectRead},
		int64(timeout+30), binding.Audience,
	)
}

func (s *SQLEngineService) issueExecutionAuthorization(
	ctx context.Context,
	tenantID uint,
	userAccessToken string,
	executionID uuid.UUID,
	engineIDs []uint,
	effects []SQLExecutionEffect,
	expiresIn int64,
	audience string,
) (*IssuedSQLExecutionAuthorization, error) {
	if s == nil || s.cfg == nil || s.executionAuthorizations == nil || tenantID == 0 ||
		executionID == uuid.Nil || !validEngineIDs(engineIDs) {
		return nil, fmt.Errorf("SQL 执行授权服务未正确初始化")
	}
	issued, err := s.executionAuthorizations.Issue(ctx, userAccessToken, commonClient.IssueExecutionAuthorizationRequest{
		Audience: audience, ExecutionID: executionID.String(),
		Accesses: executionEngineAccessScopes(engineIDs, effects), ExpiresIn: expiresIn,
	})
	if err != nil {
		return nil, fmt.Errorf("签发执行授权失败: %w", err)
	}
	return issuedSQLExecutionAuthorization(issued, tenantID, effects, engineIDs)
}

func (s *SQLEngineService) TestAuthorizedConnection(
	ctx context.Context,
	tenantID uint,
	userAccessToken string,
	executionID uuid.UUID,
	engineID uint,
) error {
	if s == nil || s.cfg == nil || s.systemService == nil || s.executionAuthorizations == nil ||
		tenantID == 0 || engineID == 0 || executionID == uuid.Nil {
		return fmt.Errorf("SQL 连接测试服务未正确初始化")
	}
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, 0)
	if err != nil {
		return err
	}
	authorization, err := s.IssueReadExecutionAuthorization(
		ctx, tenantID, userAccessToken, executionID, []uint{engineID}, timeout,
	)
	if err != nil {
		return fmt.Errorf("签发连接测试授权失败: %w", err)
	}
	engine, err := s.executionEngine(ctx, tenantID, executionID, engineID, authorization)
	if err != nil {
		return err
	}

	testCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	if err := dbbridge.TestConnection(testCtx, engine); err != nil {
		return fmt.Errorf("%w: %v", ErrSQLConnectionTestFailed, err)
	}
	return nil
}

func (s *SQLEngineService) IssueSQLExecutionAuthorizationFromExecution(
	ctx context.Context,
	tenantID uint,
	parentExecutionID uuid.UUID,
	executionID uuid.UUID,
	engineID uint,
	attempt int,
	leaseToken string,
	sqlContent string,
	timeout int,
) (*IssuedSQLExecutionAuthorization, error) {
	if s == nil || s.cfg == nil || s.systemService == nil || tenantID == 0 || engineID == 0 ||
		parentExecutionID == uuid.Nil || executionID == uuid.Nil || attempt <= 0 || strings.TrimSpace(leaseToken) == "" {
		return nil, fmt.Errorf("SQL 执行授权服务未正确初始化")
	}
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, timeout)
	if err != nil {
		return nil, err
	}
	effect, expiresIn, err := s.sqlExecutionAuthorizationRequest(sqlContent, timeout)
	if err != nil {
		return nil, err
	}
	return s.issueExecutionAuthorizationFromExecution(
		ctx, tenantID, parentExecutionID, executionID, attempt, leaseToken,
		[]uint{engineID}, []SQLExecutionEffect{effect}, expiresIn, "develop",
	)
}

func (s *SQLEngineService) IssueReadExecutionAuthorizationFromExecution(
	ctx context.Context,
	tenantID uint,
	parentExecutionID uuid.UUID,
	executionID uuid.UUID,
	engineIDs []uint,
	timeout int,
) (*IssuedSQLExecutionAuthorization, error) {
	if s == nil || s.cfg == nil {
		return nil, fmt.Errorf("SQL 执行授权服务未正确初始化")
	}
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, timeout)
	if err != nil {
		return nil, err
	}
	return s.issueExecutionAuthorizationFromExecution(
		ctx, tenantID, parentExecutionID, executionID, 0, "", engineIDs, []SQLExecutionEffect{SQLExecutionEffectRead},
		int64(timeout+30), "develop",
	)
}

func (s *SQLEngineService) IssueFederatedReadExecutionAuthorizationFromExecution(
	ctx context.Context,
	tenantID uint,
	parentExecutionID uuid.UUID,
	executionID uuid.UUID,
	binding *models.FederatedQueryBinding,
	attempt int,
	leaseToken string,
	timeout int,
) (*IssuedSQLExecutionAuthorization, error) {
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, timeout)
	if err != nil {
		return nil, err
	}
	engineIDs, err := federatedAuthorizationEngineIDs(binding)
	if err != nil {
		return nil, federatedBindingError(ctx)
	}
	return s.issueExecutionAuthorizationFromExecution(
		ctx, tenantID, parentExecutionID, executionID, attempt, leaseToken,
		engineIDs, []SQLExecutionEffect{SQLExecutionEffectRead},
		int64(timeout+30), binding.Audience,
	)
}

func (s *SQLEngineService) IssueExistingTableWriteAuthorizationFromExecution(
	ctx context.Context,
	tenantID uint,
	parentExecutionID uuid.UUID,
	executionID uuid.UUID,
	engineID uint,
	attempt int,
	leaseToken string,
	timeout int,
) (*IssuedSQLExecutionAuthorization, error) {
	if s == nil || s.cfg == nil || s.systemService == nil || tenantID == 0 || engineID == 0 ||
		parentExecutionID == uuid.Nil || executionID == uuid.Nil || attempt <= 0 || strings.TrimSpace(leaseToken) == "" {
		return nil, fmt.Errorf("既有表写入查询授权服务未正确初始化")
	}
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, timeout)
	if err != nil {
		return nil, err
	}
	effects := []SQLExecutionEffect{SQLExecutionEffectRead, SQLExecutionEffectWrite}
	issued, err := s.systemService.WithTenantID(tenantID).IssueExecutionAuthorizationFromExecution(
		ctx,
		commonClient.IssueExecutionAuthorizationFromExecutionRequest{
			ParentExecutionID: parentExecutionID.String(), Audience: commonExecution.AudienceDevelop,
			ExecutionID: executionID.String(), Attempt: attempt, LeaseToken: leaseToken,
			Accesses:  executionEngineAccessScopes([]uint{engineID}, effects),
			ExpiresIn: int64(timeout + 30),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("从父执行签发既有表写入查询授权失败: %w", err)
	}
	return issuedSQLExecutionAuthorization(issued, tenantID, effects, []uint{engineID})
}

func (s *SQLEngineService) issueExecutionAuthorizationFromExecution(
	ctx context.Context,
	tenantID uint,
	parentExecutionID uuid.UUID,
	executionID uuid.UUID,
	attempt int,
	leaseToken string,
	engineIDs []uint,
	effects []SQLExecutionEffect,
	expiresIn int64,
	audience string,
) (*IssuedSQLExecutionAuthorization, error) {
	if s == nil || s.cfg == nil || s.systemService == nil || tenantID == 0 || !validEngineIDs(engineIDs) ||
		parentExecutionID == uuid.Nil || executionID == uuid.Nil {
		return nil, fmt.Errorf("SQL 执行授权服务未正确初始化")
	}
	issued, err := s.systemService.WithTenantID(tenantID).IssueExecutionAuthorizationFromExecution(
		ctx,
		commonClient.IssueExecutionAuthorizationFromExecutionRequest{
			ParentExecutionID: parentExecutionID.String(),
			Audience:          audience,
			ExecutionID:       executionID.String(),
			Attempt:           attempt,
			LeaseToken:        leaseToken,
			Accesses:          executionEngineAccessScopes(engineIDs, effects),
			ExpiresIn:         expiresIn,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("从父执行签发 SQL 执行授权失败: %w", err)
	}
	return issuedSQLExecutionAuthorization(issued, tenantID, effects, engineIDs)
}

func executionEngineAccessScopes(engineIDs []uint, effects []SQLExecutionEffect) []commonClient.ExecutionEngineAccessScope {
	formattedEffects := formatSQLExecutionEffects(effects)
	accesses := make([]commonClient.ExecutionEngineAccessScope, 0, len(engineIDs))
	for _, engineID := range engineIDs {
		accesses = append(accesses, commonClient.ExecutionEngineAccessScope{
			EngineID: strconv.FormatUint(uint64(engineID), 10),
			Effects:  append([]string(nil), formattedEffects...),
		})
	}
	return accesses
}

func (s *SQLEngineService) sqlExecutionAuthorizationRequest(
	sqlContent string,
	timeout int,
) (SQLExecutionEffect, int64, error) {
	effect, err := ClassifySQLExecutionEffect(sqlContent)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %v", ErrSQLExecutionUnclassifiable, err)
	}
	if timeout <= 0 {
		return "", 0, fmt.Errorf("query authorization timeout must be positive")
	}
	return effect, int64(timeout + 30), nil
}

func issuedSQLExecutionAuthorization(
	issued *commonClient.IssuedExecutionAuthorization,
	tenantID uint,
	effects []SQLExecutionEffect,
	engineIDs []uint,
) (*IssuedSQLExecutionAuthorization, error) {
	if issued == nil || issued.TenantID != strconv.FormatUint(uint64(tenantID), 10) {
		return nil, fmt.Errorf("执行授权租户与当前上下文不一致")
	}
	authorizationID, err := parseIssuedAuthorizationID(issued.ID)
	if err != nil {
		return nil, err
	}
	actorPrincipalID, err := parseIssuedAuthorizationID(issued.ActorPrincipalID)
	if err != nil {
		return nil, err
	}
	membershipID, err := parseIssuedAuthorizationID(issued.TenantMembershipID)
	if err != nil {
		return nil, err
	}
	authorizationVersion, err := parseIssuedAuthorizationID(issued.IssuedAuthorizationVersion)
	if err != nil {
		return nil, err
	}
	return &IssuedSQLExecutionAuthorization{
		AuthorizationID: authorizationID, Effects: append([]SQLExecutionEffect(nil), effects...), EngineIDs: append([]uint(nil), engineIDs...), ActorPrincipalID: actorPrincipalID,
		ActorTenantMembershipID: membershipID, IssuedAuthorizationVersion: authorizationVersion,
		ExpiresAt: issued.ExpiresAt.UTC(),
	}, nil
}

func (s *SQLEngineService) ExecuteIssuedSQLAuthorization(
	ctx context.Context,
	tenantID uint,
	executionID uuid.UUID,
	engineID uint,
	sqlContent string,
	parameters map[string]interface{},
	timeout int,
	limit int,
	authorization *IssuedSQLExecutionAuthorization,
) (*SQLResult, error) {
	timeout, err := s.normalizedTimeoutForTenant(ctx, tenantID, timeout)
	if err != nil {
		return nil, err
	}
	if snapshot, ok := ctx.Value(querySnapshotKey{}).(querySnapshot); ok {
		limit = snapshot.ResultLimit + 1
	} else if limit <= 0 {
		_, _, policyLimit, policyErr := s.resolveExecutionPolicy(ctx, tenantID)
		if policyErr != nil {
			return nil, policyErr
		}
		limit = policyLimit
	}
	executionEffect, err := ClassifySQLExecutionEffect(sqlContent)
	if err != nil || authorization == nil || !containsSQLExecutionEffect(authorization.Effects, executionEffect) {
		return nil, fmt.Errorf("执行 SQL 效果不在授权范围内")
	}
	var proof *commonClient.DevelopSQLWriteRequest
	if executionEffect == SQLExecutionEffectWrite {
		lease, ok := commonExecution.LeaseFromContext(ctx)
		if !ok || lease.TenantID != int(tenantID) || lease.ExecutionID != executionID.String() || lease.Attempt < 1 || lease.Token == "" {
			return nil, plugin.ErrBoundedTargetChanged
		}
		proof = &commonClient.DevelopSQLWriteRequest{Attempt: lease.Attempt, LeaseToken: lease.Token}
	}
	getAccess := func(call context.Context) (*commonClient.ExecutionEngineAccess, error) {
		return s.executionAccess(call, tenantID, executionID, engineID, authorization, proof)
	}
	started := time.Now()
	access, err := getAccess(ctx)
	if err != nil {
		return nil, err
	}
	engine := access.Engine
	if err := requireQueryParameterCapability(engine, "sql", parameters); err != nil {
		return nil, err
	}
	if !dbbridge.SupportsReadOnlySQLExecution(engine.EngineType) {
		return nil, ErrControlledSQLExecutionUnsupported
	}

	execCtx, cancel := context.WithTimeout(plugin.WithPoolEngineVersion(ctx, engine.ID, engine.Version), time.Duration(timeout)*time.Second)
	defer cancel()
	if executionEffect == SQLExecutionEffectRead {
		if s.protectionGate == nil {
			return nil, protection.ErrRequired
		}
		enginePlugin, err := plugin.Get(engine.EngineType)
		if err != nil {
			return nil, err
		}
		provider, ok := enginePlugin.(plugin.QueryRuntimeProvider)
		if !ok {
			return nil, ErrControlledSQLExecutionUnsupported
		}
		_, guarded := enginePlugin.(plugin.GuardedQueryReadSessionProvider)
		prepareLimit := limit
		if guarded {
			prepareLimit = 0 // The guarded cursor applies the limit when fetching the batch.
		}
		prepared, err := provider.PrepareQuery(execCtx, plugin.ConnectionInfo(engine.ConnectionInfo), plugin.QueryRequest{
			EngineID: engine.ID, Language: "sql", Query: sqlContent,
			Options: plugin.QueryOptions{
				EngineID: engine.ID, EngineType: engine.EngineType, Limit: prepareLimit,
				Timeout: time.Duration(timeout) * time.Second, ReadOnly: true, Parameters: parameters,
			},
		})
		if err != nil {
			return nil, err
		}
		protectResult, endProtection, err := s.protectionGate.BeginPreparedQuery(execCtx, tenantID, enginePlugin, prepared)
		if err != nil {
			return nil, err
		}
		defer endProtection()
		var queryResult *plugin.QueryResult
		if guarded {
			queryResult, err = s.executeSourceAuthorizedSQL(execCtx, tenantID, executionID, engine, authorization, enginePlugin, prepared, limit, "", protectResult)
		} else {
			queryResult, err = prepared.Execute(execCtx)
			if err == nil {
				err = protectResult(queryResult)
			}
		}
		if err != nil {
			return nil, err
		}
		rows := queryResult.Rows
		if rows == nil {
			rows = []map[string]interface{}{}
		}
		return &SQLResult{
			Columns: queryResult.Columns, Fields: queryResult.Fields, Rows: rows, RowsAffected: int64(len(rows)), Effect: executionEffect,
		}, nil
	}

	if proof != nil && (engine.EngineType == "postgresql" || engine.EngineType == "mysql") {
		if access.DevelopWrite == nil || access.Audience != commonExecution.AudienceDevelop || engine.Version != access.DevelopWrite.EngineVersion {
			return nil, plugin.ErrBoundedTargetChanged
		}
		proof.GrantID = access.DevelopWrite.GrantID
		var stop func()
		execCtx, stop, err = watchSQLWrite(execCtx, engine.ID, engine.EngineType, started, *access.DevelopWrite, getAccess, 10*time.Second)
		if err != nil {
			return nil, err
		}
		defer stop()
	}
	rowsAffected, err := dbbridge.ExecuteStatement(execCtx, engine, sqlContent, parameters)
	if err != nil {
		return nil, err
	}
	return &SQLResult{
		Columns: []string{}, Rows: []map[string]interface{}{}, RowsAffected: rowsAffected, Effect: executionEffect,
	}, nil
}

func (s *SQLEngineService) executionEngine(
	ctx context.Context,
	tenantID uint,
	executionID uuid.UUID,
	engineID uint,
	authorization *IssuedSQLExecutionAuthorization,
) (*commonModels.Engine, error) {
	access, err := s.executionAccess(ctx, tenantID, executionID, engineID, authorization, nil)
	if err != nil {
		return nil, err
	}
	return access.Engine, nil
}

func (s *SQLEngineService) executionAccess(ctx context.Context, tenantID uint, executionID uuid.UUID, engineID uint, authorization *IssuedSQLExecutionAuthorization, proof *commonClient.DevelopSQLWriteRequest) (*commonClient.ExecutionEngineAccess, error) {
	if s == nil || s.systemService == nil || tenantID == 0 || engineID == 0 || executionID == uuid.Nil ||
		authorization == nil || authorization.AuthorizationID <= 0 || len(authorization.Effects) == 0 ||
		!containsEngineID(authorization.EngineIDs, engineID) ||
		!authorization.ExpiresAt.After(time.Now().UTC()) {
		return nil, fmt.Errorf("执行授权无效或已过期")
	}
	var read *commonClient.DevelopQueryAdmission
	if authorization.standaloneSQL && len(authorization.Effects) == 1 && authorization.Effects[0] == SQLExecutionEffectRead {
		lease, ok := commonExecution.LeaseFromContext(ctx)
		if !ok || lease.TenantID != int(tenantID) || lease.ExecutionID != executionID.String() {
			return nil, commonClient.ErrDevelopQueryReadDenied
		}
		read = &commonClient.DevelopQueryAdmission{Attempt: lease.Attempt, LeaseToken: lease.Token}
	}
	access, err := s.systemService.WithTenantID(tenantID).GetExecutionEngineAccess(
		ctx,
		strconv.FormatInt(authorization.AuthorizationID, 10),
		commonClient.ExecutionEngineAccessRequest{
			ExecutionID:     executionID.String(),
			EngineID:        strconv.FormatUint(uint64(engineID), 10),
			RequiredEffects: formatSQLExecutionEffects(authorization.Effects),
			DevelopWrite:    proof,
			DevelopRead:     read,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("获取执行期引擎访问失败: %w", err)
	}
	return access, nil
}

func formatSQLExecutionEffects(effects []SQLExecutionEffect) []string {
	formatted := make([]string, 0, len(effects))
	for _, effect := range effects {
		formatted = append(formatted, string(effect))
	}
	return formatted
}

func containsSQLExecutionEffect(effects []SQLExecutionEffect, required SQLExecutionEffect) bool {
	for _, effect := range effects {
		if effect == required {
			return true
		}
	}
	return false
}

func (s *SQLEngineService) ExecutionEngines(
	ctx context.Context,
	tenantID uint,
	executionID uuid.UUID,
	authorization *IssuedSQLExecutionAuthorization,
) ([]commonModels.Engine, error) {
	if authorization == nil || len(authorization.EngineIDs) == 0 {
		return nil, nil
	}
	engines := make([]commonModels.Engine, 0, len(authorization.EngineIDs))
	for _, engineID := range authorization.EngineIDs {
		engine, err := s.executionEngine(ctx, tenantID, executionID, engineID, authorization)
		if err != nil {
			return nil, err
		}
		engines = append(engines, *engine)
	}
	return engines, nil
}

func parseIssuedAuthorizationID(value string) (int64, error) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 || strconv.FormatInt(parsed, 10) != value {
		return 0, fmt.Errorf("System 返回了无效的执行授权标识")
	}
	return parsed, nil
}

func (s *SQLEngineService) GenerateAuthorizedSampleQuery(
	ctx context.Context,
	tenantID uint,
	userAccessToken string,
	executionID uuid.UUID,
	engineID uint,
	locator *resourcetree.ResourceLocator,
) (string, string, error) {
	if locator.EngineID != engineID {
		return "", "", fmt.Errorf("%w: 引擎 ID 不匹配", ErrSampleQueryResourceInvalid)
	}

	authorization, err := s.IssueReadExecutionAuthorization(
		ctx, tenantID, userAccessToken, executionID, []uint{engineID}, 10,
	)
	if err != nil {
		return "", "", err
	}
	engine, err := s.executionEngine(ctx, tenantID, executionID, engineID, authorization)
	if err != nil {
		return "", "", err
	}
	model, err := dbbridge.EngineCatalogModel(engine.EngineType)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrSampleQueryResourceInvalid, err)
	}
	selectedPath, err := resourcetree.EngineCatalogPathFromLocator(model, locator)
	if err != nil || len(selectedPath.Segments) < 2 {
		return "", "", fmt.Errorf("%w: 资源不是可查询数据项", ErrSampleQueryResourceInvalid)
	}

	if s.protectionGate == nil {
		return "", "", protection.ErrRequired
	}
	enginePlugin, err := plugin.Get(engine.EngineType)
	if err != nil {
		return "", "", err
	}
	if _, guarded := enginePlugin.(plugin.GuardedQueryReadSessionProvider); guarded || engine.EngineType == "elasticsearch" {
		return s.generateGuardedExecutableSampleQuery(ctx, tenantID, userAccessToken, executionID, engine, enginePlugin, authorization, &selectedPath)
	}
	return s.generateProtectedExecutableSampleQuery(ctx, tenantID, engine, enginePlugin, &selectedPath)
}

func (s *SQLEngineService) generateProtectedExecutableSampleQuery(
	ctx context.Context,
	tenantID uint,
	engine *commonModels.Engine,
	enginePlugin plugin.EnginePlugin,
	selectedPath *plugin.EngineCatalogPath,
) (string, string, error) {
	if s == nil || s.protectionGate == nil || tenantID == 0 || engine == nil || selectedPath == nil {
		return "", "", fmt.Errorf("%w: 查询模板保护执行器未正确初始化", ErrSampleQueryUnavailable)
	}
	provider, ok := enginePlugin.(plugin.QueryRuntimeProvider)
	if !ok {
		return "", "", fmt.Errorf("%w: 引擎未提供查询运行时", ErrSampleQueryUnavailable)
	}

	validationCtx, cancel := context.WithTimeout(plugin.WithPoolEngineVersion(ctx, engine.ID, engine.Version), 10*time.Second)
	defer cancel()
	query, language := provider.GenerateSampleQuery(validationCtx, plugin.ConnectionInfo(engine.ConnectionInfo), plugin.SampleQueryOptions{Path: *selectedPath})
	query = strings.TrimSpace(query)
	language = strings.ToLower(strings.TrimSpace(language))
	if query == "" || language == "" {
		return "", "", ErrSampleQueryUnavailable
	}

	prepared, err := provider.PrepareQuery(validationCtx, plugin.ConnectionInfo(engine.ConnectionInfo), plugin.QueryRequest{
		EngineID: engine.ID, Language: language, Query: query, TargetPath: selectedPath,
		Options: plugin.QueryOptions{
			EngineID: engine.ID, EngineType: engine.EngineType, Limit: 10, ReadOnly: true,
		},
	})
	if err != nil {
		return "", "", fmt.Errorf("%w: 样例查询准备失败: %v", ErrSampleQueryUnavailable, err)
	}
	protectResult, endProtection, err := s.protectionGate.BeginPreparedQuery(validationCtx, tenantID, enginePlugin, prepared)
	if err != nil {
		return "", "", err
	}
	defer endProtection()
	result, err := prepared.Execute(validationCtx)
	if err != nil {
		return "", "", fmt.Errorf("%w: 样例查询执行失败: %v", ErrSampleQueryUnavailable, err)
	}
	if result == nil {
		return "", "", fmt.Errorf("%w: 样例查询没有返回数据", ErrSampleQueryResourceEmpty)
	}
	if err := protectResult(result); err != nil {
		return "", "", err
	}
	if len(result.Rows) == 0 {
		return "", "", fmt.Errorf("%w: 样例查询没有返回数据", ErrSampleQueryResourceEmpty)
	}
	return query, language, nil
}

func formatEngineIDs(engineIDs []uint) []string {
	result := make([]string, 0, len(engineIDs))
	for _, engineID := range engineIDs {
		result = append(result, strconv.FormatUint(uint64(engineID), 10))
	}
	return result
}

func validEngineIDs(engineIDs []uint) bool {
	if len(engineIDs) == 0 {
		return false
	}
	seen := make(map[uint]struct{}, len(engineIDs))
	for _, engineID := range engineIDs {
		if engineID == 0 {
			return false
		}
		if _, exists := seen[engineID]; exists {
			return false
		}
		seen[engineID] = struct{}{}
	}
	return true
}

func containsEngineID(engineIDs []uint, target uint) bool {
	for _, engineID := range engineIDs {
		if engineID == target {
			return true
		}
	}
	return false
}

func (s *SQLEngineService) normalizedTimeoutForTenant(ctx context.Context, tenantID uint, timeout int) (int, error) {
	if snapshot, ok := ctx.Value(querySnapshotKey{}).(querySnapshot); ok {
		return snapshot.Timeout, nil
	}
	defaultTimeout, maxTimeout, _, err := s.resolveExecutionPolicy(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	if timeout > maxTimeout {
		timeout = maxTimeout
	}
	return timeout, nil
}

// Native table writes cannot apply post-read masking. Keep each actual source's
// existing unmanaged gate active until the provider's transaction finishes.
func (s *SQLEngineService) executeTableResult(ctx context.Context, tenantID uint, engine *commonModels.Engine, target *resourcetree.ResourceLocator, query string, parameters map[string]interface{}, mode string) (*plugin.TableResult, error) {
	if s.protectionGate == nil || tenantID == 0 {
		return nil, protection.ErrRequired
	}
	prepared, err := dbbridge.PrepareTableResult(ctx, engine, target, query, parameters, mode)
	if err != nil {
		return nil, err
	}
	readSet, err := prepared.ReadSet(ctx)
	if err != nil {
		return nil, err
	}
	enginePlugin, err := plugin.Get(engine.EngineType)
	if err != nil {
		return nil, err
	}
	for _, path := range readSet.Paths {
		end, err := s.protectionGate.BeginCatalogPath(ctx, tenantID, enginePlugin, path)
		if err != nil {
			return nil, err
		}
		defer end()
	}
	return prepared.Execute(ctx)
}
