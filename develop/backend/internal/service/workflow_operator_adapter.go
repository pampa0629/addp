package service

import (
	"fmt"
	"slices"

	"github.com/addp/common/engine/workflowaccess"
	commonModels "github.com/addp/common/models"
	developi18n "github.com/addp/develop/backend/i18n"
)

type workflowResourceInputSpec struct {
	PublicParam   string
	RuntimeParams []string
}

type workflowResourceOutputSpec struct {
	ParentParam   string
	NameParam     string
	RuntimeParams []string
}

type workflowOperatorAdapterSpec struct {
	OperatorID            string
	PublicParameters      []commonModels.ParameterDescriptor
	ResourceInputs        []workflowResourceInputSpec
	ResourceOutputs       []workflowResourceOutputSpec
	RuntimeParams         []string
	AccessPlan            *workflowAccessPlanSpec
	ParameterPresentation map[string]workflowParameterPresentation
}

// Presentation translates runtime-owned parameters without duplicating their schema.
type workflowParameterPresentation struct {
	DisplayName string
	Description string
}

type workflowAccessPlanSpec struct {
	SourceAccessMethods []string
	TargetAccessMethods []string
	SingleFile          bool
	CreateOnly          bool
	SourceFormat        string
	SourceFormats       []string
	SourceKind          string
	SourceScope         string
	SourceDataTypes     []string
	TargetFormat        string
	TargetFormatOption  string
	TargetFormatValues  map[string]string
	TargetKind          string
	TargetExtension     string
	TargetContentType   string
	BatchOutput         bool
	OptionParams        []string
}

var workflowOperatorAdapterSpecs = map[string]map[string]workflowOperatorAdapterSpec{
	"ai_workflow": {
		"raster_load":    semanticRasterAdapter("raster_load"),
		"raster_save":    semanticRasterAdapter("raster_save"),
		"candidate_load": candidateAdapter("candidate_load"),
		"candidate_save": candidateAdapter("candidate_save"),
	},
	"geopython_workflow": {
		"load":              workflowPythonLoadAdapterSpec(),
		"raster_load":       workflowRasterAdapterSpec("raster_load"),
		"raster_save":       workflowRasterAdapterSpec("raster_save"),
		"raster_save_tiles": workflowRasterAdapterSpec("raster_save_tiles"),
		"raster_to_cog":     workflowRasterAdapterSpec("raster_to_cog"),
		"save":              workflowPythonSaveAdapterSpec(),
		"vector_to_pmtiles": workflowVectorTileAdapterSpec(),
	},
	"spark_workflow": {
		"load": workflowLoadAdapterSpec("load"),
		"save": workflowSaveAdapterSpec("save"),
	},
	"supermap_workflow": {
		"datasource.open_postgis": workflowSuperMapOpenPostgisAdapterSpec(),
		"datasource.create":       workflowSuperMapCreateUdbxAdapterSpec(),
		"osgb_scene_to_s3m":       workflowSuperMapS3MAdapterSpec(),
		"sgm_to_osgb":             workflowSuperMapSGMAdapterSpec(),
	},
	"model3d_workflow":    model3DWorkflowAdapterSpecs(),
	"pointcloud_workflow": pointCloudWorkflowAdapterSpecs(),
	"document_workflow": {
		"document_to_pdf": conversionAdapterSpec("document_to_pdf", "PPTX", "pptx", "file", "file", nil, "pdf", "file", ".pdf", "application/pdf", []commonModels.ParameterDescriptor{
			{Name: "strip_embedded_media", Type: "boolean", Default: true, DisplayName: developi18n.MsgWorkflowStripMediaLabel, Description: developi18n.MsgWorkflowStripMediaDescription},
		}),
	},
}

func workflowVectorTileAdapterSpec() workflowOperatorAdapterSpec {
	spec := conversionAdapterSpec("vector_to_pmtiles", "矢量", "", "file", "file", []string{"table"}, "pmtiles", "file", ".pmtiles", "application/vnd.pmtiles", []commonModels.ParameterDescriptor{
		{Name: "min_zoom", Type: "integer", Required: true, Default: 0, DisplayName: developi18n.MsgVectorMinZoomLabel, Description: developi18n.MsgVectorMinZoomDescription},
		{Name: "max_zoom", Type: "integer", Required: true, DisplayName: developi18n.MsgVectorMaxZoomLabel, Description: developi18n.MsgVectorMaxZoomDescription},
		{Name: "layer_name", Type: "string", Required: true, DisplayName: developi18n.MsgVectorLayerLabel, Description: developi18n.MsgVectorLayerDescription},
		{Name: "attributes", Type: "array", Default: []string{}, DisplayName: developi18n.MsgVectorAttributesLabel, Description: developi18n.MsgVectorAttributesDescription},
	})
	spec.RuntimeParams = []string{"access_plan", "tile", "options"}
	spec.AccessPlan.SourceFormats = []string{"shapefile", "geojson"}
	for i := range spec.PublicParameters {
		if spec.PublicParameters[i].Name == "source_resource" {
			spec.PublicParameters[i].UIConfig["file_formats"] = spec.AccessPlan.SourceFormats
			spec.PublicParameters[i].UIConfig["selectable_node_types"] = []string{"file", "object"}
		}
	}
	return spec
}

