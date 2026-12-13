package objectcontent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/addp/common/contentio"
	commondataitem "github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	_ "github.com/addp/common/format/builtin"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/common/logger"
	"github.com/addp/common/spatial"
	"github.com/addp/manager/internal/models"
)

// ObjectContentRequest 描述对象内容的上下文信息。
type ObjectContentRequest struct {
	EngineType  string
	Locator     string
	Bucket      string
	Path        string // 目录路径（以 / 结尾），不含文件名
	Name        string // 文件名
	Format      string
	Extension   string
	ContentType string
	Size        int64
	Attributes  map[string]interface{}
	PreviewURL  string
}

type vectorTileContentHandler struct{ baseContentHandler }

func (h *vectorTileContentHandler) Handle(_ context.Context, req *ObjectContentRequest, _ ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	metadata := buildPreviewMetadata(req, 0)
	metadata["render_source"] = "business_pmtiles"
	metadata["tile_url_template"] = strings.TrimSpace(req.PreviewURL)
	metadata["locator"] = strings.TrimSpace(req.Locator)
	if info := commonJSON.Section(req.Attributes, "format_info.pmtiles"); len(info) > 0 {
		for _, key := range []string{"min_zoom", "max_zoom", "tile_entries_count", "tile_contents_count"} {
			if value, ok := info[key]; ok {
				metadata[key] = value
			}
		}
	}
	if spatial := commonJSON.Section(req.Attributes, "capabilities.spatial"); len(spatial) > 0 {
		for _, key := range []string{"extent", "extent_srid", "srid", "crs_ref"} {
			if value, ok := spatial[key]; ok {
				metadata[key] = value
			}
		}
	}
	content := &models.ObjectPreviewContent{Kind: models.ObjectPreviewKindVectorTile, PreviewMaterial: models.PreviewMaterialURL, FrontendRenderer: models.ObjectPreviewKindVectorTile, URL: strings.TrimSpace(req.PreviewURL), Metadata: metadata}
	return decoratePreviewContent(content), false, nil
}

// ObjectContentProvider 用于按需读取对象数据，limit <= 0 表示使用默认限制。
type ObjectContentProvider func(limit int64) ([]byte, bool, error)

// ObjectStreamProvider 用于获取对象的流式读取器（用于大文件容器场景）
type ObjectStreamProvider func() (io.ReadCloser, error)

// ObjectContentHandler 定义对象内容插件需要实现的接口。
type ObjectContentHandler interface {
	Name() string
	Priority() int
	Matches(req *ObjectContentRequest) bool
	Handle(ctx context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error)
}

// StreamableContentHandler 扩展接口，支持流式处理大文件容器
type StreamableContentHandler interface {
	ObjectContentHandler
	HandleStream(ctx context.Context, req *ObjectContentRequest, streamer ObjectStreamProvider) (*models.ObjectPreviewContent, bool, error)
}

// ObjectContentRegistry 负责根据优先级注册和解析对象内容插件。
type ObjectContentRegistry struct {
	handlers []ObjectContentHandler
}

func NewObjectContentRegistry() *ObjectContentRegistry {
	return &ObjectContentRegistry{
		handlers: make([]ObjectContentHandler, 0),
	}
}

func (r *ObjectContentRegistry) Register(handler ObjectContentHandler) {
	if handler == nil {
		return
	}
	for index, existing := range r.handlers {
		if existing != nil && existing.Name() == handler.Name() {
			r.handlers[index] = handler
			r.sortHandlers()
			return
		}
	}
	r.handlers = append(r.handlers, handler)
	r.sortHandlers()
}

func (r *ObjectContentRegistry) Unregister(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	filtered := r.handlers[:0]
	for _, handler := range r.handlers {
		if handler != nil && handler.Name() == name {
			continue
		}
		filtered = append(filtered, handler)
	}
	r.handlers = filtered
}

func (r *ObjectContentRegistry) sortHandlers() {
	sort.SliceStable(r.handlers, func(i, j int) bool {
		return r.handlers[i].Priority() > r.handlers[j].Priority()
	})
}

func (r *ObjectContentRegistry) Resolve(req *ObjectContentRequest) ObjectContentHandler {
	if r == nil || req == nil {
		return nil
	}
	tableContent := isTableObjectContentRequest(req)
	for _, handler := range r.handlers {
		if tableContent && isGenericObjectContentHandler(handler) {
			return nil
		}
		if handler.Matches(req) {
			return handler
		}
	}
	return nil
}

func isTableObjectContentRequest(req *ObjectContentRequest) bool {
	if req == nil {
		return false
	}
	formatType := normalizeFileTableFormat(req.Format)
	if formatType == "" || formatType == format.FormatUnknown {
		formatType = format.DetectFormat(req.Name, nil)
	}
	if formatType == format.FormatUnknown && req.Extension != "" {
		formatType = format.DetectFormat("file"+req.Extension, nil)
	}
	if formatType == format.FormatUnknown && req.ContentType != "" {
		formatType = format.MIMEToFormat(req.ContentType)
	}
	if formatType != "" && formatType != format.FormatUnknown {
		if _, err := format.GetTableSampleReader(formatType); err == nil {
			return true
		}
		if _, err := format.GetMultiTableSampleReader(formatType); err == nil {
			return true
		}
	}
	return false
}

func isGenericObjectContentHandler(handler ObjectContentHandler) bool {
	if handler == nil {
		return false
	}
	switch handler.Name() {
	case "builtin:content-text", "builtin:content-unsupported":
		return true
	default:
		return false
	}
}

// ------------ 辅助函数 ------------

func buildPreviewMetadata(req *ObjectContentRequest, limit int64) map[string]interface{} {
	if req == nil {
		return map[string]interface{}{}
	}

	// 按照路径统一规范：path 是目录路径（以/结尾），name 是文件名
	metadata := map[string]interface{}{
		"bucket":     req.Bucket,
		"path":       req.Path, // 目录路径（以 / 结尾）
		"name":       req.Name, // 文件名
		"size_bytes": req.Size,
		"limit":      limit,
	}
	if req.Extension != "" {
		metadata["extension"] = req.Extension
	}
	if req.Format != "" {
		metadata["format"] = req.Format
	}
	if req.ContentType != "" {
		metadata["content_type"] = req.ContentType
	}
	appendAttributePreviewMetadata(metadata, req.Attributes, req.Format)
	return metadata
}

func appendAttributePreviewMetadata(metadata map[string]interface{}, attrs map[string]interface{}, formatName string) {
	if metadata == nil || len(attrs) == 0 {
		return
	}
	copyMetadataValue(metadata, attrs, "width", "type_info.media", "width")
	copyMetadataValue(metadata, attrs, "height", "type_info.media", "height")
	copyMetadataValue(metadata, attrs, "duration_ms", "type_info.media", "duration_ms")
	copyMetadataValue(metadata, attrs, "encoding", "type_info.media", "encoding")
	copyMetadataValue(metadata, attrs, "color_space", "type_info.media", "color_space")
	copyMetadataValue(metadata, attrs, "page_count", "type_info.document", "page_count")
	copyMetadataValue(metadata, attrs, "title", "type_info.document", "title")
	copyMetadataValue(metadata, attrs, "author", "format_info.pdf", "author")
	copyMetadataValue(metadata, attrs, "creator", "format_info.pdf", "creator")
	if modelInfo := commonJSON.Section(attrs, "type_info.model_3d"); len(modelInfo) > 0 {
		metadata["model_3d"] = modelInfo
	}
	if pointCloudInfo := commonJSON.Section(attrs, "type_info.point_cloud"); len(pointCloudInfo) > 0 {
		metadata["point_cloud"] = pointCloudInfo
	}
	if gaussianSplatInfo := commonJSON.Section(attrs, "type_info.gaussian_splat"); len(gaussianSplatInfo) > 0 {
		metadata["gaussian_splat"] = gaussianSplatInfo
	}
	if cadInfo := commonJSON.Section(attrs, "type_info.cad"); len(cadInfo) > 0 {
		metadata["cad"] = cadInfo
	}
	if formatName != "" {
		if formatAttrs := commonJSON.Section(attrs, "format_info."+formatName); len(formatAttrs) > 0 {
			metadata["format_info"] = map[string]interface{}{
				formatName: formatAttrs,
			}
		}
	}
	if tilesInfo := commonJSON.Section(attrs, "format_info.3dtiles"); len(tilesInfo) > 0 {
		metadata["format_info"] = map[string]interface{}{
			"3dtiles": tilesInfo,
		}
	}
}

