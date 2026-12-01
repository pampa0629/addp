// Package enginetest provides engine fixtures for Transfer tests.
package enginetest

import (
	"context"
	"fmt"
	transfermodels "github.com/addp/transfer/internal/models"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
	"github.com/addp/transfer/internal/planner"
)

// Descriptors projects fixture bindings without exposing their connection details.
func Descriptors(bindings planner.StaticEngineResolver) func(context.Context, uint, uint) (*models.EngineRuntimeDescriptor, error) {
	return func(_ context.Context, _, id uint) (*models.EngineRuntimeDescriptor, error) {
		b, ok := bindings[id]
		if !ok {
			return nil, fmt.Errorf("engine %d not found", id)
		}
		d := &models.EngineRuntimeDescriptor{ID: id, EngineType: b.Type, LifecycleState: "active", ConnectionStatus: "online", Version: b.EngineVersion}
		if b.Capabilities != nil {
			caps, err := plugin.MarshalEngineCapabilities(*b.Capabilities)
			if err != nil {
				return nil, err
			}
			raw := models.JSONString(caps)
			d.Capabilities = &raw
		}
		return d, nil
	}
}

// CDCTarget checks the configured integration fixture target.
func CDCTarget(bindings planner.StaticEngineResolver) func(context.Context, *transfermodels.TransferTask, int64, bool) error {
	return func(ctx context.Context, task *transfermodels.TransferTask, version int64, initial bool) error {
		spec, err := planner.ParseDatabaseCDCTaskSpec(task.Config)
		if err != nil {
			return err
		}
		parent, err := spec.Target.ParentResourceLocator()
		if err != nil {
			return err
		}
		b, ok := bindings[parent.EngineID]
		if !ok || b.EngineVersion != version {
			return fmt.Errorf("fixture target engine revision mismatch")
		}
		provider, err := plugin.Get(b.Type)
		if err != nil {
			return err
		}
		return provider.(plugin.CDCTargetChecker).CheckCDCTarget(ctx, b.ConnInfo, parent.Path[0], spec.Target.Name, initial)
	}
}