// Raster IO uses the same access-plan adapter, with source/target independently optional.
func semanticRasterAdapter(id string) workflowOperatorAdapterSpec {
	spec := workflowRasterAdapterSpec(id)
	if id == "raster_load" {
		spec.AccessPlan.SingleFile = true
		spec.AccessPlan.SourceFormats = []string{"tiff"}
	} else {
		spec.AccessPlan.TargetFormatOption = ""
		spec.AccessPlan.TargetFormatValues = nil
		spec.ParameterPresentation = nil
		requireMountedCreate(&spec)
	}
	for i := range spec.PublicParameters {
		p := &spec.PublicParameters[i]
		switch p.Name {
		case "source_resource":
			p.DisplayName, p.Description = developi18n.MsgSemanticSourceLabel, developi18n.MsgSemanticSourceDescription
			p.UIConfig["file_formats"] = spec.AccessPlan.SourceFormats
		case "target_resource":
			p.DisplayName, p.Description = developi18n.MsgSemanticTargetLabel, developi18n.MsgSemanticTargetDescription
			p.UIConfig["target_name_extension"] = ".tif"
		}
	}
	return spec
}

func candidateAdapter(id string) workflowOperatorAdapterSpec {
	spec := conversionAdapterSpec(id, "GeoJSON", "geojson", "file", "file", nil,
		"geojson", "file", ".geojson", "application/geo+json", nil)
	spec.RuntimeParams = []string{"access_plan"}
	if id == "candidate_load" {
		spec.AccessPlan.TargetKind = ""
		spec.AccessPlan.SourceFormats = []string{"geojson"}
		spec.AccessPlan.SingleFile = true
		spec.PublicParameters = spec.PublicParameters[:2]
		p := &spec.PublicParameters[0]
		p.UIConfig["selectable_node_types"] = []string{"file", "object"}
		p.DisplayName, p.Description = developi18n.MsgCandidateSourceLabel, developi18n.MsgCandidateSourceDescription
	} else {
		spec.AccessPlan.SourceKind = ""
		spec.PublicParameters = spec.PublicParameters[2:]
		p := &spec.PublicParameters[0]
		p.DisplayName, p.Description = developi18n.MsgCandidateTargetLabel, developi18n.MsgCandidateTargetDescription
		requireMountedCreate(&spec)
	}
	return spec
}

func workflowRasterAdapterSpec(id string) workflowOperatorAdapterSpec {
	options := []commonModels.ParameterDescriptor(nil)
	if id == "raster_to_cog" {
		options = []commonModels.ParameterDescriptor{
			{Name: "source_crs", Type: "string", Required: false, Description: "缺失时补充源 CRS"},
			{Name: "compression", Type: "string", Default: "DEFLATE", Description: "COG 压缩算法", Enum: []string{"DEFLATE", "LZW", "ZSTD", "NONE"}},
			{Name: "blocksize", Type: "integer", Default: 512, Description: "COG 块大小"},
			{Name: "overview_resampling", Type: "string", Default: "nearest", Description: "COG 金字塔重采样", Enum: []string{"nearest", "bilinear", "cubic", "cubicspline", "lanczos", "average", "mode"}},
		}
	}
	spec := conversionAdapterSpec(id, "栅格", "", "file", "file", nil, "tiff", "file", "", "image/tiff", options)
	spec.AccessPlan.SourceFormats = []string{"tiff", "png", "jpeg", "img", "jpeg2000", "grd"}
	for i := range spec.PublicParameters {
		parameter := &spec.PublicParameters[i]
		if parameter.Name == "source_resource" {
			parameter.UIConfig["file_formats"] = spec.AccessPlan.SourceFormats
			parameter.UIConfig["selectable_node_types"] = []string{"file", "object"}
		}
		if parameter.Name == "target_resource" {
			parameter.UIConfig["target_name_extension"] = ".tif"
		}
	}
	if id == "raster_load" {
		spec.AccessPlan.TargetKind = ""
		spec.PublicParameters = spec.PublicParameters[:2]
	} else if id == "raster_save" || id == "raster_save_tiles" {
		spec.AccessPlan.SourceKind = ""
		spec.PublicParameters = spec.PublicParameters[2:]
	}
	if id == "raster_save" {
		spec.AccessPlan.TargetFormatOption = "profile"
		spec.AccessPlan.TargetFormatValues = map[string]string{"geotiff": "tiff", "cog": "tiff", "png": "png", "jpeg": "jpeg"}
		spec.ParameterPresentation = map[string]workflowParameterPresentation{
			"profile":      {DisplayName: developi18n.MsgRasterSaveEncodingLabel, Description: developi18n.MsgRasterSaveEncodingDescription},
			"jpeg_quality": {DisplayName: developi18n.MsgRasterJPEGQualityLabel, Description: developi18n.MsgRasterJPEGQualityDescription},
		}
		for i := range spec.PublicParameters {
			if spec.PublicParameters[i].Name == "target_resource" {
				spec.PublicParameters[i].UIConfig["target_name_extension"] = ""
				spec.PublicParameters[i].Description = developi18n.MsgRasterSaveTargetDescription
			}
		}
	}
	if id == "raster_save_tiles" {
		spec.AccessPlan.TargetKind = "directory"
		spec.AccessPlan.BatchOutput = true
		for i := range spec.PublicParameters {
			if spec.PublicParameters[i].Name == "target_resource" {
				spec.PublicParameters[i].UIConfig["target_name_kind"] = "directory"
				spec.PublicParameters[i].UIConfig["target_name_extension"] = ""
			}
		}
	}
	if id != "raster_to_cog" {
		spec.RuntimeParams = []string{"access_plan"}
	}
	return spec
}

