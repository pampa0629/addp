package builtin

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
)

// The overview owns topic navigation; the topic directory and those links must
// agree, so deleting or adding an entire topic cannot silently change coverage.
var documentationTopicLink = regexp.MustCompile(`\(builtin-formats/([^#)]+\.md)(?:#[^)]*)?\)`)

func checkTopicDocuments(docs formatDocuments, want map[documentedFormat]bool) []string {
	var issues []string
	linked := map[string]bool{}
	for _, match := range documentationTopicLink.FindAllStringSubmatch(docs.overview, -1) {
		linked[match[1]] = true
		if _, ok := docs.topics[match[1]]; !ok {
			issues = append(issues, "missing format topic: "+match[1])
		}
	}
	if len(linked) == 0 {
		issues = append(issues, "builtin overview: missing format topic navigation")
	}
	for name, text := range docs.topics {
		if !linked[name] {
			issues = append(issues, "format topic missing from navigation: "+name)
		}
		got, errors := topicLayoutEntries(name, text)
		issues = append(issues, errors...)
		formats := map[format.FormatType]bool{}
		for entry := range got {
			formats[entry.format] = true
			if !want[entry] {
				issues = append(issues, fmt.Sprintf("%s: unexpected %s/%s/%s", name, entry.dataType, entry.format, entry.layout))
			}
		}
		// A topic need not cover every registered format, but each format included
		// in its identity tables must record all declared layouts/classifications.
		for entry := range want {
			if formats[entry.format] && !got[entry] {
				issues = append(issues, fmt.Sprintf("%s: missing %s/%s/%s", name, entry.dataType, entry.format, entry.layout))
			}
		}
	}
	return issues
}

func topicLayoutEntries(name, text string) (map[documentedFormat]bool, []string) {
	got := map[documentedFormat]bool{}
	var issues []string
	section := ""
	identitySection, foundTable, sections := false, false, 0
	finish := func() {
		if identitySection && !foundTable {
			issues = append(issues, name+" "+section+": missing structured identity table")
		}
	}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "#") {
			finish()
			identitySection, foundTable = line == "### 识别与组织", false
			if strings.HasPrefix(line, "## ") {
				section = line
			}
			if identitySection {
				sections++
			}
			continue
		}
		if !identitySection || !strings.HasPrefix(line, "|") {
			continue
		}
		end := i + 1
		for end < len(lines) && strings.HasPrefix(lines[end], "|") {
			end++
		}
		block := strings.Join(lines[i:end], "\n")
		i = end - 1
		headers := strings.Split(strings.TrimPrefix(strings.TrimSuffix(line, "|"), "|"), "|")
		for j := range headers {
			headers[j] = strings.Trim(strings.TrimSpace(headers[j]), "`")
		}
		if len(headers) < 2 {
			issues = append(issues, name+" "+section+": identity table requires at least two columns")
			continue
		}
		transposed := headers[0] == "维度"
		if !transposed && !(slices.Contains(headers, "layout") && slices.Contains(headers, "data_type") && slices.Contains(headers, "format")) {
			// Header classification tables and concrete path examples may follow
			// the identity table; they are not another format identity declaration.
			if !foundTable || slices.Contains(headers, "layout") || slices.Contains(headers, "format") {
				issues = append(issues, name+" "+section+": identity table must contain layout, data_type and format")
			}
			continue
		}
		rows, err := documentationTable("### table\n"+block, "### table", headers)
		if err != nil {
			issues = append(issues, name+" "+section+": "+err.Error())
			continue
		}
		foundTable = true
		add := func(layout, dataType, identity string) {
			layouts, types, formats := documentationIDs(layout), documentationIDs(dataType), documentationIDs(identity)
			if len(layouts) == 0 || len(types) == 0 || len(formats) == 0 {
				issues = append(issues, name+" "+section+": layout, data_type and format require IDs in backticks")
			}
			for _, l := range layouts {
				for _, dt := range types {
					for _, f := range formats {
						got[documentedFormat{datatype.DataType(dt), format.FormatType(f), l}] = true
					}
				}
			}
		}
		if transposed {
			fields := map[string][]string{}
			for _, row := range rows {
				key := strings.Trim(row[0], "`")
				if !slices.Contains([]string{"layout", "data_type", "format"}, key) {
					continue
				}
				if _, exists := fields[key]; exists {
					issues = append(issues, name+" "+section+": duplicate identity field "+key)
				}
				fields[key] = row[1:]
			}
			if len(fields) != 3 {
				issues = append(issues, name+" "+section+": missing layout, data_type or format row")
				continue
			}
			for column := 0; column < len(headers)-1; column++ {
				add(fields["layout"][column], fields["data_type"][column], fields["format"][column])
			}
		} else {
			for _, row := range rows {
				add(row[slices.Index(headers, "layout")], row[slices.Index(headers, "data_type")], row[slices.Index(headers, "format")])
			}
		}
	}
	finish()
	if sections == 0 {
		issues = append(issues, name+": missing structured identity sections")
	}
	return got, issues
}

