package builtin

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
)

type documentedFormat struct {
	dataType datatype.DataType
	format   format.FormatType
	layout   string
}

type formatDocuments struct {
	concept, overview string
	topics            map[string]string
}

var documentationCode = regexp.MustCompile("`([^`]+)`")

func TestFormatDocumentation(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	documents := formatDocuments{
		concept:  read("docs/concepts/addp数据类型和格式体系图.md"),
		overview: read("docs/spec/addp内置数据类型与文件格式规范.md"),
	}
	documents.topics = map[string]string{}
	topicFiles, err := filepath.Glob(filepath.Join(root, "docs/spec/builtin-formats/*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range topicFiles {
		documents.topics[filepath.Base(path)] = read(filepath.Join("docs/spec/builtin-formats", filepath.Base(path)))
	}

	// Read the enum with Go's parser rather than copying its members into this test.
	source, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, "common/datatype/data_type.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var dataTypes []datatype.DataType
	for _, declaration := range source.Decls {
		group, ok := declaration.(*ast.GenDecl)
		if !ok || group.Tok != token.CONST {
			continue
		}
		for _, declaration := range group.Specs {
			value := declaration.(*ast.ValueSpec)
			typeName, ok := value.Type.(*ast.Ident)
			if !ok || typeName.Name != "DataType" {
				continue
			}
			for _, expression := range value.Values {
				literal, ok := expression.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					t.Fatal("DataType constants must have literal string identities")
				}
				identity, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				if !datatype.IsKnownDataType(datatype.DataType(identity)) {
					t.Fatalf("declared datatype %q is missing from the runtime known-type set", identity)
				}
				dataTypes = append(dataTypes, datatype.DataType(identity))
			}
		}
	}
	if len(dataTypes) == 0 {
		t.Fatal("no DataType constants found")
	}
	descriptors := format.ListFormatDescriptors()
	if len(descriptors) == 0 {
		t.Fatal("builtin format registry is empty")
	}
	classified := documentedContentClassifications(t)
	validate := func(docs formatDocuments, descriptors []format.FormatDescriptor, types []datatype.DataType) []string {
		return checkFormatDocuments(docs, descriptors, types, classified)
	}
	if issues := validate(documents, descriptors, dataTypes); len(issues) != 0 {
		t.Fatalf("format documentation drift:\n%s", strings.Join(issues, "\n"))
	}

	t.Run("topic drift", func(t *testing.T) {
		checkTopicDocumentationMutations(t, documents, func(docs formatDocuments) []string {
			return validate(docs, descriptors, dataTypes)
		})
	})
	t.Logf("checked %d datatypes and %d registered formats against both summaries and %d format topics", len(dataTypes), len(descriptors), len(documents.topics))

	// Mutate in-memory documents only. The current compact summaries are
	// authoritative for type identities and explicit format examples. Layout
	// identities remain checked wherever a topic declares a structured table.
	tests := []struct {
		name, part, heading string
		keyColumn           int
		key                 string
		column              int
		old, replacement    string
		want                string
	}{
		{"removed native datatype", "concept", "## 数据类型", 0, "key_value", -1, "", "", "key_value"},
		{"wrong overview datatype", "overview", "## 总览", 0, "document", 0, "document", "table", "builtin overview: unexpected table/xml"},
		{"unregistered overview format", "overview", "## 总览", 1, "xml", 1, "`xml`", "`new_format`", "builtin overview: unexpected document/new_format"},
		{"topic layout", "CAD.md", "### 识别与组织", 0, "layout", 1, "`single`", "`multi`", "cad/dwg/multi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs := documents
			part := map[string]*string{"concept": &docs.concept, "overview": &docs.overview}[tt.part]
			topic := docs.topics[tt.part]
			if part == nil {
				part = &topic
			}
			before, section, ok := strings.Cut(*part, tt.heading+"\n")
			if !ok {
				t.Fatalf("missing fixture heading: %s", tt.heading)
			}
			lines := strings.Split(section, "\n")
			changed := false
			for i, line := range lines {
				if !strings.HasPrefix(line, "|") {
					continue
				}
				cells := strings.Split(strings.Trim(line, "|"), "|")
				if len(cells) <= tt.keyColumn || (strings.Trim(strings.TrimSpace(cells[tt.keyColumn]), "`") != tt.key && !slices.Contains(documentationIDs(cells[tt.keyColumn]), tt.key)) {
					continue
				}
				if tt.column < 0 {
					lines = slices.Delete(lines, i, i+1)
				} else {
					if len(cells) <= tt.column {
						continue
					}
					if !strings.Contains(cells[tt.column], tt.old) {
						continue
					}
					cells[tt.column] = strings.Replace(cells[tt.column], tt.old, tt.replacement, 1)
					lines[i] = "|" + strings.Join(cells, "|") + "|"
				}
				changed = true
				break
			}
			if !changed {
				t.Fatal("drift fixture did not modify a table row")
			}
			*part = before + tt.heading + "\n" + strings.Join(lines, "\n")
			if tt.part != "concept" && tt.part != "overview" {
				docs.topics = map[string]string{}
				for name, text := range documents.topics {
					docs.topics[name] = text
				}
				docs.topics[tt.part] = topic
			}
			if issues := strings.Join(validate(docs, descriptors, dataTypes), "\n"); !strings.Contains(issues, tt.want) {
				t.Fatalf("drift not diagnosed as %q:\n%s", tt.want, issues)
			}
		})
	}
	t.Run("new datatype", func(t *testing.T) {
		if issues := strings.Join(validate(documents, descriptors, append(slices.Clone(dataTypes), "new_type")), "\n"); !strings.Contains(issues, "new_type") {
			t.Fatalf("new datatype omitted from docs was accepted: %s", issues)
		}
	})
}

