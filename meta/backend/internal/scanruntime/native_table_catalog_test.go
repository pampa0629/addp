package scanruntime

import (
	"log/slog"
	"os"
	"testing"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
)

func TestPolarisMetaScan(t *testing.T) {
	uri := os.Getenv("POLARIS_TEST_URI")
	if uri == "" {
		t.Skip("run make test-common-iceberg-rest")
	}
	db := metatest.OpenMetadataDB(t)
	repo := repository.NewScanRepository(db)
	runtime := NewDatabaseRuntime(db, slog.Default(), repo, nil)
	catalog := &icebergrest.Plugin{}
	resource := &commonModels.Engine{ID: 43, Name: "fixture", EngineType: icebergrest.Type, ConnectionInfo: commonModels.ConnectionInfo{
		"catalog_uri": uri + "/api/catalog", "warehouse": "lake-fixture", "client_id": "root", "client_secret": os.Getenv("POLARIS_BOOTSTRAP_SECRET"),
		"oauth_scope": "PRINCIPAL_ROLE:ALL", "bucket": "lake-fixture", "prefix": "warehouse",
	}}
	req := scanflow.DispatchRequest{Resource: resource, TenantID: 8}
	root := plugin.EngineCatalogRootPath(catalog.EngineCatalogModel(), resource.ID)
	var fingerprint, tableUUID string
	for i, depth := range []string{"basic", "deep", "basic"} {
		req.ScanDepth = depth
		result, err := runtime.ScanNativeTables(t.Context(), catalog, req, root)
		if err != nil || result.Items != 1 {
			t.Fatalf("%s scan: %+v, %v", depth, result, err)
		}
		item, found, err := repo.FindItemByFullName(8, resource.ID, "science/observations")
		if err != nil || !found {
			t.Fatalf("missing logical table: %v", err)
		}
		if commonJSON.String(item.Attributes, "item", "format") != "iceberg" || item.ItemType != "table" {
			t.Fatalf("wrong item: %+v", item)
		}
		native := commonJSON.Section(item.Attributes, "type_info.table.native")
		uuid := commonJSON.String(item.Attributes, "type_info.table.native", "table_uuid")
		if depth == "deep" {
			fields := commonJSON.InterfaceSlice(commonJSON.Section(item.Attributes, "type_info.table")["fields"])
			if len(fields) != 1 {
				t.Fatalf("expected one persisted Iceberg field, got %d", len(fields))
			}
			field := commonJSON.InterfaceMap(fields[0])
			identity := commonJSON.Section(field, "iceberg")
			if field["name"] != "station" || identity["table_uuid"] != uuid || commonJSON.InterfaceInt64(identity["field_id"]) != 1 {
				t.Fatal("deep scan lost the protection identity of station")
			}
		}
		if uuid == "" || native["snapshot_id"] != nil || native["metadata_location"] == nil {
			t.Fatalf("wrong empty table facts: %+v", native)
		}
		if i == 0 {
			fingerprint, tableUUID = item.Fingerprint, uuid
			target := root
			target.Segments = append(target.Segments, plugin.EngineCatalogSegment{Term: "namespace", Kind: "namespace", Name: "science"}, plugin.EngineCatalogSegment{Term: "table", Kind: "table", Name: "observations"})
			live, err := catalog.ResolvePath(t.Context(), plugin.ConnectionInfo(resource.ConnectionInfo), target)
			if err != nil || live == nil || live.Table == nil || live.Table.Native["table_uuid"] != tableUUID {
				t.Fatalf("live grant verification and stored table UUID differ: %v", err)
			}
			if native["schema"] != nil || item.ScannedDepth != "basic" {
				t.Fatal("basic scan persisted deep schema")
			}
		} else if item.Fingerprint != fingerprint || uuid != tableUUID || item.ScannedDepth != "deep" || native["schema"] == nil || native["partition_spec"] == nil {
			t.Fatalf("lost stable identity or deep facts: %+v", item)
		}
	}
}