func workflowSuperMapS3MAdapterSpec() workflowOperatorAdapterSpec {
	spec := conversionAdapterSpec(
		"osgb_scene_to_s3m", "OSGB Scene", "osgb_scene", "directory", "directory", nil,
		"s3m", "directory", "", "", nil,
	)
	spec.RuntimeParams = []string{"access_plan"}
	spec.AccessPlan.SourceAccessMethods = []string{workflowaccess.MethodMountedPath}
	for index := range spec.PublicParameters {
		parameter := &spec.PublicParameters[index]
		if parameter.UIType == "resource_tree_picker" {
			binding, _ := parameter.UIConfig["resource_binding"].(map[string]interface{})
			if binding["mode"] == "existing" {
				parameter.UIConfig["engine_families"] = []string{"file"}
			} else {
				parameter.UIConfig["engine_families"] = []string{"file", "object"}
			}
		}
	}
	return spec
}

func workflowSuperMapSGMAdapterSpec() workflowOperatorAdapterSpec {
	spec := conversionAdapterSpec("sgm_to_osgb", "SGM", "sgm", "file", "file", []string{"model_3d"}, "osgb", "file", ".osgb", "application/octet-stream", nil)
	// This runtime operator consumes only access_plan, unlike other conversions.
	spec.RuntimeParams = []string{"access_plan"}
	return spec
}

// Only mounted file targets support atomic create without replacement.
func requireMountedCreate(spec *workflowOperatorAdapterSpec) {
	spec.AccessPlan.CreateOnly = true
	spec.AccessPlan.TargetAccessMethods = []string{workflowaccess.MethodMountedPath}
	for i := range spec.PublicParameters {
		p := &spec.PublicParameters[i]
		switch p.Name {
		case "target_resource":
			p.UIConfig["engine_families"] = []string{"file"}
		case "write_mode":
			p.Enum = []string{workflowaccess.UserWriteModeCreate}
		}
	}
}

func buildingExtrudeAdapter() workflowOperatorAdapterSpec {
	return geoJSONModelAdapter("building_extrude", []commonModels.ParameterDescriptor{
		{Name: "height_strategy", Type: "string", Enum: []string{"fixed", "attribute", "floors", "footprint_heuristic"}, DisplayName: developi18n.MsgHeightStrategyLabel, Description: developi18n.MsgHeightStrategyDescription},
		{Name: "height_m", Type: "number", Default: 10, DisplayName: developi18n.MsgBuildingHeightMLabel, Description: developi18n.MsgBuildingHeightMDescription},
		{Name: "facade_style_field", Type: "string", DisplayName: developi18n.MsgFacadeFieldLabel, Description: developi18n.MsgFacadeFieldDescription},
		{Name: "height_field", Type: "string", DisplayName: developi18n.MsgBuildingHeightFieldLabel, Description: developi18n.MsgBuildingHeightFieldDescription},
		{Name: "floors_field", Type: "string", DisplayName: developi18n.MsgBuildingFloorsFieldLabel, Description: developi18n.MsgBuildingFloorsFieldDescription},
		{Name: "floor_height_m", Type: "number", Default: 3, DisplayName: developi18n.MsgBuildingFloorHeightMLabel, Description: developi18n.MsgBuildingFloorHeightMDescription},
		{Name: "min_area_m2", Type: "number", Default: 0, DisplayName: developi18n.MsgBuildingMinAreaM2Label, Description: developi18n.MsgBuildingMinAreaM2Description},
		{Name: "roof_style", Type: "string", Enum: []string{"flat", "gable"}, Default: "flat", DisplayName: developi18n.MsgBuildingRoofStyleLabel, Description: developi18n.MsgBuildingRoofStyleDescription},
		{Name: "roof_pitch_deg", Type: "number", Default: 18, DisplayName: developi18n.MsgBuildingRoofPitchLabel, Description: developi18n.MsgBuildingRoofPitchDescription},
	})
}

func treeModelAdapter() workflowOperatorAdapterSpec {
	return geoJSONModelAdapter("tree_model", []commonModels.ParameterDescriptor{
		{Name: "height_m", Type: "number", Default: 6, DisplayName: developi18n.MsgTreeHeightLabel, Description: developi18n.MsgTreeHeightDescription},
		{Name: "height_field", Type: "string", DisplayName: developi18n.MsgTreeHeightFieldLabel, Description: developi18n.MsgTreeHeightFieldDescription},
		{Name: "height_strategy", Type: "string", Enum: []string{"fixed", "attribute", "crown_heuristic"}, Default: "fixed", DisplayName: developi18n.MsgTreeHeightStrategyLabel, Description: developi18n.MsgTreeHeightStrategyDescription},
		{Name: "trunk_radius_m", Type: "number", Default: 0.12, DisplayName: developi18n.MsgTrunkRadiusLabel, Description: developi18n.MsgTrunkRadiusDescription},
		{Name: "segments", Type: "integer", Default: 8, DisplayName: developi18n.MsgTreeSegmentsLabel, Description: developi18n.MsgTreeSegmentsDescription},
		{Name: "min_area_m2", Type: "number", Default: 0, DisplayName: developi18n.MsgBuildingMinAreaM2Label, Description: developi18n.MsgBuildingMinAreaM2Description},
	})
}

