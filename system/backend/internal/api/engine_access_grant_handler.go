package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	commonapi "github.com/addp/common/api"
	engineplugin "github.com/addp/common/engine/plugin"
	sharedauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	modulei18n "github.com/addp/system/i18n"
	"github.com/addp/system/internal/engineaccess"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type engineAccessGrantService interface {
	ListServiceSources(context.Context, engineaccess.Actor, int64, uint) ([]engineaccess.ServiceSourceGrant, error)
	RevokeServiceSource(context.Context, engineaccess.Actor, int64, string, string) error
	MyCreateDirectories(context.Context, string) ([]engineaccess.CreateDirectoryCandidate, error)
	RevokeGrant(context.Context, engineaccess.RevokeGrantInput) (*engineaccess.GrantRevocation, error)
	CreateIndependentGrant(context.Context, engineaccess.CreateIndependentGrantInput) (*engineaccess.SourceGrantView, error)
	ListSourceGrants(context.Context, engineaccess.Actor, int64, int, int, engineaccess.SourceGrantFilter) ([]engineaccess.SourceGrantView, int64, error)
	ListSourceGrantRelations(context.Context, engineaccess.Actor, int64, int, int, engineaccess.SourceGrantFilter) ([]engineaccess.SourceGrantRelation, int64, error)
}

type EngineAccessGrantHandler struct{ service engineAccessGrantService }

type RevokeEngineAccessGrantRequest struct {
	Reason string `json:"reason" binding:"required"`
}

type CreateIndependentEngineAccessGrantRequest struct {
	VersionScope         string                         `json:"version_scope,omitempty" enums:"current,history"`
	ConfirmDropGrant     bool                           `json:"confirm_drop_grant,omitempty"`
	RequestID            string                         `json:"request_id"`
	CatalogPath          engineplugin.EngineCatalogPath `json:"catalog_path"`
	NodeRecursive        *bool                          `json:"node_recursive,omitempty"`
	ItemFingerprint      string                         `json:"item_fingerprint,omitempty"`
	ExpectedBoundaryHash string                         `json:"expected_boundary_hash,omitempty"`
	RecipientType        string                         `json:"recipient_type" enums:"user,department,project_group"`
	RecipientID          string                         `json:"recipient_id"`
	Action               string                         `json:"action" enums:"read,metadata_read,create,insert,update,delete,overwrite,alter_schema,drop"`
	ExpiryMode           string                         `json:"expiry_mode" enums:"at_time,until_revoked"`
	ExpiresAt            *time.Time                     `json:"expires_at"`
	Reason               string                         `json:"reason"`
}

