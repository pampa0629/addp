package service

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/common/format"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/models"
)

type storageModelCheck func(context.Context, string, commonClient.ManagerFileExpectedSource) error

func (f storageModelCheck) CheckManagerFileRead(ctx context.Context, token string, expected commonClient.ManagerFileExpectedSource) error {
	return f(ctx, token, expected)
}

type storageModelIO struct {
	*downloadTestFilePlugin
	stats, opens       int
	statPath, openPath plugin.EngineCatalogPath
	reportedSize       *int64
}

func (p *storageModelIO) DescribeEngineCatalogFacts(ctx context.Context, info plugin.ConnectionInfo, path plugin.EngineCatalogPath, options plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	p.stats++
	p.statPath = path
	if info["identity"] != "same-version" {
		return nil, errors.New("connection changed after source decision")
	}
	facts, err := p.downloadTestFilePlugin.DescribeEngineCatalogFacts(ctx, info, path, options)
	if facts != nil && facts.Storage != nil && p.reportedSize != nil {
		facts.Storage.SizeBytes = p.reportedSize
	}
	return facts, err
}
func (p *storageModelIO) OpenContent(ctx context.Context, info plugin.ConnectionInfo, path plugin.EngineCatalogPath, options plugin.ReadOptions) (io.ReadCloser, error) {
	p.opens++
	p.openPath = path
	if info["identity"] != "same-version" {
		return nil, errors.New("connection changed after source decision")
	}
	return p.downloadTestFilePlugin.OpenContent(ctx, info, path, options)
}

func storageModelFixture(t *testing.T, object bool, requestedKind ...string) (*MetadataService, *StorageDataItem, *storageModelIO, *uint, *models.DownloadPlan) {
	t.Helper()
	kind, engineType, name := "file", "nfs", "models/ exact %.ifc"
	if object {
		kind, engineType, name = "object", "minio", "bucket/"+name
	}
	if len(requestedKind) > 0 {
		engineType = requestedKind[0]
	}
	previous, previousErr := plugin.Get(engineType)
	p := &storageModelIO{downloadTestFilePlugin: newDownloadTestFilePlugin(engineType, map[string]string{name: "original IFC bytes"})}
	p.objectCatalog = object
	plugin.Register(p)
	t.Cleanup(func() {
		if previousErr == nil {
			plugin.Register(previous)
		} else {
			plugin.Unregister(engineType)
		}
	})
	tenant := uint(11)
	attrs := commonModels.JSONMap{"item": map[string]interface{}{"layout": "single", "data_type": "model_3d", "format": "ifc", "refs": []interface{}{map[string]interface{}{"path": name, "role": "model", "primary": true, "required": true}}}, "storage": map[string]interface{}{"physical_path": name}}
	item := &commonModels.MetaItem{ID: 1, TenantID: tenant, EngineID: 9, ItemType: kind, Name: " exact %.ifc", FullName: name, Fingerprint: commonModels.GenerateItemFingerprint(9, name), Attributes: attrs}
	resource := &models.Engine{ID: 9, Version: 7, EngineType: engineType, TenantID: &tenant, LifecycleState: "active", ConnectionStatus: "online", ConnectionInfo: models.ConnectionInfo{"identity": "same-version"}}
	target := &StorageDataItem{EngineID: 9, EngineType: engineType, StorageRef: name, ItemFingerprint: item.Fingerprint, Descriptor: dataitem.ItemDescriptor{Layout: format.LayoutSingle, DataType: datatype.Model3D, Format: "ifc"}, engine: resource, item: item, locator: resourcetree.LocatorFromFullName(9, engineType, kind, name, &item.ID).ToURI()}
	plan := &models.DownloadPlan{Kind: models.DownloadKindStream, Refs: []models.DownloadRef{{StorageRef: name, Role: "model", Required: true, Primary: true}}}
	return &MetadataService{}, target, p, &tenant, plan
}

