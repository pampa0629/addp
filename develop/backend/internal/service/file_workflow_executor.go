package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/execution"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/google/uuid"
)

type privateFileCleanup struct {
	batch *fileWorkflowInputs
	state fileWorkflowInputCleanup
}

// The map owns only live batches created by this instance. It is not another
// queue, authorization cache or reconstruction of a persisted path.
type privateFileWorkflowExecutor struct {
	productionRuntime func(uint) client.ProductionGrantRuntime
	productionScanner client.ProductionScanner
	repository        *repository.FileExecutionRepository
	instanceID        string
	authority         func(uint) fileSourceAuthority
	admission         func(uint) fileAdmissionAuthority
	publication       func(uint) filePublicationAuthority
	provider          fileSourceProvider
	endpoint          func(context.Context, uint, uint) (plugin.ConnectionInfo, error)
	credential        func(context.Context, uint) (string, error)
	protectSource     func(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error)
	mu                sync.Mutex
	pending           map[string]privateFileCleanup
	publicationCursor string
}

func newPrivateFileWorkflowExecutor(repo *repository.FileExecutionRepository, workflow *WorkflowEngineService, instanceID string) *privateFileWorkflowExecutor {
	f := &privateFileWorkflowExecutor{repository: repo, instanceID: instanceID, pending: map[string]privateFileCleanup{}}
	if workflow == nil || workflow.systemService == nil {
		return f
	}
	f.productionRuntime = func(tenant uint) client.ProductionGrantRuntime { return workflow.systemService.WithTenantID(tenant) }
	if workflow.metaClient != nil {
		f.productionScanner = workflow.metaClient
	}
	f.authority = func(tenant uint) fileSourceAuthority { return workflow.systemService.WithTenantID(tenant) }
	f.admission = func(tenant uint) fileAdmissionAuthority { return workflow.systemService.WithTenantID(tenant) }
	f.publication = func(tenant uint) filePublicationAuthority { return workflow.systemService.WithTenantID(tenant) }
	f.credential = workflow.systemService.TenantServiceAccessToken
	if workflow.protectionGate != nil {
		f.protectSource = workflow.protectionGate.BeginCatalogPath
	}
	if p, err := plugin.Get("nfs"); err == nil {
		f.provider, _ = p.(fileSourceProvider)
	}
	f.endpoint = func(ctx context.Context, tenant, id uint) (plugin.ConnectionInfo, error) {
		descriptor, err := workflow.systemService.WithTenantID(tenant).GetEngineRuntimeDescriptor(ctx, id)
		if err != nil {
			return nil, err
		}
		engine := descriptor.AsEngine()
		if engine == nil || engine.ID != id || engine.EngineType != "geopython_workflow" || !engineselection.IsAvailable(engine) {
			return nil, errFileWorkflowInputs
		}
		capabilities, err := engineselection.ParseCapabilities(engine.Capabilities)
		if err != nil || capabilities == nil || capabilities.Compute == nil || capabilities.Compute.Workflow == nil || !capabilities.Compute.Workflow.Supported || capabilities.Compute.Workflow.PrivateFilesAPI != plugin.WorkflowPrivateFilesAPIV2 {
			return nil, errFileWorkflowInputs
		}
		return plugin.ConnectionInfo(engine.ConnectionInfo), nil
	}
	return f
}

func (s *ExecutionService) PrivateFilesUnstopped(active map[string]struct{}) int {
	f := s.privateFiles
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for id, p := range f.pending {
		if _, running := active[id]; running {
			continue
		}
		if !p.state.SourcesStopped || !p.state.RuntimeStopped {
			count++
		}
	}
	return count
}