func copyMetadataValue(metadata map[string]interface{}, attrs map[string]interface{}, targetKey, section, sourceKey string) {
	if _, exists := metadata[targetKey]; exists {
		return
	}
	value := commonJSON.Value(attrs, section, sourceKey)
	if value == nil || commonJSON.InterfaceString(value) == "" {
		return
	}
	metadata[targetKey] = value
}

func setPreviewMaterial(content *models.ObjectPreviewContent, material string) {
	material = normalizePreviewMaterial(material)
	if content == nil || material == "" {
		return
	}
	content.PreviewMaterial = material
	if content.Metadata == nil {
		content.Metadata = map[string]interface{}{}
	}
	if _, exists := content.Metadata["preview_material"]; !exists {
		content.Metadata["preview_material"] = material
	}
}

func setFrontendRenderer(content *models.ObjectPreviewContent, renderer string) {
	if content == nil || renderer == "" {
		return
	}
	content.FrontendRenderer = renderer
	if content.Metadata == nil {
		content.Metadata = map[string]interface{}{}
	}
	if _, exists := content.Metadata["frontend_renderer"]; !exists {
		content.Metadata["frontend_renderer"] = renderer
	}
}

func decoratePreviewContent(content *models.ObjectPreviewContent) *models.ObjectPreviewContent {
	if content == nil {
		return nil
	}
	normalizeEmptyTruncatedPreview(content)
	if content.PreviewMaterial == "" {
		content.PreviewMaterial = normalizePreviewMaterial(metadataString(content.Metadata, "preview_material"))
	}
	if content.FrontendRenderer == "" {
		content.FrontendRenderer = metadataString(content.Metadata, "frontend_renderer")
	}
	if content.PreviewMaterial == "" {
		content.PreviewMaterial = defaultPreviewMaterial(content)
	}
	if content.FrontendRenderer == "" {
		content.FrontendRenderer = defaultFrontendRenderer(content.Kind)
	}
	if content.Metadata == nil {
		content.Metadata = map[string]interface{}{}
	}
	if content.PreviewMaterial != "" {
		if _, exists := content.Metadata["preview_material"]; !exists {
			content.Metadata["preview_material"] = content.PreviewMaterial
		}
	}
	if content.FrontendRenderer != "" {
		if _, exists := content.Metadata["frontend_renderer"]; !exists {
			content.Metadata["frontend_renderer"] = content.FrontendRenderer
		}
	}
	return content
}

func normalizeEmptyTruncatedPreview(content *models.ObjectPreviewContent) {
	if content == nil || !content.Truncated || previewContentHasMaterial(content) {
		return
	}
	content.Truncated = false
}

func previewContentHasMaterial(content *models.ObjectPreviewContent) bool {
	if content == nil {
		return false
	}
	return strings.TrimSpace(content.Text) != "" ||
		content.JSON != nil ||
		content.GeoJSON != nil ||
		strings.TrimSpace(content.Data) != "" ||
		strings.TrimSpace(content.URL) != ""
}

func metadataString(metadata map[string]interface{}, key string) string {
	if metadata == nil {
		return ""
	}
	value, ok := metadata[key]
	if !ok {
		return ""
	}
	if str, ok := value.(string); ok {
		return strings.TrimSpace(str)
	}
	return ""
}

func defaultPreviewMaterial(content *models.ObjectPreviewContent) string {
	if content == nil {
		return ""
	}
	if strings.ToLower(strings.TrimSpace(content.Kind)) == models.ObjectPreviewKindUnsupported {
		return models.PreviewMaterialUnsupported
	}
	if content.URL != "" {
		return models.PreviewMaterialURL
	}
	if content.Encoding == "base64" && content.Data != "" {
		return models.PreviewMaterialRawBinary
	}
	if content.GeoJSON != nil {
		return models.PreviewMaterialGeoJSON
	}
	if content.JSON != nil && strings.ToLower(strings.TrimSpace(content.Kind)) == models.ObjectPreviewKindContainer {
		return models.PreviewMaterialContainer
	}
	if content.JSON != nil && strings.ToLower(strings.TrimSpace(content.Kind)) == models.ObjectPreviewKindTable {
		return models.PreviewMaterialTable
	}
	if content.JSON != nil {
		return models.PreviewMaterialJSON
	}
	if content.Text != "" {
		switch strings.ToLower(strings.TrimSpace(content.Kind)) {
		case models.ObjectPreviewKindMarkdown:
			return models.PreviewMaterialMarkdown
		default:
			return models.PreviewMaterialText
		}
	}
	return ""
}

func normalizePreviewMaterial(material string) string {
	material = strings.ToLower(strings.TrimSpace(material))
	if !models.IsKnownPreviewMaterial(material) {
		return ""
	}
	return material
}

func defaultFrontendRenderer(kind string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	switch kind {
	case models.ObjectPreviewKindPDF:
		return models.ObjectPreviewKindPDF
	case models.ObjectPreviewKindDOC, models.ObjectPreviewKindDOCX, models.ObjectPreviewKindRTF, models.ObjectPreviewKindWPS:
		return models.ObjectPreviewRendererOffice
	case models.ObjectPreviewKindPPTX:
		return models.ObjectPreviewKindPPTX
	case models.ObjectPreviewKindImage:
		return models.ObjectPreviewKindImage
	case models.ObjectPreviewKindVideo:
		return models.ObjectPreviewKindVideo
	case models.ObjectPreviewKindAudio:
		return models.ObjectPreviewKindAudio
	case models.ObjectPreviewKindJSON:
		return models.ObjectPreviewKindJSON
	case models.ObjectPreviewKindContainer:
		return models.ObjectPreviewKindContainer
	case models.ObjectPreviewKindMarkdown:
		return models.ObjectPreviewKindMarkdown
	case models.ObjectPreviewKindTable:
		return models.ObjectPreviewKindTable
	case models.ObjectPreviewKindModel3D:
		return models.ObjectPreviewKindModel3D
	case models.ObjectPreviewKindPointCloud:
		return models.ObjectPreviewKindPointCloud
	case models.ObjectPreviewKindGaussianSplat:
		return models.ObjectPreviewKindGaussianSplat
	case models.ObjectPreviewKindText:
		return models.ObjectPreviewKindText
	case models.ObjectPreviewKindUnsupported:
		return models.ObjectPreviewKindUnsupported
	default:
		return ""
	}
}

func buildLimitExceededMessage(kind string, req *ObjectContentRequest, limit int64) string {
	sizeInMB := float64(req.Size) / (1024 * 1024)
	limitInMB := float64(limit) / (1024 * 1024)
	label := contentKindLabel(kind)
	return fmt.Sprintf("%s 文件超过预览限制 (%.2f MB / %.2f MB)，建议下载查看", label, sizeInMB, limitInMB)
}

func contentKindLabel(kind string) string {
	labels := map[string]string{
		models.ObjectPreviewKindPDF:           "PDF",
		models.ObjectPreviewKindDOC:           "DOC",
		models.ObjectPreviewKindDOCX:          "DOCX",
		models.ObjectPreviewKindRTF:           "RTF",
		models.ObjectPreviewKindWPS:           "WPS",
		models.ObjectPreviewKindPPTX:          "PPTX",
		models.ObjectPreviewKindImage:         "图片",
		models.ObjectPreviewKindVideo:         "视频",
		models.ObjectPreviewKindAudio:         "音频",
		models.ObjectPreviewKindJSON:          "JSON",
		models.ObjectPreviewKindContainer:     "容器",
		models.ObjectPreviewKindModel3D:       "三维模型",
		models.ObjectPreviewKindPointCloud:    "点云",
		models.ObjectPreviewKindGaussianSplat: "高斯泼溅",
		models.ObjectPreviewKindText:          "文本",
		models.ObjectPreviewKindMarkdown:      "Markdown",
		models.ObjectPreviewKindUnsupported:   "暂不支持的格式",
	}
	if label, ok := labels[kind]; ok {
		return label
	}
	return strings.ToUpper(kind)
}

// ------------ 匹配器 ------------

type objectContentMatcher struct {
	formats      []string
	extensions   []string
	contentTypes []string
}

