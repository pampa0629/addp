package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/addp/common/dataprotection"
	platformsearch "github.com/addp/common/infra/search"
	"github.com/alicebob/miniredis/v2"
	miniserver "github.com/alicebob/miniredis/v2/server"
	"github.com/redis/go-redis/v9"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/manager/internal/config"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/testfixture"
	"github.com/meilisearch/meilisearch-go"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func contentDeliveryServiceFixture(t *testing.T, handler http.Handler) (*HybridSearchService, *gorm.DB) {
	t.Helper()
	svc, db, _ := contentDeliveryEndpointFixture(t, handler)
	return svc, db
}

func contentDeliveryEndpointFixture(t *testing.T, handler http.Handler) (*HybridSearchService, *gorm.DB, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	testfixture.ContentIndexSQLite(t, db)
	repo := repository.NewContentIndexDeliveryRepository(db, "content")
	store, err := projectionstore.Migrate(db, "manager", "manager", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	epoch, err := repo.ConfirmTarget(t.Context(), config.SearchEndpointID(server.URL), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.ActivateIfSettled(t.Context(), epoch); err != nil {
		t.Fatal(err)
	}
	client := meilisearch.New(server.URL, meilisearch.WithCustomClient(&http.Client{Timeout: time.Second}), meilisearch.DisableRetries())
	svc := &HybridSearchService{contentIndex: "content", enabled: true, deliveries: repo, protectionStore: store, epoch: epoch, endpointID: config.SearchEndpointID(server.URL), log: slog.Default()}
	svc.writer = meiliContentWriter{client, svc.contentIndex}
	svc.keywordIndex = meiliKeywordIndex{client, svc.contentIndex}
	svc.initialized.Store(true)
	svc.ordinalReady.Store(true)
	cache := miniredis.RunT(t)
	// Miniredis implements INFO clients only.
	cache.Server().SetPreHook(func(peer *miniserver.Peer, cmd string, args ...string) bool {
		if cmd != "INFO" || len(args) != 1 || args[0] != "server" {
			return false
		}
		peer.WriteBulk("# Server\r\nrun_id:0123456789abcdef0123456789abcdef01234567\r\n")
		return true
	})
	svc.checkpoints = redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = svc.checkpoints.Close() })
	svc.searchSessions = newSearchSessionRegistry()
	return svc, db, server.URL
}

func contentDeliveryDocument() commonClient.ManagerContentDocument {
	return commonClient.ManagerContentDocument{DocumentID: "item", PayloadKind: commonClient.ManagerContentPayloadTechnicalMetadata, EngineID: 9, DataItemType: "table", Name: "persons"}
}

