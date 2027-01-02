package execution

import (
	"testing"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
)

func TestENVIReadAdmissionDoesNotEnableModelConversionOrOtherEngines(t *testing.T) {
	for _, kind := range []string{"nfs", "minio", "ftp", "s3", "localfs"} {
		main, header := plugin.FileItemPath(14, "imagery/grid.bin"), plugin.FileItemPath(14, "imagery/grid.hdr")
		if kind == "minio" {
			main = plugin.ObjectItemPath(14, "bucket", "imagery/grid.bin")
			header = plugin.ObjectItemPath(14, "bucket", "imagery/grid.hdr")
		}
		pair, err := authorizationfacts.NewFileCompositionBoundary("envi", []authorizationfacts.FileCompositionRef{{Target: main, Role: "raster", Required: true, Primary: true}, {Target: header, Role: "header", Required: true}})
		if err != nil {
			t.Fatal(err)
		}
		if got := ManagerFileSourceComposition(kind, pair); got != (kind == "nfs" || kind == "minio") {
			t.Fatalf("unexpected ENVI engine admission %s: %v", kind, got)
		}
		if ManagerModel3DSourceComposition(kind, pair) || ManagerModel3DFileFormat("envi") || ManagerModel3DConversionFormat("envi") {
			t.Fatal("ENVI escaped into model conversion")
		}
	}
	if ManagerModel3DFileFormat("skp") || ManagerModel3DConversionFormat("skp") {
		t.Fatal("SKP exact composition admission was reopened")
	}
}

func TestGIMAdmitsOnlyCurrentSingleNFSFileOrMinIOObject(t *testing.T) {
	ref := authorizationfacts.FileCompositionRef{Target: plugin.FileItemPath(14, "models/grid.GIM"), Role: "model", Primary: true, Required: true}
	boundary, err := authorizationfacts.NewFileCompositionBoundary("gim", []authorizationfacts.FileCompositionRef{ref})
	if err != nil || !boundary.RequiresExactFileRead() || boundary.FTPReadable() || ManagerModel3DConversionFormat("gim") {
		t.Fatalf("bad GIM boundary %v %v", boundary, err)
	}
	for _, kind := range []string{"nfs", "ftp", "minio", "hdfs"} {
		if ManagerCurrentFileSourceComposition(kind, boundary) != (kind == "nfs") || ManagerFileSourceComposition(kind, boundary) || ManagerModel3DSourceComposition(kind, boundary) {
			t.Errorf("unexpected admission %s", kind)
		}
	}
	ref.Target = plugin.ObjectItemPath(14, "bucket", "3d/grid.GIM")
	obj, err := authorizationfacts.NewFileCompositionBoundary("gim", []authorizationfacts.FileCompositionRef{ref})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"minio", "nfs", "ftp", "hdfs", "s3", "rustfs", ""} {
		if ManagerCurrentFileSourceComposition(kind, obj) != (kind == "minio") || ManagerFileSourceComposition(kind, obj) || ManagerModel3DSourceComposition(kind, obj) {
			t.Errorf("unexpected GIM object admission %s", kind)
		}
	}
	for _, target := range []plugin.EngineCatalogPath{plugin.ObjectItemPath(14, "bucket", "grid.gim.txt"), plugin.FileItemPath(14, "models/grid.glb")} {
		ref.Target = target
		if _, err := authorizationfacts.NewFileCompositionBoundary("gim", []authorizationfacts.FileCompositionRef{ref}); err == nil {
			t.Error("invalid source", target)
		}
	}
	ref.Target = plugin.FileItemPath(14, "models/other.gim")
	ref.Primary = false
	if _, err := authorizationfacts.NewFileCompositionBoundary("gim", append(boundary.Refs, ref)); err == nil {
		t.Error("sibling admitted")
	}
}
