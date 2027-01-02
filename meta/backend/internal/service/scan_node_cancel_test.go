package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanresource"
	"github.com/addp/meta/internal/scantask"
	"gorm.io/gorm"
)

func TestNodeCancellation(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	createTaskExecutionTable(t, db)
	exerciseNodeCancellation(t, db)
}

func exerciseNodeCancellation(t *testing.T, db *gorm.DB) {
	for _, mode := range []string{"pending", "running", "managed"} {
		t.Run("node_"+mode, func(t *testing.T) {
			ctx := WithScanRefreshCredential(withMetaTestUserOrigin(t.Context(), 7, 33), "current-user")
			depth := "basic"
			if mode == "running" {
				depth = "deep"
			}
			run := scantask.NewManualExecution(7, 33, 9, 0, "filesystem", nil, []string{"3d"}, nil, depth, true, "manager", time.Now())
			if err := execution.ApplyUserOrigin(ctx, run); err != nil {
				t.Fatal(err)
			}
			run.ExecutionConfig["engine_type"] = "nfs"
			run.ExecutionConfig["engine_version"] = "3"
			target := plugin.FileDirectoryPath(9, "3d")
			actor := ScanCancellationActor{PrincipalID: *run.ActorPrincipalID, MembershipID: run.ActorTenantMembershipID, AuthorizationVersion: *run.IssuedAuthorizationVersion}
			frozen := authorization.MetadataRefreshScope{TenantID: 7, EngineVersion: "3", Query: authorization.MetadataRefreshQuery{Kind: "node", Target: target}, Operator: authorization.SharingFulfillmentOperator{PrincipalID: actor.PrincipalID, MembershipID: *actor.MembershipID, AuthorizationVersion: actor.AuthorizationVersion}, ObservedAt: time.Now(), Ranges: []authorization.MetadataRefreshRange{{Node: &authorization.SourceNodeScope{Target: target, Recursive: true}}}}
			if err := freezeManualRefreshScope(run, &frozen); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(run).Error; err != nil {
				t.Fatal(err)
			}
			svc := NewScanExecutionService(db, nil, nil, nil)
			live := frozen
			var denied error
			svc.SetMetadataRefreshScopeClient(refreshScopeClientFunc(func(_ context.Context, token string, q authorization.MetadataRefreshQuery) (*authorization.MetadataRefreshScope, error) {
				if token != "current-user" || !reflect.DeepEqual(q, frozen.Query) {
					t.Fatal("did not recheck original directory with current credential")
				}
				return &live, denied
			}))
			other := actor
			other.PrincipalID++
			reject := func(a ScanCancellationActor) {
				t.Helper()
				if _, err := svc.CancelOwnNodeScan(ctx, 7, run.ExecutionID, a); !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatalf("invalid cancellation: %v", err)
				}
			}
			reject(other)
			wrongMember := actor
			m := *actor.MembershipID + 1
			wrongMember.MembershipID = &m
			reject(wrongMember)
			if _, err := svc.CancelOwnNodeScan(ctx, 8, run.ExecutionID, actor); !errors.Is(err, commonapi.ErrNotFound) {
				t.Fatal(err)
			}
			denied = commonapi.ErrForbidden
			reject(actor)
			denied = nil
			live.EngineVersion = "4"
			reject(actor)
			live = frozen
			live.Ranges = []authorization.MetadataRefreshRange{{Node: &authorization.SourceNodeScope{Target: target}}}
			reject(actor)
			live = frozen
			live.Operator.AuthorizationVersion++
			reject(actor)
			live = frozen
			if _, err := svc.CancelManagedScan(ctx, 7, run.ExecutionID, other, func(context.Context, uint) error { return commonapi.ErrForbidden }); !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatal(err)
			}
			if err := svc.checkScanCancellation(ctx, 7, run.ExecutionID); err != nil {
				t.Fatal("denial changed execution", err)
			}
			if mode == "managed" {
				result, err := svc.CancelManagedScan(ctx, 7, run.ExecutionID, other, func(_ context.Context, id uint) error {
					if id != 9 {
						t.Fatal("wrong engine")
					}
					return nil
				})
				if err != nil || result.Status != "cancelled" {
					t.Fatalf("managed cancel %v %v", result, err)
				}
				return
			}
			var readCtx context.Context
			if mode == "running" {
				claimed, lease, err := svc.ClaimNextBoundedExecution(ctx, "node-fixture", time.Now(), time.Minute)
				if err != nil || claimed == nil || claimed.ExecutionID != run.ExecutionID {
					t.Fatalf("claim %v %v", claimed, err)
				}
				run = claimed
				svc.BindBoundedLease(run.ExecutionID, *lease)
				defer svc.UnbindBoundedLease(*lease)
				svc.SetCollectionAuthorizationClient(collectionClientFunc(func(_ context.Context, _ uint, r execution.MetaCollectionAccessRequest) (*execution.MetaCollectionAccessObservation, error) {
					return &execution.MetaCollectionAccessObservation{ExecutionID: r.ExecutionID, ExecutionPlanDigest: r.ExecutionPlanDigest, ObservedAt: time.Now()}, nil
				}))
				readCtx, err = svc.bindCollectionRead(ctx, run, *lease)
				if err != nil {
					t.Fatal(err)
				}
			}
			accepted, err := svc.CancelOwnNodeScan(ctx, 7, run.ExecutionID, actor)
			if err != nil {
				t.Fatal(err)
			}
			dto := models.NewScanExecutionResponse(accepted)
			b, _ := json.Marshal(dto)
			if !dto.ScanContext.NodeRefresh || !dto.ScanContext.CancellationRequested || strings.Contains(string(b), "refresh_scope") || strings.Contains(string(b), "user_requested") {
				t.Fatalf("projection %s", b)
			}
			if mode == "running" {
				if accepted.Status != "running" || accepted.CompletedAt != nil {
					t.Fatal("premature terminal")
				}
				svc.UpdateExecutionProgress(run.ExecutionID, 7, map[string]any{"progress": 37})
				if err := scanresource.CheckScanContinuation(readCtx); !errors.Is(err, errScanCancellationRequested) {
					t.Fatal("worker did not stop", err)
				}
				if err := svc.completeBoundedExecution(ctx, run, "failed", time.Now(), scantask.FailedExecutionFields(nil, "filesystem", errScanCancellationRequested)); err != nil {
					t.Fatal(err)
				}
			} else if accepted.Attempt != 0 || accepted.StartedAt != nil {
				t.Fatal("claimed cancelled pending execution")
			}
			final, err := svc.CancelOwnNodeScan(ctx, 7, run.ExecutionID, actor)
			if err != nil || final.Status != "cancelled" || final.CompletedAt == nil || len(final.ErrorDetails) != 0 || mode == "running" && final.Progress != 37 {
				t.Fatalf("final result %+v %v", final, err)
			}
		})
	}
}
