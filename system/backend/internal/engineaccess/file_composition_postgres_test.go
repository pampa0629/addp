package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	systemauthorization "github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Formal System commands and real User credentials; only the Meta fact owner
// and metadata-only Provider are fixtures. This is not a real FTP content T4.
func exerciseFileCompositionGrants(t *testing.T, db *gorm.DB, tenantID, adminID int64,
	roles *iam.TenantRoleService, newUser func(*testing.T, time.Duration) (userProvenance, time.Time)) {
	t.Run("file composition source grants", func(t *testing.T) {
		exerciseMetadataOnlyGrants(t, db, tenantID, adminID, roles, newUser)
		t.Run("STL single-primary SQL contract", func(t *testing.T) { exerciseSTLCompositionSQL(t, db) })
		t.Run("glTF multi SQL contract", func(t *testing.T) { exerciseGLTFCompositionSQL(t, db) })
		t.Run("TIFF PAM SQL contract", func(t *testing.T) { exerciseTIFFCompositionSQL(t, db) })
		for _, fixture := range []struct{ kind, format string }{{"ftp", "csv"}, {"ftp", "json"}, {"ftp", "parquet"}, {"ftp", "geojson"}, {"ftp", "jpeg"}, {"ftp", "tiff"}, {"ftp", "3ds"}, {"nfs", "3ds"}, {"ftp", "dae"}, {"nfs", "dae"}, {"minio", "3ds"}, {"minio", "dae"}, {"ftp", "obj"}, {"nfs", "obj"}, {"minio", "obj"}, {"ftp", "stl"}, {"nfs", "stl"}, {"minio", "stl"}, {"ftp", "glb"}, {"nfs", "glb"}, {"minio", "glb"}, {"ftp", "gltf"}, {"nfs", "gltf"}, {"minio", "gltf"}, {"ftp", "fbx"}, {"nfs", "fbx"}, {"minio", "fbx"}, {"nfs", "filegdb"}, {"nfs", "smwu"}, {"nfs", "udb"}, {"nfs", "envi"}, {"minio", "envi"}, {"nfs", "geopackage"}, {"nfs", "kml"}, {"nfs", "kmz"}, {"nfs", "netcdf"}, {"nfs", "html"}, {"nfs", "gim"}, {"minio", "gim"}, {"ftp", "gim"}, {"ftp", "html"}, {"ftp", "kml"}, {"ftp", "netcdf"}, {"ftp", "geopackage"}, {"nfs", "tiff"}, {"minio", "tiff"}, {"nfs", "jpeg"}, {"minio", "jpeg"}, {"minio", "geojson"}, {"rustfs", "csv"}, {"rustfs", "json"}, {"rustfs", "parquet"}, {"rustfs", "text"}, {"rustfs", "png"}, {"rustfs", "geojson"}, {"rustfs", "tiff"}, {"s3", "parquet"}, {"iceberg_rest", "iceberg"}} {
			kind, format := fixture.kind, fixture.format
			t.Run(kind+"/"+format, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
				defer cancel()
				tenant := uint(tenantID)
				host := kind + "-" + format + ".file-composition.invalid"
				engine := models.Engine{Name: "File composition fixture " + format, EngineType: kind, TenantID: &tenant, Version: 1,
					LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": host}, IdentityKey: models.JSONString(`{"host":"` + host + `"}`)}
				if kind == "iceberg_rest" {
					storage := models.Engine{Name: "Iceberg warehouse storage", EngineType: "minio", TenantID: &tenant, Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"endpoint": "warehouse.invalid"}, IdentityKey: models.JSONString(`{"endpoint":"warehouse.invalid"}`)}
					if err := db.Table("system.engines").Create(&storage).Error; err != nil {
						t.Fatal(err)
					}
					engine.ConnectionInfo = models.ConnectionInfo{"catalog_uri": "https://polaris.invalid/api/catalog", "warehouse": "lake", "storage_engine_id": storage.ID, "bucket": "iceberg", "prefix": "warehouse"}
				}
				if err := db.Table("system.engines").Create(&engine).Error; err != nil {
					t.Fatal(err)
				}
				targetFor := func(name string) plugin.EngineCatalogPath {
					if kind == "iceberg_rest" {
						p := plugin.EngineCatalogRootPath(plugin.IcebergCatalogModel(), engine.ID)
						for _, seg := range []plugin.EngineCatalogSegment{{Term: "namespace", Kind: "namespace", Name: "团.队"}, {Term: "namespace", Kind: "namespace", Name: "science/data"}, {Term: "table", Kind: "table", Name: name}} {
							p.Segments = append(p.Segments, seg)
						}
						return p
					}
					if kind == "minio" || kind == "rustfs" || kind == "s3" {
						return plugin.ObjectItemPath(engine.ID, "models", name)
					}
					return plugin.FileItemPath(engine.ID, "models/"+name)
				}
				itemType := "file"
				if kind == "minio" || kind == "rustfs" || kind == "s3" {
					itemType = "object"
				}
				primary := targetFor("scene." + format)
				if format == "geopackage" {
					primary = targetFor("scene.gpkg")
				}
				if format == "tiff" {
					primary = targetFor("scene.tif")
				}
				if format == "netcdf" {
					primary = targetFor("scene.nc")
				}
				if format == "envi" {
					primary = targetFor("scene.img")
				}
				if format == "filegdb" {
					primary = plugin.FileDirectoryPath(engine.ID, "models/scene.gdb")
				}
				factsFor := func(texture string) authorizationfacts.AuthorizationFacts {
					if kind == "iceberg_rest" {
						return icebergGrantFacts(t, primary)
					}
					if kind == "ftp" && (&authorizationfacts.FileCompositionBoundary{Format: format}).SingleTableFile() {
						return *hdfsSingleFileFacts(t, primary, format)
					}
					if kind == "s3" {
						facts := exactNativeObjectFacts(t, primary)
						facts.NativeObjectFormat = format
						return facts
					}
					if kind == "rustfs" && format != "tiff" && format != "geojson" {
						return exactNativeObjectFacts(t, primary)
					}
					if format == "geopackage" {
						return *developGeoPackageFacts(t, primary)
					}
					refs := []authorizationfacts.FileCompositionRef{
						{Target: primary, Role: "model", Required: true, Primary: true},
						{Target: targetFor(texture), Role: "texture", Required: true},
					}
					if format == "stl" || format == "glb" || format == "fbx" || format == "gim" {
						refs = refs[:1]
					}
					switch format {
					case "kml", "kmz", "netcdf":
						refs = refs[:1]
						refs[0].Role = "container"
					case "jpeg":
						refs = refs[:1]
						refs[0].Role = "image"
					case "smwu", "html":
						refs = refs[:1]
						refs[0].Role = "main"
					case "udb":
						refs[0].Role = "main"
						refs[1].Role = "attributes"
						refs[1].Target = targetFor("scene.udd")
					}
					if format == "obj" {
						refs = append(refs, authorizationfacts.FileCompositionRef{Target: targetFor("model.mtl"), Role: "material_library", Required: true})
					}
					if format == "gltf" {
						refs[0].Role = "manifest"
						refs[1].Role = "image"
						refs = append(refs, authorizationfacts.FileCompositionRef{Target: targetFor("buffers/mesh.bin"), Role: "buffer", Required: true})
					}
					if format == "filegdb" {
						facts := authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: engine.ID, ItemType: "file", FullName: primary.StringPath(), ItemFingerprint: commonmodels.GenerateItemFingerprint(engine.ID, primary.StringPath()), BasisState: authorizationfacts.AuthorizationBasisComplete, ObservedAt: time.Now(), Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "whole", Scope: &authorizationfacts.ScopeBoundary{Format: "filegdb", RuleVersion: 1, Root: primary}}}
						hash, err := facts.ComputeBoundaryHash()
						if err != nil {
							t.Fatal(err)
						}
						facts.BoundaryHash = &hash
						return facts
					}
					if format == "envi" {
						refs[0].Role = "raster"
						refs[1].Role = "header"
						name := "scene.hdr"
						if texture == "B.PNG" {
							name = "scene.img.hdr"
						}
						refs[1].Target = targetFor(name)
					}
					layout := ""
					if format == "geojson" {
						refs = refs[:1]
						refs[0].Role = "data"
					}
					if format == "tiff" {
						refs = refs[:1]
						refs[0].Role = "image"
						layout = "single"
						if texture == "B.PNG" {
							layout = "multi"
							refs = append(refs,
								authorizationfacts.FileCompositionRef{Target: targetFor("scene.tif.aux.xml"), Role: "auxiliary_metadata"},
								authorizationfacts.FileCompositionRef{Target: targetFor("scene.hdr"), Role: "header"},
								authorizationfacts.FileCompositionRef{Target: targetFor("scene.tfw"), Role: "world_file"},
								authorizationfacts.FileCompositionRef{Target: targetFor("scene.tif.msk"), Role: "mask"},
							)
						}
					}
					composition, err := authorizationfacts.NewScannedFileCompositionBoundary(format, layout, refs)
					if err != nil {
						t.Fatal(err)
					}
					facts := authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1,
						EngineID: engine.ID, ItemType: itemType, FullName: primary.StringPath(), ItemFingerprint: commonmodels.GenerateItemFingerprint(engine.ID, primary.StringPath()),
						BasisState: authorizationfacts.AuthorizationBasisComplete, ObservedAt: time.Now(), Boundary: &authorizationfacts.AuthorizationBoundary{Layout: composition.Layout(), FileComposition: composition}}
					hash, err := facts.ComputeBoundaryHash()
					if err != nil {
						t.Fatal(err)
					}
					facts.BoundaryHash = &hash
					return facts
				}
				current := factsFor("A.PNG")
				original := current
				var weights *authorizationfacts.AuthorizationFacts
				weightsTarget := targetFor("weights.tif")
				if kind == "nfs" && format == "tiff" {
					facts := current
					composition, err := authorizationfacts.NewScannedFileCompositionBoundary("tiff", "single", []authorizationfacts.FileCompositionRef{
						{Target: weightsTarget, Role: "image", Required: true, Primary: true},
					})
					if err != nil {
						t.Fatal(err)
					}
					facts.FullName = weightsTarget.StringPath()
					facts.ItemFingerprint = commonmodels.GenerateItemFingerprint(engine.ID, facts.FullName)
					facts.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", FileComposition: composition}
					hash, err := facts.ComputeBoundaryHash()
					if err != nil {
						t.Fatal(err)
					}
					facts.BoundaryHash, weights = &hash, &facts
				}
				var dataSource *authorizationfacts.AuthorizationFacts
				dataSourceTarget := targetFor("map.udb")
				if format == "smwu" {
					composition, err := authorizationfacts.NewScannedFileCompositionBoundary("udb", "multi", []authorizationfacts.FileCompositionRef{
						{Target: dataSourceTarget, Role: "main", Required: true, Primary: true},
						{Target: targetFor("map.udd"), Role: "attributes", Required: true},
					})
					if err != nil {
						t.Fatal(err)
					}
					dataSource = &authorizationfacts.AuthorizationFacts{
						SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: engine.ID, ItemType: "file",
						FullName: dataSourceTarget.StringPath(), ItemFingerprint: commonmodels.GenerateItemFingerprint(engine.ID, dataSourceTarget.StringPath()),
						BasisState: authorizationfacts.AuthorizationBasisComplete, ObservedAt: time.Now(),
						Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "multi", FileComposition: composition},
					}
					hash, err := dataSource.ComputeBoundaryHash()
					if err != nil {
						t.Fatal(err)
					}
					dataSource.BoundaryHash = &hash
				}
				offline := false
				repo := NewRepository(db)
				service := NewService(repo, func(engine *models.Engine) bool { return engine.EngineType == kind }).WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, wantedTenant uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
					if wantedTenant == tenant && dataSource != nil && fp == dataSource.ItemFingerprint {
						return dataSource, nil
					}
					if wantedTenant == tenant && weights != nil && fp == weights.ItemFingerprint {
						return weights, nil
					}
					if wantedTenant != tenant || fp != current.ItemFingerprint {
						t.Fatal("wrong trusted Meta lookup")
					}
					if offline {
						return nil, errors.New("fixture Meta offline")
					}
					copy := current
					return &copy, nil
				})).WithIndependentTargetVerifier(independentVerifierFunc(func(c context.Context, wanted int64, target plugin.EngineCatalogPath) (int64, error) {
					key := target.StringPath()
					if wanted != tenantID || (key != primary.StringPath() && (dataSource == nil || key != dataSourceTarget.StringPath()) &&
						(weights == nil || key != weightsTarget.StringPath())) {
						t.Fatal("wrong exact Provider target")
					}
					actual, err := repo.engine(c, tenantID, int64(engine.ID), false)
					if err != nil {
						return 0, err
					}
					return actual.Version, nil
				}))
				role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.file_grant_issuer_" + kind + "_" + format, Name: "File grant issuer",
					PermissionKeys: []string{"system.engine_access_delegation.create", "system.engine_access_grant.create", "system.engine_access_grant.read", "system.engine_access_grant.revoke"}, ActorPrincipalID: adminID})
				if err != nil {
					t.Fatal(err)
				}
				operator, _ := newUser(t, time.Hour)
				if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenantID, MembershipID: operator.MembershipID, RoleIDs: []int64{role.ID}, ActorPrincipalID: adminID, Reason: "Explicit file issuer fixture"}); err != nil {
					t.Fatal(err)
				}
				principal, err := iam.NewRepository(db).GetPrincipal(ctx, operator.PrincipalID)
				if err != nil {
					t.Fatal(err)
				}
				actor := Actor{TenantID: tenantID, PrincipalID: operator.PrincipalID, MembershipID: operator.MembershipID, AuthorizationVersion: principal.AuthorizationVersion, TokenExpiresAt: time.Now().Add(time.Hour)}
				reader, _ := newUser(t, time.Hour)
				readerPermissions := []string{ManagerPreviewReadPermission, "manager.derived_artifact.create"}
				if dataSource != nil {
					readerPermissions = append(readerPermissions, ServiceMapPublishPermission)
				}
				if format == "geojson" || kind == "iceberg_rest" {
					readerPermissions = append(readerPermissions, "develop.task.execute", "develop.data_read.execute")
				}
				if kind == "nfs" && format == "tiff" {
					readerPermissions = append(readerPermissions, DevelopDirectoryWritePermission)
				}
				if kind == "rustfs" && format == "text" {
					readerPermissions = append(readerPermissions, "knowledge.library.update", "meta.catalog.read")
				}
				if kind == "rustfs" && format == "parquet" {
					readerPermissions = append(readerPermissions, "transfer.task.execute", "develop.data_write.execute", "system.execution_authorization.create")
				}
				if kind == "minio" && format == "tiff" {
					readerPermissions = append(readerPermissions, "manager.data_item.create")
				}
				readRole, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.file_grant_reader_" + kind + "_" + format, Name: "File reader", PermissionKeys: readerPermissions, ActorPrincipalID: adminID})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenantID, MembershipID: reader.MembershipID, RoleIDs: []int64{readRole.ID}, ActorPrincipalID: adminID, Reason: "Read without issuance"}); err != nil {
					t.Fatal(err)
				}
				identity := iam.NewRepository(db)
				tokens, err := iam.NewTokenFamilyService(identity, iam.BrowserSessionConfig{AccessTokenTTL: time.Hour, ResourceTicketOwners: []string{"manager"}}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				selection, err := iam.NewContextSelectionService(identity, tokens)
				if err != nil {
					t.Fatal(err)
				}
				var authenticatedAt time.Time
				if err := db.WithContext(ctx).Raw("SELECT clock_timestamp()").Scan(&authenticatedAt).Error; err != nil {
					t.Fatal(err)
				}
				login, err := selection.BeginContextSelection(ctx, iam.BeginContextSelectionInput{PrincipalID: reader.PrincipalID,
					Authentication: iam.SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: iam.AssuranceLevelAAL1, AuthenticatedAt: authenticatedAt}})
				if err != nil {
					t.Fatal(err)
				}
				session := login.Session
				if login.Challenge != nil {
					session, err = selection.ConsumeContextSelection(ctx, iam.ConsumeContextSelectionInput{SelectionTicket: login.Challenge.SelectionTicket, Choice: iam.ContextSelectionChoice{Type: iam.ContextTypeTenant, TenantMembershipID: &reader.MembershipID}})
				}
				if err != nil || session == nil {
					t.Fatal("real User session missing", err)
				}
				if kind == "nfs" && format == "netcdf" {
					t.Run("object preview diagnostics", func(t *testing.T) {
						exercisePreviewDiagnostics(t, ctx, service, session.AccessToken, primary)
					})
				}
				if kind == "nfs" && format == "tiff" {
					path := plugin.FileDirectoryPath(engine.ID, "models")
					service.WithNodeIdentityReader(nodeIdentityReaderFunc(func(_ context.Context, tenant uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
						if q.Target.StringPath() != path.StringPath() {
							t.Fatal("unrelated path queried")
						}
						return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
					}))
					direct := false
					expiry := authenticatedAt.Add(5 * time.Minute)
					command := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: uuid.New(), CatalogPath: path, NodeRecursive: &direct, RecipientType: "user", RecipientID: reader.PrincipalID, Action: shared.SourceAccessCreate, ExpiryMode: shared.SharingExpiryAtTime, ExpiresAt: &expiry, Reason: "Create directly under models"}
					grant, err := service.CreateIndependentGrant(ctx, command)
					if err != nil {
						t.Fatal(err)
					}
					dirs, err := service.MyCreateDirectories(ctx, session.AccessToken)
					if err != nil || len(dirs) != 1 || dirs[0].EngineID != engine.ID || dirs[0].CatalogPath.StringPath() != path.StringPath() || !dirs[0].ExpiresAt.Equal(expiry) {
						t.Fatal("own create directory", dirs, err)
					}
					currentReader, err := iam.NewRepository(db).GetPrincipal(ctx, reader.PrincipalID)
					if err != nil {
						t.Fatal(err)
					}
					who := userProvenance{PrincipalID: reader.PrincipalID, MembershipID: reader.MembershipID, AuthorizationVersion: currentReader.AuthorizationVersion}
					version := strconv.FormatInt(engine.Version, 10)
					var destinations []execution.DevelopBoundFileTarget
					for _, filename := range []string{"models/d8.tif", "models/sub/not-direct.tif", "models2/other.tif", "models/length.tif"} {
						destinations = append(destinations, execution.DevelopBoundFileTarget{Target: plugin.FileItemPath(engine.ID, filename), Mode: "fail", EngineVersion: version})
					}
					matched, err := service.prepareCreateGrants(ctx, tenantID, who, destinations)
					if err != nil || len(matched) != 2 || matched[0].RequestID != grant.RequestID || matched[3].RequestID != grant.RequestID {
						t.Fatal("direct target matching", matched, err)
					}
					if ids, err := service.repository.currentCreateGrantIDs(ctx, tenantID, who, matched); err != nil || !ids[grant.RequestID] {
						t.Fatal("live Grant missing", err)
					}
					request := shared.SourceMetadataCheckRequest{Targets: []plugin.EngineCatalogPath{primary}}
					result, err := service.CheckManagerObjectPreview(ctx, session.AccessToken, request)
					if err != nil || !result.Matches(request) || result.Targets[0].Visible || result.Targets[0].ContentReadable {
						t.Fatalf("create exposed a DataItem: %+v %v", result, err)
					}
					if _, err = service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grant.RequestID, Reason: "Withdraw creation fixture"}); err != nil {
						t.Fatal(err)
					}
					if dirs, err := service.MyCreateDirectories(ctx, session.AccessToken); err != nil || len(dirs) != 0 {
						t.Fatal("revoked directory visible", dirs, err)
					}
					if ids, err := service.repository.currentCreateGrantIDs(ctx, tenantID, who, matched); err != nil || len(ids) != 0 {
						t.Fatal("revoked binding remained current", err)
					}
					if err := db.Raw("SELECT clock_timestamp()+interval '3 seconds'").Scan(&expiry).Error; err != nil {
						t.Fatal(err)
					}
					command.RequestID = uuid.New()
					replacement, err := service.CreateIndependentGrant(ctx, command)
					if err != nil {
						t.Fatal(err)
					}
					if ids, err := service.repository.currentCreateGrantIDs(ctx, tenantID, who, matched); err != nil || len(ids) != 0 {
						t.Fatal("new Grant revived old credential", err)
					}
					currentTargets, err := service.prepareCreateGrants(ctx, tenantID, who, destinations)
					if err != nil || currentTargets[0].RequestID != replacement.RequestID {
						t.Fatal("new Grant not independently matched", err)
					}
					if err := db.Exec("SELECT pg_sleep(GREATEST(0, EXTRACT(EPOCH FROM (?::timestamptz-clock_timestamp())))+0.03)", expiry).Error; err != nil {
						t.Fatal(err)
					}
					if ids, err := service.repository.currentCreateGrantIDs(ctx, tenantID, who, currentTargets); err != nil || len(ids) != 0 {
						t.Fatal("expired binding remained current", err)
					}
					if dirs, err := service.MyCreateDirectories(ctx, session.AccessToken); err != nil || len(dirs) != 0 {
						t.Fatal("expired directory visible", err)
					}
					t.Log("NFS create only: direct children, no metadata or read, independent reissue, revocation and database-clock expiry passed")
					service.WithNodeIdentityReader(nil)
				}
				if kind == "iceberg_rest" {
					command := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: uuid.New(), CatalogPath: primary, ItemFingerprint: current.ItemFingerprint, ExpectedBoundaryHash: *current.BoundaryHash, RecipientType: "user", RecipientID: reader.PrincipalID, Action: "read", ExpiryMode: "until_revoked", Reason: "read this Iceberg table"}
					executions, err := iam.NewExecutionAuthorizationService(iam.NewRepository(db))
					if err != nil {
						t.Fatal(err)
					}
					cluster := models.Engine{Name: "Iceberg Spark cluster", EngineType: "spark", TenantID: &tenant, Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{}, IdentityKey: models.JSONString(`{"host":"spark-iceberg"}`)}
					if err := db.WithContext(ctx).Table("system.engines").Create(&cluster).Error; err != nil {
						t.Fatal(err)
					}
					var proofs []client.DevelopQueryReadRequest
					for _, audience := range []string{"duckdb", "spark"} {
						scopes := []iam.ExecutionEngineAccessScope{{EngineID: int64(engine.ID), Effects: []string{"read"}}}
						proof := client.DevelopQueryReadRequest{SampleCredential: session.AccessToken, ReadSet: &plugin.QueryReadSet{Paths: []plugin.EngineCatalogPath{primary}}, SourceVersions: map[string]string{strconv.Itoa(int(engine.ID)): strconv.FormatInt(engine.Version, 10)}}
						if audience == "spark" {
							scopes = append(scopes, iam.ExecutionEngineAccessScope{EngineID: int64(cluster.ID), Effects: []string{"read"}})
							proof.EngineID = strconv.Itoa(int(cluster.ID))
							proof.EngineVersion = strconv.FormatInt(cluster.Version, 10)
						}
						trace := "iceberg-" + audience
						issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{SourceAccessToken: session.AccessToken, Audience: audience, ExecutionID: uuid.New(), Accesses: scopes, ExpiresIn: time.Minute, Audit: iam.AuditMetadata{RequestID: &trace}})
						if err != nil {
							t.Fatal(err)
						}
						proof.AuthorizationID = strconv.FormatInt(issued.ID, 10)
						proof.ExecutionID = issued.ExecutionID.String()
						proofs = append(proofs, proof)
					}
					read := func(want bool) {
						t.Helper()
						_, err := service.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, service, session.AccessToken), session.AccessToken, SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{primary}})
						if (err == nil) != want {
							t.Fatalf("Iceberg read want %v, got %v", want, err)
						}
						intent := client.IcebergReadIntent{FieldSelection: icebergGrantFields(current.TableUUID), Protection: client.IcebergProtection{State: client.IcebergUnmanaged, ItemFingerprint: current.ItemFingerprint}, ExecutionID: uuid.NewString(), Target: primary, TableUUID: current.TableUUID, EngineVersion: engine.Version, UserCredential: session.AccessToken}
						expires, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-manager", "addp-duckdb", intent)
						if (err == nil) != want || (want && !expires.After(time.Now())) {
							t.Fatalf("Iceberg read delegation want %v, got %v", want, err)
						}
						if _, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-manager", "addp-spark", intent); err == nil {
							t.Fatal("Manager delegated to unexpected runtime")
						}
						for _, proof := range proofs {
							proof.ReadSet = &plugin.QueryReadSet{Paths: []plugin.EngineCatalogPath{primary}}
							runtime := "addp-duckdb"
							if proof.EngineID != "" {
								runtime = "addp-spark"
							}
							intent.ExecutionID, intent.Develop, intent.UserCredential = proof.ExecutionID, &proof, ""
							expires, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-develop", runtime, intent)
							if (err == nil) != want || (want && !expires.After(time.Now())) {
								t.Fatalf("Develop %s want %v, got %v", runtime, want, err)
							}
							aggregate := intent
							aggregate.SourceFields, aggregate.FieldSelection = intent.FieldSelection, nil
							aggregate.Aggregate = &client.IcebergAggregate{Measures: []client.IcebergMeasure{
								{Op: "count_rows", Alias: "n"}, {Op: "max", Field: &aggregate.SourceFields[1], Alias: "high"},
							}}
							aggregate.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{
								{Field: aggregate.SourceFields[0], Terms: []client.IcebergTerm{{Op: "not_null"}}},
							}}
							for _, keys := range []client.IcebergGroupKeys{nil, {aggregate.SourceFields[1]}, {aggregate.SourceFields[1], aggregate.SourceFields[0]}} {
								aggregate.Aggregate.Keys = keys
								if keys != nil {
									aggregate.GroupLimit = 10
								}
								until, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-develop", runtime, aggregate)
								if (err == nil) != want || want && !until.After(time.Now()) {
									t.Fatalf("Develop aggregate %s with %d keys want %v, got %v", runtime, len(keys), want, err)
								}
							}
						}
					}
					read(false)
					grant, err := service.CreateIndependentGrant(ctx, command)
					if err != nil {
						t.Fatal(err)
					}
					read(true)
					// A current table Grant alone cannot admit a different schema.
					frozen := icebergGrantFields(current.TableUUID)
					sourceHash, err := dataprotection.TableSchemaSnapshotHash([]datatype.FieldInfo{
						{Name: "phone", Type: datatype.FieldTypeString, Nullable: true, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: current.TableUUID, FieldID: 9}},
						{Name: "station", Type: datatype.FieldTypeBigInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: current.TableUUID, FieldID: 4}},
					})
					if err != nil {
						t.Fatal(err)
					}
					protectionExpiry := time.Now().Add(15 * time.Second)
					preview := client.IcebergReadIntent{ExecutionID: uuid.NewString(), Target: primary, TableUUID: current.TableUUID, EngineVersion: engine.Version, UserCredential: session.AccessToken, FieldSelection: frozen,
						Protection: client.IcebergProtection{State: dataprotection.ProjectionStateActive, ItemFingerprint: current.ItemFingerprint, SourceSnapshotHash: sourceHash, ExpiresAt: &protectionExpiry}}
					if until, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-manager", "addp-duckdb", preview); err != nil || !until.Equal(protectionExpiry) {
						t.Fatalf("protection deadline: %v %v", until, err)
					}
					for _, proof := range proofs {
						runtime := "addp-duckdb"
						if proof.EngineID != "" {
							runtime = "addp-spark"
						}
						query := preview
						query.ExecutionID, query.Develop, query.UserCredential = proof.ExecutionID, &proof, ""
						if _, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-develop", runtime, query); !errors.Is(err, commonapi.ErrForbidden) {
							t.Fatalf("managed %s: %v", runtime, err)
						}
						query.Protection = client.IcebergProtection{State: client.IcebergUnmanaged, ItemFingerprint: current.ItemFingerprint}
						query.FieldSelection = icebergGrantFields(current.TableUUID)
						query.ExplicitProjection, query.SourceFields = true, frozen
						query.FieldSelection = query.FieldSelection[:1]
						query.FieldSelection[0].Alias = "contact"
						if _, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-develop", runtime, query); err != nil {
							t.Fatalf("direct field %s: %v", runtime, err)
						}
						query.FieldSelection[0].FieldID++
						if _, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-develop", runtime, query); !errors.Is(err, ErrAuthorizationBoundaryChanged) {
							t.Fatalf("changed ID %s: %v", runtime, err)
						}
					}
					preview.Protection.SourceSnapshotHash = "stale"
					if _, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-manager", "addp-duckdb", preview); !errors.Is(err, commonapi.ErrForbidden) {
						t.Fatalf("stale projection: %v", err)
					}

					current = factsFor("replacement")
					read(false)
					current = original
					read(true)
					if _, err = service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grant.RequestID, Reason: "withdraw Iceberg read"}); err != nil {
						t.Fatal(err)
					}
					read(false)
					// Reuse the exact read and execution checks under each node scope.
					service.WithNodeIdentityReader(nodeIdentityReaderFunc(func(_ context.Context, tenant uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
						return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
					}))
					base := primary
					nodeGrant := func(depth int, recursive bool, action string, deadline *time.Time) uuid.UUID {
						t.Helper()
						node := base
						node.Segments = base.Segments[:depth]
						input := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: uuid.New(), CatalogPath: node, NodeRecursive: &recursive, RecipientType: "user", RecipientID: reader.PrincipalID, Action: action, ExpiryMode: "until_revoked", Reason: "Iceberg namespace fixture"}
						if deadline != nil {
							input.ExpiryMode, input.ExpiresAt = "at_time", deadline
						}
						g, err := service.CreateIndependentGrant(ctx, input)
						if err != nil || g.NodeRecursive == nil || *g.NodeRecursive != recursive || g.ItemFingerprint != "" {
							t.Fatalf("node %v: %+v %v", node, g, err)
						}
						return g.RequestID
					}
					revoke := func(id uuid.UUID) {
						t.Helper()
						if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: id, Reason: "withdraw Iceberg scope"}); err != nil {
							t.Fatal(err)
						}
						read(false)
					}
					principal, err = identity.GetPrincipal(ctx, reader.PrincipalID)
					if err != nil {
						t.Fatal(err)
					}
					metadata := nodeGrant(3, false, "metadata_read", nil)
					binding, err := current.MetadataBinding()
					if err != nil {
						t.Fatal(err)
					}
					observed, err := repo.readCurrentSourceRules(ctx, sourceReadRequest{TenantID: tenantID, Source: userProvenance{PrincipalID: reader.PrincipalID, MembershipID: reader.MembershipID, AuthorizationVersion: principal.AuthorizationVersion}, Action: "metadata_read", Targets: []plugin.EngineCatalogPath{primary}, Bindings: []authorizationfacts.Binding{binding}})
					if err != nil || !observed.Covered {
						t.Fatal("metadata grant missing", err)
					}
					read(false)
					revoke(metadata)
					direct := nodeGrant(2, false, "read", nil)
					read(false)
					primary = targetFor("direct")
					primary.Segments = append(primary.Segments[:2], primary.Segments[3])
					current = icebergGrantFacts(t, primary)
					read(true)
					revoke(direct)
					primary, current = base, original
					for _, depth := range []int{3, 2, 1} {
						id := nodeGrant(depth, depth != 3, "read", nil)
						read(true)
						current = icebergGrantFacts(t, primary)
						stale := client.IcebergReadIntent{FieldSelection: icebergGrantFields(original.TableUUID), Protection: client.IcebergProtection{State: client.IcebergUnmanaged, ItemFingerprint: original.ItemFingerprint}, ExecutionID: uuid.NewString(), Target: primary, TableUUID: original.TableUUID, EngineVersion: engine.Version, UserCredential: session.AccessToken}
						if _, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-manager", "addp-duckdb", stale); !errors.Is(err, ErrAuthorizationBoundaryChanged) {
							t.Fatalf("stale UUID: %v", err)
						}
						for _, proof := range proofs {
							runtime := "addp-duckdb"
							if proof.EngineID != "" {
								runtime = "addp-spark"
							}
							stale.ExecutionID, stale.Develop, stale.UserCredential = proof.ExecutionID, &proof, ""
							if _, err := service.AuthorizeIcebergRead(ctx, tenantID, "addp-develop", runtime, stale); !errors.Is(err, ErrAuthorizationBoundaryChanged) {
								t.Fatalf("Develop %s accepted stale UUID or failed for another reason: %v", runtime, err)
							}
						}
						read(true)
						primary = targetFor("future")
						current = icebergGrantFacts(t, primary)
						read(true)
						primary = targetFor("future")
						primary.Segments[1].Name += "2"
						current = icebergGrantFacts(t, primary)
						read(depth == 1)
						primary, current = base, original
						revoke(id)
					}
					now, err := repo.wallClock(ctx)
					if err != nil {
						t.Fatal(err)
					}
					deadline := now.Add(3 * time.Second)
					nodeGrant(1, true, "read", &deadline)
					read(true)
					if err := db.Exec("SELECT pg_sleep(GREATEST(0, EXTRACT(EPOCH FROM (?::timestamptz-clock_timestamp())))+0.03)", deadline).Error; err != nil {
						t.Fatal(err)
					}
					read(false)
					t.Log("Iceberg metadata, direct/recursive namespaces, engine, future tables, UUID change, sibling, revocation and expiry checked for Manager, DuckDB and Spark")
					return
				}
				if kind == "ftp" && (current.SingleFileRead != nil || format == "tiff" || format == "jpeg" || format == "geojson") {
					exerciseObjectPreviewVisibility(t, db, service, ctx, actor, reader, session.AccessToken, primary, current)
					return
				}
				if kind == "s3" {
					exerciseExactObjectSourceRead(t, service, ctx, actor, reader, session.AccessToken, primary, &current)
					return
				}
				if kind == "rustfs" {
					if format == "text" {
						exerciseKnowledgeBatch(t, db, service, ctx, actor, reader, primary, &current)
					}
					if format == "parquet" {
						exerciseTransferObjectAuthorization(t, db, service, ctx, actor, reader, session.AccessToken, primary, current)
					}
					exerciseObjectPreviewVisibility(t, db, service, ctx, actor, reader, session.AccessToken, primary, current)
					exerciseExactObjectSourceRead(t, service, ctx, actor, reader, session.AccessToken, primary, &current)
					return
				}
				if current.Boundary.FileComposition.RequiresExactFileRead() {
					if kind == "nfs" || kind == "minio" {
						parent := plugin.FileDirectoryPath(engine.ID, "models")
						if kind == "minio" {
							parent = plugin.ObjectDirectoryPath(engine.ID, "models", "")
						}
						service.WithNodeIdentityReader(nodeIdentityReaderFunc(func(_ context.Context, tenant uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
							return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
						}))
						recursive := kind == "minio"
						node, err := service.CreateIndependentGrant(ctx, CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID),
							RequestID: uuid.New(), CatalogPath: parent, NodeRecursive: &recursive,
							RecipientType: "user", RecipientID: reader.PrincipalID, Action: shared.SourceAccessRead,
							ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Existing directory permission fixture"})
						if err != nil {
							t.Fatal(err)
						}
						nodeRequest := shared.SourceMetadataCheckRequest{Targets: []plugin.EngineCatalogPath{primary}}
						result, err := service.CheckManagerObjectPreview(ctx, session.AccessToken, nodeRequest)
						if err != nil || !result.Matches(nodeRequest) || !result.Targets[0].Visible || result.Targets[0].ContentReadable {
							t.Fatalf("directory Grant must allow only %s navigation: %+v, %v", format, result, err)
						}
						if _, err = service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: node.RequestID, Reason: "Withdraw directory fixture"}); err != nil {
							t.Fatal(err)
						}
						service.WithNodeIdentityReader(nil)
						exerciseObjectPreviewVisibility(t, db, service, ctx, actor, reader, session.AccessToken, primary, current)
					} else {
						_, err := service.resolveReadBindings(ctx, tenantID, []plugin.EngineCatalogPath{primary})
						if !errors.Is(err, commonapi.ErrForbidden) {
							t.Fatalf("FTP %s content binding should be denied, got %v", format, err)
						}
					}
					return
				}
				if format == "geopackage" {
					exerciseGeoPackageGrant(t, db, service, ctx, actor, reader, kind, primary, &current)
					return
				}
				request := SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{primary}}
				superMap := format == "smwu" || format == "udb"
				if current.Boundary.FileComposition != nil && !superMap {
					request.ExpectedSource = &client.ManagerFileExpectedSource{EngineVersion: "1", FileComposition: *current.Boundary.FileComposition.Clone()}
				}
				read := func(request SourceReadCheckRequest, want bool) {
					t.Helper()
					result, err := service.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, service, session.AccessToken), session.AccessToken, request)
					if want && (err != nil || result == nil) {
						t.Fatalf("read denied: %v", err)
					}
					if !want && (result != nil || !errors.Is(err, commonapi.ErrForbidden)) {
						t.Fatalf("unexpected rejection/result: %v %+v", err, result)
					}
				}
				read(request, false)
				input := CreateIndependentGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: uuid.New(), CatalogPath: primary,
					ItemFingerprint: current.ItemFingerprint, ExpectedBoundaryHash: *current.BoundaryHash,
					RecipientType: "user", RecipientID: reader.PrincipalID, Action: "read", ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Approve complete A composition"}
				grantA, err := service.CreateIndependentGrant(ctx, input)
				if err != nil {
					t.Fatal(err)
				}
				var stored authorizationfacts.FileCompositionBoundary
				expectedRefs := 2
				if format == "gltf" {
					expectedRefs = 3
				}
				if format == "stl" || format == "glb" || format == "fbx" || format == "tiff" || format == "jpeg" || format == "geojson" || format == "smwu" {
					expectedRefs = 1
				}
				if format == "obj" {
					expectedRefs = 3
				}
				if format == "filegdb" {
					var scope authorizationfacts.ScopeBoundary
					if json.Unmarshal(grantA.ScopeBoundary, &scope) != nil || scope.Root.StringPath() != primary.StringPath() || len(grantA.FileComposition) > 0 {
						t.Fatal("whole boundary not persisted exclusively")
					}
				} else if json.Unmarshal(grantA.FileComposition, &stored) != nil || len(stored.Refs) != expectedRefs {
					t.Fatal("approved composition not persisted")
				}
				read(request, true)
				if weights != nil {
					t.Run("dual TIFF requires both Grants and uses the earliest expiry", func(t *testing.T) {
						source := input
						source.CatalogPath, source.ItemFingerprint, source.ExpectedBoundaryHash = weightsTarget, weights.ItemFingerprint, *weights.BoundaryHash
						exerciseDualTIFFDevelopGrants(t, db, service, ctx, primary, source, reader)
					})
				}
				if dataSource != nil {
					request := SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{primary, dataSourceTarget}}
					preview := func(allowed bool) {
						t.Helper()
						result, err := service.CheckServiceMapRenderRead(ctx, tenantID, client.ServiceMapRenderReadRequest{PublisherID: reader.PrincipalID, Targets: request.Targets})
						if allowed && (err != nil || result == nil) || !allowed && (result != nil || !errors.Is(err, commonapi.ErrForbidden)) {
							t.Fatalf("map preview allowed=%t: result=%v err=%v", allowed, result, err)
						}
					}
					preview(false)
					// A single map version requires both DataItems, including
					// the database sidecar. The repository and grants are real.
					version := "v1"
					service.WithExecutionEngineSnapshot(func(e *models.Engine) (*models.Engine, error) { return e, nil })
					var inspected int
					service.workspaceRevision = func(_ context.Context, _ plugin.ConnectionInfo, target plugin.EngineCatalogPath, expected string, issue bool) (string, error) {
						if expected != "" {
							if target.StringPath() != primary.StringPath() || expected != strings.Repeat("b", 64) {
								t.Fatal("wrong workspace digest target")
							}
							if issue {
								inspected++
							}
						}
						if target.StringPath() == targetFor("map.udd").StringPath() {
							return version, nil
						}
						if target.StringPath() != primary.StringPath() && target.StringPath() != dataSourceTarget.StringPath() {
							t.Fatal("wrong source revision target")
						}
						return "stable", nil
					}
					src := client.ServiceSource{Revision: uuid.NewString(), ServiceType: "map", ServiceID: 15, ItemID: 49580, Target: primary, Dependencies: []plugin.EngineCatalogPath{dataSourceTarget}, WorkspaceSHA256: strings.Repeat("b", 64), DefinitionHash: strings.Repeat("c", 64)}
					publish := func(want error) {
						t.Helper()
						got, err := service.IssueServiceSource(ctx, tenantID, client.ServiceSourcePublication{Source: src, UserCredential: session.AccessToken})
						if !errors.Is(err, want) || (got == nil) != (want != nil) {
							t.Fatalf("workspace publication got %v, want %v", err, want)
						}
					}
					check := func(want error) {
						t.Helper()
						got, err := service.CheckServiceSource(ctx, tenantID, src)
						if !errors.Is(err, want) || (got == nil) != (want != nil) {
							t.Fatalf("workspace grant got %v, want %v", err, want)
						}
					}
					publish(commonapi.ErrForbidden)
					sourceGrant := input
					sourceGrant.RequestID, sourceGrant.CatalogPath = uuid.New(), dataSourceTarget
					sourceGrant.ItemFingerprint, sourceGrant.ExpectedBoundaryHash = dataSource.ItemFingerprint, *dataSource.BoundaryHash
					grant, err := service.CreateIndependentGrant(ctx, sourceGrant)
					if err != nil {
						t.Fatal(err)
					}
					preview(true)
					if observed, err := service.CheckServiceMapPublishRead(authenticatedManagerReadRequest(ctx, service, session.AccessToken), session.AccessToken, request); err != nil || observed == nil {
						t.Fatalf("map publish source check: result=%v, err=%v", observed, err)
					}
					publish(nil)
					check(nil)
					if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grant.RequestID, Reason: "Withdraw UDB read"}); err != nil {
						t.Fatal(err)
					}
					preview(false)
					check(nil)
					version = "v2"
					check(commonapi.ErrForbidden)
					version = "v1"
					check(nil)
					if err := service.RevokeServiceSource(ctx, actor, int64(engine.ID), src.Revision, "Withdraw only workspace publication"); err != nil {
						t.Fatal(err)
					}
					check(commonapi.ErrForbidden)
					if inspected != 1 {
						t.Fatalf("workspace body reads %d", inspected)
					}
					sourceGrant.RequestID = uuid.New()
					if _, err := service.CreateIndependentGrant(ctx, sourceGrant); err != nil {
						t.Fatal(err)
					}
					preview(true)
				}
				if superMap {
					if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grantA.RequestID, Reason: "Withdraw map source"}); err != nil {
						t.Fatal(err)
					}
					read(request, false)
					input.RequestID = uuid.New()
					if _, err := service.CreateIndependentGrant(ctx, input); err != nil {
						t.Fatal(err)
					}
					read(request, true)
					if format == "udb" {
						for index := range stored.Refs {
							if !stored.Refs[index].Primary {
								stored.Refs[index].Target = targetFor("other.udd")
							}
						}
						memberJSON, _ := json.Marshal(stored)
						primaryJSON, _ := json.Marshal(primary)
						var valid bool
						if err := db.Raw("SELECT system.valid_source_file_composition(?::jsonb,?::jsonb,?)", string(memberJSON), string(primaryJSON), engine.ID).Scan(&valid).Error; err != nil || valid {
							t.Fatalf("unrelated UDD accepted or check failed: valid=%v err=%v", valid, err)
						}
					}
					return
				}
				if format == "geojson" {
					exerciseDevelopGeoJSONFileSource(t, db, service, tenantID, reader, current)
					return
				}
				if kind == "minio" && format == "tiff" {
					exerciseImageSegmentationAccess(t, db, service, tenantID, reader, current)
				}
				if format != "glb" && format != "filegdb" && format != "tiff" && format != "jpeg" {
					exerciseManagerFileAuthorization(t, db, service, tenantID, reader, session.AccessToken, actor, engine.ID, host, current)
				}
				// A primary-only row cannot become a full composition Grant.
				bare, err := prepareIndependentGrant(input)
				if err != nil {
					t.Fatal(err)
				}
				bare.RequestID = uuid.New()
				if err := repo.insertSourceGrant(ctx, bare); !errors.Is(err, commonapi.ErrBadRequest) {
					t.Fatal("primary-only upgrade accepted", err)
				}
				if format == "stl" || format == "glb" || format == "fbx" || format == "jpeg" || format == "filegdb" {
					current.BasisState, current.Boundary, current.BoundaryHash = authorizationfacts.AuthorizationBasisIncomplete, nil, nil
					if result, err := service.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, service, session.AccessToken), session.AccessToken, request); result != nil || !errors.Is(err, commonapi.ErrConflict) {
						t.Fatal("incomplete file facts did not fail closed", err)
					}
					current = original
					read(request, true)
					if err := db.Table("system.engines").Where("id=?", engine.ID).Update("version", 2).Error; err != nil {
						t.Fatal(err)
					}
					if request.ExpectedSource != nil {
						read(request, false)
						request.ExpectedSource.EngineVersion = "2"
					}
					read(request, true)
					offline = true
					if result, err := service.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, service, session.AccessToken), session.AccessToken, request); result != nil || !errors.Is(err, ErrAuthorizationFactsUnavailable) {
						t.Fatal("Meta outage allowed file read", err)
					}
					offline = false
					if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grantA.RequestID, Reason: "Withdraw file read"}); err != nil {
						t.Fatal(err)
					}
					read(request, false)
					if format == "filegdb" {
						var expires time.Time
						if err := db.Raw("SELECT clock_timestamp()+interval '2 seconds'").Scan(&expires).Error; err != nil {
							t.Fatal(err)
						}
						input.RequestID, input.ExpiryMode, input.ExpiresAt = uuid.New(), shared.SharingExpiryAtTime, &expires
						if _, err := service.CreateIndependentGrant(ctx, input); err != nil {
							t.Fatal("expiring whole grant", err)
						}
						read(request, true)
						if err := db.Exec("SELECT pg_sleep(GREATEST(0, EXTRACT(EPOCH FROM (?::timestamptz-clock_timestamp())))+0.03)", expires).Error; err != nil {
							t.Fatal(err)
						}
						read(request, false)
					}
					return
				}
				current = factsFor("B.PNG")
				currentRequest := SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{primary}, ExpectedSource: &client.ManagerFileExpectedSource{EngineVersion: "1", FileComposition: *current.Boundary.FileComposition.Clone()}}
				read(currentRequest, false) // old A Grant alone does not cover B.
				read(request, false)
				current = factsFor("B.PNG")
				read(request, false)
				if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grantA.RequestID, Reason: "Withdraw obsolete A"}); err != nil {
					t.Fatal(err)
				}
				read(currentRequest, false)
				input.RequestID, input.ExpectedBoundaryHash, input.Reason = uuid.New(), *current.BoundaryHash, "Explicitly approve B composition"
				grantB, err := service.CreateIndependentGrant(ctx, input)
				if err != nil {
					t.Fatal(err)
				}
				read(currentRequest, true)
				if format == "tiff" {
					exerciseManagerFileAuthorization(t, db, service, tenantID, reader, session.AccessToken, actor, engine.ID, host, current)
					// A registered optional mask remains part of B's immutable Grant.
					// A later committed Meta refresh without it is a new composition.
					withMask := current
					var refs []authorizationfacts.FileCompositionRef
					for _, ref := range current.Boundary.FileComposition.Refs {
						if ref.Role != "mask" {
							refs = append(refs, ref)
						}
					}
					composition, err := authorizationfacts.NewScannedFileCompositionBoundary("tiff", "multi", refs)
					if err != nil {
						t.Fatal(err)
					}
					current.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "multi", FileComposition: composition}
					hash, err := current.ComputeBoundaryHash()
					if err != nil {
						t.Fatal(err)
					}
					current.BoundaryHash = &hash
					read(currentRequest, false)
					read(SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{primary}, ExpectedSource: &client.ManagerFileExpectedSource{EngineVersion: "1", FileComposition: *composition}}, false)
					current = withMask
					read(currentRequest, true)
				}
				read(request, false) // B's active Grant must not authorize A's cached GLB.
				delegation, err := iam.NewDelegationService(identity, systemauthorization.ToolAuthorizationCatalog{}, iam.DelegationServiceConfig{})
				if err != nil {
					t.Fatal(err)
				}
				delegate, err := delegation.IssueDelegatedAccessToken(ctx, iam.IssueDelegatedAccessTokenInput{SourceAccessToken: session.AccessToken, Audience: "manager", Scopes: []string{"data.preview"}, AgentRunID: uuid.NewString(), ToolCallID: uuid.NewString()})
				if err != nil {
					t.Fatal(err)
				}
				if result, err := service.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, service, delegate.AccessToken), delegate.AccessToken, currentRequest); result != nil || (!errors.Is(err, commonapi.ErrUnauthorized) && !errors.Is(err, commonapi.ErrForbidden)) {
					t.Fatal("raw delegated managed-result read accepted", err)
				}
				if err := db.Table("system.engines").Where("id=?", engine.ID).Update("version", 2).Error; err != nil {
					t.Fatal(err)
				}
				read(currentRequest, false)
				currentRequest.ExpectedSource.EngineVersion = "2"
				read(currentRequest, true)
				current.ObservedAt = time.Now() // re-observation is not a changed boundary.
				read(currentRequest, true)
				offline = true
				if result, err := service.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, service, session.AccessToken), session.AccessToken, currentRequest); result != nil || !errors.Is(err, ErrAuthorizationFactsUnavailable) {
					t.Fatal("Meta outage allowed cached composition", err)
				}
				offline = false
				if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(engine.ID), RequestID: grantB.RequestID, Reason: "Withdraw B"}); err != nil {
					t.Fatal(err)
				}
				read(currentRequest, false)
				if kind == "nfs" && format == "tiff" {
					exerciseObjectPreviewVisibility(t, db, service, ctx, actor, reader, session.AccessToken, primary, current)
					exerciseEngineNavigation(t, db, service, ctx, actor, reader, session.AccessToken, primary, current)
				}
				prior, err := repo.findSourceGrant(ctx, grantA.RequestID)
				if err != nil || !equalJSON(prior.FileComposition, grantA.FileComposition) || prior.BoundaryHash != *original.BoundaryHash {
					t.Fatal("old approved composition was overwritten", err)
				}
			})
		}
	})
}