// Create godoc
// @Summary 显式签发独立数据授权 | Issue explicit independent data access
// @Description Git read 可指定 version_scope=current（默认）或 history（含当前及该路径历史）。 | Git read accepts version_scope=current (default) or history (current and historical versions of this path).
// @Description 当前 Tenant User 需授予功能和目标引擎管理范围。精确 DataItem 提交指纹及预期边界摘要，System 独立读取 Meta 完整边界并按已接入 profile 核验；支持持续节点授权的引擎（含 Iceberg REST）显式提交 node_recursive，不带指纹或摘要。整引擎使用经 Meta 核验的递归根路径。节点在期限内覆盖当前及以后新识别项；非递归只覆盖直属项。两种目标互斥，无需企业 Catalog 编目 | Current Tenant User needs Grant creation permission and target engine management scope. Exact DataItems carry fingerprint and expected boundary hash, independently verified from complete Meta facts for admitted profiles. Supported node scopes, including Iceberg REST namespaces, carry explicit node_recursive without item fingerprint/hash. Entire-engine scope uses the Meta-verified recursive root. Covers current and future identified items during validity; nonrecursive scopes cover direct DataItems only. The variants are mutually exclusive and require no enterprise Catalog curation
// @Description 同命令同操作者同参数重试仅恢复原签发及撤销事实，不续期或恢复读取。不同参数 409；成功不替代消费侧功能权限、当前主体和安全策略 | Identical command, operator and parameters recover issuance and revocation history without renewal or restored access. Changed parameters return 409; success does not replace consumer permissions, current identity or security policy
// @Description 同目标、接收方和动作已有有效授权时，新命令返回 409 engine_access_grant_relation_exists，不重复发放或静默变更期限；包括业务批准来源 | A new command returns 409 engine_access_grant_relation_exists when the same target, recipient and action already have active access, including business-approved Grants. No duplicate issuance or silent validity change
// @Description PostgreSQL / MySQL 关系表写入另需 system.engine_access_grant.approve。整引擎或命名空间用 node_recursive=true，精确表绑定当前物理身份。个人、部门和项目组均可办理。create 仅限父范围。仅签发 drop 时必须确认 confirm_drop_grant=true，含他人创建的表，不替代执行确认。写入不含读取 | Relational writes also require system.engine_access_grant.approve. Use node_recursive=true for engine or namespace. Exact tables bind native identity. Users, departments and project groups are eligible. Only drop requires confirm_drop_grant=true, including tables created by others. Execution requires separate confirmation. Table creation requires parent scope. No implied read.
// @Description NFS create 仅允许同租户个人在已登记 NFS 普通目录下限时直属新建，不含读取、递归或覆盖 | NFS create is limited to an individual in this tenant, a registered NFS directory and a fixed expiry. No read, recursion or overwrite
// @Description 可靠识别的 DataItem 支持 metadata_read（仅查看元数据）；read（读取内容并包含必要元数据）仍按已接入内容 profile 核验。metadata_target 仅支持 metadata_read；节点按插件目录模型办理，Iceberg namespace 逐段提交，精确表仍绑定 UUID。动作必须明确填写，不自动提升 | Reliably identified DataItems support metadata_read; read still requires an admitted content profile. metadata_target permits metadata_read only. Node scopes follow the engine catalog model. Pass each Iceberg namespace segment separately. Exact tables retain their UUID binding. Explicit action is required and never upgraded
// @Description MinIO 整表 Parquet 的精确 read 以 Meta 的整表根、指纹和读边界摘要提交，按格式范围授权同一 DataItem。 | Exact read for a whole MinIO Parquet dataset submits Meta's table root, fingerprint and read boundary hash, granting that same DataItem under its format scope.
// @Tags 源数据授权 | Source Data Grants
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param request body CreateIndependentEngineAccessGrantRequest true "命令、精确数据项或显式节点范围、接收方、动作、期限与原因 | Command, exact DataItem or explicit node scope, recipient, action, expiry and reason"
// @Success 201 {object} engineaccess.SourceGrantView "已提交的签发历史，不是访问凭据 | Committed issuance history, not an access credential"
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.create"]
// @x-addp-conditional-permissions ["system.engine_access_grant.approve"]
// @Router /engines/{id}/access_grants [post]
func (h *EngineAccessGrantHandler) Create(c *gin.Context) {
	actor, engineID, ok := engineAccessActor(c)
	if !ok {
		return
	}
	var request CreateIndependentEngineAccessGrantRequest
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	id, err := uuid.Parse(request.RequestID)
	recipientID, recipientErr := parseIAMDecimalID(request.RecipientID)
	if err != nil || id == uuid.Nil || id.String() != request.RequestID || recipientErr != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	row, err := h.service.CreateIndependentGrant(c.Request.Context(), engineaccess.CreateIndependentGrantInput{
		VersionScope: request.VersionScope, Actor: actor, EngineID: engineID, RequestID: id, CatalogPath: request.CatalogPath, NodeRecursive: request.NodeRecursive,
		ItemFingerprint: request.ItemFingerprint, ExpectedBoundaryHash: request.ExpectedBoundaryHash,
		RecipientType: request.RecipientType, RecipientID: recipientID, Action: request.Action, ConfirmDropGrant: request.ConfirmDropGrant,
		ExpiryMode: request.ExpiryMode, ExpiresAt: request.ExpiresAt, Reason: request.Reason,
		Audit: iamAuditMetadataWithStatus(c, http.StatusCreated)})
	if err != nil {
		respondIndependentGrantError(c, err)
		return
	}
	c.JSON(http.StatusCreated, row)
}

