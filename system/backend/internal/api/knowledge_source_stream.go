package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	sharedauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/resourcetree"
	sysi18n "github.com/addp/system/i18n"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
)

const knowledgeSourceStreamMaxBytes int64 = 64 << 20

const knowledgeSourceAuthorizationRequiredCode = "source_authorization_required"

const knowledgeSourceUnavailableCode = "source_unavailable"

const knowledgeSourceResultTooLargeCode = "result_too_large"

type knowledgeSourceStreamReader interface {
	ObserveCurrentSourceRead(ctx context.Context, credential string, request engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error)
}

type KnowledgeSourceStreamHandler struct {
	observe  knowledgeSourceStreamReader
	engines  *service.EngineService
	maxBytes int64
}

func RegisterKnowledgeSourceStreamRoutes(api *gin.RouterGroup, runtime *IAMRuntime, handler *KnowledgeSourceStreamHandler) error {
	if api == nil || runtime == nil || runtime.Authentication == nil || runtime.UserAccessCredential == nil || handler == nil || handler.observe == nil || handler.engines == nil {
		return errors.New("knowledge source stream dependencies required")
	}
	tenant, err := middleware.NewIAMContextGuard("tenant")
	if err != nil {
		return err
	}
	// Knowledge can run without the Manager module. Catalog visibility is the
	// prerequisite for this endpoint, while the actual source Grant remains
	// enforced by ObserveCurrentSourceRead below.
	permission, err := middleware.NewIAMPermissionGuard(engineaccess.MetaCatalogReadPermission)
	if err != nil {
		return err
	}
	api.GET("/knowledge/source-stream", runtime.Authentication, runtime.UserAccessCredential, tenant, permission, handler.Stream)
	api.HEAD("/knowledge/source-stream", runtime.Authentication, runtime.UserAccessCredential, tenant, permission, handler.Check)
	return nil
}

// resolveKnowledgeSourceTarget validates the locator and returns the canonical
// EngineCatalogPath used by both the content stream and the authorization-only
// probe. Keeping this boundary shared prevents the probe from accepting a
// broader path grammar than the actual source read.
func resolveKnowledgeSourceTarget(c *gin.Context) (plugin.EngineCatalogPath, bool) {
	locatorValue := strings.TrimSpace(c.Query("locator"))
	storageRef := strings.TrimSpace(c.Query("storage_ref"))
	if locatorValue == "" || storageRef == "" || c.Request.URL.RawQuery == "" {
		respondIAMError(c, commonapi.ErrBadRequest)
		return plugin.EngineCatalogPath{}, false
	}
	locator, err := resourcetree.ParseURI(locatorValue)
	if err != nil || locator == nil || locator.EngineID == 0 || len(locator.Path) == 0 {
		respondIAMError(c, commonapi.ErrBadRequest)
		return plugin.EngineCatalogPath{}, false
	}
	if strings.Trim(strings.Join(locator.Path, "/"), "/") != strings.Trim(storageRef, "/") {
		respondIAMError(c, commonapi.ErrForbidden)
		return plugin.EngineCatalogPath{}, false
	}
	var target plugin.EngineCatalogPath
	if locator.CatalogPath != nil {
		target = *locator.CatalogPath
		if target.EngineID != locator.EngineID || target.Version != plugin.EngineCatalogPathVersion || len(target.Segments) == 0 || target.StringPath() != strings.Trim(storageRef, "/") {
			respondIAMError(c, commonapi.ErrForbidden)
			return plugin.EngineCatalogPath{}, false
		}
		last := target.Segments[len(target.Segments)-1]
		if last.Kind != plugin.EngineCatalogKindFile && last.Kind != plugin.EngineCatalogKindObject {
			respondIAMError(c, commonapi.ErrForbidden)
			return plugin.EngineCatalogPath{}, false
		}
	} else {
		switch locator.Type {
		case resourcetree.TypeObject:
			bucket, objectPath, splitErr := plugin.SplitObjectRefPath(storageRef)
			if splitErr != nil {
				respondIAMError(c, commonapi.ErrBadRequest)
				return plugin.EngineCatalogPath{}, false
			}
			target = plugin.ObjectItemPath(locator.EngineID, bucket, objectPath)
		case resourcetree.TypeFile:
			target = plugin.FileItemPath(locator.EngineID, storageRef)
		default:
			respondIAMError(c, commonapi.ErrForbidden)
			return plugin.EngineCatalogPath{}, false
		}
	}
	return target, true
}

