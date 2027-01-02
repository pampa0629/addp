package execution

import (
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
)

func ManagerFileSourceEngineType(engineType string) bool {
	return engineType == "nfs" || engineType == "minio" || engineType == "ftp"
}

// ManagerCurrentFileSourceComposition admits synchronous user reads only.
// Background work must still use ManagerFileSourceComposition.
func ManagerCurrentFileSourceComposition(engineType string, composition *authorizationfacts.FileCompositionBoundary) bool {
	if composition != nil && composition.Format == "gim" {
		primary, err := composition.PrimaryTarget()
		return err == nil && engineType != "" && composition.ExactReadEngine(primary.Segments[len(primary.Segments)-1].Term) == engineType
	}
	if engineType == "ftp" && composition.FTPReadable() && composition.DataType() != "model_3d" {
		primary, err := composition.PrimaryTarget()
		return err == nil && primary.Segments[len(primary.Segments)-1].Term == plugin.EngineCatalogTermFile
	}
	return ManagerFileSourceComposition(engineType, composition)
}

// ManagerFileSourceComposition admits exact file sources for background tasks.
func ManagerFileSourceComposition(engineType string, composition *authorizationfacts.FileCompositionBoundary) bool {
	if composition == nil || composition.Format == "gim" || composition.DataType() == "" {
		return false
	}
	if composition.Format == "html" && engineType != "nfs" {
		return false
	}
	if engineType != "nfs" && engineType != "minio" && (engineType != "ftp" || composition.DataType() != "model_3d") {
		return false
	}
	if (composition.Format == "ifc" || composition.Format == "stl" || composition.Format == "glb" || composition.Format == "fbx") && len(composition.Refs) != 1 {
		return false
	}
	primary, err := composition.PrimaryTarget()
	if err != nil {
		return false
	}
	term := primary.Segments[len(primary.Segments)-1].Term
	return (engineType == "minio" && term == plugin.EngineCatalogTermObject) || ((engineType == "ftp" || engineType == "nfs") && term == plugin.EngineCatalogTermFile)
}