// List godoc
// @Summary 查看当前源数据授权关系 | List current source-data authorization relations
// @Description 选择具体用户时按表展开当前个人、部门及项目组来源；inspection 为不可缓存的源规则观察，不是实际访问许可。其他条件查询直接接收方关系，筛选后计数及分页 | A selected user expands current personal and organization sources per table; inspection is an uncached source-rule observation, not access Allow. Other filters list direct-recipient relations before counting and pagination
// @Description 节点和数据项保持原签发目标；具体账号的 sources 显示当前个人与组织的真实来源及各自撤销编号，不逐项伪造节点签发历史。来源取并集，撤销一个来源不收回其他有效来源 | Nodes and DataItems retain their original targets. A selected account shows current personal/organization source scopes and withdrawal anchors, without fabricated leaf issuance history. Valid sources form a union; withdrawing one preserves the others
// @Description effective_write=true 查询用户对指定目录路径的有效写入动作和全部来源，精确表重新核验 Meta 与数据库身份。空列表表示无匹配授权，不能据此签发连接 | With effective_write=true return effective write actions and all sources for a user and path. Verify Meta and native identity for exact tables. Empty means no matching Grant. This is not a credential.
// @Description 普通列表按原目标、递归选项、接收方和动作聚合未到期、未撤销的记录；长期有效优先，否则显示最晚到期。包含存量重复数量；不是实际访问裁决，不读取源端。需读取权限及当前管理资格 | Groups unexpired, unrevoked Grants by original target, recursion, recipient and action. Until-revoked dominates; otherwise latest expiry. Includes legacy duplicate count; not an effective access verdict and no source IO. Requires read permission and current management qualification
// @Tags 源数据授权 | Source Data Grants
// @Produce json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param effective_write query bool false "仅允许 true，要求 catalog_path 和具体 user | Only true, requires catalog_path and an individual user"
// @Param page query int false "页码，默认 1 | Page, default 1"
// @Param page_size query int false "每页条数，默认 20，最多 100 | Page size, default 20, maximum 100"
// @Param table_search query string false "路径名称的字面量子串，不区分大小写，去掉首尾空白，最多 200 字 | Case-insensitive literal path-name substring, trimmed, up to 200 characters"
// @Param catalog_path query string false "DataItem 或节点 EngineCatalogPath JSON，最多 4096 字节，与 table_search 互斥，须属于本引擎 | DataItem or node EngineCatalogPath JSON, up to 4096 bytes, mutually exclusive with table_search, must belong to this engine"
// @Param recipient_type query string false "接收方类型；仅指定类型时查看该类全部接收方 | Recipient type; type alone selects all recipients of that type" Enums(user,department,project_group)
// @Param recipient_id query string false "接收方编号，规范正整数十进制字符串，必须同时指定 recipient_type | Recipient ID, canonical positive decimal string; requires recipient_type"
// @Success 200 {object} object{data=[]engineaccess.SourceGrantRelation,total=int64,page=int,page_size=int,total_pages=int} "当前关系 | Current relations"
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.read"]
// @Router /engines/{id}/access_grants [get]
func (h *EngineAccessGrantHandler) List(c *gin.Context) {
	h.list(c, false)
}

