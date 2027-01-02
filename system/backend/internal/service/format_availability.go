package service

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/addp/common/dbbridge"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
)

// ListFormatCapabilities probes only platform-managed format hosts. No
// database transaction is held while waiting for an operator inventory.
func (s *EngineService) ListFormatCapabilities(ctx context.Context) ([]repository.RuntimeFormatCapability, error) {
	engines, err := s.repo.ListFormatRuntimeEngines(ctx)
	if err != nil {
		return nil, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	hosts := make([]repository.FormatRuntimeHost, len(engines))
	direct := make([]map[string]bool, len(engines))
	var wg sync.WaitGroup
	for i := range engines {
		e := &engines[i]
		h := &hosts[i]
		*h = repository.FormatRuntimeHost{EngineID: e.ID, EngineName: e.Name, LifecycleState: e.LifecycleState, ConnectionStatus: e.ConnectionStatus}
		switch {
		case e.LifecycleState != models.EngineLifecycleActive:
			h.Status = "disabled"
		case e.ConnectionStatus == models.EngineConnectionOffline:
			h.Status = "offline"
		case e.ConnectionStatus != models.EngineConnectionOnline:
			h.Status = "unknown"
		default:
			wg.Add(1)
			go func() {
				defer wg.Done()
				direct[i] = s.formatDirectOperators(probeCtx, e)
				if direct[i] == nil {
					h.Status = "discovery_failed"
					return
				}
				h.Status, h.Available = "online", true
			}()
		}
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type inventory struct {
		hosts  []repository.FormatRuntimeHost
		direct []map[string]bool
	}
	byType := map[string]*inventory{"geopython_workflow": {}, "model3d_workflow": {}}
	for i, e := range engines {
		if group := byType[e.EngineType]; group != nil {
			group.hosts = append(group.hosts, hosts[i])
			group.direct = append(group.direct, direct[i])
		}
	}
	rows := repository.RegisteredFormatCapabilities()
	for i := range rows {
		row := &rows[i]
		if row.RuntimeRequired {
			group := byType["geopython_workflow"]
			if slices.Contains(row.RuntimeCapabilities, "model_3d_info") {
				group = byType["model3d_workflow"]
			}
			setFormatAvailability(row, group.hosts, group.direct)
		}
	}
	return rows, nil
}

// A nil index means discovery failed. An empty inventory is a successful
// observation with no operators. Do not expose provider errors to either scope.
func (s *EngineService) formatDirectOperators(ctx context.Context, e *models.Engine) map[string]bool {
	runtime, err := s.workflowRuntimeProbeEngine(e)
	if err != nil {
		return nil
	}
	operators, err := dbbridge.ListWorkflowOperators(ctx, runtime)
	if err != nil {
		return nil
	}
	// As in dbbridge.RequireDirectWorkflowOperators, the first match by name
	// or ID is authoritative, even when the operator is workflow-only.
	index := make(map[string]bool, len(operators))
	for _, op := range operators {
		invalidModel := e.EngineType == "model3d_workflow" && (op.EngineType != e.EngineType || !slices.Equal(op.Effects, []string{"read"}))
		for _, name := range []string{op.Name, op.ID} {
			if _, seen := index[name]; !seen && !invalidModel {
				index[name] = slices.Contains(op.ExecutionModes, "direct")
			}
		}
	}
	return index
}

func setFormatAvailability(row *repository.RuntimeFormatCapability, hosts []repository.FormatRuntimeHost, direct []map[string]bool) {
	if len(hosts) > 0 {
		row.RuntimeHosts = hosts
	}
	ops := &row.Operations
	required, ready := 0, 0
	readyOnHost := make([]int, len(hosts))
	for _, op := range []*repository.FormatOperation{&ops.Identify, &ops.Metadata, &ops.Read, &ops.Preview, &ops.Write} {
		if !op.RuntimeRequired {
			continue
		}
		required++
		op.Status = "missing"
		for j, host := range hosts {
			check := checkFormatOperators(op.RequiredOperators, host, direct[j])
			op.Hosts = append(op.Hosts, check)
			if check.Status == "available" {
				readyOnHost[j]++
			}
			if len(op.Hosts) == 1 {
				op.Status = check.Status
			} else if op.Status == "available" || check.Status == "available" {
				op.Status = "available"
			} else if op.Status != check.Status {
				op.Status = "unavailable"
			}
		}
		if op.Status == "available" {
			ready++
		}
	}
	// A model probe and its inspection must be available on one host.
	// GeoPython operations retain their existing independent routing.
	sameHost := slices.Contains(row.RuntimeCapabilities, "model_3d_info")
	switch {
	case ready > 0 && ready == required && (!sameHost || slices.Contains(readyOnHost, required)):
		row.RuntimeStatus, row.RuntimeAvailable = "available", true
	case ready > 0:
		row.RuntimeStatus = "partial"
	case len(hosts) > 0:
		row.RuntimeStatus = "unavailable"
	}
}

func checkFormatOperators(required []string, host repository.FormatRuntimeHost, direct map[string]bool) repository.FormatOperationHost {
	result := repository.FormatOperationHost{EngineID: host.EngineID, Status: host.Status}
	if !host.Available {
		return result
	}
	if len(required) == 0 {
		result.Status = "unknown"
		return result
	}
	for _, name := range required {
		if supported, ok := direct[name]; !ok {
			result.MissingOperators = append(result.MissingOperators, name)
		} else if !supported {
			result.WorkflowOnly = append(result.WorkflowOnly, name)
		}
	}
	switch {
	case len(result.MissingOperators) > 0:
		result.Status = "missing_operators"
	case len(result.WorkflowOnly) > 0:
		result.Status = "workflow_only"
	default:
		result.Status = "available"
	}
	return result
}
