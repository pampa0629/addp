package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/production"
	"github.com/addp/develop/backend/internal/config"
	"github.com/addp/develop/backend/internal/repository"
)

// Actual claimed Owner SQL, private HTTP client and local staging. Authority,
// NFS bytes and native computation remain explicit doubles, not business T4.
func TestPrivateFileWorkerDispatchRecoveryAndCapacity(t *testing.T) {
	for _, scenario := range []string{"success", "table-success", "child-success", "saved-success", "two-saves", "second-conflict-failure", "second-response-unknown", "second-late-unknown", "native-failure", "parameter-failure", "create-unknown", "execute-unknown", "cleanup-running", "cleanup-directory", "cleanup-unknown", "expired-source-window", "late-success"} {
		t.Run(scenario, func(t *testing.T) {
			var extra []string
			switch scenario {
			case "two-saves", "second-conflict-failure":
				extra = []string{"members"}
			case "second-response-unknown", "second-late-unknown":
				extra = []string{"members", "unattempted"}
			}
			saving := scenario == "saved-success" || len(extra) > 0
			db, repo, item, lease, _, issued, base := privateFileWorkerFixture(t, saving, extra...)
			queue := repository.NewExecutionRepository(db)
			executor := NewDevExecutor(nil, execution.NewTaskExecutionRepository(db), nil, nil, nil, NewSQLEngineService(&config.Config{}, nil, nil), nil, nil)
			s, err := NewExecutionService(executor, queue, repo, "fixture-instance")
			if err != nil {
				t.Fatal(err)
			}
			f := s.privateFiles
			// A stale setup observation must not stand in for the later System check.
			if scenario == "expired-source-window" || scenario == "late-success" {
				base.ObservedAt = time.Now().Add(-time.Second)
				base.ExpiresAt = time.Now().Add(-time.Millisecond)
			}
			var statusPolls, stalledRenewals atomic.Int32
			lateReplyDone := make(chan struct{})
			var protectionBegun, protectionEnded int
			f.protectSource = func(_ context.Context, tenant uint, p plugin.EnginePlugin, path plugin.EngineCatalogPath) (func(), error) {
				if tenant != 3 || p.Type() != "nfs" || protectionBegun >= len(issued.Scope.Sources) ||
					!reflect.DeepEqual(path, issued.Scope.Sources[protectionBegun].Target) {
					t.Fatal("wrong protected source", tenant, path)
				}
				protectionBegun++
				return func() { protectionEnded++ }, nil
			}
			f.authority = func(uint) fileSourceAuthority {
				if protectionBegun != len(issued.Scope.Sources) || protectionEnded != 0 {
					t.Fatal("source I/O began outside the protection gate")
				}
				if scenario != "late-success" {
					return fileInputsAuthority(base)
				}
				return fileSourceAuthorityFunc(func(ctx context.Context, ea client.IssuedDevelopFileAuthorization, request client.DevelopFileSourceAccessRequest) (*client.DevelopFileSourceAccessObservation, error) {
					// Setup/spooling are not an expiry trigger. As System would,
					// return fresh observations while keeping the fixed business deadline.
					if statusPolls.Load() != 0 {
						stalledRenewals.Add(1)
						<-ctx.Done()
						return nil, ctx.Err()
					}
					fresh := base
					fresh.ObservedAt = time.Now()
					fresh.ExpiresAt = fresh.ObservedAt.Add(300 * time.Millisecond)
					return fileInputsAuthority(fresh)(ctx, ea, request)
				})
			}
			f.provider = fileInputsProvider(fileInputsData(t))
			outputBytes := fileInputsData(t)["sources/A.gpkg"]
			outputHash := sha256.Sum256(outputBytes)
			var publishedFiles []plugin.PreparedNewFile
			resolves := 0
			if saving {
				source := f.provider.(*sourceWindowProvider)
				p := &publicationProviderFixture{sourceWindowProvider: source}
				p.prepare = func(_ context.Context, _ plugin.ConnectionInfo, r plugin.NewFilePublicationRequest, content io.Reader) (plugin.PreparedNewFile, error) {
					data, err := io.ReadAll(content)
					if err != nil || !bytes.Equal(data, outputBytes) {
						t.Fatal("Runtime output bytes changed", err)
					}
					return plugin.PreparedNewFile{NewFilePublicationRequest: r, ProviderState: []byte("private prepared bytes")}, nil
				}
				p.publish = func(_ context.Context, _ plugin.ConnectionInfo, r plugin.PreparedNewFile, _ plugin.NewFilePublicationState) (plugin.NewFilePublicationOutcome, error) {
					publishedFiles = append(publishedFiles, r)
					if len(publishedFiles) == 2 {
						switch scenario {
						case "second-conflict-failure":
							return plugin.NewFilePublicationOutcome{State: plugin.NewFileNotPublished}, fmt.Errorf("name exists")
						case "second-response-unknown", "second-late-unknown":
							return plugin.NewFilePublicationOutcome{State: plugin.NewFileUnknown}, fmt.Errorf("response lost")
						}
					}
					return plugin.NewFilePublicationOutcome{State: plugin.NewFilePublished, Evidence: &plugin.ContentWriteEvidence{Target: r.Target, Disposition: "created", SizeBytes: r.SizeBytes, Committed: true}}, nil
				}
				p.resolve = func(_ context.Context, _ plugin.ConnectionInfo, r plugin.PreparedNewFile) (plugin.NewFilePublicationOutcome, error) {
					resolves++
					if len(publishedFiles) != 2 || r.OperationID != publishedFiles[1].OperationID {
						t.Fatal("resolved a different operation", r.OperationID)
					}
					if scenario == "second-late-unknown" && resolves == 1 {
						return plugin.NewFilePublicationOutcome{State: plugin.NewFileUnknown}, fmt.Errorf("original commit still unknown")
					}
					return plugin.NewFilePublicationOutcome{State: plugin.NewFilePublished, Evidence: &plugin.ContentWriteEvidence{Target: r.Target, Disposition: "created", SizeBytes: r.SizeBytes, Committed: true}}, nil
				}
				f.provider = p
				business := time.Now().Add(30 * time.Second)
				f.publication = func(uint) filePublicationAuthority {
					return publicationAuthorityFunc(func(_ context.Context, ea client.IssuedDevelopFileAuthorization, r client.DevelopFilePublicationRequest) (*client.DevelopFilePublicationObservation, error) {
						now := time.Now()
						observation := &client.DevelopFilePublicationObservation{AuthorizationID: ea.Authorization.ID, ExecutionID: r.ExecutionID, Attempt: r.Attempt, ScopeDigest: r.ScopeDigest, ApprovalID: r.ApprovalID, OperationID: r.OperationID, Stage: r.Stage, PreparationDigest: r.PreparationDigest, ObservedAt: now, ExpiresAt: now.Add(15 * time.Second), BusinessDeadline: business}
						if r.Stage == client.DevelopFilePublicationPrepare {
							observation.Engine = &commonModels.Engine{ConnectionInfo: commonModels.ConnectionInfo{"server": "private-target"}}
						}
						return observation, nil
					})
				}
			}
			f.credential = func(context.Context, uint) (string, error) { return "addp_at_runtime_current", nil }
			var creates, uploads, dispatches, deletes atomic.Int32
			var cleanupMode atomic.Int32
			switch scenario {
			case "cleanup-running":
				cleanupMode.Store(1)
			case "cleanup-directory":
				cleanupMode.Store(2)
			case "cleanup-unknown":
				cleanupMode.Store(3)
			}
			var runtimeID atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer addp_at_runtime_current" {
					t.Error("missing current tenant credential")
				}
				record, readErr := repo.ReadPrivateRuntime(r.Context(), 3, item.ExecutionID)
				if readErr != nil {
					t.Error("remote operation before durable original Runtime record", readErr)
					w.WriteHeader(500)
					return
				}
				id := record.RuntimeExecutionID
				switch {
				case r.Method == "PUT" && r.URL.Path == "/api/private-files/"+id:
					creates.Add(1)
					runtimeID.Store(id)
					var manifest plugin.WorkflowPrivateFileManifest
					_ = json.NewDecoder(r.Body).Decode(&manifest)
					if manifest.ExecutionID != item.ExecutionID || manifest.ScopeDigest != issued.ScopeDigest || !strings.Contains(manifest.WorkflowJSON, "9007199254740993") {
						t.Error("original binding or numeric input drifted")
					}
					if scenario == "create-unknown" {
						w.WriteHeader(503)
						return
					}
					states := make([]string, len(manifest.Inputs))
					for i := range states {
						states[i] = "missing"
					}
					no := false
					w.WriteHeader(201)
					_ = json.NewEncoder(w).Encode(plugin.WorkflowPrivateFileStatus{RuntimeExecutionID: id, ExecutionID: item.ExecutionID, Attempt: 1, ScopeDigest: manifest.ScopeDigest, Inputs: states, Outputs: []plugin.WorkflowPrivateFile{}, CleanupPending: &no, Execution: json.RawMessage(`{"status":"pending"}`)})
				case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/private-files/"+id+"/inputs/"):
					uploads.Add(1)
					_, _ = io.Copy(io.Discard, r.Body)
					index, _ := strconv.Atoi(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
					_ = json.NewEncoder(w).Encode(map[string]any{"runtime_execution_id": id, "input_index": index, "state": "ready"})
				case r.Method == "POST" && r.URL.Path == "/api/workflow":
					dispatches.Add(1)
					raw, _ := io.ReadAll(r.Body)
					if strings.Contains(string(raw), "connection_info") {
						t.Error("generic connection leaked")
					}
					if scenario == "execute-unknown" {
						w.WriteHeader(503)
						return
					}
					w.WriteHeader(202)
					_ = json.NewEncoder(w).Encode(map[string]any{"execution_id": id, "status": "running"})
				case saving && r.Method == "GET" && r.URL.Path == "/api/private-files/"+id:
					stored, err := repo.ReadPrivateRuntime(r.Context(), 3, item.ExecutionID)
					if err != nil {
						t.Fatal(err)
					}
					m := stored.Manifest
					states := make([]string, len(m.Inputs))
					for i := range states {
						states[i] = "ready"
					}
					pending := false
					var receipts []plugin.WorkflowPrivateFile
					for _, node := range m.Outputs {
						receipts = append(receipts, plugin.WorkflowPrivateFile{NodeID: node, Size: int64(len(outputBytes)), SHA256: hex.EncodeToString(outputHash[:])})
					}
					_ = json.NewEncoder(w).Encode(plugin.WorkflowPrivateFileStatus{RuntimeExecutionID: id, ExecutionID: m.ExecutionID, Attempt: m.Attempt, ScopeDigest: m.ScopeDigest, Inputs: states, Outputs: receipts, CleanupPending: &pending, Execution: json.RawMessage(`{"status":"success"}`)})
				case saving && r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/private-files/"+id+"/outputs/"):
					w.Header().Set("Content-Type", "application/geopackage+sqlite3")
					_, _ = w.Write(outputBytes)
				case r.Method == "GET" && r.URL.Path == "/api/executions/"+id:
					if scenario == "late-success" {
						statusPolls.Add(1)
						<-r.Context().Done()
						// The client has lost its input observation. A late success
						// attempt cannot become a business preview or another Runtime.
						_ = json.NewEncoder(w).Encode(map[string]any{"execution_id": id, "status": "success", "result": map[string]any{"value": 7}, "logs": []plugin.WorkflowExecutionLog{{Timestamp: "2026-11-17T08:00:00Z", Level: "INFO", Event: "workflow_succeeded"}}})
						close(lateReplyDone)
						return
					}
					out := map[string]any{"execution_id": id, "status": "success", "result": map[string]any{"value": 7}}
					if scenario == "native-failure" {
						out["status"] = "failed"
						out["error_code"] = "EXECUTION_FAILED"
						out["error"] = "private path must not leak"
					}
					if scenario == "parameter-failure" {
						out["status"] = "failed"
						out["error_code"] = "INVALID_PARAMS"
						out["diagnostic"] = map[string]any{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": "operator_input_invalid", "operator": map[string]any{"node_index": 3, "operator_id": "buffer", "parameter": "input_gdf"}}
					}
					event, level := "workflow_succeeded", "INFO"
					if out["status"] == "failed" {
						event, level = "workflow_failed", "ERROR"
					}
					out["logs"] = []plugin.WorkflowExecutionLog{{Timestamp: "2026-11-17T08:00:00Z", Level: level, Event: event}}
					_ = json.NewEncoder(w).Encode(out)
				case r.Method == "GET" && r.URL.Path == "/api/private-files/"+id+"/result":
					var table *plugin.WorkflowTableResult
					if scenario == "table-success" {
						table = &plugin.WorkflowTableResult{SchemaVersion: "addp.workflow.table-result/v1", Columns: []string{"area"}, Rows: []map[string]interface{}{{"area": 42.375}}, RowCount: 1}
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"runtime_execution_id": id, "execution_id": item.ExecutionID, "attempt": 1, "scope_digest": issued.ScopeDigest, "available": table != nil, "result": table})
				case r.Method == "DELETE" && r.URL.Path == "/api/private-files/"+id:
					deletes.Add(1)
					switch cleanupMode.Load() {
					case 1:
						w.WriteHeader(202)
						fmt.Fprint(w, `{"cleanup":"pending"}`)
					case 2:
						w.WriteHeader(202)
						fmt.Fprint(w, `{"cleanup":"pending","error_code":"PRIVATE_FILES_CLEANUP_FAILED"}`)
					case 3:
						w.WriteHeader(503)
					default:
						fmt.Fprint(w, `{"cleanup":"passed"}`)
					}
				default:
					t.Error("unexpected private consumer route", r.Method, r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			t.Cleanup(server.Close)
			u, _ := url.Parse(server.URL)
			port, _ := strconv.Atoi(u.Port())
			f.endpoint = func(context.Context, uint, uint) (plugin.ConnectionInfo, error) {
				return plugin.ConnectionInfo{"host": u.Hostname(), "port": port, "protocol": "http"}, nil
			}
			var claimed execution.TaskExecution
			_ = db.First(&claimed, "execution_id = ?", item.ExecutionID).Error
			if scenario == "child-success" {
				// Only the dispatch adapter is doubled here; real parent provenance is exercised in the IAM PostgreSQL gate.
				claimed.Source = execution.ModuleOrchestrator
				if err := db.Model(&claimed).UpdateColumn("source", claimed.Source).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Execute(t.Context(), &claimed, *lease); err != nil {
				t.Fatal(err)
			}
			if scenario == "late-success" {
				if statusPolls.Load() != 1 || stalledRenewals.Load() == 0 || uploads.Load() != int32(len(issued.Scope.Sources)) {
					t.Fatal("late-success did not reach uploaded/dispatched/blocked-renewal phase", statusPolls.Load(), stalledRenewals.Load(), uploads.Load())
				}
				select {
				case <-lateReplyDone:
				case <-time.After(3 * time.Second):
					t.Fatal("controlled Runtime did not attempt its late success response")
				}
			}
			var done execution.TaskExecution
			if err := db.First(&done, "execution_id = ?", item.ExecutionID).Error; err != nil {
				t.Fatal(err)
			}
			wantStatus := "success"
			if scenario == "late-success" || scenario == "expired-source-window" || strings.Contains(scenario, "failure") || strings.HasSuffix(scenario, "unknown") && scenario != "cleanup-unknown" {
				wantStatus = "failed"
			}
			if scenario == "late-success" || scenario == "expired-source-window" {
				payload, _ := json.Marshal(done.Metadata)
				if strings.Contains(string(payload), "final_result") || strings.Contains(string(payload), `"logs"`) {
					t.Fatal("expired input produced a business preview")
				}
			}
			wantRemote := int32(1)
			if scenario == "expired-source-window" {
				wantRemote = 0
			}
			if done.Status != wantStatus || creates.Load() != wantRemote || deletes.Load() != wantRemote {
				t.Fatal(done.Status, wantStatus, creates.Load(), deletes.Load(), "expected remote operations", wantRemote)
			}
			wantDispatch := int32(1)
			if scenario == "create-unknown" || scenario == "expired-source-window" {
				wantDispatch = 0
			}
			if dispatches.Load() != wantDispatch {
				t.Fatal("remote replay/missing dispatch", dispatches.Load())
			}
			if scenario == "expired-source-window" {
				if _, err := repo.ReadPrivateRuntime(t.Context(), 3, item.ExecutionID); err == nil {
					t.Fatal("expired source observation registered a Runtime")
				}
				if uploads.Load() != 0 || s.PrivateFilesUnstopped(nil) != 0 || protectionEnded != len(issued.Scope.Sources) || done.Metadata["outputs"] != nil || done.Metadata["lineage_facts"] != nil {
					t.Fatal("pre-Runtime expiry left effects, a reservation or a protection gate", uploads.Load(), protectionEnded)
				}
				return
			}
			private, _ := repo.ReadPrivateRuntime(t.Context(), 3, item.ExecutionID)
			if private.RuntimeExecutionID != runtimeID.Load() {
				t.Fatal("UUID replaced")
			}
			if scenario != "create-unknown" && scenario != "execute-unknown" && scenario != "late-success" {
				result, ok := done.Metadata["result"].(map[string]interface{})
				if !ok {
					t.Fatal("private terminal result missing")
				}
				if scenario == "native-failure" || scenario == "parameter-failure" {
					runtimeStatus, ok := result["runtime_status"].(map[string]interface{})
					if !ok || runtimeStatus["status"] != "failed" {
						t.Fatalf("structured Runtime failure was not retained: %#v", result["runtime_status"])
					}
					wantCode := "EXECUTION_FAILED"
					if scenario == "parameter-failure" {
						wantCode = "INVALID_PARAMS"
					}
					if runtimeStatus["error_code"] != wantCode {
						t.Fatalf("wrong Runtime failure code: %#v", runtimeStatus)
					}
				}
				logs, err := plugin.DecodeWorkflowExecutionLogs(result["logs"])
				if err != nil || len(logs) != 1 {
					t.Fatalf("private terminal lost recorded logs: %v", err)
				}
				expected := "workflow_succeeded"
				if scenario == "native-failure" || scenario == "parameter-failure" {
					expected = "workflow_failed"
				}
				if logs[0].Event != expected {
					t.Fatal("private logs belong to another terminal")
				}
			}
			if scenario == "table-success" {
				entry := executor.workflowResults.get(item.ExecutionID, lease.Attempt, 3, *item.ActorPrincipalID)
				if entry == nil || !bytes.Contains(entry.data, []byte("42.375")) || len(entry.sources) != len(private.SourceReads) {
					t.Fatal("private complete table not retained with actual ReadSet")
				}
				for index, source := range entry.sources {
					if !reflect.DeepEqual(source.Target, private.SourceReads[index].ReadSet.Paths[0]) {
						t.Fatal("result used intent instead of actual read proof")
					}
				}
				t.Cleanup(func() { executor.workflowResults.remove(item.ExecutionID, lease.Token) })
				payload, _ := json.Marshal(done.Metadata)
				if bytes.Contains(payload, []byte("42.375")) {
					t.Fatal("professional rows persisted")
				}
			}
			serialized, _ := json.Marshal(done)
			if strings.Contains(string(serialized), private.InputDirectory) || strings.Contains(string(serialized), private.RuntimeExecutionID) || strings.Contains(string(serialized), "private path must not leak") {
				t.Fatal("private facts escaped", string(serialized))
			}
			if len(extra) > 0 {
				if len(publishedFiles) != 2 || publishedFiles[0].OperationID == publishedFiles[1].OperationID {
					t.Fatal("wrong publication attempts", publishedFiles)
				}
				if (resolves == 1) != (scenario == "second-response-unknown" || scenario == "second-late-unknown") {
					t.Fatal("unexpected original-operation resolution", resolves)
				}
				delivery := &fileProductionRuntime{t: t}
				f.productionRuntime = func(uint) client.ProductionGrantRuntime { return delivery }
				f.productionScanner = delivery
				if _, err := s.ContinueProductionAuthorization(t.Context(), time.Now()); err != nil || delivery.calls != 1 {
					t.Fatal("first committed output did not reach continuation", err)
				}
				if scenario == "second-late-unknown" {
					original := publishedFiles[1]
					ref := production.Reference{Owner: "develop", ExecutionID: item.ExecutionID, ResultID: original.OperationID}
					if receipt, err := NewProductionReceiptService(repo).ReadCommittedProduction(t.Context(), 3, ref); err == nil || receipt != nil {
						t.Fatal("unknown publication produced a receipt before recovery")
					}
					if _, err := s.ContinueProductionAuthorization(t.Context(), time.Now()); err != nil || delivery.calls != 1 {
						t.Fatal("unknown publication queued initial authorization", err)
					}
					record, err := repo.ReadPrivatePublication(t.Context(), 3, item.ExecutionID, original.OperationID)
					if err != nil {
						t.Fatal(err)
					}
					restarted := &privateFileWorkflowExecutor{repository: repo, provider: f.provider}
					restarted.publication = func(uint) filePublicationAuthority {
						return publicationRecoveryAuthorityFixture{recover: func(_ context.Context, ea client.IssuedDevelopFileAuthorization, approval string, req plugin.NewFilePublicationRequest) (*client.DevelopFilePublicationRecoveryAccess, error) {
							if ea.Authorization.ID != issued.Authorization.ID || approval != record.ApprovalID || !reflect.DeepEqual(req, original.NewFilePublicationRequest) {
								t.Fatal("recovery did not bind original second approval and operation")
							}
							now := time.Now()
							return &client.DevelopFilePublicationRecoveryAccess{ExpiresAt: now.Add(time.Minute), Engine: &commonModels.Engine{ConnectionInfo: commonModels.ConnectionInfo{"server": "private-target"}}, History: client.DevelopFilePublicationHistory{ReleasedAt: &now, PreparationDigest: record.PreparationDigest}}, nil
						}}
					}
					if err := restarted.recoverPrivatePublications(t.Context()); err != nil {
						t.Fatal(err)
					}
					if err := restarted.recoverPrivatePublications(t.Context()); err != nil || resolves != 2 || len(publishedFiles) != 2 {
						t.Fatal("replayed after recovery", err)
					}
					var recovered execution.TaskExecution
					if err := db.First(&recovered, "execution_id = ?", item.ExecutionID).Error; err != nil || !reflect.DeepEqual(done, recovered) {
						t.Fatal("late result rewrote the failed execution", err)
					}
				}
				if _, err := s.ContinueProductionAuthorization(t.Context(), time.Now()); err != nil {
					t.Fatal(err)
				}
				if _, err := s.ContinueProductionAuthorization(t.Context(), time.Now()); err != nil {
					t.Fatal(err)
				}
				wantDelivered := 2
				if scenario == "second-conflict-failure" {
					wantDelivered = 1
				}
				if delivery.calls != wantDelivered {
					t.Fatal("incorrect number of initial authorization deliveries", delivery.calls)
				}

				for i, file := range publishedFiles {
					ref := production.Reference{Owner: "develop", ExecutionID: item.ExecutionID, ResultID: file.OperationID}
					receipt, err := NewProductionReceiptService(repo).ReadCommittedProduction(t.Context(), 3, ref)
					if i == 1 && scenario == "second-conflict-failure" {
						if err == nil || receipt != nil {
							t.Fatal("conflict produced a receipt")
						}
						continue
					}
					if err != nil || receipt == nil || !reflect.DeepEqual(receipt.Primary, file.Target) {
						t.Fatal("wrong independent production", receipt, err)
					}
					if i == 1 && (receipt.Sources.ReadSet == nil || len(receipt.Sources.ReadSet.Paths) != 1 || receipt.Sources.ReadSet.Paths[0].StringPath() != "sources/B.gpkg") {
						t.Fatal("wrong branch sources", receipt.Sources)
					}
				}
			}
			if saving {
				if done.Metadata["outputs"] == nil || done.Metadata["lineage_facts"] == nil {
					t.Fatal("published output lacks atomic resource and lineage facts")
				}
			} else if done.Metadata["outputs"] != nil || done.Metadata["lineage_facts"] != nil {
				t.Fatal("readonly output acquired business effects")
			}
			if scenario == "parameter-failure" && done.ErrorDetails["code"] != "develop.workflow.invalid_params" {
				t.Fatal("lost original v3 parameter diagnostic", done.ErrorDetails)
			}
			wantUnstopped := 0
			if scenario == "cleanup-running" || scenario == "cleanup-unknown" {
				wantUnstopped = 1
			}
			if s.PrivateFilesUnstopped(map[string]struct{}{item.ExecutionID: {}}) != 0 {
				t.Fatal("same running batch counted twice")
			}
			if s.PrivateFilesUnstopped(nil) != wantUnstopped {
				t.Fatal("incorrect physical capacity", s.PrivateFilesUnstopped(nil))
			}
			if cleanupMode.Load() != 0 {
				if _, err := os.Stat(private.InputDirectory); err != nil {
					t.Fatal("pending directory removed", err)
				}
				// A persisted path from a different instance cannot send cleanup or drop its reservation.
				f.instanceID = "different-instance"
				before := deletes.Load()
				if s.RecoverPrivateFiles(t.Context()) == nil || deletes.Load() != before || s.PrivateFilesUnstopped(nil) != wantUnstopped {
					t.Fatal("unproven cleanup changed effects or prior physical observation", before, deletes.Load(), wantUnstopped, s.PrivateFilesUnstopped(nil))
				}
				f.instanceID = "fixture-instance"
				cleanupMode.Store(0)
				if err := s.RecoverPrivateFiles(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(private.InputDirectory); !os.IsNotExist(err) {
				t.Fatal("original local directory was not removed", err)
			}
			if s.PrivateFilesUnstopped(nil) != 0 || len(f.pending) != 0 {
				t.Fatal("stopped batch retained capacity")
			}
			before := creates.Load()
			_ = s.Execute(t.Context(), &claimed, *lease)
			if creates.Load() != before || dispatches.Load() != wantDispatch {
				t.Fatal("old execution was replayed")
			}
			if protectionBegun != len(issued.Scope.Sources) || protectionEnded != protectionBegun {
				t.Fatal("source protection lifetime not released", protectionBegun, protectionEnded)
			}
		})
	}
}

func TestPrivateFileWorkerClosesSaveAndUsesOriginalDeadline(t *testing.T) {
	for _, scenario := range []string{"save", "expired", "source-rejected", "protection-unavailable", "protected-second-source"} {
		t.Run(scenario, func(t *testing.T) {
			db, repo, item, lease, _, _, base := privateFileWorkerFixture(t, scenario == "save")
			executor := NewDevExecutor(nil, execution.NewTaskExecutionRepository(db), nil, nil, nil, NewSQLEngineService(&config.Config{}, nil, nil), nil, nil)
			s, err := NewExecutionService(executor, repository.NewExecutionRepository(db), repo, "fixture-instance")
			if err != nil {
				t.Fatal(err)
			}
			var protections, released int
			if scenario != "protection-unavailable" {
				s.privateFiles.protectSource = func(_ context.Context, _ uint, _ plugin.EnginePlugin, _ plugin.EngineCatalogPath) (func(), error) {
					protections++
					if scenario == "protected-second-source" && protections == 2 {
						return nil, errors.New("source is protected")
					}
					return func() { released++ }, nil
				}
			}
			var ioCalls atomic.Int32
			s.privateFiles.authority = func(uint) fileSourceAuthority {
				if scenario == "protected-second-source" || scenario == "protection-unavailable" {
					t.Error("protection rejection reached source authorization")
				}
				return fileInputsAuthority(base)
			}
			s.privateFiles.provider = &sourceWindowProvider{open: func(context.Context, plugin.ConnectionInfo, plugin.EngineCatalogPath, plugin.ReadOptions) (io.ReadCloser, error) {
				ioCalls.Add(1)
				return nil, fmt.Errorf("must not open")
			}}
			s.privateFiles.credential = func(context.Context, uint) (string, error) { t.Error("unexpected runtime token"); return "", nil }
			s.privateFiles.endpoint = func(ctx context.Context, tenant, id uint) (plugin.ConnectionInfo, error) {
				if scenario == "expired" && ctx.Err() == nil {
					t.Error("Worker reset original deadline")
				}
				if scenario == "save" || scenario == "protected-second-source" || scenario == "protection-unavailable" {
					t.Error("rejected workflow reached Runtime resolution")
				}
				return plugin.ConnectionInfo{"host": "127.0.0.1", "port": 1, "protocol": "http"}, nil
			}
			var claimed execution.TaskExecution
			_ = db.First(&claimed, "execution_id = ?", item.ExecutionID).Error
			if scenario == "expired" {
				past := time.Now().Add(-601 * time.Second)
				claimed.StartedAt = &past
				_ = db.Model(&claimed).Update("started_at", past).Error
			}
			if scenario == "source-rejected" {
				s.privateFiles.authority = func(uint) fileSourceAuthority {
					return fileSourceAuthorityFunc(func(context.Context, client.IssuedDevelopFileAuthorization, client.DevelopFileSourceAccessRequest) (*client.DevelopFileSourceAccessObservation, error) {
						return nil, fmt.Errorf("read denied")
					})
				}
			}
			if err := s.Execute(t.Context(), &claimed, *lease); err != nil {
				t.Fatal(err)
			}
			if scenario == "protected-second-source" && (protections != 2 || released != 1) {
				t.Fatal("already-open protection read was not released", protections, released)
			}
			if ioCalls.Load() != 0 {
				t.Fatal("bad authorization reached source")
			}
			_ = s.RecoverPrivateFiles(t.Context())
		})
	}
}

func TestPrivateFileWorkerBlockedSourceRetainsOriginalBatchAndCapacity(t *testing.T) {
	db, repo, item, lease, _, _, base := privateFileWorkerFixture(t, false)
	executor := NewDevExecutor(nil, execution.NewTaskExecutionRepository(db), nil, nil, nil, NewSQLEngineService(&config.Config{}, nil, nil), nil, nil)
	s, err := NewExecutionService(executor, repository.NewExecutionRepository(db), repo, "fixture-instance")
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(release) }) }
	defer stop()
	base.ObservedAt = time.Now()
	base.ExpiresAt = time.Now().Add(500 * time.Millisecond)
	f := s.privateFiles
	f.authority = func(uint) fileSourceAuthority { return fileInputsAuthority(base) }
	f.protectSource = func(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error) {
		return func() {}, nil
	}
	f.provider = &sourceWindowProvider{open: func(_ context.Context, _ plugin.ConnectionInfo, p plugin.EngineCatalogPath, _ plugin.ReadOptions) (io.ReadCloser, error) {
		set, _ := plugin.NewQueryReadSet(p)
		return &sourceWindowHandle{Reader: bytes.NewReader(nil), set: set, close: func() error { <-release; return nil }}, nil
	}}
	f.endpoint = func(context.Context, uint, uint) (plugin.ConnectionInfo, error) {
		return plugin.ConnectionInfo{"host": "127.0.0.1", "port": 1, "protocol": "http"}, nil
	}
	f.credential = func(context.Context, uint) (string, error) {
		t.Error("incomplete source reached Runtime")
		return "", fmt.Errorf("forbidden")
	}
	var claimed execution.TaskExecution
	_ = db.First(&claimed, "execution_id = ?", item.ExecutionID).Error
	if err := s.Execute(t.Context(), &claimed, *lease); err != nil {
		t.Fatal(err)
	}
	if s.PrivateFilesUnstopped(nil) != 1 {
		t.Fatal("blocked source released its physical slot")
	}
	original, err := repo.ReadPrivateInputDirectory(t.Context(), 3, item.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReadPrivateRuntime(t.Context(), 3, item.ExecutionID); err == nil {
		t.Fatal("blocked source invented a Runtime")
	}
	if err := s.RecoverPrivateFiles(t.Context()); err == nil || s.PrivateFilesUnstopped(nil) != 1 {
		t.Fatal("blocked source was falsely cleaned")
	}
	f.mu.Lock()
	batch := f.pending[item.ExecutionID].batch
	f.mu.Unlock()
	stop()
	waitSourceStopped(t, batch.sources[0])
	if err := s.RecoverPrivateFiles(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(original.InputDirectory); !os.IsNotExist(err) || s.PrivateFilesUnstopped(nil) != 0 {
		t.Fatal("original stopped batch did not release", err)
	}
	var terminal execution.TaskExecution
	_ = db.First(&terminal, "execution_id = ?", item.ExecutionID).Error
	if terminal.Status != "failed" {
		t.Fatal("late close revived old execution", terminal.Status)
	}
}

func TestPrivateFileRuntimeRequiresCurrentDeclaredProtocol(t *testing.T) {
	for _, version := range []string{"", "addp.workflow.private-files/v1", plugin.WorkflowPrivateFilesAPIV2} {
		t.Run(version, func(t *testing.T) {
			caps := plugin.EngineCapabilities{SchemaVersion: plugin.CapabilitiesSchemaVersion, Compute: &plugin.ComputeCapabilities{Workflow: &plugin.WorkflowCapability{Supported: true, RuntimeAPI: plugin.WorkflowRuntimeAPIAddpV1, PrivateFilesAPI: version}}}
			raw, err := json.Marshal(caps)
			if err != nil {
				t.Fatal(err)
			}
			encoded := commonModels.JSONString(raw)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/system/runtime/engine-descriptors/90" {
					t.Error(r.URL.Path)
				}
				_ = json.NewEncoder(w).Encode(commonModels.EngineRuntimeDescriptor{ID: 90, EngineType: "geopython_workflow", LifecycleState: commonModels.EngineLifecycleActive, ConnectionStatus: commonModels.EngineConnectionOnline, Capabilities: &encoded, RuntimeEndpoint: &commonModels.EngineRuntimeEndpoint{Protocol: "http", Host: "runtime", Port: 8090}})
			}))
			defer server.Close()
			sdk := client.NewSystemServiceClient(server.URL, &sourceWindowTokens{}, server.Client())
			owner := newPrivateFileWorkflowExecutor(nil, &WorkflowEngineService{systemService: sdk}, "instance")
			connection, err := owner.endpoint(t.Context(), 3, 90)
			if version == plugin.WorkflowPrivateFilesAPIV2 {
				if err != nil || connection == nil {
					t.Fatal("declared current protocol rejected", err)
				}
			} else if err == nil || connection != nil {
				t.Fatal("undeclared/retired protocol used")
			}
		})
	}
}