func TestModelRawReadCurrentCredentialAndRulesBeforeSourceIO(t *testing.T) {
	for _, object := range []bool{false, true} {
		for _, scenario := range []string{"allow", "no current credential", "ticket", "service", "denied", "unavailable", "revoked before open", "engine changed", "unsupported format", "changed composition", "extra download ref"} {
			t.Run(map[bool]string{false: "file", true: "object"}[object]+"/"+scenario, func(t *testing.T) {
				svc, target, provider, tenant, plan := storageModelFixture(t, object)
				calls := 0
				svc.SetFileSourceReadChecker(storageModelCheck(func(_ context.Context, token string, expected commonClient.ManagerFileExpectedSource) error {
					calls++
					if token != "addp_at_current_user" || expected.EngineVersion != "7" || expected.FileComposition.Format != "ifc" || len(expected.FileComposition.Refs) != 1 || expected.FileComposition.Refs[0].Target.StringPath() != target.StorageRef {
						t.Fatal("lost exact request identity or expected source")
					}
					if scenario == "denied" || scenario == "engine changed" || (scenario == "revoked before open" && calls == 2) {
						return commonClient.ErrManagerPreviewReadDenied
					}
					if scenario == "unavailable" {
						return commonClient.ErrManagerPreviewReadUnavailable
					}
					return nil
				}))
				token, human := "addp_at_current_user", true
				switch scenario {
				case "no current credential":
					token = ""
				case "ticket":
					token = "addp_rt_ticket"
				case "service":
					human = false
				case "unsupported format":
					target.Descriptor.Format = "skp"
				case "changed composition":
					target.item.Attributes["item"].(map[string]interface{})["refs"] = []interface{}{map[string]interface{}{"path": target.StorageRef, "role": "model", "required": true, "primary": true}, map[string]interface{}{"path": "models/unapproved.png", "role": "texture", "required": true}}
				case "extra download ref":
					plan.Refs = append(plan.Refs, models.DownloadRef{StorageRef: "models/unapproved.png", Role: "texture", Required: true})
				}
				reader, err := svc.OpenStorageDownloadPlan(t.Context(), target, plan, tenant, token, human)
				if scenario == "allow" {
					if err != nil {
						t.Fatal(err)
					}
					defer reader.Close()
					raw, err := io.ReadAll(reader)
					if err != nil || string(raw) != "original IFC bytes" || calls != 2 || provider.stats != 1 || provider.opens != 1 {
						t.Fatalf("raw=%q error=%v checks=%d stats=%d opens=%d", raw, err, calls, provider.stats, provider.opens)
					}
					return
				}
				if err == nil || reader != nil || provider.opens != 0 {
					t.Fatalf("denied path opened source: error=%v stats=%d opens=%d", err, provider.stats, provider.opens)
				}
				expectedStats := 0
				if scenario == "revoked before open" {
					expectedStats = 1
				}
				if provider.stats != expectedStats {
					t.Fatalf("facts read before permission: %d", provider.stats)
				}
			})
		}
	}
}

func TestModelRawReadCannotSubstituteAnotherConstituent(t *testing.T) {
	svc, target, provider, tenant, _ := storageModelFixture(t, false)
	svc.SetFileSourceReadChecker(storageModelCheck(func(context.Context, string, commonClient.ManagerFileExpectedSource) error {
		t.Fatal("out-of-composition ref reached System")
		return nil
	}))
	target.StorageRef = "models/neighbor.ifc"
	reader, _, _, _, err := svc.StreamStorageContent(t.Context(), target, "", tenant, "addp_at_current_user", true)
	if err == nil || reader != nil || provider.stats != 0 || provider.opens != 0 {
		t.Fatal("neighbor raw content was opened")
	}
}

