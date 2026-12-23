package icebergrest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/google/uuid"
)

func (p *Plugin) coordinates(path plugin.EngineCatalogPath) (ns []string, table string, err error) {
	if path.Version != plugin.EngineCatalogPathVersion || path.EngineID == 0 || len(path.Segments) == 0 || path.Segments[0] != (plugin.EngineCatalogSegment{Term: "server", Kind: "server"}) {
		return nil, "", errors.New("invalid Iceberg catalog root")
	}
	for i, seg := range path.Segments[1:] {
		if seg.Term != seg.Kind || seg.Name == "" {
			return nil, "", errors.New("invalid Iceberg segment")
		}
		switch seg.Term {
		case "namespace":
			ns = append(ns, seg.Name)
		case "table":
			if len(ns) == 0 || i != len(path.Segments)-2 {
				return nil, "", errors.New("invalid Iceberg table path")
			}
			table = seg.Name
		default:
			return nil, "", errors.New("unknown Iceberg catalog segment")
		}
	}
	return ns, table, nil
}

func nativeEntry(parent plugin.EngineCatalogPath, name, term string) plugin.EngineCatalogEntry {
	path := parent
	path.Segments = append(slices.Clone(parent.Segments), plugin.EngineCatalogSegment{Term: term, Kind: term, Name: name})
	role := plugin.EngineCatalogRoleBranch
	if term == "table" {
		role = plugin.EngineCatalogRoleLeaf
	}
	return plugin.EngineCatalogEntry{Name: name, Path: path, Term: term, Kind: term, Role: role}
}

func (p *Plugin) ListChildren(ctx context.Context, info plugin.ConnectionInfo, parent plugin.EngineCatalogPath, opts plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	ns, table, err := p.coordinates(parent)
	if err != nil || table != "" || opts.Recursive || opts.Offset < 0 {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, errors.New("invalid Iceberg children request"))
	}
	c, err := Open(ctx, catalogConnection(info))
	if err != nil {
		return nil, err
	}
	namespaces, err := c.Namespaces(ctx, ns)
	if err != nil {
		return nil, err
	}
	entries := make([]plugin.EngineCatalogEntry, 0, len(namespaces))
	for _, n := range namespaces {
		entries = append(entries, nativeEntry(parent, n[len(n)-1], "namespace"))
	}
	if len(ns) > 0 {
		ids, err := c.Tables(ctx, ns)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			entries = append(entries, nativeEntry(parent, id.Name, "table"))
		}
	}
	slices.SortFunc(entries, func(a, b plugin.EngineCatalogEntry) int {
		if a.Term != b.Term {
			return strings.Compare(a.Term, b.Term)
		}
		return strings.Compare(a.Name, b.Name)
	})
	offset := min(opts.Offset, len(entries))
	entries = entries[offset:]
	if opts.Limit > 0 && len(entries) > opts.Limit {
		entries = entries[:opts.Limit]
	}
	return entries, nil
}
func (p *Plugin) ResolvePath(ctx context.Context, info plugin.ConnectionInfo, path plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	ns, table, err := p.coordinates(path)
	if err != nil {
		return nil, err
	}
	if len(ns) == 0 {
		entry := plugin.EngineCatalogRootEntry(p.EngineCatalogModel(), path.EngineID, "")
		return &entry, nil
	}
	c, err := Open(ctx, catalogConnection(info))
	if err != nil {
		return nil, err
	}
	last := path.Segments[len(path.Segments)-1]
	entry := &plugin.EngineCatalogEntry{Name: last.Name, Path: path, Term: last.Term, Kind: last.Kind, Role: plugin.EngineCatalogRoleLeaf}
	if table != "" {
		loaded, err := c.LoadTable(ctx, Identifier{ns, table})
		if err != nil {
			return nil, err
		}
		entry.Table = &datatype.TableInfo{Name: table, Kind: last.Kind, Native: map[string]any{"table_uuid": loaded.Metadata.UUID.String()}}
	} else {
		entry.Role = plugin.EngineCatalogRoleBranch
		children, err := c.Namespaces(ctx, ns[:len(ns)-1])
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(children, func(n []string) bool { return slices.Equal(ns, n) }) {
			return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, errors.New("Iceberg namespace not found"))
		}
	}
	return entry, nil
}

type field struct {
	ID       int             `json:"id"`
	Name     string          `json:"name"`
	Required bool            `json:"required"`
	Type     json.RawMessage `json:"type"`
	Doc      string          `json:"doc"`
}

// Store JSON objects, not RawMessage byte slices: TableInfoPayload projects
// slices as arrays. Keep integers exact when preserving native declarations.
func declaration(raw json.RawMessage) (map[string]any, error) {
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	err := decoder.Decode(&value)
	return value, err
}

