package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
)

type knowledgeBatchAuthorizer interface {
	Issue(context.Context, iam.IssueKnowledgeInput) (*iam.KnowledgeIssued, error)
	Authorize(context.Context, iam.KnowledgeAccess) (*iam.ExecutionSourceReadObservation, error)
}
type knowledgeBatchHandler struct {
	service knowledgeBatchAuthorizer
	open    func(context.Context, *iam.ExecutionSourceReadObservation) (io.ReadCloser, error)
}

func registerKnowledgeBatchRoutes(api *gin.RouterGroup, runtime *IAMRuntime, service knowledgeBatchAuthorizer) error {
	if service == nil {
		return errors.New("Knowledge authorization service required")
	}
	h := knowledgeBatchHandler{service, openKnowledgeDocument}
	issue, consume, err := exactSourceAuthorizationHandlers(api, runtime, "addp-knowledge", h.Issue, h.Access, "knowledge.library.update", "meta.catalog.read", "manager.data_item.read")
	if err != nil {
		return err
	}
	api.POST("/auth/execution-authorizations/knowledge-batches", issue...)
	api.POST("/execution-authorizations/:id/knowledge-document-accesses", consume...)
	return nil
}

type KnowledgeBatchIssueRequest struct {
	ExecutionID string `json:"execution_id"`
	ExpiresIn   int64  `json:"expires_in,omitempty"`
}

