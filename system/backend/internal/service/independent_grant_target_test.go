package service

import (
	"context"
	"errors"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	plugin "github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/models"
)

type independentEngineLookup struct {
	engine *models.Engine
	err    error
}

func (f independentEngineLookup) GetForConnection(uint, uint) (*models.Engine, error) {
	return f.engine, f.err
}

func TestIndependentReadTargetVerifiesExactLeafAndEngineState(t *testing.T) {
	for _, kind := range []string{"table", "collection", "keyspace"} {
		t.Run(kind, func(t *testing.T) {
			tenant := uint(7)
			path := plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: 3, Segments: []plugin.EngineCatalogSegment{
				{Term: "server", Kind: "server"}, {Term: "database", Kind: "namespace", Name: "Outdoor"}, {Term: kind, Kind: kind, Name: "Persons"},
			}}
			if kind == "keyspace" {
				path = plugin.KeyspacePath(3)
			}
			for _, tc := range []struct {
				name                 string
				change               func(*models.Engine, *plugin.EngineCatalogEntry)
				sourceErr, errorWant error
			}{
				{name: "valid"},
				{name: "wrong tenant", change: func(e *models.Engine, _ *plugin.EngineCatalogEntry) { v := uint(8); e.TenantID = &v }, errorWant: commonapi.ErrForbidden},
				{name: "disabled", change: func(e *models.Engine, _ *plugin.EngineCatalogEntry) { e.LifecycleState = "disabled" }, errorWant: commonapi.ErrForbidden},
				{name: "wrong engine", change: func(e *models.Engine, _ *plugin.EngineCatalogEntry) { e.ID = 4 }, errorWant: commonapi.ErrForbidden},
				{name: "branch", change: func(_ *models.Engine, e *plugin.EngineCatalogEntry) { e.Role = "branch" }, errorWant: commonapi.ErrBadRequest},
				{name: "view", change: func(_ *models.Engine, e *plugin.EngineCatalogEntry) { e.Kind = "view" }, errorWant: commonapi.ErrBadRequest},
				{name: "path substitution", change: func(_ *models.Engine, e *plugin.EngineCatalogEntry) { e.Path.EngineID = 4 }, errorWant: commonapi.ErrBadRequest},
				{name: "provider failure", sourceErr: errors.New("source unavailable"), errorWant: engineaccess.ErrIndependentGrantSourceUnavailable},
			} {
				t.Run(tc.name, func(t *testing.T) {
					engine := &models.Engine{ID: 3, TenantID: &tenant, LifecycleState: models.EngineLifecycleActive, Version: 23}
					if kind == "keyspace" {
						engine.EngineType = "redis"
					}
					entry := &plugin.EngineCatalogEntry{Path: path, Term: kind, Kind: kind, Role: "leaf"}
					if tc.change != nil {
						tc.change(engine, entry)
					}
					calls := 0
					verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(_ context.Context, e *models.Engine, p plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
						calls++
						if e != engine || p.EngineID != path.EngineID {
							t.Fatal("incorrect resolution context")
						}
						return entry, tc.sourceErr
					}}
					version, err := verifier.VerifyIndependentReadTarget(context.Background(), int64(tenant), path, engineaccess.IndependentReadIdentity{})
					if !errors.Is(err, tc.errorWant) {
						t.Fatalf("version=%d err=%v want=%v", version, err, tc.errorWant)
					}
					if err == nil && (version != 23 || calls != 1) {
						t.Fatalf("version=%d calls=%d", version, calls)
					}
					if errors.Is(err, commonapi.ErrForbidden) && calls != 0 {
						t.Fatal("source queried before engine ownership/lifecycle validation")
					}
				})
			}
		})
	}
}