// Only content-dependent additions need fixtures. The full default-format
// inventory and layouts always come from the loaded registry.
func documentedContentClassifications(t *testing.T) []documentedFormat {
	t.Helper()
	jsonProvider, err := format.GetTableInfoProvider(format.FormatJSON)
	if err != nil {
		t.Fatal(err)
	}
	jsonInfo, err := jsonProvider.DescribeTable(t.Context(), strings.NewReader(`[{"id":1}]`), nil)
	if err != nil || jsonInfo == nil || jsonInfo.Table == nil {
		t.Fatalf("JSON record-set classification missing: %v, %#v", err, jsonInfo)
	}
	pointProvider, err := format.GetPointCloudInfoProvider(format.FormatPLY)
	if err != nil {
		t.Fatal(err)
	}
	point := "ply\nformat ascii 1.0\nelement vertex 1\nproperty float x\nproperty float y\nproperty float z\nend_header\n1 2 3\n"
	pointInfo, err := pointProvider.DescribePointCloud(t.Context(), format.PointCloudDescribeInput{Reader: strings.NewReader(point)}, nil)
	if err != nil || pointInfo == nil || pointInfo.PointCloud == nil {
		t.Fatalf("PLY point-cloud classification missing: %v, %#v", err, pointInfo)
	}
	splatProvider, err := format.GetGaussianSplatInfoProvider(format.FormatPLY)
	if err != nil {
		t.Fatal(err)
	}
	splat := strings.Replace(point, "end_header\n1 2 3\n", "property float opacity\nproperty float scale_0\nproperty float scale_1\nproperty float scale_2\nproperty float rot_0\nproperty float rot_1\nproperty float rot_2\nproperty float rot_3\nproperty float f_dc_0\nproperty float f_dc_1\nproperty float f_dc_2\nend_header\n1 2 3 1 0 0 0 1 0 0 0 0 0 0\n", 1)
	splatInfo, err := splatProvider.DescribeGaussianSplat(t.Context(), format.GaussianSplatDescribeInput{Reader: strings.NewReader(splat), SizeBytes: int64(len(splat))}, nil)
	if err != nil || splatInfo == nil || splatInfo.GaussianSplat == nil {
		t.Fatalf("PLY gaussian-splat classification missing: %v, %#v", err, splatInfo)
	}
	return []documentedFormat{
		{datatype.Table, format.FormatJSON, format.LayoutSingle},
		{datatype.PointCloud, format.FormatPLY, format.LayoutSingle},
		{datatype.GaussianSplat, format.FormatPLY, format.LayoutSingle},
	}
}