func exerciseGeoPackageGrant(t *testing.T, db *gorm.DB, service *Service, ctx context.Context, actor Actor, reader userProvenance,
	kind string, target plugin.EngineCatalogPath, current *authorizationfacts.AuthorizationFacts) {
	t.Helper()
	input := CreateIndependentGrantInput{Actor: actor, EngineID: int64(target.EngineID), RequestID: uuid.New(), CatalogPath: target,
		ItemFingerprint: current.ItemFingerprint, ExpectedBoundaryHash: *current.BoundaryHash,
		RecipientType: "user", RecipientID: reader.PrincipalID, Action: "read", ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Approve complete GeoPackage"}
	if kind != "nfs" {
		if result, err := service.CreateIndependentGrant(ctx, input); result != nil || !errors.Is(err, commonapi.ErrBadRequest) {
			t.Fatalf("non-NFS GeoPackage Grant accepted or misclassified: %v %v", result, err)
		}
		return
	}

	stored := exerciseDevelopFileGrant(t, db, service, ctx, input, reader, current)
	ref := stored.Refs[0]
	for _, invalid := range []struct {
		name string
		path plugin.EngineCatalogPath
		refs []authorizationfacts.FileCompositionRef
	}{
		{"object", plugin.ObjectItemPath(target.EngineID, "files", "scene.gpkg"), []authorizationfacts.FileCompositionRef{{Target: plugin.ObjectItemPath(target.EngineID, "files", "scene.gpkg"), Role: "container", Required: true, Primary: true}}},
		{"wrong role", target, []authorizationfacts.FileCompositionRef{{Target: target, Role: "model", Required: true, Primary: true}}},
		{"optional", target, []authorizationfacts.FileCompositionRef{{Target: target, Role: "container", Primary: true}}},
		{"not primary", target, []authorizationfacts.FileCompositionRef{{Target: target, Role: "container", Required: true}}},
		{"different target", target, []authorizationfacts.FileCompositionRef{{Target: plugin.FileItemPath(target.EngineID, "models/other.gpkg"), Role: "container", Required: true, Primary: true}}},
		{"sidecar", target, []authorizationfacts.FileCompositionRef{ref, {Target: plugin.FileItemPath(target.EngineID, "models/scene.gpkg-wal"), Role: "journal", Required: true}}},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			stored.Refs = invalid.refs
			raw, _ := json.Marshal(stored)
			pathJSON, _ := json.Marshal(invalid.path)
			var valid bool
			if err := db.Raw("SELECT system.valid_source_file_composition(?::jsonb, ?::jsonb, ?) IS TRUE", string(raw), string(pathJSON), target.EngineID).Scan(&valid).Error; err != nil || valid {
				t.Fatalf("malformed GeoPackage boundary accepted: valid=%v err=%v", valid, err)
			}
		})
	}
}

