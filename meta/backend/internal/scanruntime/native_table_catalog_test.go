package scanruntime

import (
	"log/slog"
	"os"
	"testing"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaquery"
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
		public := metaquery.MetadataOnlyItem(metaquery.ToMetaItemLite(*item))
		structure := commonJSON.Section(public.Attributes, "type_info.table.native")
		if structure["table_uuid"] != uuid || structure["metadata_location"] != nil || structure["snapshot_id"] != nil {
			t.Fatal("scan identity missing or private location exposed")
		}
		if i == 0 {
			fingerprint, tableUUID = item.Fingerprint, uuid
			target := root
			target.Segments = append(target.Segments, plugin.EngineCatalogSegment{Term: "namespace", Kind: "namespace", Name: "science"}, plugin.EngineCatalogSegment{Term: "table", Kind: "table", Name: "observations"})
			live, err := catalog.ResolvePath(t.Context(), plugin.ConnectionInfo(resource.ConnectionInfo), target)
			if err != nil || live == nil || live.Table == nil || live.Table.Native["table_uuid"] != tableUUID {
				t.Fatalf("live grant verification and stored table UUID differ: %v", err)
			}
			if native["schema"] != nil || structure["schema"] != nil || item.ScannedDepth != "basic" {
				t.Fatal("basic scan persisted deep schema")
			}
		} else if item.Fingerprint != fingerprint || uuid != tableUUID || item.ScannedDepth != "deep" || native["schema"] == nil || native["partition_spec"] == nil {
			t.Fatalf("lost stable identity or deep facts: %+v", item)
		} else {
			fields := commonJSON.InterfaceSlice(commonJSON.Section(structure, "schema")["fields"])
			partition := commonJSON.Section(structure, "partition_spec")
			if len(fields) != 1 || partition == nil || len(commonJSON.InterfaceSlice(partition["fields"])) != 0 {
				t.Fatalf("scan %d: expected one field and no partitions", i)
			}
			field := commonJSON.InterfaceMap(fields[0])
			if commonJSON.InterfaceInt64(field["id"]) != 1 || field["name"] != "station" {
				t.Fatalf("scan %d: expected original station field ID", i)
			}
		}
	}
}
