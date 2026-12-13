package csv

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"github.com/addp/common/datatype"
	"io"
	"strconv"
	"strings"

	"github.com/addp/common/format"

	"github.com/addp/common/resume"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// Plugin 实现分隔文本表格格式。
type Plugin struct {
	formatType format.FormatType
	options    *format.ParseOptions
}

// NewPlugin 创建 CSV 格式 plugin
func NewPlugin(opts *format.ParseOptions) *Plugin {
	return newPlugin(format.FormatCSV, opts)
}

// NewTSVPlugin 创建 TSV 格式 plugin。
func NewTSVPlugin(opts *format.ParseOptions) *Plugin {
	return newPlugin(format.FormatTSV, opts)
}

func newPlugin(formatType format.FormatType, opts *format.ParseOptions) *Plugin {
	if opts == nil {
		opts = format.DefaultParseOptions()
	}
	copied := *opts
	switch formatType {
	case format.FormatTSV:
		copied.Delimiter = '\t'
	default:
		copied.Delimiter = ','
		formatType = format.FormatCSV
	}
	return &Plugin{formatType: formatType, options: &copied}
}

func (p *Plugin) Format() format.FormatType {
	return p.formatType
}

func (p *Plugin) SupportsAccessIndex(options *format.ParseOptions) bool {
	encoding := strings.ToLower(strings.TrimSpace(p.effectiveOptions(options).Encoding))
	return encoding == "" || encoding == "utf-8"
}

func (p *Plugin) Descriptor() format.FormatDescriptor {
	extensions := []string{".csv"}
	mimeTypes := []string{"text/csv"}
	i18nKey := "format.csv"
	if p.formatType == format.FormatTSV {
		extensions = []string{".tsv"}
		mimeTypes = []string{"text/tab-separated-values"}
		i18nKey = "format.tsv"
	}
	return format.FormatDescriptor{
		ID:             "builtin-" + string(p.formatType),
		Format:         p.formatType,
		I18nKey:        i18nKey,
		DataType:       datatype.Table,
		Layouts:        []string{format.LayoutSingle},
		Identification: format.FormatIdentification{Extensions: extensions, MimeTypes: mimeTypes},
	}
}

func (p *Plugin) effectiveOptions(options *format.ParseOptions) *format.ParseOptions {
	if p == nil || p.options == nil {
		if options != nil {
			return options
		}
		return format.DefaultParseOptions()
	}
	copied := *p.options
	if options == nil {
		return &copied
	}
	copied.Encoding = options.Encoding
	copied.SkipRows = options.SkipRows
	copied.MaxRows = options.MaxRows
	copied.SampleSize = options.SampleSize
	copied.ExtraParams = options.ExtraParams
	copied.AccessIndexStep = options.AccessIndexStep
	copied.HasHeader = options.HasHeader
	copied.CRSDefinition = options.CRSDefinition
	copied.GeometryEncoding = options.GeometryEncoding
	copied.SheetName = options.SheetName
	copied.SheetIndex = options.SheetIndex
	copied.TableSample = options.TableSample
	copied.FieldSelection = options.FieldSelection
	copied.ResumeMarker = options.ResumeMarker
	if options.Delimiter != 0 {
		copied.Delimiter = options.Delimiter
	}
	return &copied
}

// DescribeFormat 返回 CSV 格式私有元数据，写入 attributes.format_info.csv。
func (p *Plugin) DescribeFormat(ctx context.Context, input io.Reader, options *format.ParseOptions) (map[string]interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts := p.effectiveOptions(options)
	reader, _, encoding, err := p.newReader(input, opts)
	if err != nil {
		return nil, err
	}
	headers, _, err := tableHeadersAndRecords(reader, opts.HasHeader)
	if err != nil {
		return nil, err
	}
	attrs := (&Info{
		Encoding:   encoding,
		LineEnding: "\n",
	}).FormatAttributes()
	attrs["column_count"] = len(headers)
	return attrs, nil
}