// History godoc
// @Summary 查看源数据授权历史 | List source-data Grant history
// @Description 表名、接收方类型和编号条件取交集，完整结果筛选后计数及分页；包含已停用接收方的历史授权，不展开组织成员来源 | Table, recipient type and ID filters intersect before counting and pagination; includes inactive-recipient history, not expanded membership sources
// @Description 当前租户用户需读取权限及管理资格；保留所有原签发、到期与撤销事实，包含直接和业务批准，不代表当前可访问 | Current tenant user needs read permission and management qualification. Preserves original issuance, expiry and revocation for direct and business approvals; not current access Allow
// @Tags 源数据授权 | Source Data Grants
// @Produce json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param page query int false "页码，默认 1 | Page, default 1"
// @Param page_size query int false "每页条数，默认 20，最多 100 | Page size, default 20, maximum 100"
// @Param table_search query string false "路径名称的字面量子串，不区分大小写，去掉首尾空白，最多 200 字 | Case-insensitive literal path-name substring, trimmed, up to 200 characters"
// @Param catalog_path query string false "DataItem 或节点 EngineCatalogPath JSON，最多 4096 字节，与 table_search 互斥，须属于本引擎 | DataItem or node EngineCatalogPath JSON, up to 4096 bytes, mutually exclusive with table_search, must belong to this engine"
// @Param recipient_type query string false "接收方类型；仅指定类型时查看该类全部接收方 | Recipient type; type alone selects all recipients of that type" Enums(user,department,project_group)
// @Param recipient_id query string false "接收方编号，规范正整数十进制字符串，必须同时指定 recipient_type | Recipient ID, canonical positive decimal string; requires recipient_type"
// @Success 200 {object} object{data=[]engineaccess.SourceGrantView,total=int64,page=int,page_size=int,total_pages=int} "签发及撤销历史 | Issuance and revocation history"
// @Param state query string false "记录状态，省略为全部；撤销优先于到期，有效不代表实际读取许可 | Record state; omitted means all, revocation precedes expiry, active does not imply effective access" Enums(active,revoked,expired)
// @Failure 400,401,403,404,500 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.read"]
// @Router /engines/{id}/access_grants/history [get]
func (h *EngineAccessGrantHandler) History(c *gin.Context) { h.list(c, true) }

