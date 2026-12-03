package service

import (
	"context"
	"sync/atomic"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	native "github.com/addp/common/engine/plugins/native_serving"
	iserver "github.com/addp/common/engine/plugins/supermap_iserver"
	"github.com/addp/common/engine/selection"
	commonmodels "github.com/addp/common/models"
)

type ServingEngineCatalog struct {
	system   *commonClient.SystemServiceClient
	nativeID atomic.Uint64
}

func NewServingEngineCatalog(system *commonClient.SystemServiceClient) *ServingEngineCatalog {
	return &ServingEngineCatalog{system: system}
}

type ServingEngineOption struct {
	ID               uint                        `json:"id"`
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
		if d.EngineType != iserver.Type || d.EngineOrigin != "general" || d.IsBuiltin {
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
	option := &ServingEngineOption{ID: d.ID, Name: d.Name, ConnectionStatus: d.ConnectionStatus}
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
			options = append(options, *option)
		}
	}
	return options, nil
}
