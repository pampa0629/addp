package metaenrich

import (
	"bufio"
	"context"
	"fmt"
	"io"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/meta/internal/metaitem"
)

// ExtractSingleTableFileItem 提取单个表格文件 item 主事实（模式 B：文件即表）。
func ExtractSingleTableFileItem(
	ctx context.Context,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	engineID uint,
	filePath string,
	fileSize int64,
	includeAccessIndex bool,
	catalogPathFor ...func(path string) plugin.EngineCatalogPath,
) (*metaitem.CompositeItemInfo, error) {
	formatName := fileFormatName(filePath)
	return extractSingleTableFileItemWithFormat(ctx, contentReader, connInfo, engineID, filePath, fileSize, includeAccessIndex, formatName, nil, catalogPathFor...)
}

func extractSingleTableFileItemWithFormat(
	ctx context.Context,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	engineID uint,
	filePath string,
	fileSize int64,
	includeAccessIndex bool,
	formatName string,
	parseOptions *format.ParseOptions,
	catalogPathFor ...func(path string) plugin.EngineCatalogPath,
) (*metaitem.CompositeItemInfo, error) {
	formatType := format.NormalizeFormat(formatName)
	provider, providerErr := format.GetTableInfoProvider(formatType)
	if providerErr != nil {
		if parseOptions != nil {
			return nil, providerErr
		}
		return &metaitem.CompositeItemInfo{
			Layout:             format.LayoutSingle,
			DataType:           datatype.Table,
			Format:             formatName,
			PrimaryContentPath: filePath,
			RefFiles:           []string{filePath},
			SizeBytes:          &fileSize,
			Attributes:         tableFileAttributes(formatName, "single", []metaitem.StorageFileRef{{Path: filePath, Size: fileSize}}, filePath, fileSize, nil, false),
		}, nil
	}

	rc, err := contentReader.OpenContent(ctx, connInfo, resolveTableFileCatalogPath(engineID, filePath, firstCatalogPathResolver(catalogPathFor)), plugin.ReadOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to read table file %s: %w", filePath, err)
	}
	defer rc.Close()

	tableInfo, err := provider.DescribeTable(ctx, rc, parseOptions)
	if err != nil {
		if parseOptions != nil || format.IsDefinitiveParseError(err) {
			return nil, err
		}
		// Schema 解析失败时返回基础信息，不阻断扫描
		return &metaitem.CompositeItemInfo{
			Layout:             format.LayoutSingle,
			DataType:           datatype.Table,
			Format:             formatName,
			PrimaryContentPath: filePath,
			RefFiles:           []string{filePath},
			SizeBytes:          &fileSize,
			Attributes:         tableFileAttributes(formatName, "single", []metaitem.StorageFileRef{{Path: filePath, Size: fileSize}}, filePath, fileSize, nil, false),
		}, nil
	}

	fields := tableFieldsFromDescribeResult(tableInfo)

	return &metaitem.CompositeItemInfo{
		Fields:             fields,
		Layout:             format.LayoutSingle,
		DataType:           datatype.Table,
		Format:             formatName,
		PrimaryContentPath: filePath,
		RefFiles:           []string{filePath},
		SizeBytes:          &fileSize,
		Attributes:         tableFileAttributes(formatName, "single", []metaitem.StorageFileRef{{Path: filePath, Size: fileSize}}, filePath, fileSize, tableInfo, includeAccessIndex && format.SupportsAccessIndex(formatType, parseOptions)),
	}, nil
}

// ExtractSingleTableFileItemStrict 仅在格式 provider 成功解析出表结构时返回 item 主事实。
// 适用于需要通过内容结构确认是否可作为 table item 的格式。
func ExtractSingleTableFileItemStrict(
	ctx context.Context,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	engineID uint,
	filePath string,
	fileSize int64,
	includeAccessIndex bool,
	catalogPathFor ...func(path string) plugin.EngineCatalogPath,
) (*metaitem.CompositeItemInfo, error) {
	rc, err := contentReader.OpenContent(ctx, connInfo, resolveTableFileCatalogPath(engineID, filePath, firstCatalogPathResolver(catalogPathFor)), plugin.ReadOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to read table file %s: %w", filePath, err)
	}
	defer rc.Close()

	br := bufio.NewReader(rc)
	formatType := format.NormalizeFormat(fileFormatName(filePath))
	if peek, _ := br.Peek(4096); len(peek) > 0 {
		if detected := format.DetectFormat(filePath, peek); detected != format.FormatUnknown {
			formatType = detected
		}
	}
	formatName := string(formatType)
	provider, providerErr := format.GetTableInfoProvider(formatType)
	if providerErr != nil {
		return nil, providerErr
	}

	tableInfo, err := provider.DescribeTable(ctx, br, nil)
	if err != nil {
		return nil, err
	}

	fields := tableFieldsFromDescribeResult(tableInfo)
	return &metaitem.CompositeItemInfo{
		Fields:             fields,
		Layout:             format.LayoutSingle,
		DataType:           datatype.Table,
		Format:             formatName,
		PrimaryContentPath: filePath,
		RefFiles:           []string{filePath},
		SizeBytes:          &fileSize,
		Attributes:         tableFileAttributes(formatName, "single", []metaitem.StorageFileRef{{Path: filePath, Size: fileSize}}, filePath, fileSize, tableInfo, includeAccessIndex && format.SupportsAccessIndex(formatType, nil)),
	}, nil
}