func (t *Table) tableInfo(name string) (*datatype.TableInfo, error) {
	m := t.Metadata
	native := map[string]any{"table_uuid": m.UUID.String(), "format_version": m.Version, "metadata_location": t.MetadataLocation, "schema_id": m.SchemaID, "spec_id": m.SpecID}
	if m.Snapshot != nil && *m.Snapshot != -1 {
		native["snapshot_id"] = strconv.FormatInt(*m.Snapshot, 10)
	}
	out := &datatype.TableInfo{Name: name, Kind: "table", Native: native}
	for _, raw := range m.Schemas {
		var s struct {
			ID     *int    `json:"schema-id"`
			Fields []field `json:"fields"`
			Type   string  `json:"type"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		if s.ID == nil || *s.ID != m.SchemaID {
			continue
		}
		ids := make(map[int]bool, len(s.Fields))
		if s.Type != "struct" || s.Fields == nil {
			return nil, errors.New("invalid current Iceberg schema")
		}
		schema, err := declaration(raw)
		if err != nil {
			return nil, err
		}
		native["schema"] = schema
		for i, f := range s.Fields {
			if f.Name == "" || f.Name != strings.TrimSpace(f.Name) || f.ID <= 0 || ids[f.ID] {
				return nil, errors.New("invalid Iceberg field")
			}
			ids[f.ID] = true
			var typ string
			if err := json.Unmarshal(f.Type, &typ); err != nil {
				var nested struct{ Type string }
				if json.Unmarshal(f.Type, &nested) != nil || nested.Type == "" {
					return nil, errors.New("invalid Iceberg field type")
				}
				typ = nested.Type
			}
			info := datatype.FieldInfo{Name: f.Name, NativeType: typ, Type: fieldType(typ), Nullable: !f.Required, Comment: f.Doc, OrdinalPosition: i + 1,
				Iceberg: &datatype.IcebergFieldIdentity{TableUUID: m.UUID.String(), FieldID: f.ID}}
			if info.Type == datatype.FieldTypeDecimal {
				d, ok := datatype.ParseIcebergDecimal(typ)
				if !ok {
					return nil, errors.New("invalid Iceberg decimal")
				}
				info.Precision, info.Scale = d.Precision, d.Scale
			}
			out.Fields = append(out.Fields, info)
		}
		break
	}
	for _, raw := range m.Specs {
		var spec struct {
			ID *int `json:"spec-id"`
		}
		if err := json.Unmarshal(raw, &spec); err != nil {
			return nil, err
		}
		if spec.ID != nil && *spec.ID == m.SpecID {
			partition, err := declaration(raw)
			if err != nil {
				return nil, err
			}
			native["partition_spec"] = partition
			break
		}
	}
	if native["schema"] == nil || native["partition_spec"] == nil {
		return nil, fmt.Errorf("Iceberg current schema or partition spec missing")
	}
	return out, nil
}

// CurrentFields reads the live Catalog schema in the same response that
// contains the lease. It does not replace validation of the pinned file.
func (t *Table) CurrentFields() ([]datatype.FieldInfo, error) {
	info, err := t.tableInfo("")
	if err != nil {
		return nil, err
	}
	return info.Fields, nil
}

// PinnedFields describes the schema from the exact metadata file selected for
// this page. A later LoadTable response may already describe another schema.
func PinnedFields(metadata []byte, tableUUID string, snapshotID int64) ([]datatype.FieldInfo, error) {
	var table Table
	m := &table.Metadata
	if json.Unmarshal(metadata, m) != nil || m.Version != 2 || m.UUID == uuid.Nil || m.UUID.String() != tableUUID {
		return nil, ErrReadVersionChanged
	}
	current := int64(-1)
	if m.Snapshot != nil {
		current = *m.Snapshot
	}
	if current != snapshotID || (current != -1 && !slices.ContainsFunc(m.Snapshots, func(s snapshotRef) bool { return s.ID == current })) {
		return nil, ErrReadVersionChanged
	}
	return table.CurrentFields()
}

func fieldType(name string) datatype.FieldType {
	switch strings.SplitN(name, "(", 2)[0] {
	case "boolean":
		return datatype.FieldTypeBool
	case "int":
		return datatype.FieldTypeInt
	case "long":
		return datatype.FieldTypeBigInt
	case "float":
		return datatype.FieldTypeFloat
	case "double":
		return datatype.FieldTypeDouble
	case "decimal":
		return datatype.FieldTypeDecimal
	case "date":
		return datatype.FieldTypeDate
	case "time":
		return datatype.FieldTypeTime
	case "timestamp", "timestamptz":
		return datatype.FieldTypeTimestamp
	case "string":
		return datatype.FieldTypeString
	case "uuid":
		return datatype.FieldTypeUUID
	case "binary":
		return datatype.FieldTypeBytes
	case "list":
		return datatype.FieldTypeArray
	case "struct", "map":
		return datatype.FieldTypeJSON
	}
	if strings.HasPrefix(name, "fixed[") {
		return datatype.FieldTypeBytes
	}
	return datatype.FieldTypeUnknown
}
func (p *Plugin) DescribeEngineCatalogFacts(ctx context.Context, info plugin.ConnectionInfo, path plugin.EngineCatalogPath, _ plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	ns, name, err := p.coordinates(path)
	if err != nil || name == "" {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorInvalidPath, errors.New("Iceberg facts require a table"))
	}
	c, err := Open(ctx, catalogConnection(info))
	if err != nil {
		return nil, err
	}
	t, err := c.LoadTable(ctx, Identifier{ns, name})
	if err != nil {
		return nil, err
	}
	table, err := t.tableInfo(name)
	if err != nil {
		return nil, err
	}
	return &plugin.EngineCatalogFacts{Path: path, Kind: "table", Table: table}, nil
}
