package service

import (
	"bytes"
	"context"
	"reflect"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/instanceprovider"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/models"
)

// Adapter to the existing System-owned live Engine Catalog Provider, not the
// enterprise Catalog module. It never fetches samples or writes to the source.
type IndependentGrantTargetVerifier struct {
	engines interface {
		GetForConnection(uint, uint) (*models.Engine, error)
	}
	resolve func(context.Context, *models.Engine, engineplugin.EngineCatalogPath) (*engineplugin.EngineCatalogEntry, error)
}

type grantRuntimeLookup struct {
	engines  *EngineService
	tenantID uint
}

func (l grantRuntimeLookup) GetEngineRuntimeDescriptor(_ context.Context, id uint) (*models.EngineRuntimeDescriptor, error) {
	return l.engines.GetRuntimeDescriptor(id, l.tenantID)
}

func NewIndependentGrantTargetVerifier(engines *EngineService) *IndependentGrantTargetVerifier {
	return &IndependentGrantTargetVerifier{engines: engines, resolve: func(ctx context.Context, engine *models.Engine, path engineplugin.EngineCatalogPath) (*engineplugin.EngineCatalogEntry, error) {
		return instanceprovider.ResolveCatalogPath(ctx, grantRuntimeLookup{engines, *engine.TenantID}, engine, path)
	}}
}

func (v *IndependentGrantTargetVerifier) VerifyIndependentReadTarget(ctx context.Context, tenantID int64, path engineplugin.EngineCatalogPath, identity engineaccess.IndependentReadIdentity) (int64, error) {
	engine, err := v.engines.GetForConnection(path.EngineID, uint(tenantID))
	if err != nil {
		return 0, engineaccess.ErrIndependentGrantSourceUnavailable
	}
	if engine.ID != path.EngineID || engine.TenantID == nil || int64(*engine.TenantID) != tenantID || engine.LifecycleState != models.EngineLifecycleActive {
		return 0, commonapi.ErrForbidden
	}
	whole := authorizationfacts.ValidWholeScopeRoot(path)
	parquetScope := identity.ScopeFormat == "parquet"
	if parquetScope && (engine.EngineType != "minio" || !authorizationfacts.ValidParquetScopeRoot(path)) {
		return 0, commonapi.ErrForbidden
	}
	if whole && engine.EngineType != "nfs" {
		return 0, commonapi.ErrForbidden
	}
	file := len(path.Segments) > 0 && (path.Segments[len(path.Segments)-1].Term == engineplugin.EngineCatalogTermFile || path.Segments[len(path.Segments)-1].Term == engineplugin.EngineCatalogTermObject)
	// Complete Meta binding was resolved before this independent structure
	// check. ENVI has no unique raw extension; never infer its identity here.
	if engine.EngineType == "s3" && (!file || identity.NativeObjectFormat != "parquet") {
		return 0, commonapi.ErrForbidden
	}
	objectEngine := engine.EngineType == "minio" || engine.EngineType == "rustfs" || engine.EngineType == "s3"
	if (engine.EngineType == "kafka") != engineplugin.IsExactTopicPath(path) || (engine.EngineType == "redis") != engineplugin.IsExactKeyspacePath(path) || (engine.EngineType == "elasticsearch") != engineplugin.IsExactIndexPath(path) {
		return 0, commonapi.ErrForbidden
	}
	if engine.EngineType == "ftp" {
		primary, err := identity.FileComposition.PrimaryTarget()
		if err != nil || !identity.FileComposition.FTPReadable() || !reflect.DeepEqual(primary, path) {
			return 0, commonapi.ErrForbidden
		}
	} else if identity.FileComposition.ExternalTableFile() {
		if engine.EngineType != "nfs" && engine.EngineType != "hdfs" {
			return 0, commonapi.ErrForbidden
		}
	} else if identity.FileComposition.SingleTableFile() != (engine.EngineType == "hdfs") {
		return 0, commonapi.ErrForbidden
	}
	// Git files are independently readable catalog leaves. Their immutable
	// repository/ref/path identity is already carried by the catalog path and
	// verified by the live provider resolution below.
	fileCandidate := engine.EngineType == "git" || engine.EngineType == "hdfs" || engine.EngineType == "ftp" || engine.EngineType == "nfs" || objectEngine
	if file && (!fileCandidate ||
		objectEngine != (path.Segments[len(path.Segments)-1].Term == engineplugin.EngineCatalogTermObject)) {
		return 0, commonapi.ErrForbidden
	}
	wanted, err := shared.EncodeSharingTarget(path)
	if err != nil {
		return 0, commonapi.ErrBadRequest
	}
	entry, err := v.resolve(ctx, engine, path)
	if err != nil {
		return 0, engineaccess.ErrIndependentGrantSourceUnavailable
	}
	if whole || parquetScope {
		if entry == nil || entry.Role != engineplugin.EngineCatalogRoleBranch {
			return 0, commonapi.ErrBadRequest
		}
	} else if entry == nil || entry.Role != engineplugin.EngineCatalogRoleLeaf ||
		(entry.Kind != engineplugin.EngineCatalogKindTable && entry.Kind != engineplugin.EngineCatalogKindCollection && !(entry.Kind == engineplugin.EngineCatalogTermKeyspace && engine.EngineType == "redis") && !(entry.Kind == "topic" && engine.EngineType == "kafka") && !(entry.Kind == "index" && engine.EngineType == "elasticsearch") && !(file && (entry.Kind == engineplugin.EngineCatalogKindFile || entry.Kind == engineplugin.EngineCatalogKindObject))) || entry.Term != entry.Kind {
		return 0, commonapi.ErrBadRequest
	}
	actual, actualErr := shared.EncodeSharingTarget(entry.Path)
	last := path.Segments[len(path.Segments)-1]
	if actualErr != nil || !bytes.Equal(wanted, actual) || last.Term != entry.Term || last.Kind != entry.Kind {
		return 0, commonapi.ErrBadRequest
	}
	dataset := entry.Table != nil && entry.Table.Native["scope_format"] == datatype.NativeDatasetScope
	if dataset != (identity.ScopeFormat == datatype.NativeDatasetScope) {
		return 0, engineaccess.ErrAuthorizationBoundaryChanged
	}
	if engine.EngineType == "iceberg_rest" && (entry.Table == nil || identity.TableUUID == "" || entry.Table.Native["table_uuid"] != identity.TableUUID) {
		return 0, engineaccess.ErrAuthorizationBoundaryChanged
	}
	return engine.Version, nil
}