func roadModelAdapter() workflowOperatorAdapterSpec {
	return geoJSONModelAdapter("road_model", []commonModels.ParameterDescriptor{
		{Name: "thickness_m", Type: "number", Default: 0.08, DisplayName: developi18n.MsgRoadThicknessLabel, Description: developi18n.MsgRoadThicknessDescription},
		{Name: "min_area_m2", Type: "number", Default: 0, DisplayName: developi18n.MsgBuildingMinAreaM2Label, Description: developi18n.MsgBuildingMinAreaM2Description},
	})
}

func vehicleModelAdapter() workflowOperatorAdapterSpec {
	return geoJSONModelAdapter("vehicle_model", []commonModels.ParameterDescriptor{
		{Name: "vehicle_style", Type: "string", Default: "auto", Enum: []string{"auto", "saloon", "sport", "estate", "utility", "shuttle", "coach"}, DisplayName: developi18n.MsgVehicleStyleLabel, Description: developi18n.MsgVehicleStyleDescription},
	})
}

func geoJSONModelAdapter(id string, options []commonModels.ParameterDescriptor) workflowOperatorAdapterSpec {
	return singleFileModelAdapter(id, "GeoJSON", "geojson", options)
}

func singleFileModelAdapter(id, label, format string, options []commonModels.ParameterDescriptor) workflowOperatorAdapterSpec {
	spec := conversionAdapterSpec(id, label, format, "file", "file", nil, "glb", "file", ".glb", "model/gltf-binary", options)
	spec.AccessPlan.SourceFormats = []string{format}
	spec.AccessPlan.SingleFile = true
	for i := range spec.PublicParameters {
		if spec.PublicParameters[i].Name == "source_resource" {
			spec.PublicParameters[i].UIConfig["selectable_node_types"] = []string{"file", "object"}
		}
	}
	requireMountedCreate(&spec)
	return spec
}

func modelGLBAdapter(id string, options []commonModels.ParameterDescriptor) workflowOperatorAdapterSpec {
	target, mime := "glb", "model/gltf-binary"
	if id == "glb_to_html" {
		target, mime = "html", "text/html"
	}
	spec := conversionAdapterSpec(id, "GLB", "glb", "file", "file", nil, target, "file", "."+target, mime, options)
	spec.AccessPlan.SourceFormats = []string{"glb"}
	spec.AccessPlan.SingleFile = true
	spec.PublicParameters[0].UIConfig["selectable_node_types"] = []string{"file", "object"}
	requireMountedCreate(&spec)
	return spec
}

func buildingFacadeAdapter() workflowOperatorAdapterSpec {
	return modelGLBAdapter("building_facade", []commonModels.ParameterDescriptor{
		{Name: "facade_style", Type: "string", Default: "residential", Enum: []string{"auto", "residential", "office", "campus", "industrial"}, DisplayName: developi18n.MsgFacadeStyleLabel, Description: developi18n.MsgFacadeStyleDescription},
		{Name: "floor_height_m", Type: "number", Default: 3.2, DisplayName: developi18n.MsgBuildingFloorHeightMLabel, Description: developi18n.MsgFacadeFloorDescription},
		{Name: "bay_width_m", Type: "number", Default: 3, DisplayName: developi18n.MsgBayWidthLabel, Description: developi18n.MsgBayWidthDescription},
	})
}

// Each secondary file has its own read-only plan, authorization and lineage port.
type modelLayerInput struct {
	port, format, label, description string
}

var modelLayerInputs = map[string]modelLayerInput{
	"terrain_model":             {"dtm", "tiff", developi18n.MsgDTMLabel, developi18n.MsgDTMDescription},
	"building_ground":           {"terrain", "glb", developi18n.MsgTerrainLabel, developi18n.MsgTerrainDescription},
	"road_drape":                {"terrain", "glb", developi18n.MsgTerrainLabel, developi18n.MsgTerrainDescription},
	"tree_ground":               {"terrain", "glb", developi18n.MsgTerrainLabel, developi18n.MsgTerrainDescription},
	"building_roof_reconstruct": {"roof", "geojson", developi18n.MsgRoofDataLabel, developi18n.MsgRoofDataDescription},
	"building_texture":          {"image", "tiff", developi18n.MsgBuildingImageLabel, developi18n.MsgBuildingImageDescription},
	"scene_compose":             {"layer", "glb", developi18n.MsgSceneLayerLabel, developi18n.MsgSceneLayerDescription},
}