func TestIndependentWholeFileGDBTargetRequiresExactNFSDirectory(t *testing.T) {
	tenant := uint(7)
	root := plugin.FileDirectoryPath(3, "exports/test.gdb")
	for _, tc := range []struct {
		name   string
		change func(*models.Engine, *plugin.EngineCatalogEntry)
		want   error
	}{
		{name: "whole root"},
		{name: "other engine type", change: func(e *models.Engine, _ *plugin.EngineCatalogEntry) { e.EngineType = "ftp" }, want: commonapi.ErrForbidden},
		{name: "not directory", change: func(_ *models.Engine, e *plugin.EngineCatalogEntry) {
			e.Role = "leaf"
			e.Kind = "file"
			e.Term = "file"
		}, want: commonapi.ErrBadRequest},
		{name: "different scope", change: func(_ *models.Engine, e *plugin.EngineCatalogEntry) {
			e.Path = plugin.FileDirectoryPath(3, "exports/other.gdb")
		}, want: commonapi.ErrBadRequest},
		{name: "fragment", change: func(_ *models.Engine, e *plugin.EngineCatalogEntry) {
			e.Path = plugin.FileItemPath(3, "exports/test.gdb/a00000001.gdbtable")
		}, want: commonapi.ErrBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &models.Engine{ID: 3, TenantID: &tenant, LifecycleState: models.EngineLifecycleActive, EngineType: "nfs", Version: 23}
			entry := &plugin.EngineCatalogEntry{Path: root, Term: "directory", Kind: "directory", Role: "branch"}
			if tc.change != nil {
				tc.change(engine, entry)
			}
			calls := 0
			verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(context.Context, *models.Engine, plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
				calls++
				return entry, nil
			}}
			version, err := verifier.VerifyIndependentReadTarget(context.Background(), 7, root, engineaccess.IndependentReadIdentity{})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got version=%d err=%v want=%v", version, err, tc.want)
			}
			if err == nil && (version != 23 || calls != 1) {
				t.Fatal("scope not verified")
			}
			if errors.Is(err, commonapi.ErrForbidden) && calls != 0 {
				t.Fatal("unsupported engine queried")
			}
		})
	}
}

func TestRustFSIndependentReadTargetRequiresExactObjectAndCurrentEngine(t *testing.T) {
	for _, name := range []string{"订单.csv", "城市网点.geojson", "合成高程.tif"} {
		for _, scenario := range []struct {
			name   string
			change func(*models.Engine, *plugin.EngineCatalogPath, *plugin.EngineCatalogEntry)
			want   error
		}{
			{name: "exact object"},
			{name: "wrong tenant", change: func(e *models.Engine, _ *plugin.EngineCatalogPath, _ *plugin.EngineCatalogEntry) {
				v := uint(8)
				e.TenantID = &v
			}, want: commonapi.ErrForbidden},
			{name: "disabled engine", change: func(e *models.Engine, _ *plugin.EngineCatalogPath, _ *plugin.EngineCatalogEntry) {
				e.LifecycleState = "disabled"
			}, want: commonapi.ErrForbidden},
			{name: "file model rejected", change: func(_ *models.Engine, p *plugin.EngineCatalogPath, _ *plugin.EngineCatalogEntry) {
				*p = plugin.FileItemPath(39, "addp-demo/samples/source.csv")
			}, want: commonapi.ErrForbidden},
			{name: "different bucket", change: func(_ *models.Engine, _ *plugin.EngineCatalogPath, e *plugin.EngineCatalogEntry) {
				e.Path = plugin.ObjectItemPath(39, "other", "samples/source.csv")
			}, want: commonapi.ErrBadRequest},
			{name: "different object", change: func(_ *models.Engine, _ *plugin.EngineCatalogPath, e *plugin.EngineCatalogEntry) {
				e.Path = plugin.ObjectItemPath(39, "addp-demo", "samples/other.csv")
			}, want: commonapi.ErrBadRequest},
			{name: "branch rejected", change: func(_ *models.Engine, _ *plugin.EngineCatalogPath, e *plugin.EngineCatalogEntry) { e.Role = "branch" }, want: commonapi.ErrBadRequest},
		} {
			t.Run(name+"/"+scenario.name, func(t *testing.T) {
				tenant := uint(7)
				engine := &models.Engine{ID: 39, TenantID: &tenant, EngineType: "rustfs", LifecycleState: models.EngineLifecycleActive, Version: 23}
				target := plugin.ObjectItemPath(39, "addp-demo", "samples/"+name)
				entry := &plugin.EngineCatalogEntry{Path: target, Term: "object", Kind: "object", Role: "leaf"}
				if scenario.change != nil {
					scenario.change(engine, &target, entry)
				}
				calls := 0
				verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(_ context.Context, e *models.Engine, p plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
					calls++
					if e != engine || p.StringPath() != target.StringPath() {
						t.Fatal("wrong exact lookup")
					}
					return entry, nil
				}}
				version, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, engineaccess.IndependentReadIdentity{})
				if !errors.Is(err, scenario.want) {
					t.Fatalf("version=%d err=%v want=%v", version, err, scenario.want)
				}
				if scenario.want == nil && (version != 23 || calls != 1) {
					t.Fatal("exact live target was not verified", version, calls)
				}
				if errors.Is(err, commonapi.ErrForbidden) && calls != 0 {
					t.Fatal("rejected identity queried source")
				}
			})
		}
	}
}