func newObjectContentMatcher(formats, exts, contentTypes []string) objectContentMatcher {
	normalizedFormats := make([]string, 0, len(formats))
	for _, formatName := range formats {
		trimmed := strings.ToLower(strings.TrimSpace(formatName))
		if trimmed != "" {
			normalizedFormats = append(normalizedFormats, trimmed)
		}
	}

	normalizedExts := make([]string, 0, len(exts))
	for _, ext := range exts {
		trimmed := strings.ToLower(strings.TrimSpace(ext))
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, ".") {
			trimmed = "." + trimmed
		}
		normalizedExts = append(normalizedExts, trimmed)
	}

	normalizedTypes := make([]string, 0, len(contentTypes))
	for _, ct := range contentTypes {
		trimmed := strings.ToLower(strings.TrimSpace(ct))
		if trimmed != "" {
			normalizedTypes = append(normalizedTypes, trimmed)
		}
	}

	return objectContentMatcher{
		formats:      normalizedFormats,
		extensions:   normalizedExts,
		contentTypes: normalizedTypes,
	}
}

func (m objectContentMatcher) matches(req *ObjectContentRequest) bool {
	if req == nil {
		return false
	}
	formatLower := normalizeContentFormat(req.Format)
	if formatLower != "" && len(m.formats) > 0 {
		for _, formatName := range m.formats {
			if formatLower == formatName {
				return true
			}
		}
		return false
	}

	if len(m.formats) == 0 && len(m.extensions) == 0 && len(m.contentTypes) == 0 {
		return true
	}

	extMatched := false
	extLower := strings.ToLower(strings.TrimSpace(req.Extension))
	if len(m.extensions) > 0 {
		for _, ext := range m.extensions {
			if extLower == ext {
				extMatched = true
				break
			}
		}
	}

	ctLower := strings.ToLower(strings.TrimSpace(req.ContentType))
	ctMatched := false
	if len(m.contentTypes) > 0 && ctLower != "" && !isGenericContentType(ctLower) {
		for _, ct := range m.contentTypes {
			target := strings.ToLower(strings.TrimSpace(ct))
			if target == "" {
				continue
			}
			if ctLower == target || strings.Contains(ctLower, target) || strings.Contains(target, ctLower) {
				ctMatched = true
				break
			}
		}
	}

	if len(m.extensions) > 0 && extMatched {
		return true
	}
	if len(m.contentTypes) > 0 && ctMatched {
		return true
	}
	return len(m.extensions) == 0 && len(m.contentTypes) == 0
}

func normalizeContentFormat(formatName string) string {
	normalized := format.NormalizeFormat(formatName)
	switch normalized {
	case "", format.FormatUnknown:
		return ""
	default:
		return string(normalized)
	}
}

// ------------ 内置处理器基类 ------------

type baseContentHandler struct {
	name     string
	priority int
	matcher  objectContentMatcher
}

func (h *baseContentHandler) Name() string {
	return h.name
}

func (h *baseContentHandler) Priority() int {
	return h.priority
}

func (h *baseContentHandler) Matches(req *ObjectContentRequest) bool {
	return h.matcher.matches(req)
}

// ------------ 内置处理器实现 ------------

type rawDocumentContentHandler struct {
	baseContentHandler
	maxBytes    int64
	contentKind string
	emptyTip    string
}

func (h *rawDocumentContentHandler) Handle(ctx context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	limit := h.maxBytes
	metadata := buildPreviewMetadata(req, limit)
	textOnly := req != nil && req.EngineType == "rustfs" && h.contentKind == models.ObjectPreviewKindPPTX
	if !textOnly && req != nil && strings.TrimSpace(req.PreviewURL) != "" {
		content := &models.ObjectPreviewContent{
			Kind:            h.contentKind,
			URL:             strings.TrimSpace(req.PreviewURL),
			PreviewMaterial: models.PreviewMaterialURL,
			Metadata:        metadata,
		}
		setFrontendRenderer(content, defaultFrontendRenderer(h.contentKind))
		return decoratePreviewContent(content), false, nil
	}
	data, truncated, err := fetcher(limit)
	if err != nil {
		return nil, false, err
	}
	if truncated {
		message := buildLimitExceededMessage(h.contentKind, req, limit)
		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind:      h.contentKind,
			Text:      message,
			Truncated: true,
			Metadata:  metadata,
		}), true, nil
	}
	if textOnly {
		reader, err := format.GetDocumentTextReader(format.FormatPPTX)
		if err != nil {
			return nil, false, err
		}
		text, cut, err := reader.ReadDocumentText(ctx, bytes.NewReader(data), maxTextPreviewBytes, nil)
		if err != nil {
			return nil, false, err
		}
		return decoratePreviewContent(&models.ObjectPreviewContent{Kind: models.ObjectPreviewKindText, Text: text, Truncated: cut, Metadata: metadata}), cut, nil
	}
	if len(data) == 0 {
		message := h.emptyTip
		if message == "" {
			message = fmt.Sprintf("%s 文件内容为空或无法读取", contentKindLabel(h.contentKind))
		}
		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind:     h.contentKind,
			Text:     message,
			Metadata: metadata,
		}), false, nil
	}

	encoded := base64.StdEncoding.EncodeToString(data)
	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind:     h.contentKind,
		Data:     encoded,
		Encoding: "base64",
		Metadata: metadata,
	}), false, nil
}

type imageContentHandler struct {
	baseContentHandler
	maxBytes int64
}

func (h *imageContentHandler) Handle(_ context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	metadata := buildPreviewMetadata(req, 0)
	if req != nil && strings.TrimSpace(req.PreviewURL) != "" {
		content := &models.ObjectPreviewContent{
			Kind:            models.ObjectPreviewKindImage,
			URL:             strings.TrimSpace(req.PreviewURL),
			PreviewMaterial: models.PreviewMaterialURL,
			Metadata:        metadata,
		}
		setFrontendRenderer(content, models.ObjectPreviewKindImage)
		return decoratePreviewContent(content), false, nil
	}
	if fetcher != nil {
		limit := h.maxBytes
		if limit <= 0 {
			limit = maxImagePreviewBytes
		}
		metadata = buildPreviewMetadata(req, limit)
		data, truncated, err := fetcher(limit)
		if err != nil {
			return nil, false, err
		}
		if truncated {
			return decoratePreviewContent(&models.ObjectPreviewContent{
				Kind:      models.ObjectPreviewKindImage,
				Text:      buildLimitExceededMessage(models.ObjectPreviewKindImage, req, limit),
				Truncated: true,
				Metadata:  metadata,
			}), true, nil
		}
		if len(data) > 0 {
			content := &models.ObjectPreviewContent{
				Kind:            models.ObjectPreviewKindImage,
				Data:            base64.StdEncoding.EncodeToString(data),
				Encoding:        "base64",
				PreviewMaterial: models.PreviewMaterialRawBinary,
				Metadata:        metadata,
			}
			setFrontendRenderer(content, models.ObjectPreviewKindImage)
			return decoratePreviewContent(content), false, nil
		}
	}
	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind:     models.ObjectPreviewKindImage,
		Text:     "图片文件内容为空或无法读取",
		Metadata: metadata,
	}), false, nil
}

type mediaStreamContentHandler struct {
	baseContentHandler
	kind string
}

func (h *mediaStreamContentHandler) Handle(_ context.Context, req *ObjectContentRequest, _ ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	metadata := buildPreviewMetadata(req, 0)
	if req != nil && strings.TrimSpace(req.PreviewURL) != "" {
		content := &models.ObjectPreviewContent{
			Kind:            h.kind,
			URL:             strings.TrimSpace(req.PreviewURL),
			PreviewMaterial: models.PreviewMaterialURL,
			Metadata:        metadata,
		}
		setFrontendRenderer(content, h.kind)
		return decoratePreviewContent(content), false, nil
	}
	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind:     h.kind,
		Text:     fmt.Sprintf("%s 文件无法获取在线预览地址，请下载后查看。", contentKindLabel(h.kind)),
		Metadata: metadata,
	}), false, nil
}

type jsonContentHandler struct {
	baseContentHandler
	maxBytes int64
	kind     string
}

func (h *jsonContentHandler) Matches(req *ObjectContentRequest) bool {
	return h.baseContentHandler.Matches(req)
}

func removeUTF8BOM(data []byte) []byte {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return data[3:]
	}
	return data
}

