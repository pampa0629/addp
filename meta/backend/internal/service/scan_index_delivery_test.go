package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scantask"
)

func indexTestClient(t *testing.T, handler http.HandlerFunc) *client.ManagerContentClient {
	t.Helper()
	manager := httptest.NewServer(handler)
	t.Cleanup(manager.Close)
	return client.NewManagerContentClient(manager.URL, client.ServiceTokenProviderFunc(func(_ context.Context, tenant uint) (string, error) {
		if tenant != 70 {
			t.Errorf("wrong tenant %d", tenant)
		}
		return "fixture", nil
	}), manager.Client())
}

func TestScanIndexDeliveryTerminalStatus(t *testing.T) {
	provider := &rescanObjectCatalog{keys: []string{"private.txt"}}
	previous, err := plugin.Get(provider.Type())
	if err != nil {
		t.Fatal(err)
	}
	plugin.Register(provider)
	t.Cleanup(func() { plugin.Register(previous) })
	db := metatest.OpenMetadataDB(t)
	createTaskExecutionTable(t, db)
	tree := newResourceTreeTestServiceWithDB(t, db, 70, 90)
	svc := NewScanExecutionService(db, nil, tree.engineService, nil)
	for _, tc := range []struct {
		depth, failKind string
		status          int
	}{
		{"basic", client.ManagerContentPayloadTechnicalMetadata, http.StatusServiceUnavailable},
		{"deep", client.ManagerContentPayloadExtractedContent, http.StatusAccepted},
		{"deep", "", http.StatusNoContent},
	} {
		t.Run(tc.depth+"/"+tc.failKind, func(t *testing.T) {
			var rejected atomic.Int32
			svc.scanService.SetContentIndexClient(indexTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				var batch client.ManagerContentBatch
				if err := json.NewDecoder(r.Body).Decode(&batch); err != nil || len(batch.Documents) != 1 {
					t.Errorf("bad batch: %v", err)
					w.WriteHeader(400)
					return
				}
				if batch.Documents[0].PayloadKind == tc.failKind {
					rejected.Add(1)
					http.Error(w, "private response body", tc.status)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			ctx := t.Context()
			now := time.Now()
			job := scantask.NewManualExecution(70, 1, 90, 0, "object", nil, []string{"bucket"}, nil, tc.depth, true, "manager", now)
			job.ExecutionConfig["engine_type"] = "s3"
			if err := db.Create(job).Error; err != nil {
				t.Fatal(err)
			}
			run, lease, err := svc.ClaimNextBoundedExecution(ctx, "index-worker", now, time.Minute)
			if err != nil || lease == nil || run.ExecutionID != job.ExecutionID {
				t.Fatalf("claim: %v", err)
			}
			svc.BindBoundedLease(run.ExecutionID, *lease)
			defer svc.UnbindBoundedLease(*lease)
			scanErr := svc.ExecuteScanRun(ctx, run.ExecutionID)
			stored, err := svc.GetExecution(ctx, run.ExecutionID, 70)
			if err != nil {
				t.Fatal(err)
			}
			if tc.failKind == "" {
				if scanErr != nil || stored.Status != "success" || len(stored.ErrorDetails) > 0 {
					t.Fatalf("confirmed run: %v %v", scanErr, stored.Status)
				}
				return
			}
			var failure *scantask.IndexDeliveryError
			if !errors.As(scanErr, &failure) || stored.Status != "failed" || rejected.Load() != 1 {
				t.Fatalf("run: %v %v, rejected=%d", scanErr, stored.Status, rejected.Load())
			}
			var item models.MetaItem
			if err := db.Where("tenant_id=? AND engine_id=? AND full_name=?", 70, 90, "bucket/private.txt").Take(&item).Error; err != nil {
				t.Fatal(err)
			}
			dto := models.NewScanExecutionResponse(stored)
			diagnostic, ok := dto.ErrorDetails["diagnostic"].(*execution.FailureDiagnostic)
			if !ok || diagnostic.Reason != "scan_index_unconfirmed" || diagnostic.Stage != "result" || dto.ErrorDetails["code"] != "meta.scan.index_unconfirmed" || dto.Metadata["items_scanned"] != float64(1) {
				t.Fatalf("missing safe diagnostic or scan counts: %+v %+v", dto.ErrorDetails, dto.Metadata)
			}
			key := "unconfirmed_metadata_documents"
			if tc.depth == "deep" {
				key = "unconfirmed_content_documents"
			}
			b, _ := json.Marshal(stored.ErrorDetails)
			if stored.ErrorDetails[key] != float64(1) || strings.Contains(string(b), "private") {
				t.Fatalf("unexpected error details: %s", b)
			}
		})
	}
}

func TestScanIndexDeliveryConcurrentBatches(t *testing.T) {
	indexer := NewIndexerService(indexTestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }), slog.New(slog.NewTextHandler(io.Discard, nil)))
	delivery := &scanIndexDelivery{executionID: "first"}
	ctx := context.WithValue(t.Context(), indexDeliveryKey{}, delivery)
	engine := &commonmodels.Engine{ID: 9, EngineType: "nfs"}
	a, b := &models.MetaItem{ItemType: "file", Name: "a", FullName: "a", Fingerprint: "a"}, &models.MetaItem{ItemType: "file", Name: "b", FullName: "b", Fingerprint: "b"}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			indexer.IndexTechnicalMetadata(ctx, engine, 70, nil, a, b)
			indexer.IndexCatalogContent(ctx, engine, 70, a, "", false)
		}()
	}
	wg.Wait()
	var got *scantask.IndexDeliveryError
	if !errors.As(delivery.result(nil), &got) || got.MetadataDocuments != 16 || got.ContentDocuments != 8 {
		t.Fatalf("unexpected counts: %+v", got)
	}
	if delivery.result(context.Canceled) != context.Canceled || (&scanIndexDelivery{}).result(nil) != nil {
		t.Fatal("index errors masked cancellation or leaked to another attempt")
	}
}