func knowledgeSourceCredential(c *gin.Context) (string, bool) {
	credential := sharedauth.CanonicalBearerToken(c.GetHeader("Authorization"))
	if credential == "" {
		respondIAMError(c, commonapi.ErrUnauthorized)
		return "", false
	}
	return credential, true
}

func (h *KnowledgeSourceStreamHandler) checkEngine(c *gin.Context, target plugin.EngineCatalogPath) (plugin.ContentReadableProvider, plugin.ConnectionInfo, bool) {
	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return nil, nil, false
	}
	engine, err := h.engines.GetForConnection(target.EngineID, tenantID)
	if err != nil || engine == nil || engine.LifecycleState != models.EngineLifecycleActive {
		respondIAMError(c, commonapi.ErrForbidden)
		return nil, nil, false
	}
	registered, err := plugin.Get(engine.EngineType)
	if err != nil {
		respondIAMError(c, commonapi.ErrForbidden)
		return nil, nil, false
	}
	reader, ok := registered.(plugin.ContentReadableProvider)
	if !ok {
		respondIAMError(c, commonapi.ErrForbidden)
		return nil, nil, false
	}
	return reader, plugin.ConnectionInfo(engine.ConnectionInfo), true
}

// Check observes current source authorization and optional Git tree facts without
// reading original bytes. Knowledge uses this before delivering indexed
// passages, so a denied source can be surfaced as a read-access request while
// avoiding repeated source reads during library search.
func (h *KnowledgeSourceStreamHandler) Check(c *gin.Context) {
	target, ok := resolveKnowledgeSourceTarget(c)
	if !ok {
		return
	}
	credential, ok := knowledgeSourceCredential(c)
	if !ok {
		return
	}
	if _, err := h.observe.ObserveCurrentSourceRead(c.Request.Context(), credential, engineaccess.SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{target}}); err != nil {
		respondKnowledgeSourceStreamObservationError(c, err)
		return
	}
	reader, connection, ok := h.checkEngine(c, target)
	if !ok {
		return
	}
	// Only a typed, authorized Git file can request a provider version.
	var blob string
	var versionErr error
	if c.GetHeader("X-ADDP-Git-Blob") == "check" {
		if !authorizationfacts.IsGitFileTarget(target) {
			respondIAMError(c, commonapi.ErrBadRequest)
			return
		}
		blob, versionErr = knowledgeGitBlob(c.Request.Context(), reader, connection, target)
	}
	// Close the revoke-between-check-and-use window for the caller's next
	// operation. Never disclose a version if access was withdrawn during
	// the provider lookup.
	if _, err := h.observe.ObserveCurrentSourceRead(c.Request.Context(), credential, engineaccess.SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{target}}); err != nil {
		respondKnowledgeSourceStreamObservationError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	if versionErr != nil {
		if plugin.IsEngineCatalogErrorKind(versionErr, plugin.EngineCatalogErrorNotFound) {
			c.Header("X-ADDP-Error-Code", "source_version_changed")
			c.Status(http.StatusConflict)
		} else {
			respondKnowledgeSourceUnavailable(c)
		}
		return
	}
	if blob != "" {
		c.Header("X-ADDP-Git-Blob", blob)
	}
	c.Status(http.StatusNoContent)
}

// The Git catalog resolves the typed ref to one commit before listing its
// tree. Never return sibling facts or use ResolvePath (it downloads the file).
func knowledgeGitBlob(ctx context.Context, reader plugin.ContentReadableProvider, connection plugin.ConnectionInfo, target plugin.EngineCatalogPath) (string, error) {
	provider, ok := reader.(plugin.EngineCatalogProvider)
	if !ok || provider.Type() != "git" || !authorizationfacts.IsGitFileTarget(target) {
		return "", errors.New("Git catalog unavailable")
	}
	parent := target
	parent.Segments = target.Segments[:len(target.Segments)-1]
	entries, err := provider.ListChildren(ctx, connection, parent, plugin.ListOptions{})
	if err != nil {
		return "", err
	}
	var blob string
	for _, entry := range entries {
		if entry.Path.EngineID != target.EngineID || entry.Path.Version != target.Version || !slices.Equal(entry.Path.Segments, target.Segments) {
			continue
		}
		if blob != "" || entry.Role != plugin.EngineCatalogRoleLeaf || entry.Storage == nil ||
			!(plugin.EngineCatalogSegment{Term: "ref", Kind: "commit", Name: entry.Storage.ETag}).ValidGitRef() {
			return "", errors.New("invalid Git file version")
		}
		blob = entry.Storage.ETag
	}
	if blob == "" {
		return "", plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, errors.New("Git file missing"))
	}
	return blob, nil
}

