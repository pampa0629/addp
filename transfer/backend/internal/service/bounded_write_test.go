package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/addp/transfer/internal/executor"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/repository"
	"github.com/google/uuid"
)

func testDecision(ttl time.Duration) client.TransferWriteDecision {
	now := time.Now().UTC()
	return client.TransferWriteDecision{ObservationTag: "test-observation", ObservedAt: now, ExpiresAt: now.Add(ttl), Plan: client.TransferWritePlan{Mode: "append", OriginalDigest: strings.Repeat("a", 64), Boundary: strings.Repeat("b", 64), Grants: map[string]string{"insert": "grant-id"}}}
}

func TestTransferWriteCancellation(t *testing.T) {
	for _, reason := range []string{"heartbeat", "expiry", "changed", "precommit"} {
		t.Run(reason, func(t *testing.T) {
			owner, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls atomic.Int32
			denied := errors.New("revoked")
			interval := time.Second
			if reason == "heartbeat" {
				interval = 20 * time.Millisecond
			}
			ctx, stop, err := watchTransferWrites(WithBoundedStop(owner, cancel), client.TransferTableWriteRequest{}, func(ctx context.Context, req client.TransferTableWriteRequest) (client.TransferWriteDecision, error) {
				d := testDecision(time.Minute)
				if reason == "expiry" {
					d.ExpiresAt = d.ObservedAt.Add(80 * time.Millisecond)
				}
				if calls.Add(1) == 1 {
					return d, nil
				}
				if req.Original == nil {
					t.Error("renewal without original plan")
				}
				if reason == "changed" {
					d.Plan.Grants["insert"] = "other"
					return d, nil
				}
				return client.TransferWriteDecision{}, denied
			}, interval)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			if reason == "changed" || reason == "precommit" {
				if err := plugin.CheckBoundedWrite(ctx); err == nil {
					t.Fatal("continued on revoked or changed grant")
				}
			}
			select {
			case <-owner.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("lease renewal owner still running")
			}
			if ctx.Err() == nil {
				t.Fatal("in-flight request still live")
			}
			before := calls.Load()
			if plugin.CheckBoundedWrite(ctx) == nil || calls.Load() != before {
				t.Fatal("reopened cancelled attempt")
			}
			if reason == "expiry" && before != 1 {
				t.Fatal("renewed past expiry")
			}
		})
	}
}

func TestTransferTableWriteBinding(t *testing.T) {
	for _, test := range []struct{ kind, term string }{{"postgresql", "schema"}, {"mysql", "database"}} {
		t.Run(test.kind, func(t *testing.T) {
			lease := execution.Lease{ExecutionID: uuid.NewString(), TenantID: 7, Attempt: 1, Token: uuid.NewString()}
			record := &execution.TaskExecution{TenantID: 7, ExecutionID: lease.ExecutionID, Attempt: 1}
			path := plugin.TabularItemPath(5, test.term, "sales", "orders")
			spec := planner.TableExportTaskSpec{Target: planner.EndpointSpec{Representation: "native", Name: "orders", ParentLocator: "addp://engine/5/path/sales?type=" + test.term}}
			var n atomic.Int32
			server := authtest.NewExecutionServiceServer(t, "7", "addp-transfer", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/system/runtime/engine-descriptors/5":
					json.NewEncoder(w).Encode(models.EngineRuntimeDescriptor{ID: 5, Version: 8, EngineType: test.kind})
				case "/api/v1/system/engine-access/write-checks/transfer-table":
					var got client.TransferTableWriteRequest
					if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&got) != nil || got.ExecutionID != lease.ExecutionID || got.LeaseToken != lease.Token || got.Attempt != 1 || !reflect.DeepEqual(got.Target, path) || got.EngineVersion != 8 {
						t.Error("wrong binding")
					}
					k := n.Add(1)
					if (k > 1) != (got.Original != nil) {
						t.Error("original decision not pinned")
					}
					if k > 2 {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					json.NewEncoder(w).Encode(testDecision(time.Minute))
				default:
					t.Error("unapproved credential fetch", r.URL.Path)
					w.WriteHeader(403)
				}
			}), "addp_at_role_service")
			defer server.Close()
			s := ExecutionEngineService{systemRuntime: client.NewSystemServiceClient(server.URL, roleTestTokens{}, server.Client())}
			ctx, stop, err := s.authorizeBoundedTarget(execution.ContextWithLease(t.Context(), lease), record, spec)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			target := executor.TableTargetPlan{Kind: executor.TableEndpointNative, Path: path, EngineVersion: 8}
			if err := matchWritePlan(ctx, test.kind, target, false); err != nil {
				t.Fatal(err)
			}
			target.TableWrite.Method = "unexpected"
			if matchWritePlan(ctx, test.kind, target, false) == nil {
				t.Fatal("unsupported method passed preflight")
			}
			target.TableWrite.Method = ""
			target.DeleteBeforeWrite = true
			if matchWritePlan(ctx, test.kind, target, false) == nil {
				t.Fatal("append allowed drop")
			}
			if err := plugin.CheckBoundedWrite(ctx); err == nil || ctx.Err() == nil || n.Load() != 3 {
				t.Fatal("denial ignored or repeated", err)
			}
		})
	}
}