// DescribeTable 从 CSV 文件中提取 table 类型信息。
func (p *Plugin) DescribeTable(ctx context.Context, input io.Reader, options *format.ParseOptions) (*format.TableDescribeResult, error) {
	opts := p.effectiveOptions(options)

	reader, prefixBytes, encoding, err := p.newReader(input, opts)
	if err != nil {
		return nil, err
	}

	// No-header data begins before the first record; reading it for column
	// discovery must not move the row-zero byte anchor past that record.
	headerBytes := prefixBytes + reader.InputOffset()
	headers, records, err := tableHeadersAndRecords(reader, opts.HasHeader)
	if err != nil {
		return nil, err
	}
	if opts.HasHeader {
		headerBytes = prefixBytes + reader.InputOffset()
	}
	var index *datatype.AccessIndex
	if encoding == "utf-8" {
		index = p.newSparseRowIndex(opts, headerBytes)
	}

	// 读取样本数据用于类型推断
	sampleRows := make([][]string, 0, opts.SampleSize)
	rowCount := int64(0)
	integers := make([]format.RecordIntegerColumn, len(headers))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record, err := records.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			var parseErr *csv.ParseError
			if !errors.As(err, &parseErr) {
				return nil, err
			}
			continue
		}
		for i, cell := range record[:min(len(headers), len(record))] {
			if _, err := p.readCell(cell, &integers[i], i); err != nil {
				return nil, err
			}
		}
		if len(sampleRows) < opts.SampleSize {
			sampleRows = append(sampleRows, record)
		}
		rowCount++
		p.recordSparseRowAnchor(index, rowCount, prefixBytes+reader.InputOffset())
	}
	if index != nil {
		index.RowCount = rowCount
	}

	// 构建 FieldInfo 列表
	fields := make([]datatype.FieldInfo, len(headers))
	for i, header := range headers {
		fieldType := p.inferColumnType(sampleRows, i)
		fields[i] = datatype.FieldInfo{
			Name:     header,
			Type:     fieldType,
			Nullable: true, // CSV 默认允许 NULL
		}
		integers[i].Apply(&fields[i])
	}

	// 构建 CSV 格式私有信息
	csvInfo := &Info{
		Delimiter:  opts.Delimiter,
		Encoding:   encoding,
		HasHeader:  opts.HasHeader,
		QuoteChar:  '"',
		EscapeChar: '"',
		LineEnding: "\n",
	}

	result := &format.TableDescribeResult{
		Table: &datatype.TableInfo{
			Name:       "csv_data", // CSV 文件没有表名，使用默认值
			RowCount:   &rowCount,
			Fields:     fields,
			PrimaryKey: []string{}, // CSV 没有主键
			Native:     csvInfo.TableNative(),
		},
		FormatInfo: csvInfo.FormatAttributes(),
	}
	if index != nil && len(index.Anchors) > 0 {
		result.AccessIndex = index
	}

	selected, err := format.ApplyFieldSelectionToTableDescribeResult(result, opts.FieldSelection)
	if err != nil {
		return nil, err
	}
	return selected, nil
}

// SampleTable 读取 CSV 表格样本。
func (p *Plugin) SampleTable(ctx context.Context, input io.Reader, offset, limit int64, options *format.ParseOptions) ([]map[string]interface{}, error) {
	opts := p.effectiveOptions(options)

	reader, _, _, err := p.newReader(input, opts)
	if err != nil {
		return nil, err
	}

	headers, dataRows, localSkip, err := p.sampleHeadersAndLocalSkip(reader, offset, opts)
	if err != nil {
		return nil, err
	}

	// 跳过到 offset
	for i := int64(0); i < localSkip; i++ {
		if _, err := dataRows.Read(); err != nil {
			if err == io.EOF {
				return []map[string]interface{}{}, nil
			}
			return nil, fmt.Errorf("failed to skip to offset: %w", err)
		}
	}

	// 读取数据
	maxRows := limit
	if limit < 0 {
		maxRows = 1<<63 - 1 // 最大值
	}

	integers := make([]format.RecordIntegerColumn, len(headers))
	records := make([]map[string]interface{}, 0)
	for i := int64(0); i < maxRows; i++ {
		record, err := dataRows.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			var parseErr *csv.ParseError
			if !errors.As(err, &parseErr) {
				return nil, err
			}
			// 容错：跳过损坏的 CSV 记录
			continue
		}

		row := make(map[string]interface{})
		for j, header := range headers {
			if j >= len(record) {
				row[header] = nil
				continue
			}

			row[header], err = p.readCell(record[j], &integers[j], j)
			if err != nil {
				return nil, err
			}
		}

		records = append(records, row)
	}

	return format.ApplyFieldSelectionToRows(records, opts.FieldSelection), nil
}