func TestContentBatchUsesOneDurableTaskForAllMembers(t *testing.T) {
	var writes atomic.Int32
	var correlation string
	at := "2026-10-14T00:00:00Z"
	var db *gorm.DB
	var svc *HybridSearchService
	svc, db = contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut && r.URL.Path == "/indexes/content/documents" {
			writes.Add(1)
			var batch []map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&batch); err != nil || len(batch) != 100 {
				t.Errorf("batch size=%d error=%v", len(batch), err)
			}
			correlation = r.URL.Query().Get("customMetadata")
			var durable models.ContentIndexDelivery
			if err := db.First(&durable).Error; err != nil || durable.TaskCorrelation != correlation || len(durable.DocumentIDs) != 100 {
				t.Errorf("batch was not registered before submission: error=%v members=%d", err, len(durable.DocumentIDs))
			}
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"taskUid":0,"indexUid":"content","type":"documentAdditionOrUpdate","enqueuedAt":%q}`, at)
			return
		}
		fmt.Fprintf(w, `{"uid":0,"indexUid":"content","type":"documentAdditionOrUpdate","status":"succeeded","enqueuedAt":%q,"customMetadata":%q}`, at, correlation)
	}))
	documents := make([]commonClient.ManagerContentDocument, 100)
	for i := range documents {
		documents[i] = contentDeliveryDocument()
		documents[i].DocumentID = fmt.Sprintf("item-%03d", i)
	}
	if err := svc.UpsertContentDocuments(t.Context(), 7, documents); err != nil {
		t.Fatal(err)
	}
	var ops []models.ContentIndexDelivery
	if err := db.Find(&ops).Error; err != nil || len(ops) != 1 || writes.Load() != 1 || ops[0].Status != repository.IndexDeliverySucceeded {
		t.Fatalf("batch did not converge as one task: ops=%d writes=%d error=%v", len(ops), writes.Load(), err)
	}
}

func TestContentDeliveryTimeoutRecoversKnownTaskWithoutResending(t *testing.T) {
	var writes atomic.Int32
	var complete atomic.Bool
	var correlation string
	at := "2026-10-04T00:00:00.123456789Z"
	svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case req.Method == http.MethodPut && req.URL.Path == "/indexes/content/documents":
			writes.Add(1)
			correlation = req.URL.Query().Get("customMetadata")
			if correlation == "" {
				t.Error("missing pre-submission correlation")
			}
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"taskUid":0,"indexUid":"content","type":"documentAdditionOrUpdate","status":"enqueued","enqueuedAt":%q}`, at)
		case req.URL.Path == "/tasks/0":
			status := "processing"
			if complete.Load() {
				status = "succeeded"
			}
			fmt.Fprintf(w, `{"uid":0,"indexUid":"content","type":"documentAdditionOrUpdate","status":%q,"enqueuedAt":%q,"customMetadata":%q}`, status, at, correlation)
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			w.WriteHeader(500)
		}
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if err := svc.UpsertContentDocuments(ctx, 7, []commonClient.ManagerContentDocument{contentDeliveryDocument(), {DocumentID: "second", PayloadKind: commonClient.ManagerContentPayloadTechnicalMetadata, EngineID: 9, DataItemType: "table", Name: "second"}}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("enqueue treated as success: %v", err)
	}
	var op models.ContentIndexDelivery
	if err := db.First(&op).Error; err != nil {
		t.Fatal(err)
	}
	if len(op.DocumentIDs) != 2 || op.Status != repository.IndexDeliverySubmitted || op.TaskUID == nil || *op.TaskUID != 0 {
		t.Fatalf("receipt not durable: %#v", op)
	}
	// A restarted replica resumes polling; no original payload is available.
	next, err := svc.deliveries.JoinTarget(t.Context(), svc.endpointID, true)
	if err != nil {
		t.Fatal(err)
	}
	svc.epoch = next
	complete.Store(true)
	if err := svc.reconcileContentDeliveries(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, err := svc.deliveries.Get(t.Context(), 7, op.ID)
	if err != nil || stored.Status != repository.IndexDeliverySucceeded || writes.Load() != 1 {
		t.Fatalf("recovery replayed write: %#v, writes=%d err=%v", stored, writes.Load(), err)
	}
	if err := svc.deliveries.RequireActive(t.Context(), next); err != nil {
		t.Fatal(err)
	}
}

func TestContentDeliveryLostResponseStaysUnknownAndCanAcknowledgeIsolation(t *testing.T) {
	var requests atomic.Int32
	var lookups atomic.Int32
	svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet && req.URL.Path == "/tasks" {
			lookups.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"results":[],"total":0,"next":null}`)
			return
		}
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	if err := svc.UpsertContentDocuments(t.Context(), 7, []commonClient.ManagerContentDocument{contentDeliveryDocument()}); err == nil {
		t.Fatal("lost response treated as success")
	}
	var op models.ContentIndexDelivery
	if err := db.First(&op).Error; err != nil {
		t.Fatal(err)
	}
	if op.Status != repository.IndexDeliveryUnknown || op.TaskUID != nil {
		t.Fatalf("unknown receipt: %#v", op)
	}
	if err := svc.reconcileContentDeliveries(t.Context()); !errors.Is(err, repository.ErrContentIndexIsolated) {
		t.Fatal(err)
	}
	if requests.Load() != 1 || lookups.Load() != 1 {
		t.Fatal("unknown write was resubmitted")
	}
	if err := svc.ReadyToAcknowledge(t.Context(), 7, "cursor"); err != nil {
		t.Fatal(err)
	}
	state, err := svc.deliveries.State(t.Context(), svc.epoch)
	if err != nil || !state.Isolated {
		t.Fatal("isolation not durable")
	}
	tenant := uint(7)
	if _, err := testSearchDocuments(t, svc, t.Context(), tenant, nil, searchVisibilityFixture{}, "persons", 10, ""); !errors.Is(err, ErrSearchIsolated) {
		t.Fatal("isolated index queried")
	}
	if requests.Load() != 1 {
		t.Fatal("isolated search contacted upstream")
	}
	if err := svc.UpsertContentDocuments(t.Context(), 7, []commonClient.ManagerContentDocument{contentDeliveryDocument()}); err == nil {
		t.Fatal("isolated outlet accepted new write")
	}
}

func TestContentDeliveryRejectsReusedTaskIdentityAndDifferentEndpoint(t *testing.T) {
	at := "2026-10-04T00:00:00Z"
	svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodPut {
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"taskUid":1,"indexUid":"content","type":"documentAdditionOrUpdate","enqueuedAt":%q}`, at)
			return
		}
		fmt.Fprint(w, `{"uid":1,"indexUid":"content","type":"documentAdditionOrUpdate","status":"succeeded","enqueuedAt":"2026-10-04T00:00:01Z"}`)
	}))
	if err := svc.UpsertContentDocuments(t.Context(), 7, []commonClient.ManagerContentDocument{contentDeliveryDocument()}); err == nil {
		t.Fatal("reused UID counted as success")
	}
	var op models.ContentIndexDelivery
	if err := db.First(&op).Error; err != nil {
		t.Fatal(err)
	}
	if op.Status != repository.IndexDeliverySubmitted {
		t.Fatal("identity mismatch changed durable result")
	}
	svc.endpointID = "another-endpoint"
	if err := svc.pollContentDelivery(t.Context(), &op); !errors.Is(err, repository.ErrContentIndexIsolated) {
		t.Fatal("different endpoint accepted old UID")
	}
}