func EnrichSingleTableFileItem(
	ctx context.Context,
	contentReader plugin.ContentReadableProvider,
	connInfo plugin.ConnectionInfo,
	engineID uint,
	item *metaitem.DetectedItem,
	filePath string,
	fileSize int64,
	includeAccessIndex bool,
	encoding string,
	hasHeader *bool,
	catalogPathFor ...func(path string) plugin.EngineCatalogPath,
) (*metaitem.DetectedItem, bool, error) {
	if item == nil || item.Layout != format.LayoutSingle {
		return item, false, nil
	}
	// 文档记录集合可由内容精化为 table；容器的表能力仅供选定 child 使用。
	if item.DataType != datatype.Table && item.DataType != datatype.Document {
		return item, false, nil
	}
	if !hasSingleTableProvider(item.Format) {
		return item, false, nil
	}
	if item.DataType == datatype.Document {
		info, err := ExtractSingleTableFileItemStrict(ctx, contentReader, connInfo, engineID, filePath, fileSize, includeAccessIndex, firstCatalogPathResolver(catalogPathFor))
		if err != nil && item.Format == string(format.FormatJSON) && jsoncCommentsPresent(ctx, contentReader, connInfo, engineID, filePath, firstCatalogPathResolver(catalogPathFor)) {
			// JSONC configuration files use the .json suffix but are documents,
			// not JSON record collections. Preserve the basic item facts and let
			// document enrichment handle the source without failing the scan.
			return item, false, nil
		}
		if format.IsProviderNotApplicableError(err) {
			return item, false, nil
		}
		if err != nil || info == nil {
			return item, false, err
		}
		return metaitem.DetectedItemFromCompositeInfo(info, filePath, fileSize), true, nil
	}
	var parseOptions *format.ParseOptions
	if encoding != "" || hasHeader != nil {
		parseOptions = format.DefaultParseOptions()
		if encoding != "" {
			parseOptions.Encoding = encoding
		}
		if hasHeader != nil {
			parseOptions.HasHeader = *hasHeader
		}
		if item.Format == "tsv" {
			parseOptions.Delimiter = '\t'
		}
	}
	info, err := extractSingleTableFileItemWithFormat(ctx, contentReader, connInfo, engineID, filePath, fileSize, includeAccessIndex, item.Format, parseOptions, firstCatalogPathResolver(catalogPathFor))
	if err != nil || info == nil {
		return item, false, err
	}
	return metaitem.DetectedItemFromCompositeInfo(info, filePath, fileSize), true, nil
}

func jsoncCommentsPresent(ctx context.Context, contentReader plugin.ContentReadableProvider, connInfo plugin.ConnectionInfo, engineID uint, filePath string, catalogPathFor func(string) plugin.EngineCatalogPath) bool {
	if contentReader == nil {
		return false
	}
	if catalogPathFor == nil {
		catalogPathFor = plugin.FileItemPathForEngine(engineID)
	}
	rc, err := contentReader.OpenContent(ctx, connInfo, catalogPathFor(filePath), plugin.ReadOptions{Length: 1 << 20})
	if err != nil {
		return false
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return false
	}
	return hasJSONCComment(data)
}

func hasJSONCComment(data []byte) bool {
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		current := data[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if current == '\\' {
				escaped = true
			} else if current == '"' {
				inString = false
			}
			continue
		}
		if current == '"' {
			inString = true
			continue
		}
		if current == '/' && i+1 < len(data) && (data[i+1] == '/' || data[i+1] == '*') {
			return true
		}
	}
	return false
}