func (h *EngineAccessGrantHandler) list(c *gin.Context, history bool) {
	actor, engineID, ok := engineAccessActor(c)
	if !ok {
		return
	}
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	page, size := 1, 20
	filter := engineaccess.SourceGrantFilter{}
	for key, values := range query {
		if len(values) != 1 {
			err = commonapi.ErrBadRequest
			break
		}
		if key == "effective_write" {
			if history || values[0] != "true" {
				err = commonapi.ErrBadRequest
				break
			}
			filter.EffectiveWrite = true
			continue
		}
		if key == "state" {
			if !history || values[0] == "" {
				err = commonapi.ErrBadRequest
				break
			}
			filter.State = values[0]
			continue
		}
		if key == "table_search" {
			filter.TableSearch = strings.TrimSpace(values[0])
			if filter.TableSearch == "" {
				err = commonapi.ErrBadRequest
				break
			}
			continue
		}
		if key == "recipient_type" {
			filter.RecipientType = values[0]
			if filter.RecipientType == "" {
				err = commonapi.ErrBadRequest
				break
			}
			continue
		}
		if key == "catalog_path" {
			decoder := json.NewDecoder(strings.NewReader(values[0]))
			decoder.DisallowUnknownFields()
			if len(values[0]) > 4096 || decoder.Decode(&filter.CatalogPath) != nil || filter.CatalogPath == nil || decoder.Decode(&struct{}{}) != io.EOF {
				err = commonapi.ErrBadRequest
				break
			}
			continue
		}
		if key == "recipient_id" {
			filter.RecipientID, err = parseIAMDecimalID(values[0])
			if err != nil {
				break
			}
			continue
		}
		if key != "page" && key != "page_size" {
			err = commonapi.ErrBadRequest
			break
		}
		value, parseErr := strconv.Atoi(values[0])
		if parseErr != nil || value <= 0 || strconv.Itoa(value) != values[0] {
			err = commonapi.ErrBadRequest
			break
		}
		if key == "page" {
			page = value
		} else {
			size = value
		}
	}
	if size > 100 || page > int(^uint(0)>>1)/size {
		err = commonapi.ErrBadRequest
	}
	if validationErr := filter.ValidateForEngine(engineID); validationErr != nil {
		err = validationErr
	}
	if err != nil {
		respondIAMError(c, err)
		return
	}
	var rows any
	var total int64
	if history {
		rows, total, err = h.service.ListSourceGrants(c.Request.Context(), actor, engineID, page, size, filter)
	} else {
		rows, total, err = h.service.ListSourceGrantRelations(c.Request.Context(), actor, engineID, page, size, filter)
	}
	if err != nil {
		respondIndependentGrantError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	commonapi.RespondPaginated(c, rows, total, page, size)
}

func respondIndependentGrantError(c *gin.Context, err error) {
	for _, value := range []struct {
		domain  error
		code    string
		message string
		status  int
	}{
		{engineaccess.ErrGrantRelationExists, "engine_access_grant_relation_exists", modulei18n.MsgGrantRelationExists, 409},
		{engineaccess.ErrIndependentGrantConflict, "engine_access_grant_command_conflict", modulei18n.MsgIndependentGrantConflict, 409},
		{engineaccess.ErrIndependentGrantEngineChanged, "engine_access_grant_engine_changed", modulei18n.MsgIndependentGrantEngineChanged, 409},
		{engineaccess.ErrIndependentGrantExpiry, "engine_access_grant_expiry_elapsed", modulei18n.MsgIndependentGrantExpiry, 409},
		{engineaccess.ErrIndependentGrantSourceUnavailable, "engine_access_grant_source_unavailable", modulei18n.MsgIndependentGrantSourceUnavailable, 503},
	} {
		if errors.Is(err, value.domain) {
			c.JSON(value.status, gin.H{"error": commoni18n.T(c, value.message), "error_code": value.code})
			return
		}
	}
	respondIAMError(c, err)
}

// Revoke godoc
// @Summary 收回整条源数据授权关系 | Withdraw a complete source-data authorization relation
// @Description 当前租户用户需管理资格及撤销权限；原子收回定位记录的同目标、同接收方、同动作全部有效 Grant，保留历史与编号集合。同参重试只恢复原结果，不影响后来新授予；个人撤销不删除组织授权、不建立 Deny | Current tenant user needs management qualification and revocation permission. Atomically withdraws all active Grants for the anchor's exact target, recipient and action, preserving history and withdrawn IDs. Identical retry recovers only the original result, not later Grants. Personal withdrawal never deletes organization Grants or creates Deny
// @Tags 源数据授权撤销 | Source Data Grant Revocation
// @Description 自然到期后首次撤销返回 409 engine_access_grant_expired，不写撤销事实；到期前已撤销的同参重试仍须当前资格有效并返回原记录。长期有效仍可撤销，五分钟办理窗口不限制撤销 | First revocation after natural expiry returns 409 engine_access_grant_expired without writing history; retries of an earlier revocation require current qualification and return the original record. Until-revoked Grants remain revocable; the five-minute fulfillment window does not limit revocation
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param request_id path string true "授权签发命令 UUID | Grant issuance command UUID"
// @Param request body RevokeEngineAccessGrantRequest true "撤销原因 | Revocation reason"
// @Success 200 {object} engineaccess.GrantRevocation "不可变撤销事实 | Immutable revocation fact"
// @Failure 400,401,403,404,409,500 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.revoke"]
// @Router /engines/{id}/access_grants/{request_id}/revoke [post]
func (h *EngineAccessGrantHandler) Revoke(c *gin.Context) {
	if rejectTenantIDQuery(c) {
		return
	}
	actor, err := engineDelegationActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engineID, err := parseIAMDecimalID(c.Param("id"))
	if err != nil {
		respondIAMError(c, err)
		return
	}
	id, err := uuid.Parse(c.Param("request_id"))
	var request RevokeEngineAccessGrantRequest
	if err != nil || id == uuid.Nil || id.String() != c.Param("request_id") || commonapi.BindOptionalJSONStrict(c, &request) != nil ||
		strings.TrimSpace(request.Reason) == "" || utf8.RuneCountInString(request.Reason) > 2000 {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	row, err := h.service.RevokeGrant(c.Request.Context(), engineaccess.RevokeGrantInput{Actor: actor, EngineID: engineID,
		RequestID: id, Reason: request.Reason, Audit: iamAuditMetadataWithStatus(c, http.StatusOK)})
	if errors.Is(err, engineaccess.ErrGrantRevocationExpired) {
		c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, modulei18n.MsgGrantRevocationExpired), "error_code": "engine_access_grant_expired"})
		return
	}
	if errors.Is(err, engineaccess.ErrGrantRevocationConflict) {
		c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, modulei18n.MsgGrantRevocationConflict), "error_code": "engine_access_grant_revocation_conflict"})
		return
	}
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.JSON(http.StatusOK, row)
}