func (p *Plugin) OpenTableWriter(ctx context.Context, output io.Writer, tableInfo *datatype.TableInfo, options *format.WriteOptions) (format.TableWriter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options != nil {
		if err := resume.RejectUnsupported(options.ResumeMarker, "csv.table_writer"); err != nil {
			return nil, err
		}
	}
	if output == nil {
		return nil, fmt.Errorf("csv table writer requires output")
	}
	fields := tableInfoFields(tableInfo)
	if len(fields) == 0 {
		return nil, fmt.Errorf("csv table writer requires table fields")
	}
	opts := p.effectiveWriteOptions(options)
	writer := csv.NewWriter(output)
	writer.Comma = opts.Delimiter
	if writer.Comma == 0 {
		writer.Comma = ','
	}
	tableWriter := &tableWriter{
		writer:     writer,
		fields:     fields,
		omitHeader: opts.OmitHeader,
	}
	if !tableWriter.omitHeader {
		if err := tableWriter.writer.Write(fields); err != nil {
			return nil, fmt.Errorf("failed to write CSV header: %w", err)
		}
	}
	return tableWriter, nil
}

func (p *Plugin) OpenTableReader(ctx context.Context, input io.Reader, options *format.ParseOptions) (format.TableReader, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options != nil {
		if err := resume.RejectUnsupported(options.ResumeMarker, "csv.table_reader"); err != nil {
			return nil, err
		}
	}
	if input == nil {
		return nil, fmt.Errorf("csv table reader requires input")
	}
	opts := p.effectiveOptions(options)
	reader, _, _, err := p.newReader(input, opts)
	if err != nil {
		return nil, err
	}

	headers, records, _, err := p.sampleHeadersAndLocalSkip(reader, 0, opts)
	if err != nil {
		return nil, err
	}
	fields := make([]datatype.FieldInfo, len(headers))
	for i, header := range headers {
		fields[i] = datatype.FieldInfo{
			Name:     header,
			Type:     datatype.FieldTypeString,
			Nullable: true,
		}
	}

	tableInfo, err := format.ApplyFieldSelectionToTableInfo(&datatype.TableInfo{
		Name:   "csv_data",
		Fields: fields,
	}, opts.FieldSelection)
	if err != nil {
		return nil, err
	}
	headerIndex := make(map[string]int, len(headers))
	for i, name := range headers {
		headerIndex[name] = i
	}
	return &tableReader{
		headerIndex: headerIndex,
		reader:      records,
		plugin:      p,
		headers:     headers,
		integers:    make([]format.RecordIntegerColumn, len(headers)),
		tableInfo:   tableInfo,
	}, nil
}

// ============ 辅助方法 ============

type tableReader struct {
	reader      *tableRecords
	plugin      *Plugin
	headerIndex map[string]int
	headers     []string
	integers    []format.RecordIntegerColumn
	tableInfo   *datatype.TableInfo
	closed      bool
}

func (r *tableReader) Fields() []datatype.FieldInfo {
	if r == nil || r.tableInfo == nil {
		return nil
	}
	return append([]datatype.FieldInfo(nil), r.tableInfo.Fields...)
}

func (r *tableReader) ReadRows(ctx context.Context, limit int) ([]map[string]interface{}, error) {
	if r.closed {
		return nil, fmt.Errorf("csv table reader is closed")
	}
	if limit < 0 {
		return nil, fmt.Errorf("csv table reader limit cannot be negative")
	}
	if limit == 0 {
		limit = 1
	}
	rows := make([]map[string]interface{}, 0, limit)
	for len(rows) < limit {
		if err := ctx.Err(); err != nil {
			return rows, err
		}
		record, err := r.reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			var parseErr *csv.ParseError
			if !errors.As(err, &parseErr) {
				return nil, err
			}
			continue
		}
		row := make(map[string]interface{}, len(r.headers))
		for i, header := range r.headers {
			if i >= len(record) {
				row[header] = nil
				continue
			}
			row[header], err = r.plugin.readCell(record[i], &r.integers[i], i)
			if err != nil {
				return nil, err
			}
		}
		rows = append(rows, row)
	}
	for i, field := range r.tableInfo.Fields {
		r.integers[r.headerIndex[field.Name]].Apply(&r.tableInfo.Fields[i])
	}
	return format.ApplyFieldSelectionToRows(rows, r.tableInfoFieldSelection()), nil
}

