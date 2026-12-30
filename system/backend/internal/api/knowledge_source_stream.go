package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/common/resourcetree"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
)

const knowledgeSourceStreamMaxBytes int64 = 64 << 20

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
	permission, err := middleware.NewIAMPermissionGuard(engineaccess.ManagerPreviewReadPermission)
	if err != nil {
		return err
	}
	api.GET("/knowledge/source-stream", runtime.Authentication, runtime.UserAccessCredential, tenant, permission, handler.Stream)
	return nil
}

// Stream reads a single protected object or file after the same current-source
// authorization observation used by Manager. It never accepts engine
// credentials from the caller and fails closed for unsupported resource kinds.
// A catalog_path query parameter may carry a base64url-encoded EngineCatalogPath
// for providers whose flat ResourceLocator path cannot preserve segment kinds.
func (h *KnowledgeSourceStreamHandler) Stream(c *gin.Context) {
	locatorValue := strings.TrimSpace(c.Query("locator"))
	storageRef := strings.TrimSpace(c.Query("storage_ref"))
	if locatorValue == "" || storageRef == "" || c.Request.URL.RawQuery == "" {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	locator, err := resourcetree.ParseURI(locatorValue)
	if err != nil || locator == nil || locator.EngineID == 0 || len(locator.Path) == 0 {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	if strings.Trim(strings.Join(locator.Path, "/"), "/") != strings.Trim(storageRef, "/") {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	var target plugin.EngineCatalogPath
	if locator.CatalogPath != nil {
		target = *locator.CatalogPath
		if target.EngineID != locator.EngineID || target.Version != plugin.EngineCatalogPathVersion || len(target.Segments) == 0 || target.StringPath() != strings.Trim(storageRef, "/") {
			respondIAMError(c, commonapi.ErrForbidden)
			return
		}
		last := target.Segments[len(target.Segments)-1]
		if last.Kind != plugin.EngineCatalogKindFile && last.Kind != plugin.EngineCatalogKindObject {
			respondIAMError(c, commonapi.ErrForbidden)
			return
		}
	} else {
		switch locator.Type {
		case resourcetree.TypeObject:
			bucket, objectPath, splitErr := plugin.SplitObjectRefPath(storageRef)
			if splitErr != nil {
				respondIAMError(c, commonapi.ErrBadRequest)
				return
			}
			target = plugin.ObjectItemPath(locator.EngineID, bucket, objectPath)
		case resourcetree.TypeFile:
			target = plugin.FileItemPath(locator.EngineID, storageRef)
		default:
			respondIAMError(c, commonapi.ErrForbidden)
			return
		}
	}
	credential := sharedauth.CanonicalBearerToken(c.GetHeader("Authorization"))
	if credential == "" {
		respondIAMError(c, commonapi.ErrUnauthorized)
		return
	}
	if _, err := h.observe.ObserveCurrentSourceRead(c.Request.Context(), credential, engineaccess.SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{target}}); err != nil {
		respondIAMError(c, err)
		return
	}
	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engine, err := h.engines.GetForConnection(locator.EngineID, tenantID)
	if err != nil || engine == nil || engine.LifecycleState != models.EngineLifecycleActive {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	registered, err := plugin.Get(engine.EngineType)
	if err != nil {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	reader, ok := registered.(plugin.ContentReadableProvider)
	if !ok {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	// Recheck immediately before opening the provider stream. The first
	// observation authorizes the locator, while this second observation closes
	// the revoke-between-check-and-use window at the actual content boundary.
	if _, err := h.observe.ObserveCurrentSourceRead(c.Request.Context(), credential, engineaccess.SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{target}}); err != nil {
		respondIAMError(c, err)
		return
	}
	stream, err := reader.OpenContent(c.Request.Context(), plugin.ConnectionInfo(engine.ConnectionInfo), target, plugin.ReadOptions{})
	if err != nil {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	defer stream.Close()
	content, err := io.ReadAll(io.LimitReader(stream, h.limit()+1))
	if err != nil {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	if int64(len(content)) > h.limit() {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", "inline")
	c.Data(http.StatusOK, http.DetectContentType(content), content)
}

func (h *KnowledgeSourceStreamHandler) limit() int64 {
	if h.maxBytes > 0 {
		return h.maxBytes
	}
	return knowledgeSourceStreamMaxBytes
}