func twoFileModelAdapter(operator string) workflowOperatorAdapterSpec {
	input := modelLayerInputs[operator]
	locator := input.port + "_locator"
	spec := modelGLBAdapter(operator, nil)
	spec.RuntimeParams = []string{"access_plan", input.port + "_access_plan"}
	spec.ResourceInputs = []workflowResourceInputSpec{{PublicParam: locator}}
	picker := resourcePickerParameter(input.port+"_resource", input.label, input.description, nil, map[string]interface{}{
		"api_base_url": "/api/v1/meta", "engine_families": []string{"file", "object"},
		"selectable_node_types": []string{"file", "object"}, "file_formats": []string{input.format},
		"resource_binding": map[string]interface{}{"mode": "existing", "locator_param": locator},
	})
	spec.PublicParameters = slices.Insert(spec.PublicParameters, 2, picker, resourceIdentityParameter(locator, input.description))
	return spec
}

func model3DWorkflowAdapterSpecs() map[string]workflowOperatorAdapterSpec {
	return map[string]workflowOperatorAdapterSpec{
		"building_extrude":          buildingExtrudeAdapter(),
		"aerial_model":              singleFileModelAdapter("aerial_model", "GeoTIFF", "tiff", nil),
		"tree_model":                treeModelAdapter(),
		"road_model":                roadModelAdapter(),
		"vehicle_model":             vehicleModelAdapter(),
		"terrain_model":             twoFileModelAdapter("terrain_model"),
		"building_ground":           twoFileModelAdapter("building_ground"),
		"road_drape":                twoFileModelAdapter("road_drape"),
		"tree_ground":               twoFileModelAdapter("tree_ground"),
		"building_roof_reconstruct": twoFileModelAdapter("building_roof_reconstruct"),
		"building_texture":          twoFileModelAdapter("building_texture"),
		"scene_compose":             twoFileModelAdapter("scene_compose"),
		"glb_to_html": modelGLBAdapter("glb_to_html", []commonModels.ParameterDescriptor{
			{Name: "viewer_title", Type: "string", DisplayName: developi18n.MsgViewerTitleLabel, Description: developi18n.MsgViewerTitleDescription},
		}),
		"building_facade": buildingFacadeAdapter(),
		"osgb_to_glb":     conversionAdapterSpec("osgb_to_glb", "OSGB 模型", "osgb", "file", "file", nil, "glb", "file", ".glb", "model/gltf-binary", nil),
		"gltf_to_glb":     conversionAdapterSpec("gltf_to_glb", "glTF 模型", "gltf", "directory", "parent", nil, "glb", "file", ".glb", "model/gltf-binary", nil),
		"fbx_to_glb":      conversionAdapterSpec("fbx_to_glb", "FBX 模型", "fbx", "directory", "parent", nil, "glb", "file", ".glb", "model/gltf-binary", nil),
		"obj_to_glb":      conversionAdapterSpec("obj_to_glb", "OBJ 模型", "obj", "directory", "parent", nil, "glb", "file", ".glb", "model/gltf-binary", nil),
		"stl_to_glb":      conversionAdapterSpec("stl_to_glb", "STL 模型", "stl", "file", "file", nil, "glb", "file", ".glb", "model/gltf-binary", nil),
		"dae_to_glb":      conversionAdapterSpec("dae_to_glb", "DAE", "dae", "directory", "parent", []string{"model_3d"}, "glb", "file", ".glb", "model/gltf-binary", nil),
		"3ds_to_glb":      conversionAdapterSpec("3ds_to_glb", "3DS", "3ds", "directory", "parent", []string{"model_3d"}, "glb", "file", ".glb", "model/gltf-binary", nil),
		"max_to_glb": conversionAdapterSpec("max_to_glb", "MAX", "max", "directory", "parent", []string{"model_3d"}, "glb", "file", ".glb", "model/gltf-binary", []commonModels.ParameterDescriptor{
			{Name: "source_unit", Type: "string", Default: "m", Enum: []string{"mm", "cm", "m", "km", "in", "ft", "mi"}, DisplayName: developi18n.MsgWorkflowSourceUnitLabel, Description: developi18n.MsgWorkflowSourceUnitDescription},
			{Name: "texture_files", Type: "object", DisplayName: developi18n.MsgWorkflowTextureFilesLabel, Description: developi18n.MsgWorkflowTextureFilesDescription},
		}),
		"skp_to_glb":            conversionAdapterSpec("skp_to_glb", "SketchUp 模型", "skp", "file", "file", []string{"model_3d"}, "glb", "file", ".glb", "model/gltf-binary", nil),
		"ifc_to_glb":            conversionAdapterSpec("ifc_to_glb", "IFC 模型", "ifc", "file", "file", nil, "glb", "file", ".glb", "model/gltf-binary", []commonModels.ParameterDescriptor{{Name: "center_model", Type: "boolean", Required: false, Default: true, Description: "转换时将 BIM 模型居中"}}),
		"osgb_scene_to_3dtiles": conversionAdapterSpec("osgb_scene_to_3dtiles", "OSGB Scene", "osgb_scene", "directory", "directory", nil, "3dtiles", "directory", "", "", nil),
		"gaussian_splat_to_ksplat": conversionAdapterSpec("gaussian_splat_to_ksplat", "Gaussian Splat", "ply", "file", "file", []string{"gaussian_splat"}, "ksplat", "file", ".ksplat", "application/vnd.gaussian-ksplat", []commonModels.ParameterDescriptor{
			{Name: "compression_level", Type: "integer", Required: false, Default: 1, Description: "KSplat 压缩等级"},
			{Name: "alpha_threshold", Type: "integer", Required: false, Default: 1, Description: "透明度阈值"},
			{Name: "spherical_harmonics_degree", Type: "integer", Required: false, Default: 0, Description: "球谐阶数"},
		}),
	}
}