func TestContentSearchDiscardsResultsIfProtectionFencesDuringExternalRead(t *testing.T) {
	var db *gorm.DB
	var svc *HybridSearchService
	var requests atomic.Int32
	installErrors := make(chan error, 1)
	svc, db = contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		err := db.Transaction(func(tx *gorm.DB) error {
			return svc.deliveries.QueueProtectionPurges(req.Context(), tx, 7, []string{"item"})
		})
		installErrors <- err
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"uid":"content","primaryKey":"id","createdAt":"2026-11-08T00:00:00Z","updatedAt":"2026-11-08T00:00:00Z"}`)
	}))
	tenant := uint(7)
	result, err := testSearchDocuments(t, svc, t.Context(), tenant, nil, searchVisibilityFixture{}, "persons", 10, "")
	if !errors.Is(err, ErrSearchIsolated) || result != nil || requests.Load() != 1 {
		t.Fatalf("old external result escaped fence: %#v %v", result, err)
	}
	if err := <-installErrors; err != nil {
		t.Fatal(err)
	}
}

func TestContentDeliveryCanceledCallerStillPersistsReceipt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { t.Error("receipt persistence called upstream") }))
	op := &models.ContentIndexDelivery{TenantID: 7, DocumentIDs: []string{"item"}, EngineIDs: []uint{9}, Kind: repository.IndexDeliveryWrite}
	if err := db.Transaction(func(tx *gorm.DB) error { return svc.deliveries.Register(t.Context(), tx, svc.epoch, op) }); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := svc.recordContentReceipt(ctx, op, deliveryReceipt{5, time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.First(op).Error; err != nil {
		t.Fatal(err)
	}
	if op.Status != repository.IndexDeliverySubmitted || op.TaskUID == nil || *op.TaskUID != 5 {
		t.Fatal("canceled caller lost received UID")
	}
}

func TestContentDeliveryPurgeWaitsForActualLateWriteAndTechnicalReplacement(t *testing.T) {
	var writes, deletes atomic.Int32
	var complete atomic.Bool
	var writeCorrelation, deleteCorrelation string
	at := "2026-10-04T00:00:00Z"
	svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/indexes/content/documents":
			if req.Method == http.MethodPost {
				deletes.Add(1)
				deleteCorrelation = req.URL.Query().Get("customMetadata")
				if deleteCorrelation == "" || deleteCorrelation == writeCorrelation {
					t.Error("purge lacks distinct correlation")
				}
				w.WriteHeader(http.StatusAccepted)
				fmt.Fprintf(w, `{"taskUid":2,"indexUid":"content","type":"documentAdditionOrUpdate","enqueuedAt":%q}`, at)
				return
			}
			writes.Add(1)
			writeCorrelation = req.URL.Query().Get("customMetadata")
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"taskUid":1,"indexUid":"content","type":"documentAdditionOrUpdate","enqueuedAt":%q}`, at)
		case "/tasks/1":
			status := "processing"
			if complete.Load() {
				status = "succeeded"
			}
			fmt.Fprintf(w, `{"uid":1,"indexUid":"content","type":"documentAdditionOrUpdate","status":%q,"enqueuedAt":%q,"customMetadata":%q}`, status, at, writeCorrelation)
		case "/indexes/content/documents/item":
			if !complete.Load() {
				t.Error("technical snapshot read before old write settled")
			}
			fmt.Fprint(w, `{"id":"item","document_id":"item","tenant_id":7,"engine_id":9,"name":"persons","data_item_type":"table","projection_time":"2026-10-09T00:00:00Z"}`)
		case "/tasks/2":
			fmt.Fprintf(w, `{"uid":2,"indexUid":"content","type":"documentAdditionOrUpdate","status":"succeeded","enqueuedAt":%q,"customMetadata":%q}`, at, deleteCorrelation)
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			w.WriteHeader(500)
		}
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if err := svc.UpsertContentDocuments(ctx, 7, []commonClient.ManagerContentDocument{contentDeliveryDocument()}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return svc.deliveries.QueueProtectionPurges(t.Context(), tx, 7, []string{"item"})
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.reconcileContentDeliveries(t.Context()); !errors.Is(err, repository.ErrContentIndexIsolated) {
		t.Fatal(err)
	}
	if deletes.Load() != 0 {
		t.Fatal("purge overtook pending write")
	}
	if err := svc.ReadyToAcknowledge(t.Context(), 7, "cursor"); err != nil {
		t.Fatal("fenced outlet blocked other capabilities")
	}
	complete.Store(true)
	if err := svc.reconcileContentDeliveries(t.Context()); err != nil {
		t.Fatal(err)
	}
	if writes.Load() != 1 || deletes.Load() != 1 {
		t.Fatalf("recovery writes/deletes %d/%d", writes.Load(), deletes.Load())
	}
	if err := svc.deliveries.RequireActive(t.Context(), svc.epoch); err != nil {
		t.Fatal(err)
	}
}

