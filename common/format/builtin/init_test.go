package builtin

import (
	"strings"
	"testing"

	"github.com/addp/common/format"
)

func TestDocumentFormatSnapshotsReflectBackendParsingBoundary(t *testing.T) {
	tests := []struct {
		formatType     format.FormatType
		wantInfo       bool
		wantTextReader bool
	}{
		{formatType: format.FormatPDF, wantInfo: true},
		{formatType: format.FormatDOC},
		{formatType: format.FormatDOCX, wantInfo: true, wantTextReader: true},
		{formatType: format.FormatRTF},
		{formatType: format.FormatPPTX, wantInfo: true, wantTextReader: true},
		{formatType: format.FormatXML, wantInfo: true, wantTextReader: true},
		{formatType: format.FormatWPS},
	}

	for _, tt := range tests {
		t.Run(string(tt.formatType), func(t *testing.T) {
			snapshot, ok := format.GetFormatCapabilitySnapshot(tt.formatType)
			if !ok {
				t.Fatalf("expected capability snapshot for %s", tt.formatType)
			}
			if !snapshot.Implementations.FormatPlugin {
				t.Fatalf("%s implementations = %#v, want format plugin", tt.formatType, snapshot.Implementations)
			}
			if snapshot.Implementations.DocumentInfoProvider != tt.wantInfo {
				t.Fatalf("%s document info provider = %v, want %v", tt.formatType, snapshot.Implementations.DocumentInfoProvider, tt.wantInfo)
			}
			if snapshot.Implementations.DocumentTextReader != tt.wantTextReader {
				t.Fatalf("%s document text reader = %v, want %v", tt.formatType, snapshot.Implementations.DocumentTextReader, tt.wantTextReader)
			}
		})
	}
}

func TestUnknownFormatSnapshotRegistersBinaryReader(t *testing.T) {
	reader, err := format.GetBinaryContentReader(format.FormatUnknown)
	if err != nil {
		t.Fatalf("GetBinaryContentReader(unknown) error = %v", err)
	}
	content, err := reader.ReadBinaryContent(t.Context(), strings.NewReader("abc"), 2, nil)
	if err != nil {
		t.Fatalf("ReadBinaryContent() error = %v", err)
	}
	if string(content.Bytes) != "ab" || !content.Truncated {
		t.Fatalf("content = %#v, want truncated ab", content)
	}

	snapshot, ok := format.GetFormatCapabilitySnapshot(format.FormatUnknown)
	if !ok {
		t.Fatal("expected unknown capability snapshot")
	}
	if !snapshot.Implementations.FormatPlugin {
		t.Fatalf("unknown implementations = %#v, want format plugin", snapshot.Implementations)
	}
	if !snapshot.Implementations.BinaryContentReader {
		t.Fatalf("unknown implementations = %#v, want binary content reader", snapshot.Implementations)
	}
}

func TestRuntimeTableFormatsExposeFactoryWithoutStreamProviders(t *testing.T) {
	for _, formatType := range []format.FormatType{format.FormatORC} {
		t.Run(string(formatType), func(t *testing.T) {
			snapshot, ok := format.GetFormatCapabilitySnapshot(formatType)
			if !ok {
				t.Fatalf("expected capability snapshot for %s", formatType)
			}
			if !snapshot.Implementations.FormatPlugin {
				t.Fatalf("%s implementations = %#v, want descriptor plugin", formatType, snapshot.Implementations)
			}
			if !snapshot.Implementations.RuntimeTable {
				t.Fatal("runtime single-file table factory is missing")
			}
			if len(snapshot.Descriptor.Layouts) != 1 || snapshot.Descriptor.Layouts[0] != format.LayoutSingle {
				t.Fatal("runtime ORC must only advertise single layout")
			}
			if snapshot.Implementations.TableInfoProvider ||
				snapshot.Implementations.TableSampleReader ||
				snapshot.Implementations.TableReaderProvider ||
				snapshot.Implementations.TableWriterProvider ||
				snapshot.Implementations.ScopeTableReader {
				t.Fatalf("%s must not expose unbound stream or scope table providers: %#v", formatType, snapshot.Implementations)
			}
		})
	}
}