// Uses actual topic documents and changes only their table cells/structure.
func checkTopicDocumentationMutations(t *testing.T, documents formatDocuments, validate func(formatDocuments) []string) {
	t.Helper()
	for _, tt := range []struct{ name, file, old, replacement, diagnostic string }{
		{"CAD layout", "CAD.md", "| `layout` | `single` |", "| `layout` | `multi` |", "cad/dwg/multi"},
		{"grouped CAD member", "CAD.md", "`dwg` 或 `dxf`", "`dwg` 或 `pdf`", "cad/pdf/single"},
		{"transposed CSV column", "表格与矢量交换.md", "| `format` | `csv` | `tsv` |", "| `format` | `csv` | `unknown` |", "table/unknown/single"},
		{"JSON container", "表格与矢量交换.md", "| `single` | `document` | `json` |", "| `single` | `container` | `json` |", "container/json/single"},
		{"PLY classification", "PLY与高斯泼溅.md", "、`point_cloud` 或 `gaussian_splat`", " 或 `gaussian_splat`", "point_cloud/ply/single"},
		{"model layout", "三维模型与场景.md", "| `layout` | `multi` |", "| `layout` | `single` |", "model_3d/gltf/single"},
		{"container datatype", "列式文件与数据容器.md", "| SQLite | `single` | `container` |", "| SQLite | `single` | `table` |", "table/sqlite/single"},
		{"unregistered example", "列式文件与数据容器.md", "| 单个 Avro 文件 | `single` | `table` | `avro` |", "| Iceberg | `whole` | `table` | `iceberg` |", "table/iceberg/whole"},
		{"Avro declared layout", "列式文件与数据容器.md", "| Avro whole scope 静态声明（未实现 scope 读取） | `whole` | `table` | `avro` |\n", "", "table/avro/whole"},
		{"media layout", "媒体与地图数据集.md", "| `layout` | `single` | `single` / `multi` |", "| `layout` | `single` | `single` |", "media/tiff/multi"},
		{"Office datatype column", "文档.md", "| `data_type` | `document` | `document` |", "| `data_type` | `document` | `table` |", "table/docx/single"},
		{"point cloud identity", "点云.md", "| `format` | `las` |", "| `format` | `not_registered` |", "point_cloud/not_registered/single"},
		{"missing field", "CAD.md", "| `format` | `dwg` 或 `dxf` |\n", "", "missing layout, data_type or format row"},
		{"duplicate field", "CAD.md", "| `layout` | `single` |", "| `layout` | `single` |\n| `layout` | `single` |", "duplicate identity field layout"},
		{"malformed column count", "文档.md", "| `format` | `doc` | `docx` | `rtf` | `pptx` | `wps` |", "| `format` | `doc` | `docx` |", "table columns"},
		{"missing horizontal header", "表格与矢量交换.md", "| 场景 | `layout` | `data_type` | `format` |", "| 场景 | 布局 | `data_type` | `format` |", "must contain layout, data_type and format"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := documents.topics[tt.file]
			if !strings.Contains(text, tt.old) {
				t.Fatal("mutation fixture does not match current table")
			}
			docs := documents
			docs.topics = maps.Clone(documents.topics)
			docs.topics[tt.file] = strings.Replace(text, tt.old, tt.replacement, 1)
			if errors := strings.Join(validate(docs), "\n"); !strings.Contains(errors, tt.diagnostic) {
				t.Fatalf("expected %q, got:\n%s", tt.diagnostic, errors)
			}
		})
	}
	for _, operation := range []string{"missing table", "missing topic", "missing navigation", "new table drift", "new valid table"} {
		t.Run(operation, func(t *testing.T) {
			docs := documents
			docs.topics = maps.Clone(documents.topics)
			var diagnostic string
			switch operation {
			case "missing table":
				text := docs.topics["CAD.md"]
				before, section, ok := strings.Cut(text, "### 识别与组织\n")
				if !ok {
					t.Fatal("missing CAD fixture section")
				}
				body, after, ok := strings.Cut(section, "### attributes 写入")
				if !ok {
					t.Fatal("missing CAD fixture boundary")
				}
				var kept []string
				for _, line := range strings.Split(body, "\n") {
					if !strings.HasPrefix(line, "|") {
						kept = append(kept, line)
					}
				}
				docs.topics["CAD.md"] = before + "### 识别与组织\n" + strings.Join(kept, "\n") + "### attributes 写入" + after
				diagnostic = "missing structured identity table"
			case "missing topic":
				delete(docs.topics, "CAD.md")
				diagnostic = "missing format topic: CAD.md"
			case "missing navigation":
				docs.overview = strings.Replace(docs.overview, "(builtin-formats/CAD.md)", "(CAD.md)", 1)
				diagnostic = "format topic missing from navigation: CAD.md"
			case "new table drift", "new valid table":
				layout := "single"
				if operation == "new table drift" {
					layout = "whole"
					diagnostic = "media/jpeg/whole"
				}
				docs.topics["新增专题.md"] = "## 新增格式\n### 识别与组织\n| 场景 | `layout` | `data_type` | `format` |\n|---|---|---|---|\n| 图片 | `" + layout + "` | `media` | `jpeg` |\n"
				docs.overview += "\n[新增专题](builtin-formats/新增专题.md)\n"
			}
			issues := strings.Join(validate(docs), "\n")
			if diagnostic == "" && issues != "" || diagnostic != "" && !strings.Contains(issues, diagnostic) {
				t.Fatalf("expected diagnostic %q, got:\n%s", diagnostic, issues)
			}
		})
	}
}
