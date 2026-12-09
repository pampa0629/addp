package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts/factstest"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scantask"
)

type refreshScopeClientFunc func(context.Context, string, authorization.MetadataRefreshQuery) (*authorization.MetadataRefreshScope, error)

func (f refreshScopeClientFunc) GetMetadataRefreshScope(ctx context.Context, token string, q authorization.MetadataRefreshQuery) (*authorization.MetadataRefreshScope, error) {
	return f(ctx, token, q)
}

func TestRefreshPlanProjectionBindsFrozenHumanAndCompleteRange(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	createTaskExecutionTable(t, db)
	binding := factstest.Binding(plugin.TabularItemPath(9, "schema", "public", "people"))
	ctx := withMetaTestUserOrigin(t.Context(), 7, 33)
	run := scantask.NewManualExecution(7, 33, 9, 0, "postgresql", nil, nil, nil, "basic", true, "manager", time.Now())
	if err := execution.ApplyUserOrigin(ctx, run); err != nil {
		t.Fatal(err)
	}
	run.ExecutionConfig["engine_type"] = "postgresql"
	run.ExecutionConfig["engine_version"] = "3"
	scope := &authorization.MetadataRefreshScope{TenantID: 7, EngineVersion: "3", Query: authorization.MetadataRefreshQuery{Kind: "node", Target: plugin.TabularNamespacePath(9, "schema", "public")}, Operator: authorization.SharingFulfillmentOperator{PrincipalID: *run.ActorPrincipalID, MembershipID: *run.ActorTenantMembershipID, AuthorizationVersion: *run.IssuedAuthorizationVersion}, ObservedAt: time.Now(), Ranges: []authorization.MetadataRefreshRange{{Item: &binding}}}
	if err := freezeManualRefreshScope(run, scope); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(run).Error; err != nil {
		t.Fatal(err)
	}
	service := NewScanExecutionService(db, nil, nil, nil)
	facts, err := service.GetScanPlanFacts(t.Context(), 7, run.ExecutionID)
	if err != nil || facts.RefreshScope == nil || facts.SourceScope != nil || facts.Validate() != nil {
		t.Fatalf("frozen facts=%+v err=%v", facts, err)
	}
	// A creator/source field cannot replace the authenticated immutable origin.
	if err := db.Model(run).Update("actor_principal_id", int64(34)).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetScanPlanFacts(t.Context(), 7, run.ExecutionID); err == nil {
		t.Fatal("wrong actor was accepted")
	}
}

func TestRefreshRangeDedupKeepsNonrecursiveChildAndIndependentSources(t *testing.T) {
	parent := authorization.SourceNodeScope{Target: plugin.FileDirectoryPath(9, "data")}
	child := authorization.SourceNodeScope{Target: plugin.FileDirectoryPath(9, "data/child"), Recursive: true}
	input := []authorization.MetadataRefreshRange{{Node: &parent}, {Node: &child}}
	if got := minimalRefreshRanges(input); len(got) != 2 {
		t.Fatal("nonrecursive parent swallowed child scope")
	}
	parent.Recursive = true
	if got := minimalRefreshRanges(input); len(got) != 1 || got[0].Node != &parent {
		t.Fatal("recursive subtree was read twice")
	}
	if len(input) != 2 {
		t.Fatal("dedup changed original Grant sources")
	}
}

