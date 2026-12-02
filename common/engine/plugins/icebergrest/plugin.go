package icebergrest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/addp/common/engine/plugin"
)

const Type = "iceberg_rest"

type Plugin struct{}

func (*Plugin) Type() string         { return Type }
func (*Plugin) DisplayName() string  { return "Iceberg REST Catalog" }
func (*Plugin) EngineOrigin() string { return "general" }
func (*Plugin) ConnectionSpec() plugin.ConnectionSpec {
	return plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "catalog_uri", LabelKey: "storageEngine.icebergUri", Input: plugin.ConnectionFieldText, Required: true, Identity: true},
		plugin.ConnectionFieldSpec{Key: "warehouse", LabelKey: "storageEngine.icebergWarehouse", Input: plugin.ConnectionFieldText, Required: true, Identity: true},
		plugin.ConnectionFieldSpec{Key: "client_id", LabelKey: "storageEngine.icebergClientID", Input: plugin.ConnectionFieldText, Required: true},
		plugin.ConnectionFieldSpec{Key: "client_secret", LabelKey: "storageEngine.icebergClientSecret", Input: plugin.ConnectionFieldPassword, Required: true, Sensitive: true},
		plugin.ConnectionFieldSpec{Key: "oauth_uri", LabelKey: "storageEngine.icebergOAuthURI", Input: plugin.ConnectionFieldText},
		plugin.ConnectionFieldSpec{Key: "oauth_scope", LabelKey: "storageEngine.icebergOAuthScope", Input: plugin.ConnectionFieldText, Default: "PRINCIPAL_ROLE:ALL"},
		plugin.ConnectionFieldSpec{Key: "storage_engine_id", LabelKey: "storageEngine.icebergStorageEngine", Input: plugin.ConnectionFieldStorageEngine, Required: true},
		plugin.ConnectionFieldSpec{Key: "bucket", LabelKey: "storageEngine.bucket", Input: plugin.ConnectionFieldText, Required: true},
		plugin.ConnectionFieldSpec{Key: "prefix", LabelKey: "storageEngine.icebergPrefix", Input: plugin.ConnectionFieldText},
	)
}
func (p *Plugin) DefaultPort() int                   { return p.ConnectionSpec().DefaultPortValue() }
func (p *Plugin) RequiredFields() []string           { return p.ConnectionSpec().RequiredFields() }
func (p *Plugin) SensitiveFields() []string          { return p.ConnectionSpec().SensitiveFields() }
func (p *Plugin) ConnectionIdentityFields() []string { return p.ConnectionSpec().IdentityFields() }
func (p *Plugin) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.EngineCatalogModelSpec{PathVersion: plugin.EngineCatalogPathVersion, RootTerm: plugin.EngineCatalogTermServer, Levels: []plugin.EngineCatalogLevelSpec{
		{Term: "namespace", Kinds: []string{"namespace"}, Role: plugin.EngineCatalogRoleBranch, Repeated: true, I18nKey: "engine.term.namespace"},
		{Term: plugin.EngineCatalogTermTable, Kinds: []string{plugin.EngineCatalogKindTable}, Role: plugin.EngineCatalogRoleLeaf},
	}}
}
func (p *Plugin) Capabilities() plugin.EngineCapabilities {
	model := p.EngineCatalogModel()
	return plugin.EngineCapabilities{SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: Type, EngineFamily: "tabular", Storage: &plugin.StorageCapabilities{
		CatalogModel: &model, Catalog: &plugin.EngineCatalogCapability{Supported: true, RealTime: true, NodeKinds: []string{"namespace", "table"}},
		Facts: &plugin.EngineCatalogFactsCapability{Supported: true, NativeFacts: true},
	}}
}

type WarehouseBinding struct {
	StorageEngineID uint
	Bucket, Prefix  string
}

func Binding(info plugin.ConnectionInfo) (WarehouseBinding, error) {
	var id uint
	switch n := info["storage_engine_id"].(type) {
	case float64:
		if n > 0 && n <= math.MaxUint32 && n == math.Trunc(n) {
			id = uint(n)
		}
	case uint:
		id = n
	case int:
		if n > 0 {
			id = uint(n)
		}
	}
	bucket, ok := info["bucket"].(string)
	prefix, _ := info["prefix"].(string)
	if id == 0 || !ok || bucket == "" || strings.ContainsAny(bucket, "/\\?#\x00") || strings.TrimSpace(bucket) != bucket {
		return WarehouseBinding{}, errors.New("invalid Iceberg storage engine or bucket")
	}
	if prefix != "" {
		for _, part := range strings.Split(prefix, "/") {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\\x00") {
				return WarehouseBinding{}, errors.New("invalid Iceberg warehouse prefix")
			}
		}
	}
	return WarehouseBinding{id, bucket, prefix}, nil
}

func (b WarehouseBinding) Overlaps(other WarehouseBinding) bool {
	return b.StorageEngineID == other.StorageEngineID && b.Bucket == other.Bucket && (b.Prefix == "" || other.Prefix == "" || b.Prefix == other.Prefix || strings.HasPrefix(b.Prefix, other.Prefix+"/") || strings.HasPrefix(other.Prefix, b.Prefix+"/"))
}

func (p *Plugin) ValidateConnectionInfo(info plugin.ConnectionInfo) error {
	for key := range info {
		if _, ok := p.ConnectionSpec().Field(key); !ok {
			return fmt.Errorf("unknown Iceberg connection field %s", key)
		}
	}
	if _, err := Binding(info); err != nil {
		return err
	}
	for _, key := range []string{"warehouse", "client_id", "client_secret"} {
		if v, ok := info[key].(string); !ok || v == "" {
			return fmt.Errorf("missing Iceberg %s", key)
		}
	}
	raw := plugin.GetString(info, "catalog_uri")
	base, err := endpoint(raw)
	if err != nil || base != raw {
		return errors.New("invalid canonical Iceberg catalog URI")
	}
	if oauth := plugin.GetString(info, "oauth_uri"); oauth != "" {
		_, err = endpoint(oauth)
	}
	return err
}
func catalogConnection(info plugin.ConnectionInfo) Connection {
	return Connection{URI: plugin.GetString(info, "catalog_uri"), Warehouse: plugin.GetString(info, "warehouse"), OAuthURI: plugin.GetString(info, "oauth_uri"), ClientID: plugin.GetString(info, "client_id"), ClientSecret: plugin.GetString(info, "client_secret"), Scope: plugin.GetString(info, "oauth_scope"), Bucket: plugin.GetString(info, "bucket"), Prefix: plugin.GetString(info, "prefix")}
}
func (p *Plugin) TestConnection(ctx context.Context, info plugin.ConnectionInfo) error {
	c, err := Open(ctx, catalogConnection(info))
	if err != nil {
		return err
	}
	_, err = c.Namespaces(ctx, nil)
	return err
}