func TestAvroExposesSingleFileReadersOnly(t *testing.T) {
	snapshot, ok := format.GetFormatCapabilitySnapshot(format.FormatAvro)
	if !ok || !snapshot.Implementations.TableInfoProvider || !snapshot.Implementations.TableSampleReader || !snapshot.Implementations.TableReaderProvider {
		t.Fatalf("Avro single-file readers missing: %#v", snapshot)
	}
	if snapshot.Implementations.TableWriterProvider || snapshot.Implementations.ScopeTableReader {
		t.Fatalf("Avro must not advertise unimplemented writer/scope reader: %#v", snapshot.Implementations)
	}
	if got := format.DetectFormat("unknown.bin", []byte{'O', 'b', 'j', 1}); got != format.FormatAvro {
		t.Fatalf("OCF signature detected as %q", got)
	}
}

func TestMDBWeakIdentityBelongsOnlyToAccess(t *testing.T) {
	if detected := format.DetectFormat("source.mdb", nil); detected != format.FormatAccess {
		t.Fatalf("DetectFormat(source.mdb) = %q, want access", detected)
	}
	access, ok := format.GetFormatCapabilitySnapshot(format.FormatAccess)
	if !ok || !access.Implementations.RuntimeFormatDetector {
		t.Fatalf("access capability snapshot = %#v, want runtime format detector", access)
	}
	pgeo, ok := format.GetFormatCapabilitySnapshot(format.FormatPGeo)
	if !ok {
		t.Fatal("expected PGeo capability snapshot")
	}
	if len(pgeo.Descriptor.Identification.Extensions) != 0 || len(pgeo.Descriptor.Identification.MimeTypes) != 0 {
		t.Fatalf("PGeo weak identification = %#v, want none", pgeo.Descriptor.Identification)
	}
}

func TestPointCloudFormatsExposeExpectedProviders(t *testing.T) {
	tests := []struct {
		formatType format.FormatType
		wantInfo   bool
	}{
		{formatType: format.FormatLAS, wantInfo: true},
		{formatType: format.FormatLAZ, wantInfo: true},
		{formatType: format.FormatCOPC, wantInfo: true},
		{formatType: format.FormatE57, wantInfo: true},
		{formatType: format.FormatPCD, wantInfo: true},
		{formatType: format.FormatXYZ, wantInfo: true},
	}

	for _, tt := range tests {
		t.Run(string(tt.formatType), func(t *testing.T) {
			snapshot, ok := format.GetFormatCapabilitySnapshot(tt.formatType)
			if !ok {
				t.Fatalf("expected capability snapshot for %s", tt.formatType)
			}
			if !snapshot.Implementations.FormatPlugin {
				t.Fatalf("%s implementations = %#v, want format plugin", tt.formatType, snapshot.Implementations)
			}
			if snapshot.Descriptor.DataType != "point_cloud" {
				t.Fatalf("%s data_type = %q, want point_cloud", tt.formatType, snapshot.Descriptor.DataType)
			}
			if snapshot.Implementations.PointCloudInfoProvider != tt.wantInfo {
				t.Fatalf("%s point cloud info provider = %v, want %v", tt.formatType, snapshot.Implementations.PointCloudInfoProvider, tt.wantInfo)
			}
		})
	}
}

func TestWholeScopePointCloudFormatsExposeScopeProviders(t *testing.T) {
	snapshot, ok := format.GetFormatCapabilitySnapshot(format.FormatEPT)
	if !ok {
		t.Fatal("expected capability snapshot for ept")
	}
	if !snapshot.Implementations.FormatPlugin {
		t.Fatalf("ept implementations = %#v, want format plugin", snapshot.Implementations)
	}
	if snapshot.Descriptor.DataType != "point_cloud" {
		t.Fatalf("ept data_type = %q, want point_cloud", snapshot.Descriptor.DataType)
	}
	if !snapshot.Implementations.ScopePointCloudInfoProvider {
		t.Fatalf("ept implementations = %#v, want scope point cloud provider", snapshot.Implementations)
	}
	if snapshot.Implementations.PointCloudInfoProvider {
		t.Fatalf("ept should not expose single-resource point cloud provider: %#v", snapshot.Implementations)
	}
}

