package executor

import (
	"context"
	"github.com/addp/common/datatype"
	"io"
	"strings"
	"testing"

	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	csvformat "github.com/addp/common/format/plugins/csv"
	"github.com/addp/common/resume"
)

func TestTableTransferExecutorWritesEncodedCSVToNativeTable(t *testing.T) {
	reader := &fakeContentReader{content: "id,name\n1,Alice\n2,Bob\n3,Carol\n"}
	writer := &fakeBatchWriter{}
	preparer := &fakeTableWritePreparer{}
	exec := &TableTransferExecutor{
		SourceContentReader:     reader,
		SourceTableReadProvider: csvformat.NewPlugin(nil),
		TargetNativePreparer:    preparer,
		TargetNativeWriter:      writer,
	}

	metrics, err := exec.Execute(context.Background(), TableTransferPlan{
		Source:    TableSourcePlan{Kind: TableEndpointEncoded, Format: format.FormatCSV},
		Target:    TableTargetPlan{Kind: TableEndpointNative},
		BatchSize: 2,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if metrics.RecordsRead != 3 || metrics.RecordsWritten != 3 || metrics.Batches != 2 {
		t.Fatalf("metrics = %#v, want 3 read/written and 2 batches", metrics)
	}
	if len(writer.batches) != 2 {
		t.Fatalf("written batches = %d, want 2", len(writer.batches))
	}
	if got := writer.batches[0].Rows[0]["name"]; got != "Alice" {
		t.Fatalf("first row name = %#v, want Alice", got)
	}
	if len(reader.opens) != 1 || reader.opens[0] != 0 {
		t.Fatalf("source open offsets = %#v, want one full read", reader.opens)
	}
	if len(preparer.fields) != 2 || preparer.fields[0].Name != "id" {
		t.Fatalf("prepare fields = %#v, want CSV inferred fields", preparer.fields)
	}
}

func TestEncodedDelimitedSourcePreservesFirstRowAndMetaTypes(t *testing.T) {
	for _, tsv := range []bool{false, true} {
		for _, project := range []bool{false, true} {
			name := "csv"
			provider := csvformat.NewPlugin(nil)
			content := "1,Alice\n2,Bob\n"
			if tsv {
				name = "tsv"
				provider = csvformat.NewTSVPlugin(nil)
				content = strings.ReplaceAll(content, ",", "\t")
			}
			t.Run(name+map[bool]string{false: "/all", true: "/project-reorder"}[project], func(t *testing.T) {
				options := format.DefaultParseOptions()
				options.HasHeader = false
				if tsv {
					options.Delimiter = '\t'
				}
				info := &datatype.TableInfo{Fields: []datatype.FieldInfo{{Name: "Column1", Type: datatype.FieldTypeBigInt}, {Name: "Column2", Type: datatype.FieldTypeString}}}
				writer := &fakeBatchWriter{}
				preparer := &fakeTableWritePreparer{}
				plan := TableTransferPlan{Source: TableSourcePlan{Kind: TableEndpointEncoded, ParseOptions: options, TableInfo: info}, Target: TableTargetPlan{Kind: TableEndpointNative}, BatchSize: 1}
				idName := "Column1"
				if project {
					options.FieldSelection = &format.FieldSelectionOptions{Include: []string{"Column2", "Column1"}, MissingFieldPolicy: format.MissingFieldError}
					plan.Transforms = []TableTransformPlan{{Type: "field_mapping", FieldMapping: &FieldMappingTransformPlan{Mode: FieldMappingModeProject, Fields: []FieldMappingFieldPlan{{Source: "Column2", Target: "name"}, {Source: "Column1", Target: "id"}}}}}
					idName = "id"
				}
				exec := &TableTransferExecutor{SourceContentReader: &fakeContentReader{content: content}, SourceTableReadProvider: provider, TargetNativePreparer: preparer, TargetNativeWriter: writer}
				metrics, err := exec.Execute(context.Background(), plan)
				if err != nil {
					t.Fatal(err)
				}
				if metrics.RecordsRead != 2 || metrics.RecordsWritten != 2 || len(writer.batches) != 2 || writer.batches[0].Rows[0][idName] != int64(1) {
					t.Fatalf("first row or batch lost: %+v / %+v", metrics, writer.batches)
				}
				idIndex := 0
				if project {
					idIndex = 1
				}
				if preparer.fields[idIndex].Type != datatype.FieldTypeBigInt {
					t.Fatalf("Meta type replaced by reader string: %+v", preparer.fields)
				}
				if len(info.Fields) != 2 || info.Fields[0].Name != "Column1" {
					t.Fatal("source declaration mutated")
				}
			})
		}
	}
}

func TestEncodedSourceRejectsFieldConflictBeforeAnyTargetEffects(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		fields        []datatype.FieldInfo
		header        bool
	}{
		{"header-mode", "1,Alice\n2,Bob\n", []datatype.FieldInfo{{Name: "id"}, {Name: "name"}}, false},
		{"field-order", "id,name\n1,Alice\n", []datatype.FieldInfo{{Name: "name"}, {Name: "id"}}, true},
		{"field-count", "id,name\n1,Alice\n", []datatype.FieldInfo{{Name: "id"}}, true},
		{"private-header", "private_user_value,private_token_value\n1,Alice\n", []datatype.FieldInfo{{Name: "id"}, {Name: "name"}}, true},
	} {
		for _, encodedTarget := range []bool{false, true} {
			for _, passthrough := range []bool{false, true} {
				t.Run(tc.name+map[bool]string{false: "/native", true: "/encoded"}[encodedTarget]+map[bool]string{false: "/all", true: "/passthrough"}[passthrough], func(t *testing.T) {
					source := &headerTrackedContent{fakeContentReader: fakeContentReader{content: tc.content}}
					native := &fakeNativeTableWriter{}
					output := &headerTargetContent{}
					provider := &headerTrackedProvider{TableReaderProvider: csvformat.NewPlugin(nil)}
					options := format.DefaultParseOptions()
					options.HasHeader = tc.header
					plan := TableTransferPlan{Source: TableSourcePlan{Kind: TableEndpointEncoded, ParseOptions: options, TableInfo: &datatype.TableInfo{Fields: tc.fields}}, Target: TableTargetPlan{Kind: TableEndpointNative, DeleteBeforeWrite: true}}
					exec := &TableTransferExecutor{SourceContentReader: source, SourceTableReadProvider: provider, TargetNativePreparer: native, TargetNativeWriter: native, TargetDeleteProvider: native}
					if encodedTarget {
						plan.Target.Kind = TableEndpointEncoded
						exec.TargetContentWriter = output
						exec.TargetTableWriterProvider = csvformat.NewPlugin(nil)
					}
					if passthrough {
						plan.Transforms = []TableTransformPlan{{Type: "field_mapping", FieldMapping: &FieldMappingTransformPlan{Mode: FieldMappingModePassthrough, Fields: []FieldMappingFieldPlan{{Source: "id", Target: "copied_id"}}}}}
					}
					_, err := exec.Execute(context.Background(), plan)
					if err == nil {
						t.Fatal("source field conflict silently accepted")
					}
					if !strings.Contains(err.Error(), "encoded source field") || strings.Contains(err.Error(), "private_user_value") || strings.Contains(err.Error(), "private_token_value") {
						t.Fatalf("wrong or unsafe mismatch diagnostic: %v", err)
					}
					if native.deleted || len(native.preparedFields) > 0 || len(native.batches) > 0 || output.creates > 0 {
						t.Fatal("target effects occurred before source validation")
					}
					if source.closed != 1 {
						t.Fatalf("source closes=%d, want1", source.closed)
					}
					if provider.closed != 1 {
						t.Fatalf("format reader closes=%d, want1", provider.closed)
					}
				})
			}
		}
	}
}

func TestDelimitedAmbiguousHeadersStopBeforeTargetChanges(t *testing.T) {
	for _, tc := range []struct {
		provider      *csvformat.Plugin
		content, want string
	}{
		{csvformat.NewPlugin(nil), "a,,c\nleft,middle,right\n", "empty table header at column 2"},
		{csvformat.NewTSVPlugin(nil), "id\tid\nfirst\tsecond\n", "duplicate table header at column 2 (first at column 1)"},
	} {
		t.Run(string(tc.provider.Format()), func(t *testing.T) {
			source := &headerTrackedContent{fakeContentReader: fakeContentReader{content: tc.content}}
			target := &fakeNativeTableWriter{}
			exec := &TableTransferExecutor{SourceContentReader: source, SourceTableReadProvider: tc.provider, TargetNativePreparer: target, TargetNativeWriter: target, TargetDeleteProvider: target}
			_, err := exec.Execute(t.Context(), TableTransferPlan{
				Source: TableSourcePlan{Kind: TableEndpointEncoded, Format: tc.provider.Format()},
				Target: TableTargetPlan{Kind: TableEndpointNative, DeleteBeforeWrite: true},
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected source diagnostic: %v", err)
			}
			if target.deleted || len(target.preparedFields) > 0 || len(target.batches) > 0 || source.closed != 1 {
				t.Fatalf("target changed or source not closed: target=%+v source closes=%d", target, source.closed)
			}
		})
	}
}

func TestEncodedDelimitedHeaderOnlyPreservesDeclaredEmptyTable(t *testing.T) {
	for _, tsv := range []bool{false, true} {
		provider := csvformat.NewPlugin(nil)
		content := "id,name\n"
		options := format.DefaultParseOptions()
		if tsv {
			provider = csvformat.NewTSVPlugin(nil)
			content = "id\tname\n"
			options.Delimiter = '\t'
		}
		writer := &fakeBatchWriter{}
		preparer := &fakeTableWritePreparer{}
		info := &datatype.TableInfo{Fields: []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt}, {Name: "name", Type: datatype.FieldTypeString}}}
		exec := &TableTransferExecutor{SourceContentReader: &fakeContentReader{content: content}, SourceTableReadProvider: provider, TargetNativePreparer: preparer, TargetNativeWriter: writer}
		metrics, err := exec.Execute(context.Background(), TableTransferPlan{Source: TableSourcePlan{Kind: TableEndpointEncoded, ParseOptions: options, TableInfo: info}, Target: TableTargetPlan{Kind: TableEndpointNative}})
		if err != nil {
			t.Fatal(err)
		}
		if metrics.RecordsRead != 0 || metrics.RecordsWritten != 0 || len(writer.batches) != 0 || len(preparer.fields) != 2 || preparer.fields[0].Type != datatype.FieldTypeBigInt {
			t.Fatalf("empty table declaration lost: %+v / %+v", metrics, preparer.fields)
		}
	}
}