func (h *jsonContentHandler) Handle(ctx context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	reader, readerErr := format.GetDocumentTextReader(format.FormatJSON)
	var text string
	var truncated bool
	var err error
	if readerErr == nil {
		var data []byte
		var fetchTruncated bool
		data, fetchTruncated, err = fetcher(h.maxBytes)
		if err == nil {
			var readerTruncated bool
			text, readerTruncated, err = reader.ReadDocumentText(ctx, bytes.NewReader(data), h.maxBytes, nil)
			truncated = fetchTruncated || readerTruncated
		}
	} else {
		var data []byte
		data, truncated, err = fetcher(h.maxBytes)
		text = string(removeUTF8BOM(data))
	}
	if err != nil {
		return nil, false, err
	}
	var parsed interface{}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind:      models.ObjectPreviewKindText,
			Text:      text,
			Truncated: truncated,
		}), truncated, nil
	}
	formatType := detectJSONContentFormat(req, []byte(text))
	if preview, ok := buildSpatialJSONPreview(ctx, formatType, []byte(text), parsed); ok {
		preview.Truncated = truncated
		return decoratePreviewContent(preview), truncated, nil
	}
	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind: models.ObjectPreviewKindJSON,
		Text: text,
		JSON: parsed,
	}), truncated, nil
}

func detectJSONContentFormat(req *ObjectContentRequest, peek []byte) format.FormatType {
	if req != nil {
		if detected := format.DetectFormat(req.Name, peek); detected != format.FormatUnknown {
			return detected
		}
		if detected := format.DetectFormat("file"+req.Extension, peek); detected != format.FormatUnknown {
			return detected
		}
		if detected := format.MIMEToFormat(req.ContentType); detected != format.FormatUnknown {
			return detected
		}
		if normalized := format.NormalizeFormat(req.Format); normalized != format.FormatUnknown {
			return normalized
		}
	}
	if detected := format.DetectFormat("", peek); detected != format.FormatUnknown {
		return detected
	}
	return format.FormatJSON
}

func buildSpatialJSONPreview(ctx context.Context, formatType format.FormatType, data []byte, parsed interface{}) (*models.ObjectPreviewContent, bool) {
	opts := format.DefaultParseOptions()
	infoProvider, err := format.GetTableInfoProvider(formatType)
	if err != nil {
		return nil, false
	}
	sampleReader, err := format.GetTableSampleReader(formatType)
	if err != nil {
		return nil, false
	}

	tableInfo, err := infoProvider.DescribeTable(ctx, bytes.NewReader(data), opts)
	if err != nil {
		return nil, false
	}
	if tableInfo == nil || tableInfo.Table == nil || tableInfo.Spatial == nil || !tableInfo.Spatial.IsSpatial() {
		return nil, false
	}

	sampleRecords, _ := sampleReader.SampleTable(ctx, bytes.NewReader(data), 0, 10, opts)

	metadata := make(map[string]interface{})
	columns := make([]map[string]interface{}, 0, len(tableInfo.Table.Fields))
	for _, field := range tableInfo.Table.Fields {
		col := map[string]interface{}{
			"name":     field.Name,
			"type":     string(field.Type),
			"nullable": field.Nullable,
		}
		if field.Type == datatype.FieldTypeGeometry {
			col["type"] = "geometry"
		}
		columns = append(columns, col)
	}
	metadata["columns"] = columns

	if tableInfo.Table.RowCount != nil {
		metadata["record_count"] = *tableInfo.Table.RowCount
		metadata["feature_count"] = *tableInfo.Table.RowCount
	}

	if spatialInfo := tableInfo.Spatial; spatialInfo != nil {
		geometryField := spatialInfo.PrimaryGeometryName()
		geometryType := spatialInfo.PrimaryGeometryType()
		metadata["geometry_field"] = geometryField
		metadata["geometry_type"] = geometryType
		metadata["geometry_types"] = []string{geometryType}
		sourceSRID := spatialInfo.PrimarySRIDValue()
		sourceCRS := spatialInfo.PrimaryCRSRef()
		if sourceCRS == "" && sourceSRID > 0 {
			sourceCRS = datatype.EPSGCRSRef(sourceSRID)
		}
		metadata["source_srid"] = sourceSRID
		if sourceCRS != "" {
			metadata["source_crs"] = sourceCRS
			if definition := spatialInfo.CRSDefinitionByID(sourceCRS); definition != nil {
				metadata["source_crs_definition"] = definition
			}
			metadata["transform_status"] = "not_transformed"
			if sourceSRID == spatial.SRIDWGS84 {
				metadata["preview_hint"] = "direct_renderable"
			} else {
				metadata["preview_hint"] = "frontend_transform_required"
			}
		} else {
			metadata["transform_status"] = "unknown_crs"
			metadata["preview_hint"] = "unknown_crs"
		}
	}

	if len(sampleRecords) > 0 {
		metadata["sample_records"] = sampleRecords
	}

	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind:             models.ObjectPreviewKindJSON,
		PreviewMaterial:  models.PreviewMaterialGeoJSON,
		FrontendRenderer: "map",
		Text:             string(data),
		GeoJSON:          parsed,
		Metadata:         metadata,
	}), true
}

func emptyContainerPreview(formatName string) map[string]interface{} {
	return buildContainerPreview(formatName, "", "", []map[string]interface{}{}, map[string]interface{}{})
}

type containerPreviewChildren struct {
	Children         []map[string]interface{}
	RawCount         int
	VisibleCount     int
	IgnoredCount     int
	GroupedItemCount int
	GroupedRefCount  int
	FilteredCount    int
	Resolved         bool
}

func buildContainerPreviewFromMetaAttributes(attrs map[string]interface{}, sizeBytes int64) map[string]interface{} {
	containerAttrs := commonJSON.Section(attrs, "type_info.container")
	if len(containerAttrs) == 0 {
		return nil
	}
	formatName := canonicalContainerPreviewFormat(stringAttribute(attrs, "format"))
	formatAttrs := commonJSON.Section(attrs, "format_info."+formatName)

	children := interfaceSlice(containerAttrs["children"])
	if len(children) == 0 {
		return nil
	}

	resolved := normalizeContainerAttributeChildrenForPreview(formatName, children)
	if resolved == nil {
		resolved = resolveContainerAttributeChildrenForPreview(formatName, children)
	}
	if resolved != nil && len(resolved.Children) > 0 {
		summary := buildContainerSummary(formatName, containerAttrs, formatAttrs, sizeBytes)
		applyContainerChildrenSummary(summary, resolved)
		defaultChild := containerDefaultChild(formatName, formatAttrs, resolved.Children)
		return buildContainerPreview(formatName, defaultChild, defaultChild, resolved.Children, summary)
	}

	previewChildren := make([]map[string]interface{}, 0, len(children))
	for index, item := range children {
		child := rawMapAttribute(item)
		if len(child) == 0 {
			continue
		}
		childInfo := ContainerChildInfoFromMap(child)
		if childInfo.Format == "" && formatName != "" {
			childInfo.Format = formatName
		}
		previewChildren = append(previewChildren, containerChildPreviewMap(childInfo, index))
	}
	if len(previewChildren) == 0 {
		return nil
	}

	summary := buildContainerSummary(formatName, containerAttrs, formatAttrs, sizeBytes)
	applyContainerChildrenSummary(summary, &containerPreviewChildren{
		Children:      previewChildren,
		RawCount:      len(children),
		VisibleCount:  len(previewChildren),
		FilteredCount: len(children) - len(previewChildren),
	})
	defaultChild := containerDefaultChild(formatName, formatAttrs, previewChildren)
	return buildContainerPreview(formatName, defaultChild, defaultChild, previewChildren, summary)
}

func canonicalContainerPreviewFormat(formatName string) string {
	normalized := format.NormalizeFormat(formatName)
	if normalized == "" || normalized == format.FormatUnknown {
		return ""
	}
	return string(normalized)
}

func normalizeContainerAttributeChildrenForPreview(formatName string, children []interface{}) *containerPreviewChildren {
	if len(children) == 0 {
		return nil
	}
	normalized := make([]map[string]interface{}, 0, len(children))
	skippedCount := 0
	hasResolvedChild := false
	for index, item := range children {
		child := rawMapAttribute(item)
		if len(child) == 0 {
			skippedCount++
			continue
		}
		if !containerAttributeChildIsResolved(child) {
			return nil
		}
		childInfo := ContainerChildInfoFromMap(child)
		if childInfo.Format == "" && formatName != "" {
			childInfo.Format = formatName
		}
		normalized = append(normalized, containerChildPreviewMap(childInfo, index))
		if len(childInfo.Refs) > 0 || strings.EqualFold(childInfo.ChildKind, "multi") {
			hasResolvedChild = true
		}
	}
	if len(normalized) == 0 || !hasResolvedChild {
		return nil
	}
	return &containerPreviewChildren{
		Children:      normalized,
		RawCount:      len(children),
		VisibleCount:  len(normalized),
		FilteredCount: skippedCount,
		Resolved:      true,
	}
}