func (r *tableReader) tableInfoFieldSelection() *format.FieldSelectionOptions {
	if r == nil || r.tableInfo == nil || len(r.tableInfo.Fields) == 0 {
		return nil
	}
	include := make([]string, 0, len(r.tableInfo.Fields))
	for _, field := range r.tableInfo.Fields {
		include = append(include, field.Name)
	}
	return &format.FieldSelectionOptions{Include: include, MissingFieldPolicy: format.MissingFieldIgnore}
}

func (r *tableReader) Close(ctx context.Context) error {
	if r.closed {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.closed = true
	return nil
}

type tableWriter struct {
	writer     *csv.Writer
	fields     []string
	omitHeader bool
	closed     bool
}

func (w *tableWriter) WriteRows(ctx context.Context, rows []map[string]interface{}) error {
	if w.closed {
		return fmt.Errorf("csv table writer is closed")
	}
	record := make([]string, len(w.fields))
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		for i, field := range w.fields {
			record[i] = csvValue(row[field])
		}
		if err := w.writer.Write(record); err != nil {
			return fmt.Errorf("failed to write CSV row: %w", err)
		}
	}
	return w.writer.Error()
}

func (w *tableWriter) Close(ctx context.Context) error {
	if w.closed {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w.writer.Flush()
	w.closed = true
	return w.writer.Error()
}

func (p *Plugin) effectiveWriteOptions(options *format.WriteOptions) *format.WriteOptions {
	opts := format.DefaultWriteOptions()
	if p != nil && p.formatType == format.FormatTSV {
		opts.Delimiter = '\t'
	}
	if options == nil {
		return opts
	}
	opts.Encoding = options.Encoding
	opts.ExtraParams = options.ExtraParams
	opts.OmitHeader = options.OmitHeader
	opts.ResumeMarker = options.ResumeMarker
	if options.Delimiter != 0 {
		opts.Delimiter = options.Delimiter
	}
	return opts
}

func tableInfoFields(tableInfo *datatype.TableInfo) []string {
	if tableInfo == nil {
		return nil
	}
	fields := make([]string, 0, len(tableInfo.Fields))
	for _, field := range tableInfo.Fields {
		name := strings.TrimSpace(field.Name)
		if name == "" {
			continue
		}
		fields = append(fields, name)
	}
	return fields
}

func csvValue(value interface{}) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	default:
		return fmt.Sprint(value)
	}
}

// configureReader 配置 CSV reader（使用默认 options）
func (p *Plugin) configureReader(reader *csv.Reader) {
	p.configureReaderWithOptions(reader, p.options)
}

// newReader 在文件起点识别 BOM，所有读取路径共用同一解码器和 CSV parser。
// UTF-16 解码后的 InputOffset 不可用作源文件字节索引。
func (p *Plugin) newReader(input io.Reader, opts *format.ParseOptions) (*csv.Reader, int64, string, error) {
	encoding := strings.ToLower(strings.TrimSpace(opts.Encoding))
	switch encoding {
	case "":
		encoding = "utf-8"
	case "utf-8", "utf-16le", "utf-16be", "gbk", "gb18030":
	default:
		return nil, 0, "", fmt.Errorf("unsupported CSV encoding %q", opts.Encoding)
	}
	var prefixBytes int64
	if opts.TableSample == nil || !opts.TableSample.InputIsPositioned {
		buffered := bufio.NewReader(input)
		prefix, _ := buffered.Peek(4)
		switch {
		case strings.HasPrefix(string(prefix), "\xff\xfe\x00\x00"), strings.HasPrefix(string(prefix), "\x00\x00\xfe\xff"):
			return nil, 0, "", fmt.Errorf("unsupported CSV encoding UTF-32")
		case strings.HasPrefix(string(prefix), "\xef\xbb\xbf"):
			encoding, prefixBytes = "utf-8", 3
		case strings.HasPrefix(string(prefix), "\xff\xfe"):
			encoding, prefixBytes = "utf-16le", 2
		case strings.HasPrefix(string(prefix), "\xfe\xff"):
			encoding, prefixBytes = "utf-16be", 2
		}
		_, _ = buffered.Discard(int(prefixBytes))
		input = buffered
	}
	if encoding == "utf-16le" || encoding == "utf-16be" {
		order := unicode.BigEndian
		if encoding == "utf-16le" {
			order = unicode.LittleEndian
		}
		input = unicode.UTF16(order, unicode.IgnoreBOM).NewDecoder().Reader(input)
	} else if encoding == "gbk" {
		input = simplifiedchinese.GBK.NewDecoder().Reader(input)
	} else if encoding == "gb18030" {
		input = simplifiedchinese.GB18030.NewDecoder().Reader(input)
	}
	reader := csv.NewReader(input)
	p.configureReaderWithOptions(reader, opts)
	return reader, prefixBytes, encoding, nil
}

