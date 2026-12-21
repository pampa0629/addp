package service

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/addp/common/engine/plugin"
	native "github.com/addp/common/engine/plugins/native_serving"

	commonmodels "github.com/addp/common/models"
	"github.com/addp/service/internal/models"
)

var ErrServingUnavailable = errors.New("bound serving engine unavailable")

// The registration channel delivers the assigned engine ID only once.
// A database outage during binding should not strand an otherwise healthy replica.
func (s *TileServiceService) BindRegisteredNativeEngine(ctx context.Context, id uint) {
	for ctx.Err() == nil && id != 0 {
		if err := s.AttachNativeServingEngine(ctx, id); err == nil {
			return
		} else {
			log.Printf("native serving binding failed, retrying: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second * 5):
		}
	}
}

// AttachNativeServingEngine adopts only pre-binding tile definitions at the registered native endpoint.
func (s *TileServiceService) AttachNativeServingEngine(ctx context.Context, id uint) error {
	if id == 0 {
		return ErrServingUnavailable
	}
	if err := s.repo.BindUnassignedNativeServices(ctx, id); err != nil {
		return err
	}
	s.engines.nativeID.Store(uint64(id))
	return nil
}

func (s *TileServiceService) boundTileCapabilities(ctx context.Context, tenantID, id uint) (*plugin.ServingCapabilities, error) {
	if id == 0 || id != uint(s.engines.nativeID.Load()) {
		return nil, ErrServingUnavailable
	}
	d, err := s.engines.system.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, id)
	if err != nil {
		return nil, errors.Join(ErrServingUnavailable, err)
	}
	option, err := s.engines.option(d, "tile")
	if err != nil || option == nil || option.ConnectionStatus != commonmodels.EngineConnectionOnline {
		return nil, ErrServingUnavailable
	}
	return &plugin.ServingCapabilities{Publications: option.Publications}, nil
}

func (s *TileServiceService) CheckServingEngine(ctx context.Context, svc *models.TileService, protocol string) error {
	caps, err := s.boundTileCapabilities(ctx, svc.TenantID, svc.ServingEngineID)
	if err != nil {
		return err
	}
	for _, layer := range svc.Layers {
		p := native.TilePublication(layer.LayerType, protocol)
		if !caps.Supports(p) {
			return ErrServingUnavailable
		}
	}
	return nil
}

// The native tile definition can independently enable XYZ and OGC Tiles after publication.
// WMTS capabilities follow XYZ. Every attached layer must support that definition.
func (s *TileServiceService) requireLayerEngine(ctx context.Context, tenantID, id uint, layerType string) error {
	caps, err := s.boundTileCapabilities(ctx, tenantID, id)
	if err != nil {
		return err
	}
	for _, protocol := range []string{"xyz", "ogc_tiles", "wmts"} {
		if !caps.Supports(native.TilePublication(layerType, protocol)) {
			return ErrServingUnavailable
		}
	}
	return nil
}

var ErrTileProtocol = errors.New("unsupported tile protocol configuration")

func validateTileSwitches(switches map[string]interface{}) error {
	for name, raw := range switches {
		if name != "xyz" && name != "ogc_tiles" {
			return ErrTileProtocol
		}
		settings, ok := raw.(map[string]interface{})
		if !ok {
			return ErrTileProtocol
		}
		if _, ok := settings["enabled"].(bool); !ok {
			return ErrTileProtocol
		}
	}
	return nil
}
