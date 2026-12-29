package dataitem_test

import (
	"testing"

	. "github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	_ "github.com/addp/common/format/builtin"
)

func TestResolveItemsGroupsShapefileRefs(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindContainer,
		Candidates: []Candidate{
			{Path: "roads.shp", Name: "roads.shp", SizeBytes: &size},
			{Path: "roads.shx", Name: "roads.shx", SizeBytes: &size},
			{Path: "roads.dbf", Name: "roads.dbf", SizeBytes: &size},
			{Path: "roads.prj", Name: "roads.prj", SizeBytes: &size},
			{Path: "readme.md", Name: "readme.md", SizeBytes: &size},
		},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %#v, want shapefile + markdown", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutMulti || item.Format != "shapefile" || item.PrimaryContentPath != "roads.shp" {
		t.Fatalf("first item = %#v, want multi shapefile", item)
	}
	if len(item.RefList) != 4 {
		t.Fatalf("refs = %#v, want 4", item.RefList)
	}
	if !result.Claims["roads.shp"] || !result.Claims["roads.shx"] || !result.Claims["roads.dbf"] {
		t.Fatalf("claims = %#v, want shapefile refs claimed", result.Claims)
	}
	if result.Items[1].Layout != format.LayoutSingle || result.Items[1].DataType != datatype.Document {
		t.Fatalf("second item = %#v, want document single", result.Items[1])
	}
}

func TestResolveItemsGroupsShapefileMetadataXMLAndKeepsStandaloneXML(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		Candidates: []Candidate{
			{Path: "WGS84_Points.shp", Name: "WGS84_Points.shp", SizeBytes: &size},
			{Path: "WGS84_Points.shx", Name: "WGS84_Points.shx", SizeBytes: &size},
			{Path: "WGS84_Points.dbf", Name: "WGS84_Points.dbf", SizeBytes: &size},
			{Path: "WGS84_Points.shp.xml", Name: "WGS84_Points.shp.xml", ContentType: "application/xml", SizeBytes: &size},
			{Path: "catalog.xml", Name: "catalog.xml", ContentType: "application/xml", SizeBytes: &size},
		},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %#v, want shapefile and standalone XML", result.Items)
	}
	shapefile := result.Items[0]
	if shapefile.Format != string(format.FormatShapefile) || len(shapefile.RefList) != 4 {
		t.Fatalf("shapefile = %#v, want .shp.xml grouped as fourth ref", shapefile)
	}
	if !result.Claims["WGS84_Points.shp.xml"] {
		t.Fatalf("claims = %#v, want Shapefile metadata XML claimed", result.Claims)
	}
	var metadataRef *ItemRef
	for index := range shapefile.RefList {
		if shapefile.RefList[index].Role == "metadata" {
			metadataRef = &shapefile.RefList[index]
			break
		}
	}
	if metadataRef == nil || metadataRef.Extension != ".shp.xml" || metadataRef.Required {
		t.Fatalf("metadata ref = %#v, want optional Shapefile XML metadata", metadataRef)
	}
	standalone := result.Items[1]
	if standalone.Format != string(format.FormatXML) || standalone.DataType != datatype.Document || standalone.Layout != format.LayoutSingle {
		t.Fatalf("standalone item = %#v, want single XML document", standalone)
	}
}