func containerAttributeChildIsResolved(child map[string]interface{}) bool {
	if len(child) == 0 {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(commonJSON.InterfaceString(child["child_kind"])), "multi") {
		return true
	}
	return len(interfaceSlice(child["refs"])) > 0
}

func containerChildKindFromMap(child map[string]interface{}) string {
	return strings.TrimSpace(commonJSON.InterfaceString(child["child_kind"]))
}

func resolveContainerAttributeChildrenForPreview(formatName string, children []interface{}) *containerPreviewChildren {
	if len(children) == 0 {
		return nil
	}
	candidates := make([]commondataitem.Candidate, 0, len(children))
	rawCount := len(children)
	skippedCount := 0
	for _, item := range children {
		child := rawMapAttribute(item)
		if len(child) == 0 {
			skippedCount++
			continue
		}
		childKind := strings.ToLower(containerChildKindFromMap(child))
		if childKind == "directory" {
			skippedCount++
			continue
		}
		if childKind != "" && childKind != "file" && childKind != "object" && childKind != "entry" && childKind != "multi" {
			continue
		}
		pathValue := commonJSON.InterfaceString(child["path"])
		name := commonJSON.InterfaceString(child["name"])
		if pathValue == "" {
			pathValue = name
		}
		var sizePtr *int64
		if size := commonJSON.InterfaceInt64(child["uncompressed_size"]); size > 0 {
			sizePtr = &size
		}
		props := map[string]interface{}{}
		for key, value := range child {
			props[key] = value
		}
		candidates = append(candidates, commondataitem.Candidate{
			Path:       pathValue,
			Name:       name,
			SizeBytes:  sizePtr,
			Properties: props,
		})
	}
	if len(candidates) == 0 {
		return nil
	}
	resolved, err := commondataitem.ResolveItems(commondataitem.ResolveInput{
		ScopeKind:  commondataitem.ScopeKindContainer,
		Candidates: candidates,
		Options: commondataitem.ResolveOptions{
			IncludeIgnored: true,
		},
	})
	if err != nil || resolved == nil {
		return nil
	}
	previewChildren := make([]map[string]interface{}, 0, len(resolved.Items))
	groupedItemCount := 0
	groupedRefCount := 0
	for index, item := range resolved.Items {
		childInfo := commondataitem.ContainerChildInfoFromResolvedItem(item)
		if item.Layout == format.LayoutMulti {
			groupedItemCount++
			if len(item.RefList) > 1 {
				groupedRefCount += len(item.RefList) - 1
			}
		}
		previewChildren = append(previewChildren, containerChildPreviewMap(childInfo, index))
	}
	if len(previewChildren) == 0 {
		return nil
	}
	return &containerPreviewChildren{
		Children:         previewChildren,
		RawCount:         rawCount,
		VisibleCount:     len(previewChildren),
		IgnoredCount:     len(resolved.Ignored),
		GroupedItemCount: groupedItemCount,
		GroupedRefCount:  groupedRefCount,
		FilteredCount:    skippedCount + len(resolved.Ignored),
		Resolved:         true,
	}
}

func containerChildPreviewMap(childInfo datatype.ContainerChildInfo, index int) map[string]interface{} {
	key := containerChildKey(childInfo.Name, commonJSON.InterfaceString(childInfo.Native["table"]), index)
	child := make(map[string]interface{}, len(childInfo.Native)+8)
	for key, value := range childInfo.Native {
		if isContainerChildInternalProperty(key) || isContainerChildSchemaProperty(key) {
			continue
		}
		child[key] = value
	}
	for key, value := range map[string]interface{}{
		"key":        key,
		"name":       childInfo.Name,
		"label":      childInfo.Name,
		"child_kind": childInfo.ChildKind,
		"data_type":  childInfo.DataType,
		"format":     childInfo.Format,
	} {
		child[key] = value
	}
	if layout := containerChildPreviewLayout(childInfo); layout != "" {
		child["layout"] = layout
	}
	if childInfo.RowCount != nil {
		child["row_count"] = *childInfo.RowCount
	}
	if childInfo.EstimatedRowCount != nil {
		child["estimated_row_count"] = *childInfo.EstimatedRowCount
	}
	if childInfo.ColumnCount != nil {
		child["column_count"] = *childInfo.ColumnCount
	}
	if childInfo.HasHeader != nil {
		child["has_header"] = *childInfo.HasHeader
	}
	if len(childInfo.Refs) > 0 {
		child["refs"] = containerChildRefDescriptors(childInfo)
	}
	return child
}

func containerChildPreviewLayout(childInfo datatype.ContainerChildInfo) string {
	if len(childInfo.Refs) > 0 || strings.EqualFold(childInfo.ChildKind, "multi") {
		return string(format.LayoutMulti)
	}
	return ""
}

func isContainerChildInternalProperty(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "refs", "ref_paths", "components", "component_paths", "organization":
		return true
	default:
		return false
	}
}

func containerChildRefDescriptors(childInfo datatype.ContainerChildInfo) []map[string]interface{} {
	refs := make([]format.RelatedRef, 0, len(childInfo.Refs))
	for _, ref := range childInfo.Refs {
		role := ref.Role
		if role == "" {
			role = contentio.RoleAuxiliary
		}
		contentRef := contentio.NewRef(ref.Path, role)
		refs = append(refs, format.NewRelatedRef(contentRef, ref.Required, ref.Primary))
	}
	descriptors := format.DescribeRefs(format.NormalizeFormat(childInfo.Format), refs)
	result := make([]map[string]interface{}, 0, len(descriptors))
	for index, descriptor := range descriptors {
		key := strings.TrimSpace(descriptor.Key)
		if key == "" {
			key = strings.TrimSpace(descriptor.Role)
		}
		if key == "" {
			key = fmt.Sprintf("%d", index)
		}
		item := map[string]interface{}{
			"key":      key,
			"path":     descriptor.Path,
			"role":     descriptor.Role,
			"label":    descriptor.Label,
			"required": descriptor.Required,
			"primary":  descriptor.Primary,
		}
		if descriptor.DataType != "" {
			item["data_type"] = descriptor.DataType
		}
		if descriptor.Format != "" {
			item["format"] = string(descriptor.Format)
		}
		if descriptor.Extension != "" {
			item["extension"] = descriptor.Extension
		}
		result = append(result, item)
	}
	return result
}

func buildContainerPreview(formatName, defaultChild, activeChild string, children []map[string]interface{}, summary map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"format":        formatName,
		"default_child": defaultChild,
		"active_child":  activeChild,
		"children":      children,
		"summary":       summary,
	}
}

func buildContainerSummary(formatName string, containerAttrs, formatAttrs map[string]interface{}, sizeBytes int64) map[string]interface{} {
	summary := map[string]interface{}{}
	for key, value := range formatAttrs {
		summary[key] = value
	}
	if childCount := commonJSON.InterfaceInt64(containerAttrs["child_count"]); childCount > 0 {
		summary["child_count"] = childCount
	}
	if sampledChildren := commonJSON.InterfaceInt64(formatAttrs["sampled_children"]); sampledChildren > 0 {
		summary["sampled_children"] = sampledChildren
	}
	if sizeBytes > 0 {
		summary["size_bytes"] = sizeBytes
	}
	return summary
}

func applyContainerChildrenSummary(summary map[string]interface{}, resolved *containerPreviewChildren) {
	if summary == nil || resolved == nil {
		return
	}
	if resolved.RawCount > 0 {
		summary["raw_child_count"] = resolved.RawCount
		if _, exists := summary["child_count"]; !exists {
			summary["child_count"] = resolved.RawCount
		}
	}
	summary["visible_child_count"] = resolved.VisibleCount
	summary["sampled_children"] = resolved.VisibleCount
	if resolved.FilteredCount > 0 {
		summary["filtered_child_count"] = resolved.FilteredCount
	}
	if resolved.IgnoredCount > 0 {
		summary["ignored_child_count"] = resolved.IgnoredCount
	}
	if resolved.GroupedItemCount > 0 {
		summary["grouped_item_count"] = resolved.GroupedItemCount
	}
	if resolved.GroupedRefCount > 0 {
		summary["grouped_ref_count"] = resolved.GroupedRefCount
	}
	if resolved.Resolved {
		summary["layout_resolved"] = true
	}
	if resolved.RawCount > 0 && resolved.VisibleCount >= resolved.RawCount {
		summary["children_truncated"] = false
	}
}