type headerTrackedProvider struct {
	format.TableReaderProvider
	closed int
}

func (p *headerTrackedProvider) OpenTableReader(ctx context.Context, input io.Reader, options *format.ParseOptions) (format.TableReader, error) {
	reader, err := p.TableReaderProvider.OpenTableReader(ctx, input, options)
	if err != nil {
		return nil, err
	}
	return &headerTrackedTableReader{TableReader: reader, closed: &p.closed}, nil
}

type headerTrackedTableReader struct {
	format.TableReader
	closed *int
}

func (r *headerTrackedTableReader) Close(ctx context.Context) error {
	*r.closed++
	return r.TableReader.Close(ctx)
}

type headerTrackedContent struct {
	fakeContentReader
	closed int
}

func (r *headerTrackedContent) OpenContent(ctx context.Context, conn engineplugin.ConnectionInfo, path engineplugin.EngineCatalogPath, options engineplugin.ReadOptions) (io.ReadCloser, error) {
	input, err := r.fakeContentReader.OpenContent(ctx, conn, path, options)
	if err != nil {
		return nil, err
	}
	return headerTrackedInput{ReadCloser: input, closed: &r.closed}, nil
}

type headerTrackedInput struct {
	io.ReadCloser
	closed *int
}

func (r headerTrackedInput) Close() error { *r.closed++; return r.ReadCloser.Close() }