func pointCloudWorkflowAdapterSpecs() map[string]workflowOperatorAdapterSpec {
	result := map[string]workflowOperatorAdapterSpec{}
	for _, item := range []struct{ id, label, format string }{
		{"las_to_copc", "LAS 点云", "las"},
		{"laz_to_copc", "LAZ 点云", "laz"},
		{"e57_to_copc", "E57 点云", "e57"},
		{"pcd_to_copc", "PCD 点云", "pcd"},
		{"xyz_to_copc", "XYZ 点云", "xyz"},
	} {
		result[item.id] = conversionAdapterSpec(item.id, item.label, item.format, "file", "file", []string{"point_cloud"}, "copc", "file", ".copc.laz", "application/vnd.laszip+copc", []commonModels.ParameterDescriptor{
			{Name: "threads", Type: "integer", Required: false, Default: 4, Description: "COPC 写入线程数"},
			{Name: "a_srs", Type: "string", Required: false, Description: "缺失时补充的源坐标参考系"},
		})
	}
	return result
}

func conversionAdapterSpec(
	operatorID, sourceLabel, sourceFormat, sourceKind, sourceScope string,
	sourceDataTypes []string,
	targetFormat, targetKind, targetExtension, contentType string,
	options []commonModels.ParameterDescriptor,
) workflowOperatorAdapterSpec {
	fileFormats := []string{sourceFormat}
	if operatorID == "gaussian_splat_to_ksplat" {
		fileFormats = []string{"ply", "splat"}
	}
	sourceUI := map[string]interface{}{
		"api_base_url":          "/api/v1/meta",
		"engine_families":       []string{"file", "object"},
		"selectable_node_types": []string{"file", "object", "directory"},
		"file_formats":          fileFormats,
		"resource_binding": map[string]interface{}{
			"mode":          "existing",
			"locator_param": "locator",
		},
	}
	if len(sourceDataTypes) > 0 {
		sourceUI["data_types"] = sourceDataTypes
	}
	public := []commonModels.ParameterDescriptor{
		resourcePickerParameter("source_resource", "数据源", "选择已有的"+sourceLabel+"数据项。", nil, sourceUI),
		resourceIdentityParameter("locator", "源数据项 ResourceLocator"),
		resourcePickerParameter("target_resource", "输出位置", "选择业务存储中的目标目录、Bucket 或 Prefix。", nil, map[string]interface{}{
			"api_base_url":                 "/api/v1/meta",
			"engine_families":              []string{"file", "object"},
			"selectable_parent_node_types": []string{"root", "directory", "dir", "bucket", "prefix"},
			"target_name_kind":             map[bool]string{true: "dataset", false: "file"}[targetKind == "directory"],
			"target_name_extension":        targetExtension,
			"resource_binding": map[string]interface{}{
				"mode":                 "target",
				"parent_locator_param": "target_parent_locator",
				"name_param":           "target_name",
				"default_params":       map[string]interface{}{"write_mode": "create"},
			},
		}),
		resourceIdentityParameter("target_parent_locator", "目标父节点 ResourceLocator"),
		resourceIdentityParameter("target_name", "目标名称"),
		{Name: "write_mode", Type: "string", Required: true, Default: "create", Enum: []string{"create", "overwrite"}, Description: "用户目标写入模式。overwrite 需要当前目标覆盖权限"},
	}
	public = append(public, options...)
	optionNames := make([]string, 0, len(options))
	for _, option := range options {
		optionNames = append(optionNames, option.Name)
	}
	return workflowOperatorAdapterSpec{
		OperatorID:       operatorID,
		PublicParameters: public,
		RuntimeParams:    []string{"access_plan", "options"},
		AccessPlan: &workflowAccessPlanSpec{
			SourceFormat: sourceFormat, SourceKind: sourceKind, SourceScope: sourceScope, SourceDataTypes: sourceDataTypes,
			TargetFormat: targetFormat, TargetKind: targetKind, TargetExtension: targetExtension, TargetContentType: contentType,
			OptionParams: optionNames,
		},
	}
}