// MyCreateDirectories godoc
// @Summary 列出本人获权的新建目录 | List the caller's authorized creation directories
// @Description 仅返回当前账号直接获权且经 Meta 确认的目录，不返回目录内容。候选不代替保存时逐目标核验 | Returns only confirmed directories granted directly to the caller, without contents. Each output still requires current authorization.
// @Tags 源数据授权 | Source Data Grants
// @Produce json
// @Security BearerAuth
// @Success 200 {array} engineaccess.CreateDirectoryCandidate "本人可选目录 | Eligible directories"
// @Failure 400,401,403,500,503 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.data_write.execute"]
// @Router /engine-access/my-create-directories [get]
func (h *EngineAccessGrantHandler) MyCreateDirectories(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if c.Request.URL.RawQuery != "" {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	rows, err := h.service.MyCreateDirectories(c.Request.Context(), sharedauth.CanonicalBearerToken(c.GetHeader("Authorization")))
	if err != nil {
		respondIndependentGrantError(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

// ServiceSources godoc
// @Summary 查看数据项的服务来源授权 | List service grants for a managed table
// @Tags 源数据授权 | Source Data Grants
// @Produce json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param item_id query integer true "数据项 ID | DataItem ID"
// @Success 200 {array} engineaccess.ServiceSourceGrant
// @Failure 400,401,403,404,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.read"]
// @Router /engines/{id}/access_grants/service-sources [get]
func (h *EngineAccessGrantHandler) ServiceSources(c *gin.Context) {
	actor, engine, ok := engineAccessActor(c)
	if !ok {
		return
	}
	item, err := strconv.ParseUint(c.Query("item_id"), 10, 63)
	if err != nil || item == 0 || len(c.Request.URL.Query()) != 1 || len(c.Request.URL.Query()["item_id"]) != 1 {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	rows, err := h.service.ListServiceSources(c.Request.Context(), actor, engine, uint(item))
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, rows)
}

// RevokeServiceSource godoc
// @Summary 只撤销指定服务版本的来源读取授权 | Revoke only one service revision source grant
// @Tags 源数据授权 | Source Data Grants
// @Accept json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param revision path string true "发布版本 | Publication revision"
// @Param request body RevokeEngineAccessGrantRequest true "撤销原因 | Revocation reason"
// @Success 204 "已撤销 | Revoked"
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.revoke"]
// @Router /engines/{id}/access_grants/service-sources/{revision}/revoke [post]
func (h *EngineAccessGrantHandler) RevokeServiceSource(c *gin.Context) {
	actor, engine, ok := engineAccessActor(c)
	if !ok {
		return
	}
	var req RevokeEngineAccessGrantRequest
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &req) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	if err := h.service.RevokeServiceSource(c.Request.Context(), actor, engine, c.Param("revision"), req.Reason); err != nil {
		respondIAMError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
