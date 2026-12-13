package service

import (
	"bytes"
	"encoding/json"
	"path"
	"reflect"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/resourcetree"
)

// The graph enters the trusted projection once through the ordinary validator.
// UseNumber preserves numeric lexemes; neither the frozen config nor projected
// parameters pass through JSONMap/float64. Resource display data is not authority.
func fileWorkflowRuntimeDefinition(facts *client.DevelopFileExecutionFacts) (string, error) {
	var config, content map[string]json.RawMessage
	if json.Unmarshal(facts.ConfigJSON, &config) != nil || json.Unmarshal(config["content"], &content) != nil {
		return "", errFileWorkflowInputs
	}
	var definition map[string]interface{}
	decoder := json.NewDecoder(bytes.NewReader(content["workflow_definition"]))
	decoder.UseNumber()
	if decoder.Decode(&definition) != nil || ValidateWorkflowDefinition(definition) != nil {
		return "", errFileWorkflowInputs
	}
	tasks, _ := workflowTasksFromInterface(definition["tasks"])
	sources := map[string]execution.DevelopFileSourceIntent{}
	for _, source := range facts.Intent.Sources {
		sources[source.NodeID] = source
	}
	read := map[string]bool{}
	saved := 0
	projectedTasks := make([]map[string]interface{}, 0, len(tasks))
	for _, task := range tasks {
		id := task["id"].(string)
		operator := task["operator"].(string)
		params := task["params"].(map[string]interface{})
		projected := params
		switch operator {
		case "load", "raster_load":
			source, known := sources[id]
			option := "geom_column"
			if operator == "raster_load" {
				option = "source_crs"
			}
			if !known || read[id] || !fileWorkflowOnlyKeys(params, "locator", "source_resource", option) {
				return "", errFileWorkflowInputs
			}
			locator, ok := params["locator"].(string)
			if !ok {
				return "", errFileWorkflowInputs
			}
			target, err := fileWorkflowLocatorPath(locator)
			if err != nil || !reflect.DeepEqual(target, source.Target) {
				return "", errFileWorkflowInputs
			}
			read[id] = true
			projected = map[string]interface{}{}
			if value, present := params[option]; present {
				projected[option] = value
			}
		case "save", "raster_save":
			if saved >= len(facts.Intent.Targets) || id != facts.Intent.Targets[saved].NodeID {
				return "", errFileWorkflowInputs
			}
			target, err := fileWorkflowSaveTarget(operator, id, params)
			if err != nil || !reflect.DeepEqual(*target, facts.Intent.Targets[saved]) {
				return "", errFileWorkflowInputs
			}
			saved++
			projected = make(map[string]interface{})
			for key, value := range params {
				switch key {
				case "target_parent_locator", "target_name", "target_resource", "write_mode":
				case "jpeg_quality":
					// Saved image settings can include this JPEG-only option. Private raster output is always COG.
					number, ok := value.(json.Number)
					quality, err := number.Int64()
					if !ok || err != nil || quality < 1 || quality > 100 {
						return "", errFileWorkflowInputs
					}
				default:
					projected[key] = value
				}
			}
		default:
			if _, boundSource := sources[id]; boundSource {
				return "", errFileWorkflowInputs
			}
			// Runtime additionally admits only registered in-memory operators.
			for _, key := range []string{"connection_info", "path", "access_plan", "locator", "source_resource", "target_resource", "target_parent_locator", "target_name", "engine_id", "schema", "table"} {
				if _, present := params[key]; present {
					return "", errFileWorkflowInputs
				}
			}
		}
		projectedTasks = append(projectedTasks, map[string]interface{}{"id": id, "operator": operator, "params": projected, "depends_on": task["depends_on"]})
	}
	if len(read) != len(sources) || saved != len(facts.Intent.Targets) {
		return "", errFileWorkflowInputs
	}
	raw, err := json.Marshal(map[string]interface{}{"tasks": projectedTasks})
	if err != nil {
		return "", errFileWorkflowInputs
	}
	return string(raw), nil
}

// Submission and frozen Runtime projection use one exact file-target parser.
// It declares a target; System alone seals its Engine version and approves I/O.
func fileWorkflowSaveTarget(operator, id string, params map[string]interface{}) (*execution.DevelopFileTargetIntent, error) {
	parent, parentOK := params["target_parent_locator"].(string)
	name, nameOK := params["target_name"].(string)
	if !parentOK || !nameOK || strings.ContainsAny(name, "/\\\x00") {
		return nil, errFileWorkflowInputs
	}
	extension := strings.ToLower(path.Ext(name))
	switch operator {
	case "save":
		if _, ok := params["input_df"]; !ok || params["mode"] != "fail" || extension != ".gpkg" ||
			!fileWorkflowOnlyKeys(params, "input_df", "mode", "target_parent_locator", "target_name", "target_resource") {
			return nil, errFileWorkflowInputs
		}
	case "raster_save":
		if _, ok := params["input_raster"]; !ok || params["write_mode"] != "create" || params["profile"] != "cog" ||
			(extension != ".tif" && extension != ".tiff") ||
			!fileWorkflowOnlyKeys(params, "input_raster", "write_mode", "profile", "compression", "blocksize", "overview_resampling", "jpeg_quality",
				"target_parent_locator", "target_name", "target_resource") {
			return nil, errFileWorkflowInputs
		}
	default:
		return nil, errFileWorkflowInputs
	}
	loc, err := resourcetree.ParseURI(parent)
	if err != nil || (loc.Type != resourcetree.TypeRoot && loc.Type != resourcetree.TypeDirectory && loc.Type != resourcetree.TypeDir) {
		return nil, errFileWorkflowInputs
	}
	child := &resourcetree.ResourceLocator{EngineID: loc.EngineID, Type: resourcetree.TypeFile, Path: append(append([]string(nil), loc.Path...), name)}
	target, err := resourcetree.EngineCatalogPathFromLocator(plugin.FileCatalogModel(), child)
	if err != nil {
		return nil, errFileWorkflowInputs
	}
	return &execution.DevelopFileTargetIntent{NodeID: id, Target: target, Mode: "fail"}, nil
}

func fileWorkflowOnlyKeys(params map[string]interface{}, keys ...string) bool {
	allowed := map[string]bool{}
	for _, key := range keys {
		allowed[key] = true
	}
	for key := range params {
		if !allowed[key] {
			return false
		}
	}
	return true
}
func fileWorkflowLocatorPath(raw string) (plugin.EngineCatalogPath, error) {
	loc, err := resourcetree.ParseURI(raw)
	if err != nil || (loc.Type != resourcetree.TypeFile && loc.Type != resourcetree.TypeObject) {
		return plugin.EngineCatalogPath{}, errFileWorkflowInputs
	}
	model := plugin.FileCatalogModel()
	if loc.Type == resourcetree.TypeObject {
		model = plugin.ObjectCatalogModel()
	}
	return resourcetree.EngineCatalogPathFromLocator(model, loc)
}