func workflowSuperMapOpenPostgisAdapterSpec() workflowOperatorAdapterSpec {
	return workflowOperatorAdapterSpec{
		OperatorID: "datasource.open_postgis",
		PublicParameters: []commonModels.ParameterDescriptor{
			resourcePickerParameter(
				"source_resource",
				"数据源",
				"选择已有 PostGIS 空间表。",
				nil,
				map[string]interface{}{
					"api_base_url":              "/api/v1/meta",
					"engine_families":           []string{"tabular"},
					"selectable_node_types":     []string{"table"},
					"enable_geometry_detection": true,
					"require_geometry":          true,
					"resource_binding": map[string]interface{}{
						"mode":          "existing",
						"locator_param": "locator",
						"type_values": map[string]interface{}{
							"table": "table", "collection": "table",
						},
					},
				},
			),
			resourceIdentityParameter("locator", "源表 ResourceLocator"),
			resourcePickerParameter(
				"target_resource",
				"输出位置",
				"选择已注册为 SuperMap SDX+ 的 PostGIS Schema 或数据库。",
				map[string]interface{}{"read_only": false},
				map[string]interface{}{
					"api_base_url":                 "/api/v1/meta",
					"engine_families":              []string{"tabular"},
					"selectable_parent_node_types": []string{"schema", "database"},
					"allow_create_table":           true,
					"require_spatial_workspace": map[string]interface{}{
						"ecosystem": "supermap",
						"kind":      "sdx+",
					},
					"resource_binding": map[string]interface{}{
						"mode":                 "target",
						"parent_locator_param": "target_parent_locator",
						"name_param":           "target_name",
						"default_params":       map[string]interface{}{"read_only": false},
					},
				},
			),
			resourceIdentityParameter("target_parent_locator", "目标父节点 ResourceLocator"),
			resourceIdentityParameter("target_name", "目标 Dataset 名称"),
		},
		ResourceInputs: []workflowResourceInputSpec{{
			PublicParam:   "locator",
			RuntimeParams: []string{"engine_id", "connection_info", "schema", "table"},
		}},
		ResourceOutputs: []workflowResourceOutputSpec{{
			ParentParam:   "target_parent_locator",
			NameParam:     "target_name",
			RuntimeParams: []string{"engine_id", "connection_info", "schema", "table"},
		}},
	}
}

func workflowSuperMapCreateUdbxAdapterSpec() workflowOperatorAdapterSpec {
	return workflowOperatorAdapterSpec{
		OperatorID: "datasource.create",
		PublicParameters: []commonModels.ParameterDescriptor{
			resourcePickerParameter(
				"target_resource",
				"UDBX 保存目录",
				"选择 NFS 目录保存 UDBX 成果文件。",
				nil,
				map[string]interface{}{
					"api_base_url":                 "/api/v1/meta",
					"engine_families":              []string{"file"},
					"selectable_parent_node_types": []string{"root", "directory", "dir"},
					"resource_binding": map[string]interface{}{
						"mode":                 "target",
						"parent_locator_param": "target_parent_locator",
						"name_param":           "target_name",
						"default_params":       map[string]interface{}{"overwrite": false},
					},
				},
			),
			resourceIdentityParameter("target_parent_locator", "目标父节点 ResourceLocator"),
			resourceIdentityParameter("target_name", "UDBX 文件名"),
		},
		ResourceOutputs: []workflowResourceOutputSpec{{
			ParentParam:   "target_parent_locator",
			NameParam:     "target_name",
			RuntimeParams: []string{"engine_id", "connection_info", "path"},
		}},
	}
}

func workflowPythonSaveAdapterSpec() workflowOperatorAdapterSpec {
	return workflowOperatorAdapterSpec{
		OperatorID: "save",
		PublicParameters: []commonModels.ParameterDescriptor{
			resourcePickerParameter(
				"target_resource",
				"保存目标",
				"选择目标 Schema、数据库、目录、Bucket 或 Prefix。",
				nil,
				map[string]interface{}{
					"api_base_url":                 "/api/v1/meta",
					"engine_families":              []string{"tabular", "dynamic_schema", "file", "object"},
					"selectable_parent_node_types": []string{"schema", "database", "root", "directory", "dir", "bucket", "prefix"},
					"resource_binding": map[string]interface{}{
						"mode":                 "target",
						"parent_locator_param": "target_parent_locator",
						"name_param":           "target_name",
						"default_params":       map[string]interface{}{"mode": "replace"},
					},
				},
			),
			resourceIdentityParameter("target_parent_locator", "目标父节点 ResourceLocator"),
			resourceIdentityParameter("target_name", "目标名称"),
		},
		ResourceOutputs: []workflowResourceOutputSpec{{
			ParentParam:   "target_parent_locator",
			NameParam:     "target_name",
			RuntimeParams: []string{"engine_id", "connection_info", "schema", "table", "path"},
		}},
	}
}

func workflowPythonLoadAdapterSpec() workflowOperatorAdapterSpec {
	return workflowOperatorAdapterSpec{
		OperatorID: "load",
		PublicParameters: []commonModels.ParameterDescriptor{
			resourcePickerParameter(
				"source_resource",
				"数据源",
				"选择已有数据库表、文件或对象。",
				nil,
				map[string]interface{}{
					"api_base_url":          "/api/v1/meta",
					"engine_families":       []string{"tabular", "dynamic_schema", "file", "object"},
					"selectable_node_types": []string{"table", "collection", "file", "object"},
					"file_formats":          []string{"csv", "parquet", "xlsx", "json", "feather", "shp", "geojson", "gpkg", "kml", "gml", "fgb"},
					"resource_binding": map[string]interface{}{
						"mode":                  "existing",
						"locator_param":         "locator",
						"geometry_column_param": "geom_column",
					},
				},
			),
			resourceIdentityParameter("locator", "源资源 ResourceLocator"),
		},
		ResourceInputs: []workflowResourceInputSpec{{
			PublicParam:   "locator",
			RuntimeParams: []string{"engine_id", "connection_info", "schema", "table", "path"},
		}},
	}
}