func TestModelRawReadRechecksEveryRangeRequest(t *testing.T) {
	svc, target, _, tenant, _ := storageModelFixture(t, false)
	denied := false
	var scopes []commonClient.ManagerFileExpectedSource
	svc.SetFileSourceReadChecker(storageModelCheck(func(_ context.Context, _ string, expected commonClient.ManagerFileExpectedSource) error {
		scopes = append(scopes, expected)
		if denied {
			return commonClient.ErrManagerPreviewReadDenied
		}
		return nil
	}))
	r, _, _, _, err := svc.StreamStorageContent(t.Context(), target, "bytes=0-3", tenant, "addp_at_current_user", true)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	denied = true
	r, _, _, _, err = svc.StreamStorageContent(t.Context(), target, "bytes=4-7", tenant, "addp_at_current_user", true)
	if !errors.Is(err, commonClient.ErrManagerPreviewReadDenied) || r != nil || len(scopes) != 3 || !reflect.DeepEqual(scopes[0], scopes[2]) {
		t.Fatal("range request reused a prior Allow")
	}
}

func TestGitStorageReadChecksExactRefBeforeStatAndOpen(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		checks, stats, opens int
		want                 error
	}{
		{"allowed", 2, 1, 1, nil},
		{"expired", 1, 0, 0, commonClient.ErrManagerPreviewReadDenied},
		{"revoked before open", 2, 1, 0, commonClient.ErrManagerPreviewReadDenied},
		{"service", 0, 0, 0, commonClient.ErrManagerPreviewCredentialRejected},
		{"other ref kind", 0, 0, 0, commonClient.ErrManagerPreviewReadDenied},
		{"no catalog", 0, 0, 0, commonClient.ErrManagerPreviewReadDenied},
		{"other file", 0, 0, 0, commonClient.ErrManagerPreviewReadDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, seed, provider, tenant, _ := storageModelFixture(t, false, "git")
			path := gitplugin.FilePath(gitplugin.RefPath(9, []string{"group", "team"}, "repo", gitplugin.KindBranch, "feature/api"), "doc/image.png")
			item := seed.item
			item.Name, item.FullName = "image.png", path.StoragePath()
			item.Fingerprint = commonModels.GenerateItemFingerprint(9, item.FullName)
			item.Attributes = commonModels.JSONMap{"item": map[string]any{"data_type": "media", "format": "png", "layout": "single"}, "storage": map[string]any{"catalog_path": path, "physical_path": item.FullName}}
			loc, err := resourcetree.LocatorFromCatalogPath(path, resourcetree.TypeFile, nil, &item.ID)
			if err != nil {
				t.Fatal(err)
			}
			target, _, err := storageDataItemFromMeta(loc, seed.engine, item, *tenant)
			if err != nil {
				t.Fatal(err)
			}
			provider.files[path.StringPath()] = "sample"
			checks := 0
			svc.SetObjectSourceReadChecker(storageWholeCheck(func(_ context.Context, token string, paths []plugin.EngineCatalogPath) error {
				checks++
				if token != "addp_at_current_user" || !reflect.DeepEqual(paths, []plugin.EngineCatalogPath{path}) {
					t.Fatal("lost Git ref or original credential")
				}
				if tc.name == "expired" || tc.name == "revoked before open" && checks == 2 {
					return commonClient.ErrManagerPreviewReadDenied
				}
				return nil
			}))
			switch tc.name {
			case "no catalog":
				delete(item.Attributes, "storage")
			case "other ref kind":
				loc.CatalogPath.Segments[4].Kind = gitplugin.KindTag
				target.locator = loc.ToURI()
			case "other file":
				target.StorageRef = "other.png"
			}
			reader, n, _, _, err := svc.StreamStorageContent(t.Context(), target, "", tenant, "addp_at_current_user", tc.name != "service")
			if reader != nil {
				defer reader.Close()
			}
			if !errors.Is(err, tc.want) || checks != tc.checks || provider.stats != tc.stats || provider.opens != tc.opens || (reader == nil) != (tc.want != nil) {
				t.Fatalf("err=%v checks=%d stats=%d opens=%d", err, checks, provider.stats, provider.opens)
			}
			if reader != nil {
				raw, err := io.ReadAll(reader)
				if err != nil || n != 6 || string(raw) != "sample" || !reflect.DeepEqual(provider.statPath, path) || !reflect.DeepEqual(provider.openPath, path) {
					t.Fatal("Git stream identity or content changed")
				}
			}
		})
	}
}