func TestOrchestratedTableTarget(t *testing.T) {
	spec, err := planner.ParseTableExportTaskSpec(validOverridableTargetTransferTaskConfig(), 1)
	if err != nil {
		t.Fatal(err)
	}
	parent := uuid.NewString()
	run := &execution.TaskExecution{Source: execution.ModuleOrchestrator, ParentExecutionID: &parent}
	ctx := plugin.WithBoundedWrite(t.Context(), &plugin.BoundedWrite{Mode: "existing"})
	same, err := planner.NativeTableTargetLocator(spec)
	if err != nil {
		t.Fatal(err)
	}
	other := "addp://engine/3/path/public/other?type=table"
	for _, tc := range []struct{ target, engine string }{{"", "2"}, {same, "2"}, {other, "3"}} {
		target := tc.target
		frozen := spec
		if target != "" {
			frozen, err = planner.ResolveTargetOverride(spec, target)
			if err != nil {
				t.Fatal(err)
			}
			run.Metadata = models.JSONMap{"execution_inputs": map[string]any{"target_locator": target}}
		}
		got, scoped, err := orchestratedTableTarget(ctx, run, frozen)
		if err != nil || !scoped || got != target {
			t.Fatalf("target %q: got %q, scoped=%t, err=%v", target, got, scoped, err)
		}
		scopes, err := roleTransferAccesses(frozen)
		if err != nil || len(scopes) != 2 || scopes[0].EngineID != "1" || scopes[1].EngineID != tc.engine {
			t.Fatalf("wrong frozen scopes: %+v %v", scopes, err)
		}
	}
	if _, _, err := orchestratedTableTarget(ctx, run, spec); err == nil {
		t.Fatal("accepted a different frozen target")
	}
	run.Metadata = nil
	run.ParentExecutionID = nil
	if _, _, err := orchestratedTableTarget(ctx, run, spec); err == nil {
		t.Fatal("accepted missing parent")
	}
	run.Source = execution.ModuleTransfer
	if _, scoped, err := orchestratedTableTarget(ctx, run, spec); err != nil || scoped {
		t.Fatal("changed ordinary execution", err)
	}
}

func TestBoundedClaimRequiresExplicitTaskDenial(t *testing.T) {
	for _, test := range []struct {
		status int
		code   string
		denied bool
	}{
		{403, client.TransferClaimDeniedCode, true}, {403, "", false}, {429, client.TransferClaimDeniedCode, false}, {503, "", false}, {401, "", false}, {200, "", false},
	} {
		var calls atomic.Int32
		server := authtest.NewExecutionServiceServer(t, "7", "addp-transfer", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/system/runtime/engine-descriptors/2":
				json.NewEncoder(w).Encode(models.EngineRuntimeDescriptor{ID: 2, EngineType: "postgresql", Version: 3})
			case "/api/v1/system/engine-access/write-checks/transfer-table":
				calls.Add(1)
				var got client.TransferTableWriteRequest
				if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&got) != nil || !got.Preflight || got.ExecutionID != "pending" || got.Original != nil || got.LeaseToken != "" || got.Attempt != 0 || got.EngineVersion != 3 {
					t.Error("wrong preflight")
				}
				w.WriteHeader(test.status)
				if test.status != 200 {
					json.NewEncoder(w).Encode(map[string]string{"error_code": test.code})
					return
				}
				now := time.Now()
				json.NewEncoder(w).Encode(client.TransferWriteDecision{ObservedAt: now, ExpiresAt: now.Add(10 * time.Second)})
			default:
				t.Error("unexpected credential or data request", r.URL.Path)
			}
		}), "addp_at_role_service")
		s := ExecutionEngineService{systemRuntime: client.NewSystemServiceClient(server.URL, roleTestTokens{}, server.Client())}
		run := &execution.TaskExecution{ExecutionID: "pending", Source: "transfer", TenantID: 7, SourceTaskID: execution.NewSourceTaskIDFromUint(1), TriggerType: "manual", ExecutionConfig: validOverridableTargetTransferTaskConfig()}
		until, err := s.CheckBoundedClaim(t.Context(), run)
		server.Close()
		if calls.Load() != 1 || errors.Is(err, repository.ErrBoundedClaimDenied) != test.denied || (err == nil) != (test.status == 200) || (until != nil) != (test.status == 200) {
			t.Fatalf("status %d code %q calls %d err %v", test.status, test.code, calls.Load(), err)
		}
	}
}