// A terminal execution does not terminate actual I/O. The original supervisor
// recovery round may observe/clean these batches, but cannot replay their work.
func (s *ExecutionService) RecoverPrivateFiles(ctx context.Context) error {
	f := s.privateFiles
	f.mu.Lock()
	pending := make(map[string]privateFileCleanup, len(f.pending))
	for id, p := range f.pending {
		pending[id] = p
	}
	f.mu.Unlock()
	var failures []error
	for id, p := range pending {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		b := p.batch
		var state fileWorkflowInputCleanup
		var err error
		if b.runtimeID != "" {
			var original *repository.PrivateFileRuntimeRecord
			original, err = f.repository.ReadPrivateRuntime(ctx, b.manifest.TenantID, b.manifest.ExecutionID)
			if err == nil {
				state, err = b.CleanupRecorded(ctx, f.instanceID, *original)
			}
		} else {
			var original *repository.PrivateInputDirectoryRecord
			original, err = f.repository.ReadPrivateInputDirectory(ctx, b.manifest.TenantID, b.manifest.ExecutionID)
			if err == nil {
				state, err = b.CleanupInputDirectory(ctx, f.instanceID, *original)
			}
		}
		f.mu.Lock()
		if state.LocalRemoved {
			delete(f.pending, id)
		} else if state.observed {
			f.pending[id] = privateFileCleanup{b, state}
		}
		f.mu.Unlock()
		if err != nil {
			failures = append(failures, errFileSourceCleanupPending)
		}
	}
	if err := f.repository.RejectExpiredFileSaves(ctx, 100); err != nil {
		failures = append(failures, err)
	}
	if err := f.recoverPrivatePublications(ctx); err != nil {
		failures = append(failures, err)
	}
	if _, err := s.RefreshPrivateFileAdmissions(ctx, nil); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (f *privateFileWorkflowExecutor) cleanup(b *fileWorkflowInputs) {
	if b == nil {
		return
	}
	// A cancelled business context cannot stand for completed physical cleanup.
	// The existing Runtime cleanup client bounds its own HTTP observation.
	state, _ := b.Cleanup(context.Background())
	if !state.LocalRemoved {
		f.mu.Lock()
		f.pending[b.manifest.ExecutionID] = privateFileCleanup{b, state}
		f.mu.Unlock()
	}
}

func (s *ExecutionService) executePrivateFileWorkflow(ctx context.Context, item *execution.TaskExecution, lease execution.Lease, facts *client.DevelopFileExecutionFacts, issued client.IssuedDevelopFileAuthorization, language string) error {
	f := s.privateFiles
	unavailable := func() error {
		return s.fail(ctx, item, lease, *item.StartedAt, "authorization_unavailable", fmt.Errorf("%s", commoni18n.ForLanguage(language, "develop.workflow.private_file_unavailable")))
	}
	// Only original bound executions enter here after current System admission.
	// Saved outputs use the same private publication and production continuation.
	if item.StartedAt == nil {
		return s.fail(ctx, item, lease, time.Time{}, "snapshot_invalid", fmt.Errorf("%s", commoni18n.ForLanguage(language, "develop.workflow.private_file_unavailable")))
	}
	if (len(facts.Intent.Targets) != 0 && f.publication == nil) || f.authority == nil || f.provider == nil || f.endpoint == nil || f.credential == nil || f.protectSource == nil {
		return unavailable()
	}
	var config map[string]json.RawMessage
	var engineID uint
	if json.Unmarshal(facts.ConfigJSON, &config) != nil || json.Unmarshal(config["engine_id"], &engineID) != nil || engineID == 0 {
		return unavailable()
	}
	deadline := item.StartedAt.Add(time.Duration(facts.Intent.TimeoutSeconds) * time.Second)
	if issued.Authorization.ExpiresAt.Before(deadline) {
		deadline = issued.Authorization.ExpiresAt
	}
	runCtx, cancel := context.WithDeadline(execution.ContextWithLease(ctx, lease), deadline)
	defer cancel()
	for _, source := range issued.Scope.Sources {
		provider, err := privateFileSourceProvider(source.Format, f.provider)
		if err != nil {
			return unavailable()
		}
		end, err := f.protectSource(runCtx, uint(item.TenantID), provider, source.Target)
		if err != nil {
			return unavailable()
		}
		defer end()
	}
	connection, err := f.endpoint(runCtx, uint(item.TenantID), engineID)
	if err != nil {
		return unavailable()
	}
	b, err := prepareFileWorkflowInputs(runCtx, f.instanceID, f.authority(uint(item.TenantID)), f.provider, facts, issued, lease, func(c context.Context, instance, dir string) error {
		return f.repository.RecordPrivateInputDirectory(c, lease, instance, dir)
	})
	defer f.cleanup(b)
	var status *plugin.WorkflowExecutionStatus
	if err == nil {
		err = b.Upload(runCtx, connection, uuid.NewString(), func(c context.Context) (string, error) { return f.credential(c, uint(item.TenantID)) }, func(c context.Context, record repository.PrivateFileRuntimeRecord) error {
			return f.repository.RecordPrivateRuntime(c, lease, record)
		})
	}
	if err == nil {
		_, err = b.Execute(runCtx, language)
	}
	for err == nil {
		err = b.live()
		if err != nil {
			break
		}
		callCtx, stop := b.bounded(runCtx)
		status, err = b.runtime.Execution(callCtx)
		stop()
		if err != nil || status.Status == "success" || status.Status == "failed" || status.Status == "error" {
			break
		}
		if status.Status != "pending" && status.Status != "running" {
			err = errFileWorkflowInputs
			break
		}
		timer := time.NewTimer(workflowRuntimeStatusPollInterval)
		select {
		case <-runCtx.Done():
			err = runCtx.Err()
		case <-b.ctx.Done():
			err = context.Cause(b.ctx)
		case <-timer.C:
		}
		timer.Stop()
	}
	// Do not turn late/withdrawn input into a successful business result.
	if err == nil {
		err = b.live()
	}
	keepResult := false
	defer func() {
		if !keepResult {
			s.executor.workflowResults.remove(item.ExecutionID, lease.Token)
		}
	}()
	if err == nil && status != nil && status.Status == "success" && len(facts.Intent.Targets) == 0 {
		var table *plugin.WorkflowTableResult
		table, err = b.runtime.ProfessionalResult(runCtx)
		if err == nil {
			err = b.live()
		}
		if err == nil && table != nil {
			sources := make([]workflowResultSource, 0, len(b.sourceReads))
			for index, read := range b.sourceReads {
				for _, path := range read.ReadSet.Paths {
					sources = append(sources, workflowResultSource{Provider: b.sources[index].provider, Target: path})
				}
			}
			err = s.executor.workflowResults.put(item, lease, issued.Authorization.ExpiresAt, sources, table)
		}
	}
	var committed []WorkflowProducedTarget
	var rasterResult map[string]interface{}
	publishing := err == nil && status != nil && status.Status == "success" && len(facts.Intent.Targets) > 0
	if publishing {
		for index, target := range facts.Intent.Targets {
			targetFormat := execution.DevelopFileTargetFormat(target.Target)
			if targetFormat == "" || b.runtime.OutputFormat(index) != targetFormat {
				err = errPrivatePublication
				break
			}
			file, receipt, downloadErr := b.downloadOutput(runCtx, index)
			if downloadErr != nil {
				err = downloadErr
				break
			}
			var artifact map[string]interface{}
			if targetFormat == "tiff" {
				artifact, _ = status.AllResults[target.NodeID].(map[string]interface{})
				size, _ := artifact["size_bytes"].(float64)
				if artifact["artifact_type"] != "raster" || artifact["format"] != "tiff" || artifact["profile"] != "cog" ||
					receipt.Size > 1<<53 || size != float64(receipt.Size) {
					_ = file.Close()
					err = errPrivatePublication
					break
				}
			}
			published, publishErr := f.publishPrivateFile(runCtx, lease, b.runtimeID, receipt, file)
			_ = file.Close()
			if published == nil || published.State != plugin.NewFilePublished {
				err = errPrivatePublication
				break
			}
			locator := resourcetree.LocatorFromFullName(target.Target.EngineID, "nfs", "file", target.Target.StringPath(), nil)
			if locator == nil {
				return errPrivatePublication
			}
			committed = append(committed, WorkflowProducedTarget{
				TaskID: target.NodeID, EngineID: locator.EngineID, Type: "file", Path: locator.Path,
				Locator: locator.ToURI(), WriteMode: "create",
			})
			if artifact != nil && len(status.TaskOrder) != 0 && status.TaskOrder[len(status.TaskOrder)-1] == target.NodeID {
				rasterResult = artifact
			}
			if errors.Is(publishErr, errPrivatePublicationResolved) && index+1 < len(facts.Intent.Targets) {
				err = publishErr
				break
			}
		}
	}
	result := commonModels.JSONMap{}
	message := ""
	// Keep the terminal Runtime observation even when the Owner detects a
	// follow-up error (for example while validating a failed Runtime response).
	// Without this, a Runtime that already reported a structured failure is
	// persisted as a generic "no diagnostic" execution and the caller cannot
	// distinguish invalid inputs, authorization, or an engine failure.
	if status != nil {
		result["logs"] = status.Logs
		raw := map[string]interface{}{"status": status.Status, "error_code": status.ErrorCode}
		if status.Diagnostic != nil {
			data, _ := json.Marshal(status.Diagnostic)
			var diagnostic map[string]interface{}
			_ = json.Unmarshal(data, &diagnostic)
			raw["diagnostic"] = diagnostic
		}
		result["runtime_status"] = raw
		if rasterResult != nil {
			result["final_result"] = rasterResult
		}
		if len(committed) > 0 {
			result["produced_targets"] = committed
		}
		if status.Status == "success" && status.Result != nil && len(facts.Intent.Targets) == 0 {
			data, marshalErr := json.Marshal(status.Result)
			if marshalErr == nil {
				if preview, ok := workflowFinalResultForExecution(string(data)); ok {
					result["final_result"] = preview
				}
			}
		}
	}
	if err != nil || status == nil || status.Status != "success" {
		message = commoni18n.ForLanguage(language, "develop.workflow.private_file_failed")
	}
	var definition map[string]interface{}
	if b != nil {
		decoder := json.NewDecoder(bytes.NewBufferString(b.manifest.WorkflowJSON))
		decoder.UseNumber()
		_ = decoder.Decode(&definition)
	}
	// Existing diagnostic validation owns node binding. Saved resources below
	// come from the original Provider outcome and the frozen business DAG.
	metadata := queryExecutionMetadata(result)
	for key, value := range item.Metadata {
		metadata[key] = value
	}
	if len(committed) > 0 {
		outputs := workflowExecutionOutputs(committed)
		var config map[string]interface{}
		decoder := json.NewDecoder(bytes.NewReader(facts.ConfigJSON))
		decoder.UseNumber()
		if decoder.Decode(&config) != nil {
			return errPrivatePublication
		}
		content, _ := config["content"].(map[string]interface{})
		lineage := workflowLineageFacts(content["workflow_definition"], outputs)
		if lineage == nil {
			return errPrivatePublication
		}
		metadata["outputs"], metadata["lineage_facts"] = outputs, lineage
	}
	terminal := execution.ExecutionStatusSuccess
	fields := terminalQueryFields(metadata, nil)
	if message != "" {
		terminal = execution.ExecutionStatusFailed
		suffix := "execution_failed"
		if errors.Is(err, context.DeadlineExceeded) {
			terminal = execution.ExecutionStatusTimeout
			suffix = "execution_timeout"
		}
		details := executionFailureDetails(item.TaskType, suffix, message, result, definition)
		if diagnostic, ok := details["diagnostic"].(*execution.FailureDiagnostic); ok &&
			diagnostic.Operator != nil {
			switch diagnostic.Operator.OperatorID {
			case "raster_sample_points", "raster_sample_lines", "raster_elevation_profile", "raster_vector_zonal_statistics",
				"raster_flow_length_d8", "raster_interpolate_idw", "raster_point_density", "raster_line_density":
				details["message"] = commoni18n.ForLanguage(language, "develop.workflow."+diagnostic.Reason)
			}
		}
		fields["error_details"] = details
	}
	if terminal == execution.ExecutionStatusSuccess {
		finalCtx, stop := b.bounded(runCtx)
		defer stop()
		if len(facts.Intent.Targets) > 0 {
			return f.repository.CompletePrivatePublication(finalCtx, item, lease, fields)
		}
		err = s.queue.CompleteWithLease(finalCtx, item, lease, terminal, time.Now().UTC(), fields)
		keepResult = err == nil
		return err
	}
	return s.queue.CompleteWithLease(ctx, item, lease, terminal, time.Now().UTC(), fields)
}