type headerTargetContent struct {
	fakeContentWriter
	creates int
}

func (w *headerTargetContent) CreateContent(ctx context.Context, conn engineplugin.ConnectionInfo, path engineplugin.EngineCatalogPath, options engineplugin.WriteOptions) (io.WriteCloser, error) {
	w.creates++
	return w.fakeContentWriter.CreateContent(ctx, conn, path, options)
}

func TestTableTransferExecutorPreparesNativeTargetOnce(t *testing.T) {
	reader := &fakeContentReader{content: "id,name\n1,Alice\n2,Bob\n"}
	preparer := &fakeTableWritePreparer{}
	exec := &TableTransferExecutor{
		SourceContentReader:     reader,
		SourceInfoProvider:      csvformat.NewPlugin(nil),
		SourceTableReadProvider: csvformat.NewPlugin(nil),
		TargetNativePreparer:    preparer,
		TargetNativeWriter:      &fakeBatchWriter{},
	}

	_, err := exec.Execute(context.Background(), TableTransferPlan{
		Source:    TableSourcePlan{Kind: TableEndpointEncoded, Format: format.FormatCSV},
		Target:    TableTargetPlan{Kind: TableEndpointNative},
		BatchSize: 1,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if len(preparer.fields) != 2 || preparer.fields[0].Name != "id" || preparer.fields[0].Type != "int" {
		t.Fatalf("prepare fields = %#v, want CSV inferred fields", preparer.fields)
	}
}

func TestTableInfoFieldsUseStandardTypes(t *testing.T) {
	fields := tableInfoFields(&datatype.TableInfo{
		Fields: []datatype.FieldInfo{
			{Name: "value", Type: datatype.FieldTypeFloat},
			{Name: "name", Type: datatype.FieldTypeString},
		},
	})

	if len(fields) != 2 {
		t.Fatalf("fields = %#v, want 2", fields)
	}
	if fields[0].Type != "float" || fields[1].Type != "string" {
		t.Fatalf("fields = %#v, want standard field types", fields)
	}
}

func TestTableInfoFieldsCarriesStandardFieldFacts(t *testing.T) {
	info := &datatype.TableInfo{
		Fields: []datatype.FieldInfo{
			{Name: "geom", Type: datatype.FieldTypeGeometry},
		},
	}
	fields := tableInfoFields(info)

	if len(fields) != 1 {
		t.Fatalf("fields = %#v, want one field", fields)
	}
	if fields[0].Type != datatype.FieldTypeGeometry {
		t.Fatalf("fields = %#v, want geometry field type", fields)
	}
}

func TestTableTransferExecutorPrepareAppendUsesTableInfo(t *testing.T) {
	reader := &fakeContentReader{content: "id,name\n1,Alice\n2,Bob\n"}
	preparer := &fakeTableWritePreparer{}
	exec := &TableTransferExecutor{
		SourceContentReader:     reader,
		SourceInfoProvider:      csvformat.NewPlugin(nil),
		SourceTableReadProvider: csvformat.NewPlugin(nil),
		TargetNativePreparer:    preparer,
		TargetNativeWriter:      &fakeBatchWriter{},
	}

	_, err := exec.Execute(context.Background(), TableTransferPlan{
		Source:    TableSourcePlan{Kind: TableEndpointEncoded, Format: format.FormatCSV},
		Target:    TableTargetPlan{Kind: TableEndpointNative},
		BatchSize: 2,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if len(preparer.fields) != 2 || preparer.fields[0].Name != "id" || preparer.fields[0].Type != "int" {
		t.Fatalf("prepare fields = %#v, want CSV inferred fields", preparer.fields)
	}
	if len(reader.opens) != 2 {
		t.Fatalf("source open count = %d, want one describe open and one data reader open", len(reader.opens))
	}
}

func TestTableTransferExecutorPrefersNativeTableWriteSessionForCopy(t *testing.T) {
	reader := &fakeContentReader{content: "id,name\n1,Alice\n2,Bob\n3,Carol\n"}
	writer := &fakeBatchWriter{}
	preparer := &fakeTableWritePreparer{}
	exec := &TableTransferExecutor{
		SourceContentReader:        reader,
		SourceInfoProvider:         csvformat.NewPlugin(nil),
		SourceTableReadProvider:    csvformat.NewPlugin(nil),
		TargetNativePreparer:       preparer,
		TargetNativeWriter:         writer,
		TargetTableSessionProvider: writer,
	}

	metrics, err := exec.Execute(context.Background(), TableTransferPlan{
		Source: TableSourcePlan{Kind: TableEndpointEncoded, Format: format.FormatCSV},
		Target: TableTargetPlan{
			Kind:       TableEndpointNative,
			TableWrite: engineplugin.BatchWriteOptions{Method: "copy"},
		},
		BatchSize: 2,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if metrics.RecordsRead != 3 || metrics.RecordsWritten != 3 || metrics.Batches != 2 {
		t.Fatalf("metrics = %#v, want 3 read/written and 2 batches", metrics)
	}
	if len(writer.batches) != 0 {
		t.Fatalf("direct batches = %d, want 0 when session is used", len(writer.batches))
	}
	if len(writer.sessionBatches) != 2 {
		t.Fatalf("session batches = %d, want 2", len(writer.sessionBatches))
	}
	if !writer.sessionClosed || writer.sessionAborted {
		t.Fatalf("session closed=%v aborted=%v, want closed only", writer.sessionClosed, writer.sessionAborted)
	}
	if writer.sessionOptions.Method != "copy" {
		t.Fatalf("session method = %q, want copy", writer.sessionOptions.Method)
	}
	if len(writer.sessionOptions.Fields) != 2 || writer.sessionOptions.Fields[0].Name != "id" {
		t.Fatalf("session fields = %#v, want prepared fields", writer.sessionOptions.Fields)
	}
}

func TestTableTransferExecutorPassesResumeMarkerToNativeWriteSession(t *testing.T) {
	marker := &resume.Marker{Version: resume.MarkerVersionV1, Provider: "test.target"}
	reader := &fakeContentReader{content: "id,name\n1,Alice\n"}
	writer := &fakeBatchWriter{}
	preparer := &fakeTableWritePreparer{}
	exec := &TableTransferExecutor{
		SourceContentReader:        reader,
		SourceInfoProvider:         csvformat.NewPlugin(nil),
		SourceTableReadProvider:    csvformat.NewPlugin(nil),
		TargetNativePreparer:       preparer,
		TargetNativeWriter:         writer,
		TargetTableSessionProvider: writer,
	}

	_, err := exec.Execute(context.Background(), TableTransferPlan{
		Source: TableSourcePlan{Kind: TableEndpointEncoded, Format: format.FormatCSV},
		Target: TableTargetPlan{
			Kind:         TableEndpointNative,
			TableWrite:   engineplugin.BatchWriteOptions{Method: "copy"},
			ResumeMarker: marker,
		},
		BatchSize: 1,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if writer.sessionOptions.ResumeMarker == nil || writer.sessionOptions.ResumeMarker.Provider != "test.target" {
		t.Fatalf("session resume marker = %#v, want test.target marker", writer.sessionOptions.ResumeMarker)
	}
	if writer.sessionOptions.ResumeMarker == marker {
		t.Fatal("session resume marker reused original pointer, want cloned marker")
	}
}

func TestTableTransferExecutorPassesResumeMarkerToEncodedWriter(t *testing.T) {
	reader := &fakeContentReader{content: "id\n1\n"}
	writer := &fakeContentWriter{}
	exec := &TableTransferExecutor{
		SourceContentReader:       reader,
		SourceTableReadProvider:   csvformat.NewPlugin(nil),
		TargetContentWriter:       writer,
		TargetTableWriterProvider: csvformat.NewPlugin(nil),
	}

	_, err := exec.Execute(context.Background(), TableTransferPlan{
		Source: TableSourcePlan{
			Kind:   TableEndpointEncoded,
			Format: format.FormatCSV,
			TableInfo: &datatype.TableInfo{
				Fields: []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeString}},
			},
		},
		Target: TableTargetPlan{
			Kind:         TableEndpointEncoded,
			Format:       format.FormatCSV,
			ResumeMarker: &resume.Marker{Version: resume.MarkerVersionV1, Provider: "test.target"},
		},
		BatchSize: 1,
	})
	if err == nil {
		t.Fatal("Execute succeeded with encoded target resume marker, want provider unsupported error")
	}
	if !strings.Contains(err.Error(), "csv.table_writer") {
		t.Fatalf("error = %q, want csv.table_writer unsupported error", err)
	}
}

func TestTableTransferExecutorPrefersNativeTableWriteSessionForDefaultMethod(t *testing.T) {
	reader := &fakeContentReader{content: "id,name\n1,Alice\n2,Bob\n"}
	writer := &fakeBatchWriter{}
	preparer := &fakeTableWritePreparer{}
	exec := &TableTransferExecutor{
		SourceContentReader:        reader,
		SourceInfoProvider:         csvformat.NewPlugin(nil),
		SourceTableReadProvider:    csvformat.NewPlugin(nil),
		TargetNativePreparer:       preparer,
		TargetNativeWriter:         writer,
		TargetTableSessionProvider: writer,
	}

	_, err := exec.Execute(context.Background(), TableTransferPlan{
		Source:    TableSourcePlan{Kind: TableEndpointEncoded, Format: format.FormatCSV},
		Target:    TableTargetPlan{Kind: TableEndpointNative},
		BatchSize: 2,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if len(writer.batches) != 0 {
		t.Fatalf("direct batches = %d, want 0 when session is used", len(writer.batches))
	}
	if len(writer.sessionBatches) != 1 {
		t.Fatalf("session batches = %d, want 1", len(writer.sessionBatches))
	}
	if writer.sessionOptions.Method != "" {
		t.Fatalf("session method = %q, want empty writer default", writer.sessionOptions.Method)
	}
}

func TestTableTransferExecutorRequiresNativePreparer(t *testing.T) {
	exec := &TableTransferExecutor{
		SourceContentReader:     &fakeContentReader{},
		SourceTableReadProvider: csvformat.NewPlugin(nil),
		TargetNativeWriter:      &fakeBatchWriter{},
	}

	_, err := exec.Execute(context.Background(), TableTransferPlan{
		Source: TableSourcePlan{Kind: TableEndpointEncoded, Format: format.FormatCSV},
		Target: TableTargetPlan{Kind: TableEndpointNative},
	})
	if err == nil {
		t.Fatal("Execute succeeded, want missing preparer error")
	}
	if !strings.Contains(err.Error(), "table write prepare") {
		t.Fatalf("error = %q, want table write prepare", err)
	}
}

func TestNewTableTransferExecutorLoadsEncodedToNativeProvidersFromRegistry(t *testing.T) {
	source := &fakeContentReader{engineType: "registry_import_source"}
	target := &fakeBatchWriter{engineType: "registry_import_target"}
	engineplugin.Register(source)
	engineplugin.Register(target)
	t.Cleanup(func() {
		engineplugin.Unregister(source.Type())
		engineplugin.Unregister(target.Type())
	})

	exec, err := NewTableTransferExecutor(source.Type(), target.Type(), format.FormatCSV, "")
	if err != nil {
		t.Fatalf("NewTableTransferExecutor failed: %v", err)
	}
	if exec.SourceContentReader != source {
		t.Fatalf("reader = %#v, want registered source", exec.SourceContentReader)
	}
	if exec.TargetNativeWriter != target {
		t.Fatalf("writer = %#v, want registered target", exec.TargetNativeWriter)
	}
	if exec.SourceTableReadProvider == nil || exec.SourceTableReadProvider.Format() != format.FormatCSV {
		t.Fatalf("table read provider = %#v, want csv", exec.SourceTableReadProvider)
	}
}

type fakeContentReader struct {
	engineType string
	content    string
	opens      []int64
}

func (r *fakeContentReader) Type() string {
	if r.engineType != "" {
		return r.engineType
	}
	return "fake_content_reader"
}

func (r *fakeContentReader) DisplayName() string { return "Fake Content Reader" }

func (r *fakeContentReader) EngineOrigin() string { return "general" }

func (r *fakeContentReader) DefaultPort() int { return 0 }

func (r *fakeContentReader) RequiredFields() []string { return nil }

func (r *fakeContentReader) SensitiveFields() []string { return nil }

func (r *fakeContentReader) ValidateConnectionInfo(engineplugin.ConnectionInfo) error { return nil }

func (r *fakeContentReader) TestConnection(context.Context, engineplugin.ConnectionInfo) error {
	return nil
}

func (r *fakeContentReader) Capabilities() engineplugin.EngineCapabilities {
	return engineplugin.EngineCapabilities{}
}

func (r *fakeContentReader) StoreSemantics() engineplugin.StoreSemantics {
	return engineplugin.StoreSemantics{}
}

func (r *fakeContentReader) OpenContent(_ context.Context, _ engineplugin.ConnectionInfo, _ engineplugin.EngineCatalogPath, opts engineplugin.ReadOptions) (io.ReadCloser, error) {
	r.opens = append(r.opens, opts.Offset)
	return io.NopCloser(strings.NewReader(r.content)), nil
}

type fakeBatchWriter struct {
	engineType     string
	batches        []*engineplugin.BatchData
	sessionOptions engineplugin.TableWriteSessionOptions
	sessionBatches []*engineplugin.BatchData
	sessionClosed  bool
	sessionAborted bool
}

func (w *fakeBatchWriter) Type() string {
	if w.engineType != "" {
		return w.engineType
	}
	return "fake_batch_writer"
}

func (w *fakeBatchWriter) DisplayName() string { return "Fake Batch Writer" }

func (w *fakeBatchWriter) EngineOrigin() string { return "general" }

func (w *fakeBatchWriter) DefaultPort() int { return 0 }

func (w *fakeBatchWriter) RequiredFields() []string { return nil }

func (w *fakeBatchWriter) SensitiveFields() []string { return nil }

func (w *fakeBatchWriter) ValidateConnectionInfo(engineplugin.ConnectionInfo) error { return nil }

func (w *fakeBatchWriter) TestConnection(context.Context, engineplugin.ConnectionInfo) error {
	return nil
}

func (w *fakeBatchWriter) Capabilities() engineplugin.EngineCapabilities {
	return engineplugin.EngineCapabilities{}
}

func (w *fakeBatchWriter) StoreSemantics() engineplugin.StoreSemantics {
	return engineplugin.StoreSemantics{}
}

func (w *fakeBatchWriter) WriteBatch(_ context.Context, _ engineplugin.ConnectionInfo, _ engineplugin.EngineCatalogPath, batch *engineplugin.BatchData, _ engineplugin.BatchWriteOptions) error {
	w.batches = append(w.batches, batch)
	return nil
}

func (w *fakeBatchWriter) OpenTableWriteSession(_ context.Context, _ engineplugin.ConnectionInfo, _ engineplugin.EngineCatalogPath, opts engineplugin.TableWriteSessionOptions) (engineplugin.TableWriteSession, error) {
	w.sessionOptions = opts
	return &fakeTableWriteSession{writer: w}, nil
}

type fakeTableWriteSession struct {
	writer *fakeBatchWriter
}

func (s *fakeTableWriteSession) WriteBatch(_ context.Context, batch *engineplugin.BatchData) error {
	s.writer.sessionBatches = append(s.writer.sessionBatches, batch)
	return nil
}

func (s *fakeTableWriteSession) Close(context.Context) error {
	s.writer.sessionClosed = true
	return nil
}

func (s *fakeTableWriteSession) Abort(context.Context) error {
	s.writer.sessionAborted = true
	return nil
}

type fakeTableWritePreparer struct {
	fields []datatype.FieldInfo
}

func (p *fakeTableWritePreparer) Type() string { return "fake_table_write_preparer" }

func (p *fakeTableWritePreparer) DisplayName() string { return "Fake Table Write Preparer" }

func (p *fakeTableWritePreparer) EngineOrigin() string { return "general" }

func (p *fakeTableWritePreparer) DefaultPort() int { return 0 }

func (p *fakeTableWritePreparer) RequiredFields() []string { return nil }

func (p *fakeTableWritePreparer) SensitiveFields() []string { return nil }

func (p *fakeTableWritePreparer) ValidateConnectionInfo(engineplugin.ConnectionInfo) error {
	return nil
}

func (p *fakeTableWritePreparer) TestConnection(context.Context, engineplugin.ConnectionInfo) error {
	return nil
}

func (p *fakeTableWritePreparer) Capabilities() engineplugin.EngineCapabilities {
	return engineplugin.EngineCapabilities{}
}

func (p *fakeTableWritePreparer) StoreSemantics() engineplugin.StoreSemantics {
	return engineplugin.StoreSemantics{}
}

func (p *fakeTableWritePreparer) PrepareTableWrite(_ context.Context, _ engineplugin.ConnectionInfo, _ engineplugin.EngineCatalogPath, opts engineplugin.TableWriteOptions) error {
	p.fields = append([]datatype.FieldInfo(nil), opts.Fields...)
	return nil
}