func TestManualMinIOExplicitSelectorsRequestManagedScope(t *testing.T) {
	ctx := WithScanRefreshCredential(withMetaTestUserOrigin(t.Context(), 7, 33), "ordinary-user")
	run := scantask.NewManualExecution(7, 33, 9, 0, "object_storage", nil, []string{"business/las/"}, nil, "basic", false, "meta", time.Now())
	if err := execution.ApplyUserOrigin(ctx, run); err != nil {
		t.Fatal(err)
	}
	resource := &commonmodels.Engine{ID: 9, EngineType: "minio", Version: 3}
	root := plugin.ObjectRootPath(resource.ID)
	scope := scanflow.Scope{Source: "meta", CatalogPaths: []string{"business/las/"}}
	want := authorization.MetadataRefreshQuery{Kind: "engine", Target: root}
	service := NewScanExecutionService(nil, nil, nil, nil)
	calls := 0
	service.SetMetadataRefreshScopeClient(refreshScopeClientFunc(func(_ context.Context, credential string, query authorization.MetadataRefreshQuery) (*authorization.MetadataRefreshScope, error) {
		calls++
		if credential != "ordinary-user" || !reflect.DeepEqual(query, want) {
			t.Fatalf("credential=%q query=%+v", credential, query)
		}
		return &authorization.MetadataRefreshScope{
			TenantID: 7, EngineVersion: "3", Query: want, ObservedAt: time.Now(),
			Operator: authorization.SharingFulfillmentOperator{PrincipalID: *run.ActorPrincipalID, MembershipID: *run.ActorTenantMembershipID, AuthorizationVersion: *run.IssuedAuthorizationVersion},
			Ranges:   []authorization.MetadataRefreshRange{{Node: &authorization.SourceNodeScope{Target: root, Recursive: true}}},
		}, nil
	}))
	req := &models.ScanRequest{EngineID: 9, CatalogPaths: scope.CatalogPaths}
	if observed, err := service.prepareManualRefreshScope(ctx, run, resource, req, scope); err != nil || observed == nil {
		t.Fatalf("scope=%+v error=%v", observed, err)
	}
	scope.Source = "console"
	if observed, err := service.prepareManualRefreshScope(ctx, run, resource, req, scope); err != nil || observed != nil || calls != 1 {
		t.Fatalf("registration scope=%+v calls=%d error=%v", observed, calls, err)
	}

	for _, target := range []string{
		"addp://engine/9/path/business/las?type=prefix",
		"addp://engine/9/path/business/las/well.las?type=object",
	} {
		t.Run(target, func(t *testing.T) {
			scope := scanflow.Scope{Source: "meta", Targets: []string{target}}
			req := &models.ScanRequest{EngineID: 9, Targets: scope.Targets}
			before := calls
			if observed, err := service.prepareManualRefreshScope(ctx, run, resource, req, scope); err != nil || observed == nil || calls != before+1 {
				t.Fatalf("picker scope=%+v error=%v calls=%d", observed, err, calls-before)
			}
			scope.Source = "manager"
			if observed, err := service.prepareManualRefreshScope(ctx, run, resource, req, scope); err != nil || observed != nil || calls != before+1 {
				t.Fatalf("manager scope=%+v error=%v calls=%d", observed, err, calls-before)
			}
		})
	}
	t.Run("directory node", func(t *testing.T) {
		request := models.ScanRequest{EngineID: 9, NodeID: 12}
		resolved := scanflow.Scope{Source: "meta", Mode: scanflow.ModeNode, CatalogPaths: []string{"business/las/"}}
		before := calls
		if observed, err := service.prepareManualRefreshScope(ctx, run, resource, &request, resolved); err != nil || observed == nil || calls != before+1 {
			t.Fatalf("directory scope=%+v error=%v calls=%d", observed, err, calls-before)
		}
		root := resolved
		root.CatalogPaths = nil
		if observed, err := service.prepareManualRefreshScope(ctx, run, resource, &request, root); !errors.Is(err, commonapi.ErrBadRequest) || observed != nil || calls != before+1 {
			t.Fatalf("root scope=%+v error=%v calls=%d", observed, err, calls-before)
		}
		// An explicit path cannot turn the node refresh into a sibling scan.
		request.CatalogPaths = []string{"business/las-sibling/"}
		resolved.CatalogPaths = append(resolved.CatalogPaths, request.CatalogPaths...)
		if observed, err := service.prepareManualRefreshScope(ctx, run, resource, &request, resolved); !errors.Is(err, commonapi.ErrBadRequest) || observed != nil || calls != before+1 {
			t.Fatalf("mixed scope=%+v error=%v calls=%d", observed, err, calls-before)
		}
	})
	targets := []string{"addp://engine/9/path/business/las/well.las?type=object"}
	service.SetMetadataRefreshScopeClient(refreshScopeClientFunc(func(context.Context, string, authorization.MetadataRefreshQuery) (*authorization.MetadataRefreshScope, error) {
		return nil, commonapi.ErrForbidden
	}))
	if observed, err := service.prepareManualRefreshScope(ctx, run, resource, &models.ScanRequest{EngineID: 9, Targets: targets}, scanflow.Scope{Source: "meta", Targets: targets}); !errors.Is(err, commonapi.ErrForbidden) || observed != nil {
		t.Fatalf("denied picker scope=%+v error=%v", observed, err)
	}
	if observed, err := service.prepareManualRefreshScope(ctx, run, resource, &models.ScanRequest{EngineID: 9, NodeID: 12}, scanflow.Scope{Source: "meta", Mode: scanflow.ModeNode, CatalogPaths: []string{"business/las/"}}); !errors.Is(err, commonapi.ErrForbidden) || observed != nil {
		t.Fatalf("denied directory scope=%+v error=%v", observed, err)
	}
}
