package service

import (
	"context"
	"path"
	"strconv"
	"sync/atomic"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	geo "github.com/addp/common/engine/plugins/geoserver"
	mapRuntime "github.com/addp/common/engine/plugins/mapserver"
	native "github.com/addp/common/engine/plugins/native_serving"
	"github.com/addp/common/engine/selection"
	commonmodels "github.com/addp/common/models"
)

type ServingEngineCatalog struct {
	system    *commonClient.SystemServiceClient
	nativeID  atomic.Uint64
	mapServer MapServerConfig
}

func NewServingEngineCatalog(system *commonClient.SystemServiceClient, mapServer MapServerConfig) *ServingEngineCatalog {
	return &ServingEngineCatalog{system: system, mapServer: mapServer}
}

type ServingEngineOption struct {
	ID               uint                        `json:"id"`
	DelegationReady  *bool                       `json:"delegation_ready,omitempty"`
	SourceEngineID   uint                        `json:"source_engine_id,omitempty"`
	EngineType       string                      `json:"engine_type"`
	Name             string                      `json:"name"`
	ConnectionStatus string                      `json:"connection_status"`
	Publications     []plugin.ServingPublication `json:"publications"`
}

func (s *ServingEngineCatalog) option(d *commonmodels.EngineRuntimeDescriptor, serviceType string) (*ServingEngineOption, error) {
	if d == nil || d.ID == 0 || d.LifecycleState != commonmodels.EngineLifecycleActive {
		return nil, nil
	}
	switch serviceType {
	case "tile":
		if d.ID != uint(s.nativeID.Load()) || d.EngineType != native.Type || !d.IsBuiltin {
			return nil, nil
		}
	case "map":
		if !mapEngineType(d.EngineType) || d.EngineOrigin != "general" || d.IsBuiltin {
			return nil, nil
		}
		if d.EngineType == mapRuntime.Type && !path.IsAbs(s.mapServer.Directory) {
			return nil, nil
		}
	default:
		return nil, nil
	}
	caps, err := selection.ParseCapabilities(d.Capabilities)
	if err != nil {
		return nil, err
	}
	if caps == nil || caps.Serving == nil {
		return nil, nil
	}
	option := &ServingEngineOption{ID: d.ID, EngineType: d.EngineType, Name: d.Name, ConnectionStatus: d.ConnectionStatus}
	for _, p := range caps.Serving.Publications {
		if p.ServiceType == serviceType {
			option.Publications = append(option.Publications, p)
		}
	}
	if len(option.Publications) == 0 {
		return nil, nil
	}
	return option, nil
}

func (s *ServingEngineCatalog) List(ctx context.Context, tenantID uint, serviceType string) ([]ServingEngineOption, error) {
	engines, err := s.system.WithTenantID(tenantID).ListEngineRuntimeDescriptors(ctx)
	if err != nil {
		return nil, err
	}
	options := []ServingEngineOption{}
	for i := range engines {
		option, err := s.option(&engines[i], serviceType)
		if err != nil {
			return nil, err
		}
		if option != nil {
			if option.EngineType == geo.Type || option.EngineType == mapRuntime.Type {
				engine, err := s.system.WithTenantID(tenantID).GetEngine(ctx, option.ID)
				if err != nil {
					return nil, err
				}
				if engine == nil || engine.ID != option.ID || engine.TenantID == nil || *engine.TenantID != tenantID {
					continue
				}
				info := plugin.ConnectionInfo(engine.ConnectionInfo)
				sourceID, err := strconv.ParseUint(plugin.GetString(info, "source_engine_id"), 10, 64)
				if err != nil || sourceID == 0 {
					continue
				}
				option.SourceEngineID = uint(sourceID)
				ready := option.ConnectionStatus == commonmodels.EngineConnectionOnline &&
					plugin.GetString(info, "provision_user") != "" && plugin.GetString(info, "provision_password") != ""
				option.DelegationReady = &ready
			}
			options = append(options, *option)
		}
	}
	return options, nil
}