func containerDefaultChild(formatName string, formatAttrs map[string]interface{}, children []map[string]interface{}) string {
	if value := strings.TrimSpace(commonJSON.InterfaceString(formatAttrs["default_child"])); value != "" {
		return value
	}
	if len(children) == 0 {
		return ""
	}
	return commonJSON.InterfaceString(children[0]["key"])
}

func containerChildKey(name, tableName string, index int) string {
	if name != "" {
		return name
	}
	if tableName != "" {
		return tableName
	}
	return fmt.Sprintf("%d", index)
}

func isContainerObjectContentFormat(formatName string) bool {
	formatType := normalizeFileTableFormat(formatName)
	descriptor, ok := format.GetFormatDescriptor(formatType)
	return ok && descriptor.DataType == datatype.Container && hasObjectContentContainerProvider(formatType)
}

type textContentHandler struct {
	baseContentHandler
	maxBytes   int64
	kind       string
	formatType format.FormatType
}

func (h *textContentHandler) Handle(ctx context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	data, fetchTruncated, err := fetcher(h.maxBytes)
	if err != nil {
		return nil, false, err
	}
	text := string(removeUTF8BOM(data))
	truncated := fetchTruncated
	if h.formatType != "" {
		if reader, readerErr := format.GetDocumentTextReader(h.formatType); readerErr == nil {
			var readerTruncated bool
			text, readerTruncated, err = reader.ReadDocumentText(ctx, bytes.NewReader(data), h.maxBytes, nil)
			if err != nil {
				return nil, false, err
			}
			truncated = fetchTruncated || readerTruncated
		}
	}
	text = string(removeUTF8BOM([]byte(text)))
	kind := h.kind
	if kind == "" {
		kind = models.ObjectPreviewKindText
	}
	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind:      kind,
		Text:      text,
		Truncated: truncated,
	}), truncated, nil
}

type unsupportedContentHandler struct {
	baseContentHandler
	maxBytes int64
}

func (h *unsupportedContentHandler) Handle(ctx context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	data, truncated, err := fetcher(h.maxBytes)
	if err != nil {
		return nil, false, err
	}
	binaryReader, err := format.GetBinaryContentReader(format.FormatUnknown)
	if err != nil {
		return nil, false, err
	}
	var sizeBytes int64
	var mimeType string
	if req != nil {
		sizeBytes = req.Size
		mimeType = req.ContentType
	}
	binaryContent, err := binaryReader.ReadBinaryContent(ctx, bytes.NewReader(data), h.maxBytes, &format.ParseOptions{
		ExtraParams: map[string]interface{}{
			"size_bytes": sizeBytes,
			"mime_type":  mimeType,
		},
	})
	if err != nil {
		return nil, false, err
	}
	if binaryContent != nil {
		probeTruncated := truncated || binaryContent.Truncated
		data = binaryContent.Bytes
		truncated = false

		metadata := buildPreviewMetadata(req, h.maxBytes)
		metadata["binary_probe"] = true
		metadata["probe_truncated"] = probeTruncated

		if len(data) == 0 {
			return decoratePreviewContent(&models.ObjectPreviewContent{
				Kind:     models.ObjectPreviewKindUnsupported,
				Metadata: metadata,
			}), false, nil
		}

		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind:     models.ObjectPreviewKindUnsupported,
			Metadata: metadata,
		}), false, nil
	}

	if len(data) == 0 {
		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind: models.ObjectPreviewKindUnsupported,
		}), false, nil
	}

	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind: models.ObjectPreviewKindUnsupported,
	}), false, nil
}

type containerContentHandler struct {
	baseContentHandler
	maxBytes int64
}

// HandleStream streams large file-backed containers into a temporary file before provider parsing.
func (h *containerContentHandler) HandleStream(ctx context.Context, req *ObjectContentRequest, streamer ObjectStreamProvider) (*models.ObjectPreviewContent, bool, error) {
	tmpFile, err := os.CreateTemp("", "container-preview-*.bin")
	if err != nil {
		return nil, false, fmt.Errorf("创建临时容器文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		tmpFile.Close()
		os.Remove(tmpPath)
	}()

	reader, err := streamer()
	if err != nil {
		return nil, false, fmt.Errorf("获取对象流失败: %w", err)
	}
	defer reader.Close()

	written, err := io.Copy(tmpFile, reader)
	if err != nil {
		return nil, false, fmt.Errorf("写入容器临时文件失败: %w", err)
	}

	if written == 0 {
		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind: models.ObjectPreviewKindContainer,
			Text: "容器文件为空或无法读取",
		}), false, nil
	}

	if err := tmpFile.Close(); err != nil {
		return nil, false, fmt.Errorf("关闭容器临时文件失败: %w", err)
	}

	logger.L().Info("容器预览: 流式下载完成", "path", req.Path+req.Name, "size_bytes", written, "tmp_path", tmpPath)

	return h.parseContainer(ctx, tmpPath, req)
}