func TestResolveItemsClaimsFileGDBDirectoryAsWholeContainer(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "arcgis/roads.gdb",
		Candidates: []Candidate{
			{Path: "arcgis/roads.gdb/a00000001.gdbtable", Name: "a00000001.gdbtable", SizeBytes: &size},
			{Path: "arcgis/roads.gdb/a00000001.gdbtablx", Name: "a00000001.gdbtablx", SizeBytes: &size},
			{Path: "arcgis/roads.gdb/a00000004.gdbtable", Name: "a00000004.gdbtable", SizeBytes: &size},
			{Path: "arcgis/roads.gdb/a00000004.spx", Name: "a00000004.spx", SizeBytes: &size},
			{Path: "arcgis/roads.gdb/gdb", Name: "gdb", SizeBytes: &size},
			{Path: "arcgis/roads.gdb/timestamps", Name: "timestamps", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %#v, want one FileGDB whole container", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutWhole || item.Format != string(format.FormatFileGDB) || item.DataType != datatype.Container || item.ScopePath != "arcgis/roads.gdb" {
		t.Fatalf("item = %#v, want FileGDB whole container", item)
	}
	if !result.Exclusive {
		t.Fatal("FileGDB whole scope must be exclusive")
	}
	for _, candidate := range result.Items[0].ClaimPaths {
		if !result.Claims[candidate] {
			t.Fatalf("candidate %q was not claimed: %#v", candidate, result.Claims)
		}
	}
	if len(result.Claims) != 6 {
		t.Fatalf("claims = %#v, want all FileGDB internal files", result.Claims)
	}
}

func TestResolveItemsKeepsTIFFsWithoutSidecarsSingle(t *testing.T) {
	t.Parallel()

	paths := []string{"images/solo.tif", "images/shared.tif", "images/shared.tiff"}
	candidates := make([]Candidate, 0, len(paths))
	for _, path := range paths {
		candidates = append(candidates, Candidate{Path: path})
	}
	result, err := ResolveItems(ResolveInput{
		ScopeKind:  ScopeKindDirectory,
		ScopePath:  "images",
		Candidates: candidates,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range result.Items {
		if item.Layout != format.LayoutSingle || item.Format != string(format.FormatTIFF) ||
			item.DataType != datatype.Media || len(item.RefList) != 0 || item.PrimaryContentPath != item.FullName {
			t.Errorf("item = %#v, want standalone TIFF without refs", item)
		}
	}
	if len(result.Items) != len(paths) {
		t.Fatalf("items = %d, want %d", len(result.Items), len(paths))
	}
}

func TestResolveItemsGroupsGeoTIFFSidecars(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "geotiff",
		Candidates: []Candidate{
			{Path: "geotiff/srtm_40_01.tif", Name: "srtm_40_01.tif", SizeBytes: &size},
			{Path: "geotiff/srtm_40_01.tfw", Name: "srtm_40_01.tfw", SizeBytes: &size},
			{Path: "geotiff/srtm_40_01.hdr", Name: "srtm_40_01.hdr", SizeBytes: &size},
			{Path: "geotiff/srtm_40_01.tif.aux.xml", Name: "srtm_40_01.tif.aux.xml", SizeBytes: &size},
			{Path: "geotiff/readme.md", Name: "readme.md", SizeBytes: &size},
		},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %#v, want geotiff multi + markdown", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutMulti || item.Format != string(format.FormatTIFF) || item.PrimaryContentPath != "geotiff/srtm_40_01.tif" {
		t.Fatalf("first item = %#v, want multi tiff", item)
	}
	if len(item.RefList) != 4 {
		t.Fatalf("refs = %#v, want 4", item.RefList)
	}
	for _, path := range []string{
		"geotiff/srtm_40_01.tif",
		"geotiff/srtm_40_01.tfw",
		"geotiff/srtm_40_01.hdr",
		"geotiff/srtm_40_01.tif.aux.xml",
	} {
		if !result.Claims[path] {
			t.Fatalf("claims = %#v, want %s claimed", result.Claims, path)
		}
	}
}

func TestResolveTIFFUsesEveryPresentAuxiliaryAndRequiresPrimary(t *testing.T) {
	aux := []Candidate{
		{Path: "images/a.tfw", Name: "a.tfw"}, {Path: "images/a.hdr", Name: "a.hdr"},
		{Path: "images/a.tif.aux.xml", Name: "a.tif.aux.xml"}, {Path: "images/a.prj", Name: "a.prj"},
		{Path: "images/a.tif.ovr", Name: "a.tif.ovr"}, {Path: "images/a.tif.msk", Name: "a.tif.msk"},
	}
	for mask := 0; mask < 1<<len(aux); mask++ {
		candidates := []Candidate{{Path: "images/a.tif", Name: "a.tif"}}
		for i, candidate := range aux {
			if mask&(1<<i) != 0 {
				candidates = append(candidates, candidate)
			}
		}
		for _, primary := range []bool{false, true} {
			selected := candidates
			if !primary {
				selected = candidates[1:]
			}
			result, err := ResolveItems(ResolveInput{ScopeKind: ScopeKindDirectory, ScopePath: "images", Candidates: selected})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, item := range result.Items {
				if item.Format != "tiff" {
					continue
				}
				found = true
				if !primary {
					t.Fatal("TIFF DataItem created without its primary", mask)
				}
				if len(candidates) == 1 {
					if item.Layout != format.LayoutSingle || len(item.RefList) != 0 {
						t.Fatal("standalone TIFF is not single", item)
					}
				} else if item.Layout != format.LayoutMulti || len(item.RefList) != len(candidates) {
					t.Fatalf("mask=%d lost scanned composition: %#v", mask, item)
				}
				if item.PrimaryContentPath != "images/a.tif" {
					t.Fatal("lost TIFF primary")
				}
			}
			if primary && !found {
				t.Fatal("missing TIFF item", mask)
			}
		}
	}
}

func TestResolveItemsGroupsTIFFExtensionSidecars(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "geotiff",
		Candidates: []Candidate{
			{Path: "geotiff/srtm_40_01.tiff", Name: "srtm_40_01.tiff", SizeBytes: &size},
			{Path: "geotiff/srtm_40_01.tfw", Name: "srtm_40_01.tfw", SizeBytes: &size},
		},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %#v, want one geotiff multi", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutMulti || item.Format != string(format.FormatTIFF) || item.PrimaryContentPath != "geotiff/srtm_40_01.tiff" {
		t.Fatalf("item = %#v, want .tiff primary multi", item)
	}
}

func TestResolveItemsIgnoresSystemEntries(t *testing.T) {
	t.Parallel()

	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindContainer,
		Candidates: []Candidate{
			{Path: "__MACOSX/._data.csv", Name: "._data.csv"},
			{Path: ".DS_Store", Name: ".DS_Store"},
			{Path: "._data.csv", Name: "._data.csv"},
			{Path: "Thumbs.db", Name: "Thumbs.db"},
			{Path: "desktop.ini", Name: "desktop.ini"},
			{Path: "data.csv", Name: "data.csv"},
		},
		Options: ResolveOptions{IncludeIgnored: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Ignored) != 5 {
		t.Fatalf("ignored = %#v, want system entries ignored", result.Ignored)
	}
	if len(result.Items) != 1 || result.Items[0].Format != "csv" {
		t.Fatalf("items = %#v, want one csv item", result.Items)
	}
}

func TestResolveItemsDetectsWholeScopePartitionedTable(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "dataset",
		Candidates: []Candidate{
			{Path: "dataset/dt=2026-05-05/part-000.parquet", Name: "part-000.parquet", SizeBytes: &size},
			{Path: "dataset/dt=2026-05-06/part-001.parquet", Name: "part-001.parquet", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %#v, want one whole scope item", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutWhole || item.Format != string(format.FormatParquet) || item.ScopePath != "dataset" {
		t.Fatalf("item = %#v, want parquet whole scope", item)
	}
	if !result.Exclusive {
		t.Fatal("whole scope table should be exclusive")
	}
	if !result.Claims["dataset/dt=2026-05-05/part-000.parquet"] || !result.Claims["dataset/dt=2026-05-06/part-001.parquet"] {
		t.Fatalf("claims = %#v, want parquet parts claimed", result.Claims)
	}
}

func TestResolveItemsDetectsRasterMosaicManifestWholeScope(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "mosaics/srtm",
		Candidates: []Candidate{
			{Path: "mosaics/srtm/mosaic.addp.json", Name: "mosaic.addp.json", SizeBytes: &size},
			{Path: "mosaics/srtm/index/source-index.json", Name: "source-index.json", SizeBytes: &size},
			{Path: "mosaics/srtm/overviews/overview.cog.tif", Name: "overview.cog.tif", SizeBytes: &size},
			{Path: "mosaics/srtm/leaf/a.cog.tif", Name: "a.cog.tif", SizeBytes: &size},
			{Path: "mosaics/srtm/leaf/b.cog.tif", Name: "b.cog.tif", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %#v, want one raster mosaic item", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutWhole || item.Format != string(format.FormatRasterMosaic) || item.DataType != datatype.Media {
		t.Fatalf("item = %#v, want media raster_mosaic whole item", item)
	}
	if item.ScopePath != "mosaics/srtm" || item.FullName != "mosaics/srtm" {
		t.Fatalf("item scope/full_name = %q/%q, want mosaic root", item.ScopePath, item.FullName)
	}
	if !result.Exclusive {
		t.Fatal("raster mosaic whole scope should be exclusive")
	}
	for _, path := range []string{
		"mosaics/srtm/mosaic.addp.json",
		"mosaics/srtm/index/source-index.json",
		"mosaics/srtm/overviews/overview.cog.tif",
		"mosaics/srtm/leaf/a.cog.tif",
		"mosaics/srtm/leaf/b.cog.tif",
	} {
		if !result.Claims[path] {
			t.Fatalf("claims = %#v, want %s claimed", result.Claims, path)
		}
	}
}

func TestResolveItemsDetects3DTilesManifestWholeScope(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "models/city",
		Candidates: []Candidate{
			{Path: "models/city/tileset.json", Name: "tileset.json", SizeBytes: &size},
			{Path: "models/city/0/0.b3dm", Name: "0.b3dm", SizeBytes: &size},
			{Path: "models/city/0/1.b3dm", Name: "1.b3dm", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %#v, want one 3D Tiles item", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutWhole || item.Format != string(format.Format3DTiles) || item.DataType != datatype.Model3D {
		t.Fatalf("item = %#v, want model_3d 3dtiles whole item", item)
	}
	if item.ScopePath != "models/city" || item.FullName != "models/city" {
		t.Fatalf("item scope/full_name = %q/%q, want tileset root", item.ScopePath, item.FullName)
	}
	if item.PrimaryContentPath != "models/city/tileset.json" {
		t.Fatalf("PrimaryContentPath = %q, want tileset manifest", item.PrimaryContentPath)
	}
	if item.RefList[0].Path != "models/city/tileset.json" || item.RefList[0].Role != "manifest" || !item.RefList[0].Primary {
		t.Fatalf("refs = %#v, want primary manifest", item.RefList)
	}
	if !result.Exclusive {
		t.Fatal("3D Tiles whole scope should be exclusive")
	}
	for _, path := range []string{
		"models/city/tileset.json",
		"models/city/0/0.b3dm",
		"models/city/0/1.b3dm",
	} {
		if !result.Claims[path] {
			t.Fatalf("claims = %#v, want %s claimed", result.Claims, path)
		}
	}
}

func TestResolveItemsDetectsS3MManifestWholeScope(t *testing.T) {
	t.Parallel()
	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "models/city-s3m",
		Candidates: []Candidate{
			{Path: "models/city-s3m/config/scene.scp", Name: "scene.scp", SizeBytes: &size},
			{Path: "models/city-s3m/Data/Tile_1/Tile_1.s3m", Name: "Tile_1.s3m", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %#v, want one S3M item", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutWhole || item.Format != string(format.FormatS3M) || item.DataType != datatype.Model3D {
		t.Fatalf("item = %#v, want model_3d s3m whole item", item)
	}
	if item.PrimaryContentPath != "models/city-s3m/config/scene.scp" || !result.Exclusive {
		t.Fatalf("item = %#v exclusive=%v, want canonical S3M manifest", item, result.Exclusive)
	}
	if !result.Claims["models/city-s3m/config/scene.scp"] || !result.Claims["models/city-s3m/Data/Tile_1/Tile_1.s3m"] {
		t.Fatalf("claims = %#v, want whole S3M scope claimed", result.Claims)
	}
}

func TestResolveItemsDetectsEPTManifestWholeScope(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "pointcloud/ept",
		Candidates: []Candidate{
			{Path: "pointcloud/ept/ept.json", Name: "ept.json", SizeBytes: &size},
			{Path: "pointcloud/ept/ept-data/0-0-0-0.laz", Name: "0-0-0-0.laz", SizeBytes: &size},
			{Path: "pointcloud/ept/ept-hierarchy/0-0-0-0.json", Name: "0-0-0-0.json", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %#v, want one EPT item", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutWhole || item.Format != string(format.FormatEPT) || item.DataType != datatype.PointCloud {
		t.Fatalf("item = %#v, want point_cloud ept whole item", item)
	}
	if item.ScopePath != "pointcloud/ept" || item.FullName != "pointcloud/ept" {
		t.Fatalf("item scope/full_name = %q/%q, want EPT root", item.ScopePath, item.FullName)
	}
	if item.PrimaryContentPath != "pointcloud/ept/ept.json" {
		t.Fatalf("PrimaryContentPath = %q, want EPT manifest", item.PrimaryContentPath)
	}
	if item.RefList[0].Path != "pointcloud/ept/ept.json" || item.RefList[0].Role != "manifest" || !item.RefList[0].Primary {
		t.Fatalf("refs = %#v, want primary manifest", item.RefList)
	}
	if !result.Exclusive {
		t.Fatal("EPT whole scope should be exclusive")
	}
	for _, path := range []string{
		"pointcloud/ept/ept.json",
		"pointcloud/ept/ept-data/0-0-0-0.laz",
		"pointcloud/ept/ept-hierarchy/0-0-0-0.json",
	} {
		if !result.Claims[path] {
			t.Fatalf("claims = %#v, want %s claimed", result.Claims, path)
		}
	}
}

func TestResolveItemsDetectsOSGBMetadataWholeScope(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "models/osgb",
		Candidates: []Candidate{
			{Path: "models/osgb/metadata.xml", Name: "metadata.xml", SizeBytes: &size},
			{Path: "models/osgb/Data/Tile_1/Tile_1_L14_0.osgb", Name: "Tile_1_L14_0.osgb", SizeBytes: &size},
			{Path: "models/osgb/Data/Tile_1/Tile_1_L15_00.osgb", Name: "Tile_1_L15_00.osgb", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %#v, want one OSGB item", result.Items)
	}
	item := result.Items[0]
	if item.Layout != format.LayoutWhole || item.Format != string(format.FormatOSGBScene) || item.DataType != datatype.Model3D {
		t.Fatalf("item = %#v, want model_3d osgb_scene whole item", item)
	}
	if item.ScopePath != "models/osgb" || item.FullName != "models/osgb" {
		t.Fatalf("item scope/full_name = %q/%q, want OSGB root", item.ScopePath, item.FullName)
	}
	if len(item.RefList) != 1 || item.RefList[0].Path != "models/osgb/metadata.xml" || item.RefList[0].Role != "manifest" || !item.RefList[0].Primary {
		t.Fatalf("refs = %#v, want primary metadata manifest only", item.RefList)
	}
	if !result.Exclusive {
		t.Fatal("OSGB scene whole scope should be exclusive")
	}
	for _, path := range []string{
		"models/osgb/metadata.xml",
		"models/osgb/Data/Tile_1/Tile_1_L14_0.osgb",
		"models/osgb/Data/Tile_1/Tile_1_L15_00.osgb",
	} {
		if !result.Claims[path] {
			t.Fatalf("claims = %#v, want %s claimed", result.Claims, path)
		}
	}
}

func TestResolveItemsDetectsSingleOSGBFile(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "models/singles",
		Candidates: []Candidate{
			{Path: "models/singles/tile.osgb", Name: "tile.osgb", SizeBytes: &size},
			{Path: "models/singles/readme.txt", Name: "readme.txt", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if result.Exclusive {
		t.Fatal("single OSGB file must not exclusively claim parent scope")
	}
	var osgbItem *ResolvedItem
	for i := range result.Items {
		if result.Items[i].Format == string(format.FormatOSGB) {
			osgbItem = &result.Items[i]
			break
		}
	}
	if osgbItem == nil {
		t.Fatalf("items = %#v, want single OSGB item", result.Items)
	}
	if osgbItem.Layout != format.LayoutSingle || osgbItem.DataType != datatype.Model3D || osgbItem.PrimaryContentPath != "models/singles/tile.osgb" {
		t.Fatalf("OSGB item = %#v, want model_3d osgb single item", osgbItem)
	}
	if !result.Claims["models/singles/tile.osgb"] {
		t.Fatalf("claims = %#v, want single OSGB file claimed", result.Claims)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %#v, want OSGB and readme single items", result.Items)
	}
}

func TestResolveItemsKeepsSiblingTablesAsSingles(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "dataset",
		Candidates: []Candidate{
			{Path: "dataset/sales.parquet", Name: "sales.parquet", SizeBytes: &size},
			{Path: "dataset/customers.parquet", Name: "customers.parquet", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if result.Exclusive {
		t.Fatal("independent sibling tables should not become an exclusive whole scope")
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %#v, want two single table items", result.Items)
	}
	for _, item := range result.Items {
		if item.Layout != format.LayoutSingle {
			t.Fatalf("item = %#v, want single layout", item)
		}
	}
}

func TestResolveItemsDoesNotFoldClaimedMultiRefsIntoWholeScope(t *testing.T) {
	t.Parallel()

	size := int64(10)
	result, err := ResolveItems(ResolveInput{
		ScopeKind: ScopeKindDirectory,
		ScopePath: "dataset",
		Candidates: []Candidate{
			{Path: "dataset/roads.shp", Name: "roads.shp", SizeBytes: &size},
			{Path: "dataset/roads.shx", Name: "roads.shx", SizeBytes: &size},
			{Path: "dataset/roads.dbf", Name: "roads.dbf", SizeBytes: &size},
			{Path: "dataset/part-000.parquet", Name: "part-000.parquet", SizeBytes: &size},
			{Path: "dataset/part-001.parquet", Name: "part-001.parquet", SizeBytes: &size},
		},
		Options: ResolveOptions{AllowWholeScope: true},
	})
	if err != nil {
		t.Fatalf("ResolveItems() error = %v", err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("items = %#v, want shapefile multi + parquet whole scope", result.Items)
	}
	if result.Items[0].Layout != format.LayoutMulti || result.Items[1].Layout != format.LayoutWhole {
		t.Fatalf("items = %#v, want multi before whole", result.Items)
	}
	if result.Items[1].SizeBytes == nil || *result.Items[1].SizeBytes != 20 {
		t.Fatalf("whole item size = %#v, want only parquet ref sizes", result.Items[1].SizeBytes)
	}
	if !result.Claims["dataset/roads.shp"] || !result.Claims["dataset/part-001.parquet"] {
		t.Fatalf("claims = %#v, want both multi and whole refs claimed", result.Claims)
	}
}

func TestScanTargetsFromAttributesDoesNotUseMultiRefsAsScanTargets(t *testing.T) {
	t.Parallel()

	targets := ScanTargetsFromAttributes(map[string]interface{}{
		"item": map[string]interface{}{
			"layout": "multi",
			"refs": []map[string]interface{}{
				{"path": "roads.shp"},
				{"path": "roads.shx"},
				{"path": "roads.shp"},
			},
		},
	})

	if len(targets) != 0 {
		t.Fatalf("targets = %#v, want no ref-based scan targets", targets)
	}
}

func TestScanTargetsFromAttributesRestoresPhysicalPath(t *testing.T) {
	t.Parallel()

	targets := ScanTargetsFromAttributes(map[string]interface{}{
		"item": map[string]interface{}{
			"layout": "whole",
		},
		"storage": map[string]interface{}{
			"physical_path": "/lake/sales",
		},
	})

	if len(targets) != 1 || targets[0].Path != "lake/sales" {
		t.Fatalf("targets = %#v, want physical path", targets)
	}
}

func TestScanTargetsFromAttributesFallsBackToStoragePath(t *testing.T) {
	t.Parallel()

	targets := ScanTargetsFromAttributes(map[string]interface{}{
		"item": map[string]interface{}{
			"layout": "single",
		},
		"storage": map[string]interface{}{
			"path": "/bucket/docs/readme.md",
		},
	})

	if len(targets) != 1 || targets[0].Path != "bucket/docs/readme.md" {
		t.Fatalf("targets = %#v, want storage path", targets)
	}
}

func TestDescriptorFromAttributesRestoresRelatedRefs(t *testing.T) {
	t.Parallel()

	descriptor := DescriptorFromAttributes(map[string]interface{}{
		"item": map[string]interface{}{
			"refs": []map[string]interface{}{
				{"path": "roads.shp", "role": "main", "required": true, "primary": true},
				{"path": "roads.dbf", "extension": ".dbf", "required": true},
			},
		},
	})

	refs := descriptor.RelatedRefs()
	if len(refs) != 2 {
		t.Fatalf("refs = %#v, want 2", refs)
	}
	if refs[0].Ref.Path != "roads.shp" || refs[0].Ref.Role != "main" || !refs[0].Primary {
		t.Fatalf("primary ref = %#v, want restored primary ref", refs[0])
	}
	if refs[1].Ref.Path != "roads.dbf" || refs[1].Ref.Role != "dbf" || !refs[1].Required {
		t.Fatalf("secondary ref = %#v, want extension-derived role", refs[1])
	}
}

func TestDescriptorFromAttributesNormalizesFormat(t *testing.T) {
	t.Parallel()

	unknown := DescriptorFromAttributes(map[string]interface{}{
		"item": map[string]interface{}{
			"format": "legacy_unknown",
		},
	})
	if unknown.Format != string(format.FormatUnknown) {
		t.Fatalf("legacy unknown format = %q, want unknown", unknown.Format)
	}

	csv := DescriptorFromAttributes(map[string]interface{}{
		"item": map[string]interface{}{
			"format": ".csv",
		},
	})
	if csv.Format != string(format.FormatCSV) {
		t.Fatalf("csv format = %q, want csv", csv.Format)
	}

	external := DescriptorFromAttributes(map[string]interface{}{
		"item": map[string]interface{}{
			"format": "well_log_las", "data_type": "table", "layout": "single",
			"format_plugin": map[string]interface{}{"id": "geology.well-log-las", "version": "1.0.0"},
		},
	})
	if external.Format != "well_log_las" {
		t.Fatalf("external format = %q, want custom external identity", external.Format)
	}
}

func TestPhysicalWhitespaceCandidateAndDescriptor(t *testing.T) {
	for _, name := range []string{"TEST.PNG", " TEST.PNG ", " ", "资料.png\u3000"} {
		raw := " models /" + name
		candidate := NormalizeCandidate(Candidate{Name: name, Path: raw})
		if candidate.Name != name || candidate.Path != raw {
			t.Fatalf("candidate changed: %#v", candidate)
		}
		d := DescriptorFromAttributes(map[string]interface{}{"item": map[string]interface{}{"layout": "single", "refs": []interface{}{map[string]interface{}{"path": raw, "role": "model", "primary": true, "required": true}}}, "storage": map[string]interface{}{"physical_path": raw, "name": name, "path": " models /"}})
		if d.PhysicalPath != raw || d.PrimaryContentPath != raw || d.StorageName != name || len(d.Refs) != 1 || d.Refs[0].Path != raw {
			t.Fatalf("descriptor changed: %#v", d)
		}
	}
}

func TestParquetScopeRequiresCompleteConsistentLayout(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope string
		paths []string
		want  bool
	}{
		{"independent tables with marker", "lake", []string{"sales.parquet", "orders.parquet", "_SUCCESS"}, false},
		{"single Spark part with marker", "lake", []string{"part-0.parquet", "_SUCCESS"}, true},
		{"warehouse", "lake", []string{"sales/day=1/a.parquet", "orders/day=1/b.parquet"}, false},
		{"business directory", "lake", []string{"_archive/a.parquet", "orders.parquet"}, false},
		{"partition keys differ", "lake", []string{"day=1/a.parquet", "month=1/b.parquet"}, false},
		{"partial partition", "lake/day=1", []string{"part-1.parquet", "part-2.parquet"}, false},
		{"nested partitions", "lake", []string{"year=2026/day=1/a.parquet", "year=2026/day=2/b.parquet"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var candidates []Candidate
			for _, name := range tc.paths {
				candidates = append(candidates, Candidate{Path: tc.scope + "/" + name})
			}
			result, err := ResolveItems(ResolveInput{ScopeKind: ScopeKindDirectory, ScopePath: tc.scope, Candidates: candidates, Options: ResolveOptions{AllowWholeScope: true}})
			if err != nil || result.Exclusive != tc.want {
				t.Fatalf("exclusive=%v want=%v err=%v", result.Exclusive, tc.want, err)
			}
		})
	}
}
