package metaitem

import (
	"context"

	"github.com/addp/common/dataitem"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
)

// SingleResourceInput 是 single 内容布局 item 推断的输入。
type SingleResourceInput struct {
	Name        string
	Path        string
	Size        int64
	ContentType string
	Format      string
}

// ResolveSingleResourceItem uses the same bounded structure proof as a
// directory scan for a self-contained GLB. A leaf cannot claim siblings.
func ResolveSingleResourceItem(ctx context.Context, input DirectoryResolveInput, file StorageFileRef) *DetectedItem {
	if input.StructureReader != nil && format.DetectFormat(file.Path, nil) == format.FormatGLB {
		input.EngineCatalogPathFor = func(string) plugin.EngineCatalogPath { return file.EngineCatalogPath }
		return resolveStructuredExchangeModelItem(ctx, input, file, nil, format.FormatGLB)
	}
	return InferSingleResourceItem(file)
}

// InferSingleResourceItem 基于一个资源推断基础 Meta item 语义。
func InferSingleResourceItem(file StorageFileRef) *DetectedItem {
	return InferSingleResource(SingleResourceInput{
		Name:        file.Name,
		Path:        file.Path,
		Size:        file.Size,
		ContentType: file.ContentType,
	})
}

// InferSingleResource 基于单个资源信息推断基础 Meta item 语义。
func InferSingleResource(input SingleResourceInput) *DetectedItem {
	properties := map[string]interface{}{}
	if input.Format != "" {
		properties["format"] = input.Format
	}
	resolved, _ := dataitem.ResolveItems(dataitem.ResolveInput{
		ScopeKind: dataitem.ScopeKindDirectory,
		ScopePath: input.Path,
		Candidates: []dataitem.Candidate{{
			Name:        input.Name,
			Path:        input.Path,
			ContentType: input.ContentType,
			SizeBytes:   &input.Size,
			Properties:  properties,
		}},
		Options: dataitem.ResolveOptions{MaxItems: 1},
	})
	formatName := dataitem.InferFormat(input.Name, input.ContentType, input.Format)
	item := dataitem.ResolvedItem{
		Layout:             format.LayoutSingle,
		DataType:           dataitem.InferDataType(formatName, input.ContentType),
		Format:             formatName,
		PrimaryContentPath: input.Path,
		RefList:            ItemRefsFromPaths([]string{input.Path}),
		SizeBytes:          &input.Size,
	}
	if resolved != nil && len(resolved.Items) > 0 {
		item = resolved.Items[0]
	}
	detected := detectedItemFromResolvedItem(input.Path, item)
	detected.Attributes = map[string]interface{}{"storage": map[string]interface{}{"path": input.Path, "total_size": input.Size, "content_type": input.ContentType}}
	return detected
}