func TestVectorExchangeFormatsUseRuntimeContainerReaders(t *testing.T) {
	for _, candidate := range []struct {
		formatType format.FormatType
		filename   string
	}{
		{format.FormatKML, "sites.KML"}, {format.FormatKMZ, "sites.KMZ"},
		{format.FormatGML, "sites.gml"}, {format.FormatTopoJSON, "sites.topojson"},
	} {
		t.Run(string(candidate.formatType), func(t *testing.T) {
			if got := format.DetectFormat(candidate.filename, nil); got != candidate.formatType {
				t.Fatalf("detected %s", got)
			}
			snapshot, ok := format.GetFormatCapabilitySnapshot(candidate.formatType)
			if !ok || snapshot.Descriptor.DataType != "container" {
				t.Fatalf("snapshot = %#v", snapshot)
			}
			if _, err := format.GetRuntimeContainerInfoProviderFactory(candidate.formatType); err != nil {
				t.Fatal(err)
			}
			if _, err := format.GetRuntimeScopeTableReaderFactory(candidate.formatType); err != nil {
				t.Fatal(err)
			}
			if _, err := format.GetRuntimeScopeTableWriterFactory(candidate.formatType); err == nil {
				t.Fatal("unexpected writer")
			}
			_, writerErr := format.GetTableWriterProvider(candidate.formatType)
			if (writerErr == nil) != (candidate.formatType == format.FormatKML) {
				t.Fatalf("single writer for %s: %v", candidate.formatType, writerErr)
			}
			if format.IsDocumentFormat(candidate.formatType) || !format.IsGeospatialFormat(candidate.formatType) {
				t.Fatal("wrong format classification")
			}
		})
	}
}

func TestTopologyIdentityDoesNotClaimOrdinaryJSON(t *testing.T) {
	for _, candidate := range []struct {
		content string
		want    format.FormatType
	}{
		{`{"type":"Topology","objects":{},"arcs":[]}`, format.FormatTopoJSON},
		{`{"type":"Topology","objects":{"large":{"type":"GeometryCollection","geometries":[`, format.FormatTopoJSON},
		{`{"type":"Topology"}`, format.FormatJSON},
		{`{"objects":{},"arcs":[],"type":"Topology"}`, format.FormatTopoJSON},
		{`{"type":"Topology","objects":[] ,"arcs":[]}`, format.FormatJSON},
		{`{"record":{"type":"Topology","objects":{},"arcs":[]}}`, format.FormatJSON},
		{`{"type":"FeatureCollection","features":[]}`, format.FormatGeoJSON},
		{`[{"id":1}]`, format.FormatJSON},
	} {
		if got := format.DetectFormat("source.json", []byte(candidate.content)); got != candidate.want {
			t.Errorf("%s: got %s, want %s", candidate.content, got, candidate.want)
		}
	}
	if got := format.DetectFormat("source.xml", []byte(`<root/>`)); got != format.FormatXML {
		t.Fatalf("ordinary XML = %s", got)
	}
}

func TestGRIBExposesOnlyBoundedContainerReads(t *testing.T) {
	snapshot, ok := format.GetFormatCapabilitySnapshot(format.FormatGRIB)
	if !ok || !snapshot.Implementations.RuntimeContainerInfo || !snapshot.Implementations.RuntimeContainerSlice || snapshot.Implementations.TableReaderProvider || snapshot.Implementations.TableWriterProvider {
		t.Fatalf("incorrect GRIB capabilities: %#v", snapshot)
	}
}

func TestFeatherRuntimeIdentityIsSingleReadOnlyFile(t *testing.T) {
	snapshot, ok := format.GetFormatCapabilitySnapshot(format.FormatFeather)
	if !ok || !snapshot.Implementations.RuntimeTable || snapshot.Implementations.TableWriterProvider || snapshot.Implementations.TableSampleReader {
		t.Fatalf("invalid Feather capability: %#v", snapshot)
	}
	if len(snapshot.Descriptor.Layouts) != 1 || snapshot.Descriptor.Layouts[0] != format.LayoutSingle {
		t.Fatal("Feather advertised another layout")
	}
	for _, name := range []string{"sample.feather", "sample.arrow"} {
		if format.DetectFormat(name, nil) != format.FormatFeather {
			t.Fatal("Feather missing:", name)
		}
	}
	if format.DetectFormat("unknown.bin", []byte("ARROW1")) != format.FormatFeather {
		t.Fatal("Arrow file signature missing")
	}
}

func TestIcebergFormatRequiresCatalogEvidence(t *testing.T) {
	if got := format.NormalizeFormat("iceberg"); got != format.FormatIceberg {
		t.Fatalf("catalog format = %s", got)
	}
	for _, path := range []string{"orders.iceberg", "warehouse/metadata/v1.metadata.json", "data/part-0.parquet"} {
		if got := format.DetectFormat(path, nil); got == format.FormatIceberg {
			t.Fatalf("%s identified as a catalog table", path)
		}
	}
	if _, err := format.GetScopeTableReaderProvider(format.FormatIceberg); err == nil {
		t.Fatal("directory reader advertised for catalog table")
	}
}