// configureReaderWithOptions 配置 CSV reader（使用指定 options）
func (p *Plugin) configureReaderWithOptions(reader *csv.Reader, opts *format.ParseOptions) {
	reader.Comma = opts.Delimiter
	// A tab at the beginning of a TSV field delimits an empty cell.
	reader.TrimLeadingSpace = opts.Delimiter != '\t'
	reader.LazyQuotes = true
	reader.FieldsPerRecord = -1 // 允许可变字段数

	// 跳过指定行数
	for i := 0; i < opts.SkipRows; i++ {
		reader.Read()
	}
}

// tableRecords preserves the first data record used to discover headerless columns.
// The underlying csv.Reader still owns source byte offsets and quoted-record parsing.
type tableRecords struct {
	reader *csv.Reader
	first  []string
}

func (r *tableRecords) Read() ([]string, error) {
	if r.first != nil {
		first := r.first
		r.first = nil
		return first, nil
	}
	return r.reader.Read()
}

func tableHeadersAndRecords(reader *csv.Reader, hasHeader bool) ([]string, *tableRecords, error) {
	first, err := reader.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read CSV headers: %w", err)
	}
	records := &tableRecords{reader: reader}
	if hasHeader {
		headers, err := normalizedHeaders(first)
		return headers, records, err
	}
	headers := make([]string, len(first))
	for i := range first {
		headers[i] = fmt.Sprintf("Column%d", i+1)
	}
	records.first = first
	return headers, records, nil
}

func (p *Plugin) sampleHeadersAndLocalSkip(reader *csv.Reader, offset int64, opts *format.ParseOptions) ([]string, *tableRecords, int64, error) {
	if opts != nil && opts.TableSample != nil && opts.TableSample.InputIsPositioned {
		if opts.TableSample.InputStartsAtRow > offset {
			return nil, nil, 0, fmt.Errorf("positioned CSV reader starts at row %d after requested offset %d", opts.TableSample.InputStartsAtRow, offset)
		}
		var names []string
		switch {
		case len(opts.TableSample.Fields) > 0:
			names = make([]string, len(opts.TableSample.Fields))
			for i, field := range opts.TableSample.Fields {
				names[i] = field.Name
			}
		case opts.TableSample.InputHasHeader:
			record, err := reader.Read()
			if err != nil {
				return nil, nil, 0, fmt.Errorf("failed to read positioned CSV headers: %w", err)
			}
			names = record
		default:
			return nil, nil, 0, fmt.Errorf("positioned CSV sample requires field metadata")
		}
		headers, err := normalizedHeaders(names)
		return headers, &tableRecords{reader: reader}, offset - opts.TableSample.InputStartsAtRow, err
	}

	headers, records, err := tableHeadersAndRecords(reader, opts.HasHeader)
	if err != nil {
		return nil, nil, 0, err
	}
	return headers, records, offset, nil
}

func (p *Plugin) newSparseRowIndex(opts *format.ParseOptions, headerBytes int64) *datatype.AccessIndex {
	step := int64(5000)
	if opts != nil && opts.AccessIndexStep > 0 {
		step = opts.AccessIndexStep
	}
	return &datatype.AccessIndex{
		Kind:        datatype.AccessIndexKindSparseRow,
		DataType:    datatype.Table,
		Format:      string(p.formatType),
		Unit:        datatype.AccessIndexUnitRow,
		OffsetUnit:  datatype.AccessIndexOffsetByte,
		Step:        step,
		HeaderBytes: headerBytes,
		Anchors: []datatype.AccessIndexAnchor{{
			Row:        0,
			ByteOffset: headerBytes,
		}},
	}
}

func (p *Plugin) recordSparseRowAnchor(index *datatype.AccessIndex, nextRow int64, byteOffset int64) {
	if index == nil || index.Step <= 0 || nextRow <= 0 || nextRow%index.Step != 0 {
		return
	}
	anchors := index.Anchors
	if len(anchors) > 0 && anchors[len(anchors)-1].Row == nextRow {
		index.Anchors[len(anchors)-1].ByteOffset = byteOffset
		return
	}
	index.Anchors = append(index.Anchors, datatype.AccessIndexAnchor{
		Row:        nextRow,
		ByteOffset: byteOffset,
	})
}