func (h *containerContentHandler) Handle(ctx context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	data, truncated, err := fetcher(h.maxBytes)
	if err != nil {
		return nil, false, err
	}

	if truncated {
		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind:      models.ObjectPreviewKindContainer,
			Text:      fmt.Sprintf("容器文件超过 %d MB 预览限制，建议下载查看。如需预览大文件，请联系管理员。", h.maxBytes/(1024*1024)),
			Truncated: true,
		}), true, nil
	}

	if len(data) == 0 {
		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind: models.ObjectPreviewKindContainer,
			Text: "容器文件为空或无法读取",
		}), false, nil
	}

	tmpFile, err := os.CreateTemp("", "container-preview-*.bin")
	if err != nil {
		return nil, false, fmt.Errorf("创建临时容器文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		tmpFile.Close()
		os.Remove(tmpPath)
	}()

	if _, err := tmpFile.Write(data); err != nil {
		return nil, false, fmt.Errorf("写入容器临时文件失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, false, fmt.Errorf("关闭容器临时文件失败: %w", err)
	}

	return h.parseContainer(ctx, tmpPath, req)
}

// parseContainer uses common/format container providers to build the container index.
func (h *containerContentHandler) parseContainer(ctx context.Context, tmpPath string, req *ObjectContentRequest) (*models.ObjectPreviewContent, bool, error) {
	formatType := objectContentContainerFormat(req)
	provider, err := format.GetContainerInfoProvider(formatType)
	if err != nil {
		return nil, false, fmt.Errorf("获取 %s 容器 provider 失败: %w", formatType, err)
	}

	file, err := os.Open(tmpPath)
	if err != nil {
		return nil, false, fmt.Errorf("打开临时容器文件失败: %w", err)
	}
	info, err := provider.DescribeContainer(ctx, file, &format.ParseOptions{
		ExtraParams: map[string]interface{}{
			format.ContainerChildLimitParam: 0,
			format.ContainerRowLimitParam:   0,
		},
	})
	_ = file.Close()
	if err != nil {
		logger.L().Error("容器预览: 分析失败", "error", err, "format", formatType)
		return nil, false, fmt.Errorf("提取 %s 容器元数据失败: %w", formatType, err)
	}

	metadata := buildContainerMetadataMap(info, req, formatType)
	info, resolvedSummary := resolveContainerChildrenForPreview(info)
	preview := buildContainerPreviewFromContainerInfo(info, string(formatType), resolvedSummary)
	truncated := containerInfoTruncated(info)

	content := &models.ObjectPreviewContent{
		Kind:      models.ObjectPreviewKindContainer,
		JSON:      preview,
		Metadata:  metadata,
		Truncated: truncated,
	}

	return decoratePreviewContent(content), truncated, nil
}

func buildContainerMetadataMap(info *datatype.ContainerInfo, req *ObjectContentRequest, formatType format.FormatType) map[string]interface{} {
	result := map[string]interface{}{"format": string(formatType)}
	if req != nil {
		result["size_bytes"] = req.Size
	}
	if info == nil {
		return result
	}
	result["child_count"] = info.ChildCount
	result["sampled_children"] = len(info.Children)
	return result
}

func resolveContainerChildrenForPreview(info *datatype.ContainerInfo) (*datatype.ContainerInfo, *containerPreviewChildren) {
	if info == nil || len(info.Children) == 0 {
		return info, nil
	}
	candidates := make([]commondataitem.Candidate, 0, len(info.Children))
	rawCount := info.ChildCount
	if rawCount <= 0 {
		rawCount = len(info.Children)
	}
	skippedCount := 0
	for _, child := range info.Children {
		kind := strings.ToLower(strings.TrimSpace(child.ChildKind))
		if kind == "directory" {
			skippedCount++
			continue
		}
		if kind != "" && kind != "file" && kind != "object" && kind != "entry" && kind != "multi" {
			continue
		}
		pathValue := commonJSON.InterfaceString(child.Native["path"])
		if pathValue == "" {
			pathValue = child.Name
		}
		var sizePtr *int64
		if size := commonJSON.InterfaceInt64(child.Native["uncompressed_size"]); size > 0 {
			sizePtr = &size
		}
		props := map[string]interface{}{}
		for key, value := range child.Native {
			props[key] = value
		}
		if child.Format != "" {
			props["format"] = string(child.Format)
		}
		candidates = append(candidates, commondataitem.Candidate{
			Path:       pathValue,
			Name:       child.Name,
			SizeBytes:  sizePtr,
			Properties: props,
		})
	}
	if len(candidates) == 0 {
		return info, nil
	}
	resolved, err := commondataitem.ResolveItems(commondataitem.ResolveInput{
		ScopeKind:  commondataitem.ScopeKindContainer,
		Candidates: candidates,
		Options: commondataitem.ResolveOptions{
			IncludeIgnored: true,
		},
	})
	if err != nil || resolved == nil {
		return info, nil
	}
	next := *info
	next.Children = make([]datatype.ContainerChildInfo, 0, len(resolved.Items))
	groupedItemCount := 0
	groupedRefCount := 0
	for _, item := range resolved.Items {
		if item.Layout == format.LayoutMulti {
			groupedItemCount++
			if len(item.RefList) > 1 {
				groupedRefCount += len(item.RefList) - 1
			}
		}
		next.Children = append(next.Children, commondataitem.ContainerChildInfoFromResolvedItem(item))
	}
	var summary *containerPreviewChildren
	if len(next.Children) > 0 {
		next.DefaultChild = next.Children[0].Name
		summary = &containerPreviewChildren{
			RawCount:         rawCount,
			VisibleCount:     len(next.Children),
			IgnoredCount:     len(resolved.Ignored),
			GroupedItemCount: groupedItemCount,
			GroupedRefCount:  groupedRefCount,
			FilteredCount:    skippedCount + len(resolved.Ignored),
			Resolved:         true,
		}
	}
	return &next, summary
}

func buildContainerPreviewFromContainerInfo(info *datatype.ContainerInfo, fallbackFormat string, resolvedSummary *containerPreviewChildren) map[string]interface{} {
	if info == nil {
		return emptyContainerPreview(fallbackFormat)
	}
	formatName := fallbackFormat
	children := make([]map[string]interface{}, 0, len(info.Children))
	for _, childInfo := range info.Children {
		children = append(children, containerChildPreviewMap(childInfo, len(children)))
	}

	summary := map[string]interface{}{
		"child_count":      info.ChildCount,
		"sampled_children": len(info.Children),
	}
	applyContainerChildrenSummary(summary, &containerPreviewChildren{
		RawCount:     info.ChildCount,
		VisibleCount: len(info.Children),
		FilteredCount: func() int {
			if info.ChildCount > len(info.Children) {
				return info.ChildCount - len(info.Children)
			}
			return 0
		}(),
	})
	applyContainerChildrenSummary(summary, resolvedSummary)
	if info.ChildCount > 0 && len(info.Children) >= info.ChildCount {
		summary["children_truncated"] = false
	}

	defaultChild := info.DefaultChild
	if defaultChild == "" && len(children) > 0 {
		defaultChild = commonJSON.InterfaceString(children[0]["key"])
	}
	return buildContainerPreview(formatName, defaultChild, defaultChild, children, summary)
}

func containerInfoTruncated(info *datatype.ContainerInfo) bool {
	if info == nil {
		return false
	}
	if info.ChildCount > len(info.Children) {
		return true
	}
	return false
}

func cloneInterfaceMap(input map[string]interface{}) map[string]interface{} {
	if len(input) == 0 {
		return nil
	}
	output := make(map[string]interface{}, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func objectContentContainerFormat(req *ObjectContentRequest) format.FormatType {
	if req != nil {
		for _, value := range []string{req.Format, req.Extension, req.ContentType, req.Name} {
			for _, formatType := range []format.FormatType{
				normalizeFileTableFormat(value),
				format.MIMEToFormat(value),
				format.DetectFormat(value, nil),
			} {
				if isContainerFormatType(formatType) {
					return formatType
				}
			}
		}
	}
	return firstContainerFormatType()
}

func isContainerFormatType(formatType format.FormatType) bool {
	if formatType == "" || formatType == format.FormatUnknown {
		return false
	}
	descriptor, ok := format.GetFormatDescriptor(formatType)
	return ok && descriptor.DataType == datatype.Container && hasObjectContentContainerProvider(formatType)
}

func firstContainerFormatType() format.FormatType {
	for _, descriptor := range format.ListFormatDescriptors() {
		if descriptor.DataType == datatype.Container && hasObjectContentContainerProvider(descriptor.Format) {
			return descriptor.Format
		}
	}
	return format.FormatUnknown
}

func hasObjectContentContainerProvider(formatType format.FormatType) bool {
	_, err := format.GetContainerInfoProvider(formatType)
	return err == nil
}

type commandContentHandler struct {
	baseContentHandler
	command  string
	args     []string
	maxBytes int64
}

type commandContentPayload struct {
	Path        string `json:"path"` // 目录路径（以 / 结尾）
	Name        string `json:"name"` // 文件名
	Format      string `json:"format"`
	Extension   string `json:"extension"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	MaxBytes    int64  `json:"max_bytes"`
	DataBase64  string `json:"data_base64"`
	Truncated   bool   `json:"truncated"`
}

func (h *commandContentHandler) Handle(ctx context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	data, truncated, err := fetcher(h.maxBytes)
	if err != nil {
		return nil, false, err
	}

	payload := commandContentPayload{
		Path:        req.Path,
		Name:        req.Name,
		Format:      req.Format,
		Extension:   req.Extension,
		ContentType: req.ContentType,
		Size:        req.Size,
		MaxBytes:    h.maxBytes,
		DataBase64:  base64.StdEncoding.EncodeToString(data),
		Truncated:   truncated,
	}

	input, err := json.Marshal(payload)
	if err != nil {
		return nil, false, fmt.Errorf("marshal command payload: %w", err)
	}

	cmd := execCommandContext(ctx, h.command, h.args...)
	cmd.Stdin = bytes.NewReader(input)

	output, stderr, err := runCommandCollectingOutput(cmd)
	if err != nil {
		return nil, false, fmt.Errorf("content plugin %s failed: %v (%s)", h.Name(), err, stderr)
	}
	if len(output) == 0 {
		return nil, false, fmt.Errorf("content plugin %s returned empty response", h.Name())
	}

	var preview models.ObjectPreviewContent
	if err := json.Unmarshal(output, &preview); err != nil {
		return nil, false, fmt.Errorf("content plugin %s returned invalid JSON: %w", h.Name(), err)
	}

	return decoratePreviewContent(&preview), preview.Truncated || truncated, nil
}

func execCommandContext(ctx context.Context, command string, args ...string) *exec.Cmd {
	if ctx != nil {
		return exec.CommandContext(ctx, command, args...)
	}
	return exec.Command(command, args...)
}

func runCommandCollectingOutput(cmd *exec.Cmd) ([]byte, string, error) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.String(), err
}

// ------------ 表格文件对象内容处理器 ------------

const (
	maxTablePreviewBytes = 200 * 1024 * 1024 // 200MB
	defaultTableRowLimit = 50
)

type tableContentHandler struct {
	baseContentHandler
	maxBytes int64
	rowLimit int
}

func objectTableParseOptions(req *ObjectContentRequest, formatType format.FormatType) (*format.ParseOptions, error) {
	opts := format.DefaultParseOptions()
	// The format plugin owns its delimiter default (including TSV).
	opts.Delimiter = 0
	if formatType == format.FormatCSV || formatType == format.FormatTSV {
		if encoding := commonJSON.String(req.Attributes, "format_info."+string(formatType), "encoding"); encoding != "" {
			opts.Encoding = encoding
		}
		header, err := format.HeaderModeFromOptions(commonJSON.Section(req.Attributes, "type_info.table.native"))
		if err != nil {
			return nil, err
		}
		if header != nil {
			opts.HasHeader = *header
		}
	}
	return opts, nil
}

// HandleStream 流式处理表格文件（下载到临时文件后解析）
func (h *tableContentHandler) HandleStream(ctx context.Context, req *ObjectContentRequest, streamer ObjectStreamProvider) (*models.ObjectPreviewContent, bool, error) {
	formatType := objectContentTableFormat(req)
	if formatType == format.FormatUnknown {
		return nil, false, fmt.Errorf("无法识别表格文件格式")
	}
	opts, err := objectTableParseOptions(req, formatType)
	if err != nil {
		return nil, false, err
	}
	tmpFile, err := os.CreateTemp("", "table-preview-*"+strings.ToLower(string(formatType)))
	if err != nil {
		return nil, false, fmt.Errorf("创建临时表格文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		tmpFile.Close()
		os.Remove(tmpPath)
	}()

	reader, err := streamer()
	if err != nil {
		return nil, false, fmt.Errorf("获取对象流失败: %w", err)
	}
	defer reader.Close()

	written, err := io.Copy(tmpFile, reader)
	if err != nil {
		return nil, false, fmt.Errorf("写入表格临时文件失败: %w", err)
	}
	if written == 0 {
		return decoratePreviewContent(&models.ObjectPreviewContent{
			Kind: models.ObjectPreviewKindTable,
			Text: "表格文件为空或无法读取",
		}), false, nil
	}
	if err := tmpFile.Close(); err != nil {
		return nil, false, fmt.Errorf("关闭表格临时文件失败: %w", err)
	}

	logger.L().Info("表格文件预览: 流式下载完成", "path", req.Path+req.Name, "format", formatType, "size_bytes", written, "tmp_path", tmpPath)

	f, err := os.Open(tmpPath)
	if err != nil {
		return nil, false, fmt.Errorf("打开表格临时文件失败: %w", err)
	}
	defer f.Close()

	infoProvider, err := format.GetTableInfoProvider(formatType)
	if err != nil {
		return nil, false, fmt.Errorf("获取 %s table info provider 失败: %w", formatType, err)
	}
	sampleReader, err := format.GetTableSampleReader(formatType)
	if err != nil {
		return nil, false, fmt.Errorf("获取 %s table sample reader 失败: %w", formatType, err)
	}

	tableInfo, err := infoProvider.DescribeTable(ctx, f, opts)
	if err != nil {
		return nil, false, fmt.Errorf("解析 %s Schema 失败: %w", formatType, err)
	}
	if tableInfo == nil || tableInfo.Table == nil {
		return nil, false, fmt.Errorf("解析 %s Schema 失败: 缺少 table info", formatType)
	}

	// 重新打开文件读取预览数据（DescribeTable 已消耗 reader）
	f2, err := os.Open(tmpPath)
	if err != nil {
		return nil, false, fmt.Errorf("重新打开表格临时文件失败: %w", err)
	}
	defer f2.Close()

	rowLimit := int64(h.rowLimit)
	if rowLimit <= 0 {
		rowLimit = defaultTableRowLimit
	}
	rows, err := sampleReader.SampleTable(ctx, f2, 0, rowLimit, opts)
	if err != nil {
		return nil, false, fmt.Errorf("读取 %s 预览数据失败: %w", formatType, err)
	}

	// 构建列信息
	table := tableInfo.Table
	columns := make([]map[string]interface{}, 0, len(table.Fields))
	for _, field := range table.Fields {
		col := map[string]interface{}{
			"name":     field.Name,
			"type":     string(field.Type),
			"nullable": field.Nullable,
		}
		columns = append(columns, col)
	}

	totalRows := int64(0)
	if table.RowCount != nil {
		totalRows = *table.RowCount
	}
	truncated := int64(len(rows)) < totalRows

	metadata := buildPreviewMetadata(req, h.maxBytes)
	metadata["row_count"] = totalRows
	metadata["column_count"] = len(columns)

	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind: models.ObjectPreviewKindTable,
		JSON: map[string]interface{}{
			"columns":    columns,
			"rows":       rows,
			"total_rows": totalRows,
		},
		Metadata:  metadata,
		Truncated: truncated,
	}), truncated, nil
}

// Handle 回退实现（不推荐，部分表格格式需要随机访问）
func (h *tableContentHandler) Handle(ctx context.Context, req *ObjectContentRequest, fetcher ObjectContentProvider) (*models.ObjectPreviewContent, bool, error) {
	formatType := objectContentTableFormat(req)
	if formatType == format.FormatUnknown {
		return nil, false, fmt.Errorf("无法识别表格文件格式")
	}
	opts, err := objectTableParseOptions(req, formatType)
	if err != nil {
		return nil, false, err
	}
	data, _, err := fetcher(h.maxBytes)
	if err != nil {
		return nil, false, err
	}
	if len(data) == 0 {
		return decoratePreviewContent(&models.ObjectPreviewContent{Kind: models.ObjectPreviewKindTable, Text: "表格文件为空或无法读取"}), false, nil
	}

	infoProvider, err := format.GetTableInfoProvider(formatType)
	if err != nil {
		return nil, false, fmt.Errorf("获取 %s table info provider 失败: %w", formatType, err)
	}
	sampleReader, err := format.GetTableSampleReader(formatType)
	if err != nil {
		return nil, false, fmt.Errorf("获取 %s table sample reader 失败: %w", formatType, err)
	}

	tableInfo, err := infoProvider.DescribeTable(ctx, bytes.NewReader(data), opts)
	if err != nil {
		return nil, false, fmt.Errorf("解析 %s Schema 失败: %w", formatType, err)
	}
	if tableInfo == nil || tableInfo.Table == nil {
		return nil, false, fmt.Errorf("解析 %s Schema 失败: 缺少 table info", formatType)
	}

	rowLimit := int64(h.rowLimit)
	if rowLimit <= 0 {
		rowLimit = defaultTableRowLimit
	}
	rows, err := sampleReader.SampleTable(ctx, bytes.NewReader(data), 0, rowLimit, opts)
	if err != nil {
		return nil, false, fmt.Errorf("读取 %s 预览数据失败: %w", formatType, err)
	}

	table := tableInfo.Table
	columns := make([]map[string]interface{}, 0, len(table.Fields))
	for _, field := range table.Fields {
		columns = append(columns, map[string]interface{}{
			"name":     field.Name,
			"type":     string(field.Type),
			"nullable": field.Nullable,
		})
	}

	totalRows := int64(0)
	if table.RowCount != nil {
		totalRows = *table.RowCount
	}

	return decoratePreviewContent(&models.ObjectPreviewContent{
		Kind: models.ObjectPreviewKindTable,
		JSON: map[string]interface{}{
			"columns":    columns,
			"rows":       rows,
			"total_rows": totalRows,
		},
		Metadata:  buildPreviewMetadata(req, h.maxBytes),
		Truncated: int64(len(rows)) < totalRows,
	}), int64(len(rows)) < totalRows, nil
}

func objectContentTableFormat(req *ObjectContentRequest) format.FormatType {
	if req == nil {
		return format.FormatUnknown
	}
	for _, value := range []string{req.Format, req.Extension, req.ContentType, req.Name} {
		if strings.TrimSpace(value) == "" {
			continue
		}
		if formatType := normalizeFileTableFormat(value); formatType != "" && formatType != format.FormatUnknown {
			if isTableFormatType(formatType) {
				return formatType
			}
		}
		if formatType := format.MIMEToFormat(value); formatType != format.FormatUnknown {
			if isTableFormatType(formatType) {
				return formatType
			}
		}
		if formatType := format.DetectFormat(value, nil); formatType != format.FormatUnknown {
			if isTableFormatType(formatType) {
				return formatType
			}
		}
	}
	return format.FormatUnknown
}

func isTableFormatType(formatType format.FormatType) bool {
	descriptor, ok := format.GetFormatDescriptor(formatType)
	return ok && descriptor.DataType == datatype.Table
}