func workflowLoadAdapterSpec(operatorID string) workflowOperatorAdapterSpec {
	return workflowOperatorAdapterSpec{
		OperatorID:    operatorID,
		RuntimeParams: []string{"format"},
		PublicParameters: []commonModels.ParameterDescriptor{
			resourcePickerParameter(
				"source_resource",
				"数据源",
				"选择已有数据库表、ES 索引、文件或对象。",
				nil,
				map[string]interface{}{
					"api_base_url":              "/api/v1/meta",
					"engine_families":           []string{"tabular", "dynamic_schema", "file", "object"},
					"selectable_node_types":     []string{"table", "collection", "index", "file", "object"},
					"enable_geometry_detection": true,
					"require_geometry":          false,
					"resource_binding": map[string]interface{}{
						"mode":          "existing",
						"locator_param": "locator",
						"type_param":    "source_type",
						"type_values": map[string]interface{}{
							"table": "table", "collection": "table", "index": "index", "file": "file", "object": "file",
						},
					},
				},
			),
			resourceIdentityParameter("locator", "源资源 ResourceLocator"),
		},
		ResourceInputs: []workflowResourceInputSpec{{
			PublicParam:   "locator",
			RuntimeParams: []string{"engine_id", "connection_info", "schema", "table", "index", "path"},
		}},
	}
}

func workflowSaveAdapterSpec(operatorID string) workflowOperatorAdapterSpec {
	return workflowOperatorAdapterSpec{
		OperatorID: operatorID,
		PublicParameters: []commonModels.ParameterDescriptor{
			resourcePickerParameter(
				"target_resource",
				"保存目标",
				"选择目标 Schema、数据库、目录、Bucket 或 Prefix。",
				nil,
				map[string]interface{}{
					"api_base_url":                 "/api/v1/meta",
					"engine_families":              []string{"tabular", "dynamic_schema", "file", "object"},
					"selectable_parent_node_types": []string{"schema", "database", "root", "directory", "dir", "bucket", "prefix"},
					"allow_create_table":           true,
					"resource_binding": map[string]interface{}{
						"mode":                 "target",
						"parent_locator_param": "target_parent_locator",
						"name_param":           "target_name",
						"type_param":           "target_type",
						"type_values": map[string]interface{}{
							"schema": "table", "database": "table", "root": "file", "directory": "file", "dir": "file", "bucket": "file", "prefix": "file",
						},
					},
				},
			),
			resourceIdentityParameter("target_parent_locator", "目标父节点 ResourceLocator"),
			resourceIdentityParameter("target_name", "目标名称"),
		},
		ResourceOutputs: []workflowResourceOutputSpec{{
			ParentParam:   "target_parent_locator",
			NameParam:     "target_name",
			RuntimeParams: []string{"engine_id", "connection_info", "schema", "table", "path"},
		}},
	}
}

func resourcePickerParameter(name, displayName, description string, showWhen map[string]interface{}, uiConfig map[string]interface{}) commonModels.ParameterDescriptor {
	return commonModels.ParameterDescriptor{
		Name:        name,
		DisplayName: displayName,
		Type:        "ui",
		ParamType:   "ui",
		Description: description,
		ShowWhen:    showWhen,
		UIType:      "resource_tree_picker",
		UIConfig:    uiConfig,
	}
}

func resourceIdentityParameter(name, description string) commonModels.ParameterDescriptor {
	return commonModels.ParameterDescriptor{
		Name:        name,
		Type:        "string",
		ParamType:   "resource",
		Description: description,
	}
}

func workflowOperatorAdapterSpecFor(engineType, operatorID string) (workflowOperatorAdapterSpec, bool) {
	engineSpecs, ok := workflowOperatorAdapterSpecs[engineType]
	if !ok {
		return workflowOperatorAdapterSpec{}, false
	}
	spec, ok := engineSpecs[operatorID]
	return spec, ok
}

func rejectUndeclaredWorkflowResourceParams(engineType, operatorID string, params map[string]interface{}) error {
	for _, param := range []string{"locator", "target_parent_locator", "target_name"} {
		if _, ok := params[param]; ok {
			return fmt.Errorf("workflow engine %s operator %s 未声明 Develop Adapter Spec，不允许提交资源参数 %s", engineType, operatorID, param)
		}
	}
	return nil
}

func workflowAdapterRuntimeParams(spec workflowOperatorAdapterSpec) map[string]struct{} {
	result := map[string]struct{}{}
	if spec.AccessPlan == nil && (len(spec.ResourceInputs) > 0 || len(spec.ResourceOutputs) > 0) {
		result["engine_id"] = struct{}{}
		result["connection_info"] = struct{}{}
	}
	for _, param := range spec.RuntimeParams {
		result[param] = struct{}{}
	}
	for _, input := range spec.ResourceInputs {
		for _, param := range input.RuntimeParams {
			result[param] = struct{}{}
		}
	}
	for _, output := range spec.ResourceOutputs {
		for _, param := range output.RuntimeParams {
			result[param] = struct{}{}
		}
	}
	return result
}

func rejectDirectWorkflowRuntimeParams(params map[string]interface{}, spec workflowOperatorAdapterSpec) error {
	for param := range workflowAdapterRuntimeParams(spec) {
		if _, ok := params[param]; ok {
			return fmt.Errorf("不允许直接提交运行时参数 %s，请使用 adapter spec 声明的公开资源参数", param)
		}
	}
	return nil
}