// @Summary 签发知识库批次执行授权 | Issue Knowledge batch execution authorization
// @Description 当前第一方用户确认待执行的文档清单，逐项核验读取权限 | Check each source of the first-party user's pending document batch
// @Tags 执行授权 | Execution Authorization
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body KnowledgeBatchIssueRequest true "待执行批次 | Pending execution"
// @Success 201 {object} iam.KnowledgeIssued "限时授权引用 | Expiring authorization reference"
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse "签发失败 | Issuance failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["knowledge.library.update","meta.catalog.read","manager.data_item.read"]
// @Router /auth/execution-authorizations/knowledge-batches [post]
func (h knowledgeBatchHandler) Issue(c *gin.Context) {
	var req KnowledgeBatchIssueRequest
	if bindManagerFileRequest(c, &req, "execution_id", "expires_in") != nil || req.ExpiresIn < 0 || req.ExpiresIn > 3600 {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	id, err := parseCanonicalExecutionUUID(req.ExecutionID)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	_, tenant, err := iamTenantUserActor(c)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	out, err := h.service.Issue(c.Request.Context(), iam.IssueKnowledgeInput{SourceAccessToken: sharedauth.CanonicalBearerToken(c.GetHeader("Authorization")), ExecutionID: id, ExpiresIn: time.Duration(req.ExpiresIn) * time.Second, Audit: iamAuditMetadataWithStatus(c, 201)})
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	if out == nil || out.ExecutionID != req.ExecutionID || out.ID <= 0 || out.TenantID != int64(tenant) || out.Audience != execution.AudienceKnowledge || !out.ExpiresAt.After(time.Now()) || !authorizationfacts.ValidItemFingerprint(out.ConfigDigest) {
		respondExecutionAuthorizationError(c, commonapi.ErrForbidden)
		return
	}
	c.JSON(http.StatusCreated, out)
}

type KnowledgeAccessRequest struct {
	ExecutionID  string `json:"execution_id"`
	Attempt      int    `json:"attempt"`
	LeaseToken   string `json:"lease_token"`
	BatchID      string `json:"batch_id"`
	LibraryID    int64  `json:"library_id"`
	ItemID       int64  `json:"item_id"`
	SourceDigest string `json:"source_digest"`
	Operation    string `json:"operation" enums:"check,read,verify"`
}

// @Summary 复核或读取批次内的一份文档 | Check or read one confirmed Knowledge document
// @Description 限 addp-knowledge 当前租约。check 不开流，verify 核验原件摘要，read 仅返回核验后的原件 | Active Knowledge lease only. Check opens no source. Verify checks current bytes. Read delivers only verified bytes.
// @Tags 执行授权 | Execution Authorization
// @Accept json
// @Produce octet-stream,json
// @Security BearerAuth
// @Param id path string true "授权引用 | Authorization ID"
// @Param request body KnowledgeAccessRequest true "当前租约及清单项 | Active lease and exact item"
// @Success 200 {file} binary "核验后的原件 | Verified document"
// @Success 204 "核验成功 | Check passed"
// @Failure 400,401,403,409,413,500,503 {object} IAMErrorResponse "取件失败 | Document access failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /execution-authorizations/{id}/knowledge-document-accesses [post]
func (h knowledgeBatchHandler) Access(c *gin.Context) {
	var req KnowledgeAccessRequest
	id, err := parseCanonicalIAMInt64(c.Param("id"))
	if err != nil || bindManagerFileRequest(c, &req, "execution_id", "attempt", "lease_token", "batch_id", "library_id", "item_id", "source_digest", "operation") != nil || req.LibraryID <= 0 || req.ItemID <= 0 || req.Attempt != 1 || !authorizationfacts.ValidItemFingerprint(req.SourceDigest) || (req.Operation != "check" && req.Operation != "read" && req.Operation != "verify") {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	job, e1 := parseCanonicalExecutionUUID(req.ExecutionID)
	lease, e2 := parseCanonicalExecutionUUID(req.LeaseToken)
	_, e3 := parseCanonicalExecutionUUID(req.BatchID)
	if e1 != nil || e2 != nil || e3 != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	actor, tenant, typ, err := iamTenantActor(c)
	current, ok := middleware.IAMAuthContextFromGin(c)
	if err != nil || !ok || typ != string(iam.PrincipalTypeServicePrincipal) || current.Token.Type != middleware.IAMTokenTypeServiceAccess || current.Delegation != nil || current.Client.ClientID == nil || *current.Client.ClientID != "addp-knowledge" {
		respondExecutionAuthorizationError(c, commonapi.ErrForbidden)
		return
	}
	status := http.StatusNoContent
	if req.Operation == "read" {
		status = http.StatusOK
	}
	in := iam.KnowledgeAccess{AuthorizationID: id, ExecutionID: job, Attempt: req.Attempt, LeaseToken: lease, BatchID: req.BatchID, LibraryID: req.LibraryID, ItemID: req.ItemID, SourceDigest: req.SourceDigest, ServicePrincipalID: int64(actor), ServiceClientID: *current.Client.ClientID, TenantID: int64(tenant), Audit: iamAuditMetadataWithStatus(c, status)}
	body, err := h.document(c.Request.Context(), in, req.Operation)
	if err != nil {
		if errors.Is(err, errKnowledgeSize) {
			respondKnowledgeSourceResultTooLarge(c)
			return
		}
		if errors.Is(err, errKnowledgeRead) {
			respondKnowledgeSourceUnavailable(c)
			return
		}
		respondExecutionAuthorizationError(c, err)
		return
	}
	if status == http.StatusNoContent {
		c.Status(status)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	writeKnowledgeDocument(c, "application/octet-stream", body)
}

var errKnowledgeSize = errors.New("Knowledge document too large")
var errKnowledgeRead = errors.New("Knowledge source unavailable")

func openKnowledgeDocument(ctx context.Context, o *iam.ExecutionSourceReadObservation) (io.ReadCloser, error) {
	target, err := o.Document.Target()
	if err != nil || o.Engine == nil || target.EngineID != o.Engine.ID {
		return nil, commonapi.ErrForbidden
	}
	registered, err := plugin.Get(o.Engine.EngineType)
	if err != nil {
		return nil, err
	}
	reader, ok := registered.(plugin.ContentReadableProvider)
	if !ok {
		return nil, commonapi.ErrForbidden
	}
	return reader.OpenContent(ctx, plugin.ConnectionInfo(o.Engine.ConnectionInfo), target, plugin.ReadOptions{})
}

func (h knowledgeBatchHandler) document(ctx context.Context, in iam.KnowledgeAccess, op string) ([]byte, error) {
	observe := func() (*iam.ExecutionSourceReadObservation, error) {
		o, err := h.service.Authorize(ctx, in)
		if err != nil {
			return nil, err
		}
		if o == nil || o.Document == nil || o.Document.ItemID != in.ItemID || o.Document.SourceDigest != in.SourceDigest {
			return nil, commonapi.ErrForbidden
		}
		return o, ctx.Err()
	}
	switch op {
	case "check":
		in.Phase = "check"
	case "read", "verify":
		in.Phase = "open"
	default:
		return nil, commonapi.ErrBadRequest
	}
	first, err := observe()
	if err != nil || op == "check" {
		return nil, err
	}
	stream, err := h.open(ctx, first)
	if err != nil || stream == nil {
		return nil, errKnowledgeRead
	}
	body, err := io.ReadAll(io.LimitReader(stream, knowledgeSourceStreamMaxBytes+1))
	closeErr := stream.Close()
	if err != nil || closeErr != nil {
		return nil, errKnowledgeRead
	}
	if int64(len(body)) > knowledgeSourceStreamMaxBytes {
		return nil, errKnowledgeSize
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != in.SourceDigest {
		return nil, commonapi.ErrConflict
	}
	in.Phase = "verify"
	if op == "read" {
		in.Phase = "deliver"
	}
	last, err := observe()
	if err != nil {
		return nil, err
	}
	if *last.Document != *first.Document {
		return nil, commonapi.ErrConflict
	}
	if op == "verify" {
		return nil, nil
	}
	return body, nil
}