// Stream reads a single protected object or file after the same current-source
// authorization observation used by Manager. It never accepts engine
// credentials from the caller and fails closed for unsupported resource kinds.
// A catalog_path query parameter may carry a base64url-encoded EngineCatalogPath
// for providers whose flat ResourceLocator path cannot preserve segment kinds.
func (h *KnowledgeSourceStreamHandler) Stream(c *gin.Context) {
	target, ok := resolveKnowledgeSourceTarget(c)
	if !ok {
		return
	}
	credential, ok := knowledgeSourceCredential(c)
	if !ok {
		return
	}
	if _, err := h.observe.ObserveCurrentSourceRead(c.Request.Context(), credential, engineaccess.SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{target}}); err != nil {
		respondKnowledgeSourceStreamObservationError(c, err)
		return
	}
	reader, connection, ok := h.checkEngine(c, target)
	if !ok {
		return
	}
	// Recheck immediately before opening the provider stream. The first
	// observation authorizes the locator, while this second observation closes
	// the revoke-between-check-and-use window at the actual content boundary.
	if _, err := h.observe.ObserveCurrentSourceRead(c.Request.Context(), credential, engineaccess.SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{target}}); err != nil {
		respondKnowledgeSourceStreamObservationError(c, err)
		return
	}
	stream, err := reader.OpenContent(c.Request.Context(), connection, target, plugin.ReadOptions{})
	if err != nil {
		respondKnowledgeSourceUnavailable(c)
		return
	}
	defer stream.Close()
	content, err := io.ReadAll(io.LimitReader(stream, h.limit()+1))
	if err != nil {
		respondKnowledgeSourceUnavailable(c)
		return
	}
	if int64(len(content)) > h.limit() {
		respondKnowledgeSourceResultTooLarge(c)
		return
	}
	c.Header("Content-Disposition", "inline")
	writeKnowledgeDocument(c, http.DetectContentType(content), content)
}

// Knowledge checks the complete length before consuming protected bytes.
// Set it only after authorization and all applicable size and digest checks.
func writeKnowledgeDocument(c *gin.Context, contentType string, body []byte) {
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Length", strconv.Itoa(len(body)))
	c.Data(http.StatusOK, contentType, body)
}

// respondKnowledgeSourceStreamObservationError preserves the stable error code
// used by Knowledge to offer a source-read request. A forbidden observation
// means the caller can see the catalog item but the current source grant does
// not cover it. Other failures retain System's normal error mapping and never
// expose a request action as a substitute for an unavailable control plane.
func respondKnowledgeSourceStreamObservationError(c *gin.Context, err error) {
	if !errors.Is(err, commonapi.ErrForbidden) {
		respondIAMError(c, err)
		return
	}
	code := knowledgeSourceAuthorizationRequiredCode
	c.Header("X-ADDP-Error-Code", code)
	c.JSON(http.StatusForbidden, IAMErrorResponse{
		Error:     commoni18n.T(c, commoni18n.MsgForbidden),
		ErrorCode: &code,
	})
}

// respondKnowledgeSourceUnavailable distinguishes a provider or content-read
// failure from a current-user source grant denial. Callers must keep the
// stable source_authorization_required 403 response for the latter so the
// Knowledge UI can offer a read-access request only when that action is valid.
func respondKnowledgeSourceUnavailable(c *gin.Context) {
	code := knowledgeSourceUnavailableCode
	c.JSON(http.StatusServiceUnavailable, IAMErrorResponse{
		Error:     commoni18n.T(c, sysi18n.MsgEngineCatalogEngineUnavailable),
		ErrorCode: &code,
	})
}

// respondKnowledgeSourceResultTooLarge reuses ADDP's stable result_too_large
// contract for a source body that exceeds the bounded stream response. The
// source is available, but this endpoint deliberately refuses to return a
// partial document.
func respondKnowledgeSourceResultTooLarge(c *gin.Context) {
	code := knowledgeSourceResultTooLargeCode
	c.JSON(http.StatusRequestEntityTooLarge, IAMErrorResponse{
		Error:     commoni18n.T(c, sysi18n.MsgKnowledgeSourceTooLarge),
		ErrorCode: &code,
	})
}

func (h *KnowledgeSourceStreamHandler) limit() int64 {
	if h.maxBytes > 0 {
		return h.maxBytes
	}
	return knowledgeSourceStreamMaxBytes
}