func documentationTable(text, heading string, headers []string) ([][]string, error) {
	_, section, ok := strings.Cut(text, heading+"\n")
	if !ok {
		return nil, fmt.Errorf("missing heading %s", heading)
	}
	var rows [][]string
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "|") {
			if len(rows) != 0 || strings.HasPrefix(line, "#") {
				break
			}
			continue
		}
		cells := strings.Split(strings.TrimPrefix(strings.TrimSuffix(line, "|"), "|"), "|")
		if len(cells) != len(headers) {
			return nil, fmt.Errorf("%s: expected %d table columns: %s", heading, len(headers), line)
		}
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if strings.Trim(cells[0], "-: ") == "" {
			continue
		}
		if rows == nil {
			for i, header := range headers {
				if strings.Trim(cells[i], "`") != header {
					return nil, fmt.Errorf("%s: expected table header %q, got %q", heading, header, cells[i])
				}
			}
		}
		rows = append(rows, cells)
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("%s: missing data rows", heading)
	}
	return rows[1:], nil
}

func documentationIDs(cell string) []string {
	var ids []string
	for _, match := range documentationCode.FindAllStringSubmatch(cell, -1) {
		ids = append(ids, match[1])
	}
	return ids
}

func checkFormatDocuments(docs formatDocuments, descriptors []format.FormatDescriptor, types []datatype.DataType, classified []documentedFormat) []string {
	var issues []string
	compare := func(label string, got, want map[documentedFormat]bool) {
		for entry := range want {
			if !got[entry] {
				issues = append(issues, fmt.Sprintf("%s: missing %s/%s/%s", label, entry.dataType, entry.format, entry.layout))
			}
		}
		for entry := range got {
			if !want[entry] {
				issues = append(issues, fmt.Sprintf("%s: unexpected %s/%s/%s", label, entry.dataType, entry.format, entry.layout))
			}
		}
	}
	readTable := func(text, heading string, headers []string) [][]string {
		rows, err := documentationTable(text, heading, headers)
		if err != nil {
			issues = append(issues, err.Error())
		}
		return rows
	}
	wantTypes := map[documentedFormat]bool{}
	for _, dataType := range types {
		wantTypes[documentedFormat{dataType: dataType}] = true
	}
	gotTypes := map[documentedFormat]bool{}
	for _, row := range readTable(docs.concept, "## 数据类型", []string{"类型", "语义与主要消费", "典型承载及独有约束"}) {
		ids := documentationIDs(row[0])
		if len(ids) != 1 {
			issues = append(issues, "## 数据类型: each row must name one datatype in backticks")
			continue
		}
		entry := documentedFormat{dataType: datatype.DataType(ids[0])}
		if gotTypes[entry] {
			issues = append(issues, "## 数据类型: duplicate datatype "+ids[0])
		}
		gotTypes[entry] = true
	}
	compare("## 数据类型", gotTypes, wantTypes)
	want := map[documentedFormat]bool{}
	for _, descriptor := range descriptors {
		for _, layout := range descriptor.Layouts {
			want[documentedFormat{descriptor.DataType, descriptor.Format, layout}] = true
		}
	}
	for _, entry := range classified {
		want[entry] = true
	}
	registered := map[documentedFormat]bool{}
	for entry := range want {
		registered[documentedFormat{dataType: entry.dataType, format: entry.format}] = true
	}
	for _, row := range readTable(docs.overview, "## 总览", []string{"类型", "当前格式与关键边界"}) {
		dataType := datatype.DataType(strings.Trim(strings.TrimSpace(row[0]), "`"))
		if !datatype.IsKnownDataType(dataType) {
			issues = append(issues, "builtin overview: unknown datatype "+string(dataType))
			continue
		}
		for _, token := range documentationIDs(row[1]) {
			for _, identity := range strings.Split(token, "/") {
				if strings.Contains(row[1], "不创建") && (identity == "file" || identity == "binary") {
					continue
				}
				entry := documentedFormat{dataType: dataType, format: format.FormatType(identity)}
				if !registered[entry] {
					issues = append(issues, fmt.Sprintf("builtin overview: unexpected %s/%s", dataType, identity))
				}
			}
		}
	}
	issues = append(issues, checkTopicDocuments(docs, want)...)
	slices.Sort(issues)
	return issues
}
