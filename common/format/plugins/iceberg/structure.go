package iceberg

import (
	"regexp"
	"strconv"

	"github.com/addp/common/datatype"
	"github.com/addp/common/jsonmap"
	"github.com/google/uuid"
)

// Only copy scan identities and declarations to user-facing attributes. Never
// forward the metadata location, raw schema, file properties or catalog secrets.
type scanIdentity struct {
	TableUUID     string `json:"table_uuid"`
	FormatVersion int    `json:"format_version,omitempty"`
	SnapshotID    string `json:"snapshot_id,omitempty"`
	SchemaID      *int   `json:"schema_id,omitempty"`
	SpecID        *int   `json:"spec_id,omitempty"`
	Schema        *struct {
		Fields []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"fields"`
	} `json:"schema,omitempty"`
	PartitionSpec *struct {
		Fields []struct {
			SourceID  int    `json:"source-id"`
			Transform string `json:"transform"`
		} `json:"fields"`
	} `json:"partition_spec,omitempty"`
}

var partitionTransform = regexp.MustCompile(`^(identity|year|month|day|hour|void|(bucket|truncate)\[[1-9][0-9]*\])$`)

// StructuralAttributes is shared by Meta item queries and Manager item_meta.
// The original attributes still drive the server-side read and remain private.
func StructuralAttributes(attrs map[string]any) map[string]any {
	safe := map[string]any{
		"schema_version": 1,
		"item":           map[string]any{"data_type": "table", "format": "iceberg", "layout": "single"},
	}
	table := datatype.TableInfoFromPayload(jsonmap.Section(attrs, "type_info.table"), "")
	if table == nil {
		return safe
	}
	id, err := uuid.Parse(jsonmap.InterfaceString(table.Native["table_uuid"]))
	if err != nil || id == uuid.Nil {
		return safe
	}
	// Standard fields are independent of the scan's native declarations. Never
	// publish a partial native schema or interpret malformed metadata as empty.
	out := &datatype.TableInfo{Name: table.Name, Kind: table.Kind}
	for _, f := range table.Fields {
		out.Fields = append(out.Fields, datatype.FieldInfo{
			Name: f.Name, Type: f.Type, NativeType: f.NativeType,
			Nullable: f.Nullable, OrdinalPosition: f.OrdinalPosition,
		})
	}
	var native scanIdentity
	decodeErr := jsonmap.DecodeStruct(table.Native, &native)
	snapshot, err := strconv.ParseInt(native.SnapshotID, 10, 64)
	if decodeErr != nil || native.Schema == nil || native.PartitionSpec == nil ||
		(native.SnapshotID != "" && (err != nil || snapshot < 0)) {
		native = scanIdentity{}
	} else {
		for i, part := range native.PartitionSpec.Fields {
			if !partitionTransform.MatchString(part.Transform) {
				native.PartitionSpec.Fields[i].Transform = ""
			}
		}
	}
	native.TableUUID = id.String()
	out.Native = jsonmap.MapFromStruct(native)
	safe["type_info"] = map[string]any{"table": datatype.TableInfoPayload(out)}
	return safe
}