func TestContentDeliveryOptionalAndUnavailableIndexDoesNotFailManagerConstruction(t *testing.T) {
	svc, _ := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	if _, err := svc.deliveries.ConfirmTarget(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	disabled, err := NewHybridSearchService(&config.Config{SearchIndex: "content"}, nil, nil, nil, nil, svc.deliveries, svc.protectionStore)
	if err != nil || disabled.Enabled() {
		t.Fatalf("optional index: %v", err)
	}
	if err := disabled.ReadyToAcknowledge(t.Context(), 7, "cursor"); err != nil {
		t.Fatal(err)
	}
	// The endpoint is configured but temporarily unavailable: remain fenced,
	// rather than failing the Manager process or pretending deletion succeeded.
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	t.Cleanup(unavailable.Close)
	if _, err := svc.deliveries.ConfirmTarget(t.Context(), config.SearchEndpointID(unavailable.URL), true); err != nil {
		t.Fatal(err)
	}
	configured, err := NewHybridSearchService(&config.Config{SearchIndex: "content", Search: platformsearch.Connection{Provider: platformsearch.Meilisearch, Endpoint: unavailable.URL}}, nil, nil, nil, nil, svc.deliveries, svc.protectionStore)
	if err != nil || configured.initialized.Load() {
		t.Fatalf("unavailable index construction: %v", err)
	}
	if err := configured.deliveries.RequireActive(t.Context(), configured.epoch); !errors.Is(err, repository.ErrContentIndexIsolated) {
		t.Fatal("unavailable index became active")
	}
}

func TestContentDeliveryLostResponseRecoversOriginalCorrelatedTask(t *testing.T) {
	var writes atomic.Int32
	var marker string
	var succeeded atomic.Bool
	at := time.Date(2026, 10, 5, 0, 0, 0, 123456789, time.UTC)
	originalTask := func() meilisearch.Task {
		status := meilisearch.TaskStatusProcessing
		if succeeded.Load() {
			status = meilisearch.TaskStatusSucceeded
		}
		return meilisearch.Task{UID: 0, IndexUID: "content", Type: meilisearch.TaskTypeDocumentAdditionOrUpdate, Status: status, EnqueuedAt: at, CustomMetadata: marker}
	}
	svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/indexes/content/documents":
			writes.Add(1)
			marker = req.URL.Query().Get("customMetadata")
			if marker == "" || req.Method != http.MethodPut || req.URL.Query().Get("primaryKey") != "id" || req.URL.Query().Get("skipCreation") == "true" {
				t.Error("uncorrelated submission or first document creation disabled")
			}
			w.WriteHeader(503) // accepted externally, receipt lost
		case "/tasks":
			_ = json.NewEncoder(w).Encode(meilisearch.TaskResult{Total: 1, Results: []meilisearch.Task{originalTask()}})
		case "/tasks/0":
			_ = json.NewEncoder(w).Encode(originalTask())
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			w.WriteHeader(500)
		}
	}))
	if err := svc.UpsertContentDocuments(t.Context(), 7, []commonClient.ManagerContentDocument{contentDeliveryDocument()}); !errors.Is(err, repository.ErrContentIndexIsolated) {
		t.Fatal(err)
	}
	var op models.ContentIndexDelivery
	if err := db.First(&op).Error; err != nil {
		t.Fatal(err)
	}
	if op.TaskCorrelation != op.ID || op.TaskCorrelation != marker || op.Status != repository.IndexDeliveryUnknown {
		t.Fatalf("missing durable correlation: %#v", op)
	}
	// A new startup continues the original submission without its payload.
	epoch, err := svc.deliveries.JoinTarget(t.Context(), svc.endpointID, true)
	if err != nil {
		t.Fatal(err)
	}
	svc.epoch = epoch
	if err := svc.reconcileContentDeliveries(t.Context()); !errors.Is(err, repository.ErrContentIndexIsolated) {
		t.Fatal("processing task reopened search", err)
	}
	stored, err := svc.deliveries.Get(t.Context(), 7, op.ID)
	if err != nil || stored.Status != repository.IndexDeliverySubmitted || stored.TaskEnqueuedAt != at.Format(time.RFC3339Nano) {
		t.Fatalf("original receipt not recovered: %#v %v", stored, err)
	}
	succeeded.Store(true)
	if err := svc.reconcileContentDeliveries(t.Context()); err != nil {
		t.Fatal(err)
	}
	if writes.Load() != 1 {
		t.Fatal("SDK or recovery resent original write")
	}
}