func TestS3IndependentTargetRequiresObservedParquet(t *testing.T) {
	tenant := uint(7)
	engine := &models.Engine{ID: 40, TenantID: &tenant, EngineType: "s3", LifecycleState: models.EngineLifecycleActive, Version: 3}
	target := plugin.ObjectItemPath(engine.ID, "samples", "part.parquet")
	calls := 0
	verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(_ context.Context, _ *models.Engine, p plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
		calls++
		return &plugin.EngineCatalogEntry{Path: p, Term: "object", Kind: "object", Role: "leaf"}, nil
	}}
	for _, format := range []string{"", "csv", "tiff"} {
		if _, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, engineaccess.IndependentReadIdentity{NativeObjectFormat: format}); !errors.Is(err, commonapi.ErrForbidden) {
			t.Fatal(format, err)
		}
	}
	if calls != 0 {
		t.Fatal("ineligible target contacted storage")
	}
	if v, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, engineaccess.IndependentReadIdentity{NativeObjectFormat: "parquet"}); err != nil || v != 3 || calls != 1 {
		t.Fatal(v, err, calls)
	}
}

func TestIndependentReadGrantRequiresLiveIcebergUUID(t *testing.T) {
	tenant := uint(7)
	engine := &models.Engine{ID: 3, TenantID: &tenant, EngineType: "iceberg_rest", Version: 21, LifecycleState: models.EngineLifecycleActive}
	path := plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: 3, Segments: []plugin.EngineCatalogSegment{
		{Term: "server", Kind: "server"}, {Term: "namespace", Kind: "namespace", Name: "a.b"}, {Term: "table", Kind: "table", Name: "events"}}}
	liveID := "86077f42-3c32-45a5-8827-05e5d33e707a"
	verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(context.Context, *models.Engine, plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
		return &plugin.EngineCatalogEntry{Path: path, Role: "leaf", Kind: "table", Term: "table", Table: &datatype.TableInfo{Native: map[string]any{"table_uuid": liveID}}}, nil
	}}
	for _, id := range []string{liveID, "e213d1b7-37f4-4bd8-ad92-385db2f58d73", ""} {
		version, err := verifier.VerifyIndependentReadTarget(t.Context(), int64(tenant), path, engineaccess.IndependentReadIdentity{TableUUID: id})
		if id == liveID {
			if err != nil || version != 21 {
				t.Fatalf("live table: %d %v", version, err)
			}
		} else if !errors.Is(err, engineaccess.ErrAuthorizationBoundaryChanged) {
			t.Fatalf("replaced table: %v", err)
		}
	}
}

func TestIndependentGrantRequiresCurrentDatasetShape(t *testing.T) {
	tenant := uint(7)
	engine := &models.Engine{ID: 3, TenantID: &tenant, EngineType: "postgresql", Version: 21, LifecycleState: models.EngineLifecycleActive}
	path := plugin.TabularItemPath(3, "schema", "survey", "roads")
	table := &datatype.TableInfo{Kind: "table"}
	verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(context.Context, *models.Engine, plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
		return &plugin.EngineCatalogEntry{Path: path, Role: "leaf", Kind: "table", Term: "table", Table: table}, nil
	}}
	for _, live := range []string{"", datatype.NativeDatasetScope} {
		table.Native = map[string]any{"scope_format": live}
		for _, requested := range []string{"", datatype.NativeDatasetScope} {
			version, err := verifier.VerifyIndependentReadTarget(t.Context(), int64(tenant), path, engineaccess.IndependentReadIdentity{ScopeFormat: requested})
			if live == requested && (err != nil || version != engine.Version) || live != requested && !errors.Is(err, engineaccess.ErrAuthorizationBoundaryChanged) {
				t.Fatalf("live=%q requested=%q version=%d err=%v", live, requested, version, err)
			}
		}
	}
}

