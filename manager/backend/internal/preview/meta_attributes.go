package preview

import (
	pathpkg "path"
	"strings"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/manager/internal/resourceutil"
)

// 本文件只把 PreviewRequest 已持有的 Meta item/node snapshot attributes
// 投影为 preview provider 需要的轻量结构。它不是跨模块查询入口；
// 需要重新获取权威元数据时，应通过 MetaClient 调用 Meta API。

func tableInfoFromMetaAttributes(attrs map[string]interface{}, fallbackName string) *datatype.TableInfo {
	return datatype.TableInfoFromPayload(commonJSON.Section(attrs, "type_info.table"), fallbackName)
}

func spatialInfoFromMetaAttributes(attrs map[string]interface{}) *datatype.SpatialInfo {
	return datatype.SpatialInfoFromPayload(commonJSON.Section(attrs, "capabilities.spatial"))
}

func graphInfoFromMetaAttributes(attrs map[string]interface{}) *datatype.GraphInfo {
	return datatype.GraphInfoFromPayload(commonJSON.Section(attrs, "type_info.graph"))
}

func itemDataTypeFromMetaAttributes(attrs map[string]interface{}) string {
	return strings.ToLower(strings.TrimSpace(resourceutil.StringAttribute(attrs, "data_type")))
}

func itemLayoutFromMetaAttributes(attrs map[string]interface{}) string {
	return strings.ToLower(strings.TrimSpace(resourceutil.StringAttribute(attrs, "layout")))
}

func physicalPathFromMetaAttributes(attrs map[string]interface{}) string {
	return resourceutil.StringAttribute(attrs, "physical_path")
}

func formatNameFromMetaAttributes(attrs map[string]interface{}) string {
	return strings.TrimSpace(resourceutil.StringAttribute(attrs, "format"))
}

func formatTypeFromMetaAttributes(attrs map[string]interface{}) format.FormatType {
	formatName := formatNameFromMetaAttributes(attrs)
	if formatName == "" {
		return format.FormatUnknown
	}
	if normalized := format.NormalizeFormat(formatName); normalized != format.FormatUnknown {
		return normalized
	}
	// External format plugins are intentionally absent from the built-in
	// descriptor registry. Preserve their validated canonical format ID so the
	// Manager can route the scanned item to the selected runtime reader.
	if commonJSON.String(attrs, "item.format_plugin", "id") != "" && format.IsValidExternalFormatID(formatName) {
		return format.FormatType(strings.ToLower(formatName))
	}
	return format.FormatUnknown
}

func primaryRefPathFromMetaAttributes(attrs map[string]interface{}, role string) string {
	role = strings.ToLower(strings.TrimSpace(role))
	refs := commonJSON.InterfaceSlice(commonJSON.Section(attrs, "item")["refs"])
	first := ""
	for _, raw := range refs {
		ref := commonJSON.InterfaceMap(raw)
		path := strings.Trim(commonJSON.InterfaceString(ref["path"]), "/")
		if path == "" {
			continue
		}
		refRole := strings.ToLower(strings.TrimSpace(commonJSON.InterfaceString(ref["role"])))
		if role != "" && refRole != role {
			continue
		}
		if first == "" {
			first = path
		}
		if commonJSON.InterfaceBool(ref["primary"]) {
			return path
		}
	}
	return first
}

func threeDTilesManifestObjectPath(bucket, objectPath string, attrs map[string]interface{}) string {
	return sceneManifestObjectPath(bucket, objectPath, attrs, "format_info.3dtiles", "tileset.json")
}

func s3mManifestObjectPath(bucket, objectPath string, attrs map[string]interface{}) string {
	return sceneManifestObjectPath(bucket, objectPath, attrs, "format_info.s3m", "")
}

func sceneManifestObjectPath(bucket, objectPath string, attrs map[string]interface{}, formatInfoPath, defaultManifest string) string {
	objectPath = strings.Trim(objectPath, "/")
	bucket = strings.Trim(bucket, "/")
	manifestRef := primaryRefPathFromMetaAttributes(attrs, "manifest")
	if manifestRef == "" {
		manifestRef = commonJSON.InterfaceString(commonJSON.Section(attrs, formatInfoPath)["manifest_ref"])
	}
	if manifestRef == "" {
		manifestRef = defaultManifest
	}
	manifestRef = strings.Trim(manifestRef, "/")
	if bucket != "" && strings.HasPrefix(manifestRef, bucket+"/") {
		manifestRef = strings.TrimPrefix(manifestRef, bucket+"/")
	}
	if objectPath == "" {
		return manifestRef
	}
	if manifestRef == objectPath || strings.HasPrefix(manifestRef, objectPath+"/") {
		return manifestRef
	}
	return strings.Trim(pathpkg.Join(objectPath, manifestRef), "/")
}

func fileFormatTypeFromMetaAttributes(attrs map[string]interface{}) format.FormatType {
	if formatType := formatTypeFromMetaAttributes(attrs); formatType != "" && formatType != format.FormatUnknown {
		return formatType
	}
	return format.MIMEToFormat(resourceutil.StringAttribute(attrs, "content_type"))
}