func TestBoundedRenewalNeedsLiveOriginalGrant(t *testing.T) {
	owner, cancel := context.WithCancel(t.Context())
	defer cancel()
	gate, renew := WithBoundedRenewal(owner, &execution.TaskExecution{}, true)
	if _, ok := renew(); ok {
		t.Fatal("renewed before initial authorization")
	}
	var calls atomic.Int32
	ctx, stop, err := watchTransferWrites(WithBoundedStop(gate, cancel), client.TransferTableWriteRequest{}, func(ctx context.Context, req client.TransferTableWriteRequest) (client.TransferWriteDecision, error) {
		n := calls.Add(1)
		if n > 1 && (req.Original == nil || req.Original.Grants["insert"] != "grant-id" || req.ObservationTag != "test-observation") {
			t.Error("renewal switched grant")
		}
		result := testDecision(30 * time.Second)
		if n > 2 {
			result.Plan.Grants["insert"] = "different"
		}
		return result, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	until, live := renew()
	_, changed := renew()
	_, stopped := renew()
	if !live || until == nil || changed || ctx.Err() == nil || owner.Err() == nil || stopped || calls.Load() != 3 {
		t.Fatal("renewal did not stop with original grant")
	}
}

func TestOrchestratedRenewalBindsRunningDecision(t *testing.T) {
	parent := uuid.NewString()
	run := &execution.TaskExecution{ExecutionID: uuid.NewString(), Module: execution.ModuleTransfer, TaskType: execution.TaskTypeSync, Source: execution.ModuleOrchestrator, ParentExecutionID: &parent, SourceTaskID: execution.NewSourceTaskIDFromUint(1), TenantID: 7, Attempt: 1, ExecutionConfig: validOverridableTargetTransferTaskConfig()}
	for _, kind := range []string{"postgresql", "mysql", "other"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32
			lease := execution.Lease{TenantID: 7, ExecutionID: run.ExecutionID, Attempt: 1, Token: uuid.NewString()}
			deadline := time.Now().UTC().Add(20 * time.Second).Truncate(time.Microsecond)
			server := authtest.NewExecutionServiceServer(t, "7", "addp-transfer", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/system/runtime/engine-descriptors/2":
					json.NewEncoder(w).Encode(models.EngineRuntimeDescriptor{ID: 2, EngineType: kind, Version: 3})
				case "/api/v1/system/engine-access/write-checks/transfer-table":
					n := calls.Add(1)
					var req client.TransferTableWriteRequest
					if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Preflight || req.Attempt != 1 || req.ExecutionID != lease.ExecutionID || req.LeaseToken != lease.Token || (n == 1) != (req.Original == nil) {
						t.Error("wrong child binding")
					}
					if n > 1 && (req.Original == nil || req.Original.Grants["insert"] != "grant-id" || req.ObservationTag != "test-observation") {
						t.Error("lost original grant")
					}
					if n == 3 {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					result := testDecision(30 * time.Second)
					if n == 2 {
						result.ExpiresAt = deadline
					}
					json.NewEncoder(w).Encode(result)
				default:
					t.Error("unexpected request", r.URL.Path)
				}
			}), "addp_at_role_service")
			defer server.Close()
			s := ExecutionEngineService{systemRuntime: client.NewSystemServiceClient(server.URL, roleTestTokens{}, server.Client())}
			if until, err := s.CheckBoundedClaim(t.Context(), run); until != nil || err != nil || calls.Load() != 0 {
				t.Fatal("unexpected child preflight", err)
			}
			owner, cancel := context.WithCancel(execution.ContextWithLease(t.Context(), lease))
			defer cancel()
			gate, renew := WithBoundedRenewal(owner, run, false)
			if renew == nil {
				t.Fatal("child missing renewal check")
			}
			if _, ok := renew(); ok {
				t.Fatal("renewed before initial check")
			}
			spec, err := planner.ParseTableExportTaskSpec(run.ExecutionConfig, 1)
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop, err := s.authorizeBoundedTarget(WithBoundedStop(gate, cancel), run, spec)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			until, ok := renew()
			if kind == "other" {
				if !ok || until != nil || calls.Load() != 0 {
					t.Fatal("unrelated engine changed")
				}
				return
			}
			if !ok || until == nil || !until.Equal(deadline) || calls.Load() != 2 {
				t.Fatal("heartbeat lost current decision deadline")
			}
			if _, ok := renew(); ok || owner.Err() == nil || ctx.Err() == nil || calls.Load() != 3 {
				t.Fatal("child did not stop on denial")
			}
		})
	}
	run.ExecutionConfig["replay"] = map[string]any{}
	if _, check := WithBoundedRenewal(t.Context(), run, false); check != nil {
		t.Fatal("replay gated as child")
	}
}
