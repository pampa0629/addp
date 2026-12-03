package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/workflowaccess"
	"github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
)

func (i *WorkflowContainerInspector) InspectWorkspace(ctx context.Context, source *models.Engine, tenantID uint, file, digest string) (map[string]interface{}, error) {
	const operator = "workspace.inspect"
	_, runtime, conn, err := i.resolveRuntime(ctx, tenantID, []string{operator})
	if err != nil {
		return nil, err
	}
	locator := resourcetree.LocatorFromFullName(source.ID, source.EngineType, string(resourcetree.TypeFile), file, nil)
	access, err := workflowaccess.ResolveSource(workflowaccess.ResourceSpec{Engine: source, Locator: locator, Kind: workflowaccess.KindFile, Format: "smwu"})
	if err != nil {
		return nil, err
	}
	plan, err := workflowaccess.NewSourcePlan(access)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	result, err := runtime.InvokeOperator(ctx, conn, operator, plugin.OperatorInvokeRequest{TenantID: tenantID, Params: map[string]interface{}{"access_plan": plan.JSONMap()}})
	if err != nil {
		return nil, err
	}
	if result == nil || result.Status != "success" {
		return nil, fmt.Errorf("SMWU inspection failed")
	}
	return bindWorkspaceSources(source.ID, file, digest, result.Result)
}

type workspaceLayerSource struct {
	File     string   `json:"file"`
	Alias    string   `json:"alias"`
	ReadOnly *bool    `json:"read_only"`
	Datasets []string `json:"datasets"`
}

func bindWorkspaceSources(engineID uint, workspace, digest string, result map[string]interface{}) (map[string]interface{}, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	var observation struct {
		WorkspaceSHA256 string `json:"workspace_sha256"`
		Maps            []struct {
			Name     string                 `json:"name"`
			Resolved *bool                  `json:"resolved"`
			Sources  []workspaceLayerSource `json:"sources"`
		} `json:"maps"`
	}
	if err := json.Unmarshal(raw, &observation); err != nil {
		return nil, err
	}
	if observation.WorkspaceSHA256 != digest || observation.Maps == nil {
		return nil, fmt.Errorf("workspace version or map manifest does not match the scan")
	}
	maps := make(map[string]interface{}, len(observation.Maps))
	for _, m := range observation.Maps {
		if _, exists := maps[m.Name]; exists || m.Name == "" || m.Resolved == nil || m.Sources == nil {
			return nil, fmt.Errorf("invalid workspace map definition")
		}
		sources := make(map[string]interface{}, len(m.Sources))
		resolved := *m.Resolved && len(m.Sources) > 0
		for _, s := range m.Sources {
			if _, exists := sources[s.Alias]; exists || s.Alias == "" || s.ReadOnly == nil || len(s.Datasets) == 0 || slices.Contains(s.Datasets, "") {
				return nil, fmt.Errorf("invalid workspace layer source")
			}
			target := path.Join(path.Dir(workspace), s.File)
			// Only a relative file in the same managed engine has a portable identity
			// on both the Meta runtime mount and the iServer read-only share.
			if !strings.EqualFold(path.Ext(s.File), ".udb") || path.IsAbs(s.File) || strings.ContainsAny(s.File, ":\\\x00") || strings.HasPrefix(target, "../") {
				resolved = false
				break
			}
			sources[s.Alias] = map[string]interface{}{"data_item_fingerprint": models.GenerateItemFingerprint(engineID, target), "catalog_path": target, "datasets": s.Datasets, "read_only": *s.ReadOnly}
		}
		entry := map[string]interface{}{"direct_sources_resolved": resolved}
		if resolved {
			entry["sources"] = sources
		}
		maps[m.Name] = entry
	}
	return map[string]interface{}{"maps": maps}, nil
}