func exerciseDualTIFFDevelopGrants(t *testing.T, db *gorm.DB, service *Service, ctx context.Context,
	values plugin.EngineCatalogPath, weights CreateIndependentGrantInput, reader userProvenance) {
	t.Helper()
	principal, err := iam.NewRepository(db).GetPrincipal(ctx, reader.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	auth := &iam.ExecutionAuthorization{Audience: execution.AudienceDevelop, SourceType: "user", TenantID: weights.Actor.TenantID,
		ActorPrincipalID: reader.PrincipalID, TenantMembershipID: reader.MembershipID, IssuedAuthorizationVersion: principal.AuthorizationVersion}
	intent, err := execution.NewDevelopFileIntent([]byte("{}"), 1, 45,
		[]execution.DevelopFileSourceIntent{{NodeID: "values", Target: values}, {NodeID: "weights", Target: weights.CatalogPath}},
		[]execution.DevelopFileTargetIntent{{NodeID: "save", Target: plugin.FileItemPath(values.EngineID, "outputs/result.gpkg"), Mode: "fail"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := service.PrepareDevelopFileRead(ctx, auth, *intent)
	if err != nil || len(prepared.Scope.Sources) != 2 {
		t.Fatal("dual TIFF scope was not prepared", err)
	}
	auth.DevelopFileScope = prepared.Scope.Clone()
	verify := func(want error) *iam.DevelopFileReadObservation {
		t.Helper()
		var result *iam.DevelopFileReadObservation
		err := db.Transaction(func(tx *gorm.DB) error {
			var err error
			result, err = prepared.Verify(ctx, tx, auth, nil)
			return err
		})
		if !errors.Is(err, want) || (result == nil) != (want != nil) {
			t.Fatalf("dual TIFF read qualification: got %v %v, want %v", result, err, want)
		}
		return result
	}
	verify(commonapi.ErrForbidden)
	weights.RequestID = uuid.New()
	grant, err := service.CreateIndependentGrant(ctx, weights)
	if err != nil {
		t.Fatal(err)
	}
	verify(nil)
	if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: weights.Actor, EngineID: weights.EngineID, RequestID: grant.RequestID, Reason: "Withdraw weights"}); err != nil {
		t.Fatal(err)
	}
	verify(commonapi.ErrForbidden)

	var expires time.Time
	if err := db.Raw("SELECT clock_timestamp()+interval '3 seconds'").Scan(&expires).Error; err != nil {
		t.Fatal(err)
	}
	weights.RequestID, weights.ExpiryMode, weights.ExpiresAt = uuid.New(), shared.SharingExpiryAtTime, &expires
	shortGrant, err := service.CreateIndependentGrant(ctx, weights)
	if err != nil {
		t.Fatal(err)
	}
	observation := verify(nil)
	if shortGrant.ExpiresAt == nil || observation.ExpiresAt == nil || !observation.ExpiresAt.Equal(*shortGrant.ExpiresAt) {
		t.Fatal("whole batch did not use the shorter weights Grant")
	}
	if err := db.Exec("SELECT pg_sleep(GREATEST(0, EXTRACT(EPOCH FROM (?::timestamptz-clock_timestamp())))+0.03)", *shortGrant.ExpiresAt).Error; err != nil {
		t.Fatal(err)
	}
	verify(commonapi.ErrForbidden)
}

func exerciseDevelopFileGrant(t *testing.T, db *gorm.DB, service *Service, ctx context.Context, input CreateIndependentGrantInput, reader userProvenance,
	current *authorizationfacts.AuthorizationFacts) authorizationfacts.FileCompositionBoundary {
	t.Helper()
	target, actor := input.CatalogPath, input.Actor
	principal, err := iam.NewRepository(db).GetPrincipal(ctx, reader.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	auth := &iam.ExecutionAuthorization{Audience: execution.AudienceDevelop, SourceType: "user", TenantID: actor.TenantID,
		ActorPrincipalID: reader.PrincipalID, TenantMembershipID: reader.MembershipID, IssuedAuthorizationVersion: principal.AuthorizationVersion}
	intent, err := execution.NewDevelopFileIntent([]byte(`{"fixture":true}`), 1, 45, []execution.DevelopFileSourceIntent{{NodeID: "load", Target: target}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	prepare := func() *iam.DevelopFileReadPreparation {
		t.Helper()
		prepared, err := service.PrepareDevelopFileRead(ctx, auth, *intent)
		if err != nil {
			t.Fatal(err)
		}
		if len(prepared.Scope.Sources) != 1 || prepared.Scope.Sources[0].BoundaryHash != input.ExpectedBoundaryHash {
			t.Fatal("unexpected sealed source")
		}
		return prepared
	}
	verify := func(prepared *iam.DevelopFileReadPreparation, want error) {
		t.Helper()
		sealed := *auth
		sealed.DevelopFileScope = prepared.Scope.Clone()
		err := db.Transaction(func(tx *gorm.DB) error {
			_, err := prepared.Verify(ctx, tx, &sealed, nil)
			return err
		})
		if !errors.Is(err, want) {
			t.Fatalf("Develop read qualification: got %v, want %v", err, want)
		}
	}
	verify(prepare(), commonapi.ErrForbidden)
	grant, err := service.CreateIndependentGrant(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	var stored authorizationfacts.FileCompositionBoundary
	if err := json.Unmarshal(grant.FileComposition, &stored); err != nil || stored.Validate(target.EngineID) != nil || stored.Format != "geopackage" {
		t.Fatal("GeoPackage composition was not persisted", err)
	}
	prepared := prepare()
	verify(prepared, nil)
	original := *current
	current.BasisState, current.Boundary, current.BoundaryHash = authorizationfacts.AuthorizationBasisIncomplete, nil, nil
	if _, err := service.PrepareDevelopFileRead(ctx, auth, *intent); !errors.Is(err, ErrAuthorizationBoundaryChanged) {
		t.Fatalf("incomplete boundary: %v", err)
	}
	*current = original
	if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(target.EngineID), RequestID: grant.RequestID, Reason: "Withdraw GeoPackage"}); err != nil {
		t.Fatal(err)
	}
	verify(prepared, commonapi.ErrForbidden)

	return stored
}

func icebergGrantFields(id string) []datatype.IcebergReadField {
	return []datatype.IcebergReadField{{TableUUID: id, FieldID: 9, Name: "phone", Type: datatype.FieldTypeString, Nullable: true}, {TableUUID: id, FieldID: 4, Name: "station", Type: datatype.FieldTypeBigInt}}
}

func icebergGrantFacts(t *testing.T, path plugin.EngineCatalogPath) authorizationfacts.AuthorizationFacts {
	t.Helper()
	kind, name, err := authorizationfacts.MetadataTargetIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	facts := authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, TableUUID: uuid.NewString(), EngineID: path.EngineID, ItemType: kind, FullName: name, ItemFingerprint: commonmodels.GenerateItemFingerprint(path.EngineID, name), ObservedAt: time.Now(), BasisState: authorizationfacts.AuthorizationBasisComplete, Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: path}}
	facts.IcebergFieldDigest = datatype.IcebergFieldDigest(facts.TableUUID, icebergGrantFields(facts.TableUUID))
	hash, err := facts.ComputeBoundaryHash()
	if err != nil {
		t.Fatal(err)
	}
	facts.BoundaryHash = &hash
	return facts
}