func normalizedHeaders(headers []string) ([]string, error) {
	firstColumn := make(map[string]int, len(headers))
	for i, header := range headers {
		name := strings.TrimSpace(header)
		if name == "" {
			return nil, &format.DelimitedHeaderError{Column: i + 1}
		}
		if first, exists := firstColumn[name]; exists {
			return nil, &format.DelimitedHeaderError{Column: i + 1, FirstColumn: first}
		}
		firstColumn[name] = i + 1
		headers[i] = name
	}
	return headers, nil
}

// inferColumnType 推断列的数据类型
func (p *Plugin) inferColumnType(rows [][]string, colIndex int) datatype.FieldType {
	if len(rows) == 0 {
		return datatype.FieldTypeString
	}

	// 统计各类型的出现次数
	intCount := 0
	floatCount := 0
	boolCount := 0
	dateCount := 0
	nullCount := 0
	totalCount := 0

	for _, row := range rows {
		if colIndex >= len(row) {
			continue
		}

		value := strings.TrimSpace(row[colIndex])
		totalCount++

		if value == "" || strings.EqualFold(value, "null") || strings.EqualFold(value, "na") {
			nullCount++
			continue
		}

		// 检查整数
		if _, err := strconv.ParseInt(value, 10, 64); err == nil {
			intCount++
			continue
		}

		// 检查浮点数
		if _, err := strconv.ParseFloat(value, 64); err == nil {
			floatCount++
			continue
		}

		// 检查布尔值。数值型 1/0 已在前面归为整数。
		if p.isBool(value) {
			boolCount++
			continue
		}

		// 检查日期
		if p.isDate(value) {
			dateCount++
			continue
		}
	}

	// 根据统计结果判断类型（需要80%以上的样本符合）
	threshold := float64(totalCount) * 0.8

	if float64(boolCount) >= threshold {
		return datatype.FieldTypeBool
	}
	if float64(intCount) >= threshold {
		return datatype.FieldTypeInt
	}
	if float64(floatCount+intCount) >= threshold {
		return datatype.FieldTypeDouble // CSV 中的浮点数默认为双精度
	}
	if float64(dateCount) >= threshold {
		return datatype.FieldTypeTimestamp
	}

	return datatype.FieldTypeString
}

func (p *Plugin) readCell(s string, column *format.RecordIntegerColumn, index int) (any, error) {
	v := p.convertValue(s)
	if err := column.Observe(v); err != nil {
		return nil, fmt.Errorf("column %d: %w", index+1, err)
	}
	return v, nil
}

// convertValue 将字符串转换为适当的类型
func (p *Plugin) convertValue(s string) interface{} {
	s = strings.TrimSpace(s)

	if s == "" || strings.EqualFold(s, "null") || strings.EqualFold(s, "na") {
		return nil
	}

	// 尝试整数
	if v, ok := format.ParseRecordInteger(s); ok {
		return v
	}

	// 尝试浮点数
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}

	// 尝试布尔值。数值型 1/0 已在前面归为数值。
	if p.isBool(s) {
		lower := strings.ToLower(s)
		return lower == "true" || lower == "yes" || lower == "t" || lower == "y"
	}

	return s
}

// isBool 检查是否为布尔值
func (p *Plugin) isBool(s string) bool {
	s = strings.ToLower(s)
	return s == "true" || s == "false" || s == "yes" || s == "no" ||
		s == "1" || s == "0" || s == "t" || s == "f" || s == "y" || s == "n"
}

// isDate 简单的日期检测
func (p *Plugin) isDate(s string) bool {
	datePatterns := []string{
		"2006-01-02",
		"2006/01/02",
		"01-02-2006",
		"01/02/2006",
		"2006-01-02 15:04:05",
		"02-Jan-2006",
	}

	for _, pattern := range datePatterns {
		if len(s) == len(pattern) {
			match := true
			for i, ch := range pattern {
				if ch >= '0' && ch <= '9' {
					if i >= len(s) || (s[i] < '0' || s[i] > '9') {
						match = false
						break
					}
				} else if ch != rune(s[i]) {
					match = false
					break
				}
			}
			if match {
				return true
			}
		}
	}
	return false
}

func init() {
	_ = format.RegisterFormatPlugin(NewPlugin(nil))
	_ = format.RegisterFormatPlugin(NewTSVPlugin(nil))
}