func TestContentDeliveryRecoveryRejectsInsufficientOrConflictingHistory(t *testing.T) {
	for _, scenario := range []string{"missing", "duplicate", "wrong-index", "wrong-type", "incomplete", "unexpected-next", "duplicate-uid", "budget", "changed-total", "marker-changed-on-poll", "legacy", "different-endpoint"} {
		t.Run(scenario, func(t *testing.T) {
			var marker string
			var pages int
			svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Error("recovery attempted write")
					w.WriteHeader(500)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				task := meilisearch.Task{UID: 2, IndexUID: "content", Type: meilisearch.TaskTypeDocumentAdditionOrUpdate, Status: meilisearch.TaskStatusSucceeded, EnqueuedAt: time.Now().UTC(), CustomMetadata: marker}
				if r.URL.Path == "/tasks/2" {
					task.CustomMetadata = "another-marker"
					_ = json.NewEncoder(w).Encode(task)
					return
				}
				page := meilisearch.TaskResult{Total: 1, Results: []meilisearch.Task{task}}
				switch scenario {
				case "missing":
					page.Total = 0
					page.Results = nil
				case "duplicate":
					task.UID = 1
					page.Total = 2
					page.Results = append(page.Results, task)
				case "wrong-index":
					page.Results[0].IndexUID = "other"
				case "wrong-type":
					page.Results[0].Type = meilisearch.TaskTypeDocumentDeletion
				case "incomplete":
					page.Total = 3
				case "unexpected-next":
					page.Next = 1
				case "duplicate-uid":
					page.Total = 2
					task.CustomMetadata = "unrelated"
					page.Results = append(page.Results, task)
				case "budget":
					page.Total = 10001
				case "changed-total":
					pages++
					page.Total = 2
					page.Next = 1
					page.Results[0].CustomMetadata = "unrelated"
					if pages > 1 {
						page.Total = 3
						page.Next = 0
						page.Results[0].UID = 1
					}
				}
				_ = json.NewEncoder(w).Encode(page)
			}))
			op := &models.ContentIndexDelivery{TenantID: 7, DocumentIDs: []string{"item"}, EngineIDs: []uint{9}, Kind: repository.IndexDeliveryWrite}
			if err := db.Transaction(func(tx *gorm.DB) error { return svc.deliveries.Register(t.Context(), tx, svc.epoch, op) }); err != nil {
				t.Fatal(err)
			}
			marker = op.TaskCorrelation
			if scenario == "legacy" {
				op.TaskCorrelation = ""
				if err := db.Model(op).Update("task_correlation", "").Error; err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "different-endpoint" {
				svc.endpointID = "other"
			}
			if err := svc.processContentDelivery(t.Context(), op); !errors.Is(err, repository.ErrContentIndexIsolated) {
				t.Fatal("unsafe recovery accepted", err)
			}
			stored, err := svc.deliveries.Get(t.Context(), 7, op.ID)
			if err != nil || stored.Status == repository.IndexDeliverySucceeded {
				t.Fatal("unsafe history completed delivery", err)
			}
			if err := svc.deliveries.RequireActive(t.Context(), svc.epoch); !errors.Is(err, repository.ErrContentIndexIsolated) {
				t.Fatal("unsafe history reopened outlet", err)
			}
		})
	}
}

