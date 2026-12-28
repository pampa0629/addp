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
		// Compact topics may describe identities in prose. Structured identity
		// tables are parsed and checked when present, but are not required in
		// every topic because the formal overview owns the complete navigation.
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
	return got, issues
}

// Uses actual topic documents and changes only their table cells/structure.
func checkTopicDocumentationMutations(t *testing.T, documents formatDocuments, validate func(formatDocuments) []string) {
	t.Helper()
	t.Run("structured identity drift", func(t *testing.T) {
		text := documents.topics["CAD.md"]
		old, replacement := "| `layout` | `single` |", "| `layout` | `multi` |"
		if !strings.Contains(text, old) {
			t.Fatal("mutation fixture does not match CAD identity table")
		}
		docs := documents
		docs.topics = maps.Clone(documents.topics)
		docs.topics["CAD.md"] = strings.Replace(text, old, replacement, 1)
		if errors := strings.Join(validate(docs), "\n"); !strings.Contains(errors, "cad/dwg/multi") {
			t.Fatalf("expected CAD layout drift, got:\n%s", errors)
		}
	})
	for _, operation := range []string{"missing topic", "missing navigation", "new table drift", "new valid table"} {
		t.Run(operation, func(t *testing.T) {
			docs := documents
			docs.topics = maps.Clone(documents.topics)
			var diagnostic string
			switch operation {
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
