package api

import (
	"encoding/binary"
	"math"
	"net/http"

	commoninference "github.com/addp/common/inference"
	"github.com/addp/inference/internal/modelpackage"
	"github.com/gin-gonic/gin"
)

type SemanticWindowRequest struct {
	Execution commoninference.SemanticExecution `json:"execution"`
	Width     int                               `json:"width"`
	Height    int                               `json:"height"`
	RGB       []byte                            `json:"rgb" swaggertype:"string" format:"byte"`
}

type SemanticResponse struct {
	Model  modelpackage.ModelInfo `json:"model"`
	Scores []byte                 `json:"scores,omitempty" swaggertype:"string" format:"byte"`
}

// ResolveSemanticProfile godoc
// @Summary 解析语义分割档案 | Resolve a semantic segmentation profile
// @Tags Inference Runtime
// @Accept json
// @Produce json
// @Param request body commoninference.ResolveProfileRequest true "请求 | Request"
// @Success 200 {object} commoninference.ResolveProfileResponse
// @Failure 400,403,409,503 {object} commoninference.ErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.semantic_profile.read"]
// @Router /internal/semantic/profiles/resolve [post]
func (h *Handler) ResolveSemanticProfile(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var input commoninference.ResolveProfileRequest
	if !bind(c, &input) {
		return
	}
	enforceTenant(c, &input.TenantID)
	if c.IsAborted() {
		return
	}
	if input.Operation != commoninference.OperationSemanticSegment || input.Modality != commoninference.ModalityImage {
		invalidRequest(c)
		return
	}
	result, err := h.runtime.ResolveProfile(c.Request.Context(), input)
	respond(c, result, err)
}

// SemanticCheck godoc
// @Summary 核验分割执行与模型 | Check segmentation execution and model
// @Tags Inference Runtime
// @Accept json
// @Produce json
// @Param request body commoninference.SemanticExecution true "请求 | Request"
// @Success 200 {object} SemanticResponse
// @Failure 400,403,409,503 {object} commoninference.ErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.semantic_segment.execute"]
// @Router /internal/semantic/check [post]
func (h *Handler) SemanticCheck(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var input commoninference.SemanticExecution
	if !bind(c, &input) {
		return
	}
	h.runSemantic(c, input, nil)
}

// SemanticWindow godoc
// @Summary 计算授权影像窗口 | Predict an authorized RGB window
// @Description scores 按平面存放小端 float32 前景概率，仅实例任务追加标记概率。 | Planar little-endian float32 foreground probabilities, followed by marker probabilities for instance workflows only.
// @Tags Inference Runtime
// @Accept json
// @Produce json
// @Param request body SemanticWindowRequest true "请求 | Request"
// @Success 200 {object} SemanticResponse
// @Failure 400,403,409,503 {object} commoninference.ErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.semantic_segment.execute"]
// @Router /internal/semantic/window [post]
func (h *Handler) SemanticWindow(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, (4<<20)+4096)
	var input SemanticWindowRequest
	if !bind(c, &input) {
		return
	}
	h.runSemantic(c, input.Execution, &modelpackage.Window{Width: input.Width, Height: input.Height, RGB: input.RGB})
}

func (h *Handler) runSemantic(c *gin.Context, execution commoninference.SemanticExecution, window *modelpackage.Window) {
	c.Header("Cache-Control", "no-store")
	enforceTenant(c, &execution.TenantID)
	if c.IsAborted() {
		return
	}
	info, scores, err := h.runtime.SemanticWindow(c.Request.Context(), execution, window)
	if err != nil {
		respond(c, nil, err)
		return
	}
	result := SemanticResponse{Model: info, Scores: make([]byte, 4*len(scores))}
	for i, score := range scores {
		binary.LittleEndian.PutUint32(result.Scores[4*i:], math.Float32bits(score))
	}
	respond(c, result, nil)
}

type DetectionResponse struct {
	Model modelpackage.DetectionInfo `json:"model"`
	Boxes []modelpackage.Box         `json:"boxes"`
}

// ResolveDetectionProfile godoc
// @Summary 解析旋转目标检测档案 | Resolve an oriented detection profile
// @Tags Inference Runtime
// @Accept json
// @Produce json
// @Param request body commoninference.ResolveProfileRequest true "请求 | Request"
// @Success 200 {object} commoninference.ResolveProfileResponse
// @Failure 400,403,409,503 {object} commoninference.ErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.detection_profile.read"]
// @Router /internal/detection/profiles/resolve [post]
func (h *Handler) ResolveDetectionProfile(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var input commoninference.ResolveProfileRequest
	if !bind(c, &input) {
		return
	}
	enforceTenant(c, &input.TenantID)
	if c.IsAborted() {
		return
	}
	if input.Operation != commoninference.OperationOrientedDetection || input.Modality != commoninference.ModalityImage {
		invalidRequest(c)
		return
	}
	result, err := h.runtime.ResolveProfile(c.Request.Context(), input)
	respond(c, result, err)
}

// DetectionCheck godoc
// @Summary 核验旋转目标检测执行与模型 | Check detection execution and model
// @Tags Inference Runtime
// @Accept json
// @Produce json
// @Param request body commoninference.SemanticExecution true "请求 | Request"
// @Success 200 {object} DetectionResponse
// @Failure 400,403,409,503 {object} commoninference.ErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.oriented_detection.execute"]
// @Router /internal/detection/check [post]
func (h *Handler) DetectionCheck(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var input commoninference.SemanticExecution
	if !bind(c, &input) {
		return
	}
	h.runDetection(c, input, nil)
}

// DetectionWindow godoc
// @Summary 检测授权影像窗口中的旋转目标 | Detect objects in an authorized RGB window
// @Description 返回窗口像素坐标的中心、宽高、顺时针弧度角、类别和分数。 | Returns centers and dimensions in window pixels, clockwise radians, labels and scores.
// @Tags Inference Runtime
// @Accept json
// @Produce json
// @Param request body SemanticWindowRequest true "请求 | Request"
// @Success 200 {object} DetectionResponse
// @Failure 400,403,409,503 {object} commoninference.ErrorResponse
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.oriented_detection.execute"]
// @Router /internal/detection/window [post]
func (h *Handler) DetectionWindow(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, (4<<20)+4096)
	var input SemanticWindowRequest
	if !bind(c, &input) {
		return
	}
	h.runDetection(c, input.Execution, &modelpackage.Window{Width: input.Width, Height: input.Height, RGB: input.RGB})
}

func (h *Handler) runDetection(c *gin.Context, execution commoninference.SemanticExecution, window *modelpackage.Window) {
	c.Header("Cache-Control", "no-store")
	enforceTenant(c, &execution.TenantID)
	if c.IsAborted() {
		return
	}
	info, boxes, err := h.runtime.DetectionWindow(c.Request.Context(), execution, window)
	if err != nil {
		respond(c, nil, err)
		return
	}
	respond(c, DetectionResponse{Model: info, Boxes: boxes}, nil)
}