func TestContentDeliveryLostDeleteResponseRecoversWithoutResubmitting(t *testing.T) {
	var deletes atomic.Int64
	var marker string
	at := time.Date(2026, 10, 5, 0, 0, 0, 123456789, time.UTC)
	svc, _ := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/indexes/content/documents/delete" {
			deletes.Add(1)
			marker = r.URL.Query().Get("customMetadata")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method != http.MethodGet {
			t.Errorf("unexpected recovery operation: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
			return
		}
		task := meilisearch.Task{UID: 31, IndexUID: "content", Type: meilisearch.TaskTypeDocumentDeletion, Status: meilisearch.TaskStatusSucceeded, EnqueuedAt: at, CustomMetadata: marker}
		switch r.URL.Path {
		case "/tasks":
			_ = json.NewEncoder(w).Encode(meilisearch.TaskResult{Total: 1, Results: []meilisearch.Task{task}})
		case "/tasks/31":
			_ = json.NewEncoder(w).Encode(task)
		default:
			t.Error("unexpected task lookup", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	op, err := svc.deliveries.QueueDelete(t.Context(), svc.epoch, 7, "tenant_id = 7", commonClient.ManagerContentDeleteScope{})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.processContentDelivery(t.Context(), op); !errors.Is(err, repository.ErrContentIndexIsolated) {
		t.Fatal("lost delete response accepted", err)
	}
	if marker == "" || marker != op.ID {
		t.Fatal("delete did not send its persistent identity")
	}
	svc.epoch, err = svc.deliveries.JoinTarget(t.Context(), svc.endpointID, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.reconcileContentDeliveries(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, err := svc.deliveries.Get(t.Context(), 7, op.ID)
	if err != nil || stored.Status != repository.IndexDeliverySucceeded || stored.TaskUID == nil || *stored.TaskUID != 31 || deletes.Load() != 1 {
		t.Fatalf("delete recovery lost identity or resubmitted: %#v %d %v", stored, deletes.Load(), err)
	}
}

func TestContentDeliveryRecoveryPaginatesThroughUIDZero(t *testing.T) {
	var marker string
	var pages, zeroReads int
	svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		task := meilisearch.Task{UID: 0, IndexUID: "content", Type: meilisearch.TaskTypeDocumentAdditionOrUpdate, Status: meilisearch.TaskStatusSucceeded, EnqueuedAt: time.Now().UTC(), CustomMetadata: marker}
		if r.URL.Path == "/tasks/0" {
			zeroReads++
			_ = json.NewEncoder(w).Encode(task)
			return
		}
		pages++
		if pages == 1 {
			task.UID = 2
			task.CustomMetadata = "other"
			_ = json.NewEncoder(w).Encode(meilisearch.TaskResult{Total: 3, Next: 1, Results: []meilisearch.Task{task}})
			return
		}
		if r.URL.Query().Get("from") != "1" {
			t.Error("pagination cursor omitted")
		}
		task.UID = 1
		task.CustomMetadata = "other"
		_ = json.NewEncoder(w).Encode(meilisearch.TaskResult{Total: 3, Next: 0, Results: []meilisearch.Task{task}})
	}))
	op := &models.ContentIndexDelivery{TenantID: 7, DocumentIDs: []string{"item"}, EngineIDs: []uint{9}, Kind: repository.IndexDeliveryWrite}
	if err := db.Transaction(func(tx *gorm.DB) error { return svc.deliveries.Register(t.Context(), tx, svc.epoch, op) }); err != nil {
		t.Fatal(err)
	}
	marker = op.TaskCorrelation
	if err := svc.recoverContentReceipt(t.Context(), op); err != nil {
		t.Fatal(err)
	}
	if op.TaskUID == nil || *op.TaskUID != 0 || pages != 2 || zeroReads != 1 {
		t.Fatal("UID zero pagination lost receipt")
	}
}

func TestContentDeliveryOldServerIsolatedWithoutSubmitting(t *testing.T) {
	for _, version := range []string{"1.7.6", "1.25.9", "unknown", "2.0.0"} {
		t.Run(version, func(t *testing.T) {
			svc, _ := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/version" {
					t.Error("unsupported server received index operation")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"pkgVersion":%q}`, version)
			}))
			if err := svc.writer.initialize(t.Context()); err == nil {
				t.Fatal("unsupported version accepted")
			}
		})
	}
	for _, version := range []string{"1.26.0", "1.54.3"} {
		if !supportsContentTaskCorrelation(version) {
			t.Fatal("supported version rejected")
		}
	}
}

func TestContentPurgeLostResponseRecoversWithoutResubmitting(t *testing.T) {
	var replacements atomic.Int32
	var marker string
	at := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/indexes/content/documents/item":
			requested := r.URL.Query().Get("fields")
			if strings.Contains(","+requested+",", ",content,") || strings.Contains(","+requested+",", ",metadata,") || requested == "" {
				t.Errorf("unsafe read fields: %s", requested)
			}
			fmt.Fprint(w, `{"id":"item","document_id":"item","tenant_id":7,"engine_id":9,"name":"persons","data_item_type":"table","projection_time":"2026-10-09T00:00:00Z"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/indexes/content/documents":
			replacements.Add(1)
			marker = r.URL.Query().Get("customMetadata")
			var batch []map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&batch); err != nil || len(batch) != 1 || batch[0]["name"] != "persons" {
				t.Error("technical snapshot lost", err)
			}
			if r.URL.Query().Get("primaryKey") != "id" || marker == "" {
				t.Error("replacement lacks identity")
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		case r.URL.Path == "/tasks" || r.URL.Path == "/tasks/31":
			task := meilisearch.Task{UID: 31, IndexUID: "content", Type: meilisearch.TaskTypeDocumentAdditionOrUpdate, Status: meilisearch.TaskStatusSucceeded, EnqueuedAt: at, CustomMetadata: marker}
			if r.URL.Path == "/tasks" {
				_ = json.NewEncoder(w).Encode(meilisearch.TaskResult{Total: 1, Results: []meilisearch.Task{task}})
			} else {
				_ = json.NewEncoder(w).Encode(task)
			}
		default:
			t.Errorf("unexpected operation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	if err := db.Transaction(func(tx *gorm.DB) error {
		return svc.deliveries.QueueProtectionPurges(t.Context(), tx, 7, []string{"item"})
	}); err != nil {
		t.Fatal(err)
	}
	ops, err := svc.deliveries.Recoverable(t.Context())
	if err != nil || len(ops) != 1 {
		t.Fatal(err)
	}
	op := ops[0]
	if err := svc.processContentDelivery(t.Context(), &op); !errors.Is(err, repository.ErrContentIndexIsolated) {
		t.Fatal("unknown replacement was accepted", err)
	}
	if marker != op.ID {
		t.Fatal("missing persistent correlation")
	}
	svc.epoch, err = svc.deliveries.JoinTarget(t.Context(), svc.endpointID, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.reconcileContentDeliveries(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, err := svc.deliveries.Get(t.Context(), 7, op.ID)
	if err != nil || stored.Status != repository.IndexDeliverySucceeded || replacements.Load() != 1 {
		t.Fatal("uncertain replacement was replayed", err)
	}
}

func TestContentPurgeInvalidReadRemainsQueuedAndIsolated(t *testing.T) {
	for _, response := range []string{`{"id":"item","document_id":"item","tenant_id":8,"engine_id":9}`, `{"id":"item","document_id":"item","tenant_id":7,"engine_id":9,"projection_time":"2026-10-09T00:00:00Z"}`, `unavailable`} {
		t.Run(response, func(t *testing.T) {
			svc, db := contentDeliveryServiceFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Error("invalid technical snapshot caused mutation")
					w.WriteHeader(500)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if response == "unavailable" {
					w.WriteHeader(503)
				} else {
					fmt.Fprint(w, response)
				}
			}))
			if err := db.Transaction(func(tx *gorm.DB) error {
				return svc.deliveries.QueueProtectionPurges(t.Context(), tx, 7, []string{"item"})
			}); err != nil {
				t.Fatal(err)
			}
			ops, err := svc.deliveries.Recoverable(t.Context())
			if err != nil || len(ops) != 1 {
				t.Fatal(err)
			}
			if err := svc.processContentDelivery(t.Context(), &ops[0]); !errors.Is(err, repository.ErrContentIndexIsolated) {
				t.Fatal(err)
			}
			stored, err := svc.deliveries.Get(t.Context(), 7, ops[0].ID)
			if err != nil || stored.Status != repository.IndexDeliveryQueued || stored.TaskUID != nil || stored.TaskCorrelation != "" {
				t.Fatal("unsubmitted read stranded receipt", err)
			}
			if err := svc.deliveries.RequireActive(t.Context(), svc.epoch); !errors.Is(err, repository.ErrContentIndexIsolated) {
				t.Fatal("invalid read reopened outlet", err)
			}
		})
	}
}

func TestRecoverSearchWriteFromLongHistory(t *testing.T) {
	for _, scenario := range []string{"unique", "duplicate", "missing", "changed", "wrong-tenant", "wrong-task", "switched"} {
		t.Run(scenario, func(t *testing.T) {
			const total = 10001
			at := time.Now().UTC()
			var id string
			var calls atomic.Int64
			var db *gorm.DB
			svc, database, endpoint := contentDeliveryEndpointFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet {
					t.Errorf("unexpected mutation %s", r.Method)
					w.WriteHeader(400)
					return
				}
				task := meilisearch.Task{UID: 9999, IndexUID: "content", Type: meilisearch.TaskTypeDocumentAdditionOrUpdate, Status: meilisearch.TaskStatusSucceeded, EnqueuedAt: at, CustomMetadata: id}
				if r.URL.Path == "/tasks/0" {
					_ = json.NewEncoder(w).Encode(meilisearch.Task{UID: 0})
					return
				}
				if r.URL.Path == "/tasks/9999" {
					if scenario == "wrong-task" {
						task.CustomMetadata = "changed"
					}
					if scenario == "switched" {
						if err := db.Model(&models.ContentIndexOutlet{}).Where("index_name = ?", "content").Update("epoch", "replaced").Error; err != nil {
							t.Error(err)
						}
					}
					_ = json.NewEncoder(w).Encode(task)
					return
				}
				if r.URL.Path != "/tasks" {
					t.Errorf("unexpected path %s", r.URL.Path)
					w.WriteHeader(400)
					return
				}
				q := r.URL.Query()
				from := int64(total - 1)
				if q.Get("from") != "" {
					from, _ = strconv.ParseInt(q.Get("from"), 10, 64)
				}
				limit, _ := strconv.ParseInt(q.Get("limit"), 10, 64)
				page := meilisearch.TaskResult{Total: total}
				if scenario == "changed" && limit == 1 {
					page.Total++
				}
				for uid := from; uid >= 0 && uid > from-limit; uid-- {
					item := meilisearch.Task{UID: uid}
					if uid == 9999 || (scenario == "duplicate" && uid == 2) {
						item = task
						item.UID = uid
					}
					if scenario == "missing" && uid == 2 {
						item.UID = 1
					}
					page.Results = append(page.Results, item)
				}
				if from >= limit {
					page.Next = from - limit
				}
				_ = json.NewEncoder(w).Encode(page)
			}))
			db = database
			ctx := t.Context()
			op := &models.ContentIndexDelivery{TenantID: 7, DocumentIDs: []string{"item"}, EngineIDs: []uint{9}, Kind: repository.IndexDeliveryWrite}
			if err := db.Transaction(func(tx *gorm.DB) error { return svc.deliveries.Register(ctx, tx, svc.epoch, op) }); err != nil {
				t.Fatal(err)
			}
			id = op.ID
			if err := svc.deliveries.Unknown(ctx, op); err != nil {
				t.Fatal(err)
			}
			if err := svc.deliveries.Fence(ctx, svc.epoch); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.writer.find(ctx, op); !errors.Is(err, repository.ErrContentIndexIsolated) {
				t.Fatalf("automatic budget: %v", err)
			}
			tenant := int64(7)
			if scenario == "wrong-tenant" {
				tenant++
			}
			cfg := &config.Config{SearchIndex: "content", Search: platformsearch.Connection{Provider: platformsearch.Meilisearch, Endpoint: endpoint}}
			uid, err := RecoverSearchWrite(ctx, db, cfg, tenant, id)
			stored, readErr := svc.deliveries.Get(ctx, 7, id)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if scenario != "unique" {
				if err == nil || stored.Status != repository.IndexDeliveryUnknown || stored.TaskUID != nil {
					t.Fatalf("unsafe recovery: %v %v", stored.Status, err)
				}
				if scenario == "wrong-tenant" && calls.Load() != 1 {
					t.Fatal("foreign tenant reached task history")
				}
				return
			}
			if err != nil || uid != 9999 || stored.Status != repository.IndexDeliverySubmitted || stored.TaskUID == nil || *stored.TaskUID != uid || stored.TaskEnqueuedAt != at.Format(time.RFC3339Nano) {
				t.Fatalf("receipt: %v %v %v", uid, stored.Status, err)
			}
			if err := svc.deliveries.RequireActive(ctx, svc.epoch); !errors.Is(err, repository.ErrContentIndexIsolated) {
				t.Fatal("maintenance activated outlet")
			}
			if err := svc.reconcileContentDeliveries(ctx); err != nil {
				t.Fatal(err)
			}
			if err := svc.deliveries.RequireActive(ctx, svc.epoch); err != nil {
				t.Fatal(err)
			}
		})
	}
}