func TestHDFSIndependentFileGrant(t *testing.T) {
	tenant := uint(7)
	engine := &models.Engine{ID: 39, TenantID: &tenant, EngineType: "hdfs", LifecycleState: models.EngineLifecycleActive, Version: 23}
	target := plugin.FileItemPath(39, "samples/orders.csv")
	entry := &plugin.EngineCatalogEntry{Path: target, Term: "file", Kind: "file", Role: "leaf"}
	verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(context.Context, *models.Engine, plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
		return entry, nil
	}}
	proof := engineaccess.IndependentReadIdentity{FileComposition: &authorizationfacts.FileCompositionBoundary{Format: "csv", Refs: []authorizationfacts.FileCompositionRef{{Target: target, Role: "main", Required: true, Primary: true}}}}
	if v, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, proof); err != nil || v != 23 {
		t.Fatalf("HDFS file: %d %v", v, err)
	}
	if _, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, engineaccess.IndependentReadIdentity{}); err == nil {
		t.Fatal("missing HDFS proof accepted")
	}
	entry.Path = plugin.FileItemPath(39, "other/orders.csv")
	if _, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, proof); err == nil {
		t.Fatal("different file accepted")
	}
	entry.Path = target
	engine.EngineType = "ftp"
	if _, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, proof); err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, engineaccess.IndependentReadIdentity{}); err == nil {
		t.Fatal("FTP accepted extension without proof")
	}
	if _, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, plugin.FileItemPath(39, "other/orders.csv"), proof); err == nil {
		t.Fatal("FTP accepted sibling")
	}
}

func TestGitIndependentFileGrant(t *testing.T) {
	tenant := uint(7)
	engine := &models.Engine{ID: 49, TenantID: &tenant, EngineType: "git", LifecycleState: models.EngineLifecycleActive, Version: 25}
	target := gitplugin.FilePath(gitplugin.RefPath(engine.ID, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main"), "README.md")
	entry := &plugin.EngineCatalogEntry{Path: target, Term: gitplugin.TermFile, Kind: gitplugin.KindFile, Role: plugin.EngineCatalogRoleLeaf}
	verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(context.Context, *models.Engine, plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
		return entry, nil
	}}
	if v, err := verifier.VerifyIndependentReadTarget(t.Context(), int64(tenant), target, engineaccess.IndependentReadIdentity{}); err != nil || v != engine.Version {
		t.Fatalf("Git exact file: %d %v", v, err)
	}
	entry.Path = gitplugin.FilePath(gitplugin.RefPath(engine.ID, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main"), "doc/README.md")
	if _, err := verifier.VerifyIndependentReadTarget(t.Context(), int64(tenant), target, engineaccess.IndependentReadIdentity{}); !errors.Is(err, commonapi.ErrBadRequest) {
		t.Fatalf("Git path substitution accepted: %v", err)
	}
	entry.Path = target
	entry.Role = plugin.EngineCatalogRoleBranch
	if _, err := verifier.VerifyIndependentReadTarget(t.Context(), int64(tenant), target, engineaccess.IndependentReadIdentity{}); !errors.Is(err, commonapi.ErrBadRequest) {
		t.Fatalf("Git branch entry accepted: %v", err)
	}
}

func TestNFSIndependentRuntimeTableFileGrant(t *testing.T) {
	tenant := uint(7)
	engine := &models.Engine{ID: 41, TenantID: &tenant, EngineType: "nfs", LifecycleState: models.EngineLifecycleActive, Version: 24}
	target := plugin.FileItemPath(engine.ID, "samples/well-log-validation.las")
	entry := &plugin.EngineCatalogEntry{Path: target, Term: "file", Kind: "file", Role: "leaf"}
	verifier := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: engine}, resolve: func(context.Context, *models.Engine, plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
		return entry, nil
	}}
	proof := engineaccess.IndependentReadIdentity{FileComposition: func() *authorizationfacts.FileCompositionBoundary {
		composition, err := authorizationfacts.NewExternalTableFileCompositionBoundary("well_log_las", &authorizationfacts.ExternalTablePlugin{ID: "geology.well-log-las", Version: "1.0.0"}, []authorizationfacts.FileCompositionRef{{Target: target, Role: "main", Required: true, Primary: true}})
		if err != nil {
			t.Fatal(err)
		}
		return composition
	}()}
	if v, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, proof); err != nil || v != 24 {
		t.Fatalf("NFS runtime table file: %d %v", v, err)
	}
	engine.EngineType = "ftp"
	if v, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, proof); err != nil || v != 24 {
		t.Fatalf("FTP runtime table: %d %v", v, err)
	}
	engine.EngineType = "minio"
	if _, err := verifier.VerifyIndependentReadTarget(t.Context(), 7, target, proof); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("object engine accepted external table file: %v", err)
	}
}
