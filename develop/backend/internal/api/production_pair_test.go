package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	common "github.com/addp/common/models"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/develop/backend/internal/config"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Keep IAM decisions controlled. Verify both the scope submitted to System
// and the engine actually requested after the child obtained its lease.
type pairAuthorization struct {
	sync.Mutex
	issued               map[string]client.IssuedExecutionAuthorization
	reads                map[string]int
	admitted             string
	deny                 bool
	parent, child, lease string
	refused              int
	observations         int
}

func (a *pairAuthorization) system(t *testing.T) *httptest.Server {
	u, err := url.Parse(os.Getenv("DEVELOP_POSTGRES_TEST_DSN"))
	if err != nil || u.User == nil {
		t.Fatal("missing PostgreSQL gate DSN")
	}
	pass, _ := u.User.Password()
	conn := common.ConnectionInfo{"host": u.Hostname(), "port": u.Port(), "user": u.User.Username(), "password": pass, "database": strings.TrimPrefix(u.Path, "/"), "sslmode": "disable"}
	caps, err := plugin.MarshalEngineCapabilities((&postgresql.PostgreSQLPlugin{}).Capabilities())
	if err != nil {
		t.Fatal(err)
	}
	capabilities := common.JSONString(caps)
	return authtest.NewExecutionServiceServer(t, "7", "addp-develop", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.Lock()
		defer a.Unlock()
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case path == "/api/v1/system/runtime/engine-descriptors":
			writeReleaseEngines(w)
		case path == "/api/v1/system/auth/execution-authorizations" || path == "/api/v1/system/runtime/execution-authorizations":
			var req client.IssueExecutionAuthorizationFromExecutionRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Audience != "develop" || len(req.Accesses) != 1 || strings.Join(req.Accesses[0].Effects, ",") != "read" {
				t.Error("unexpected authorization scope")
				w.WriteHeader(400)
				return
			}
			if strings.Contains(path, "/runtime/") {
				if r.Header.Get("Authorization") != "Bearer "+releaseServiceToken || req.ParentExecutionID == "" || req.ParentExecutionID != a.parent || req.ExecutionID != a.child || req.Attempt != 1 || req.LeaseToken != a.lease || req.Accesses[0].EngineID != "8" {
					t.Error("invalid production authorization lineage")
					w.WriteHeader(403)
					return
				}
				if a.deny {
					a.refused++
					w.WriteHeader(403)
					return
				}
			} else if r.Header.Get("Authorization") != "Bearer addp_at_test" || req.ParentExecutionID != "" {
				t.Error("invalid manual authorization")
				w.WriteHeader(403)
				return
			}
			id := fmt.Sprint(100 + len(a.issued))
			issued := client.IssuedExecutionAuthorization{ID: id, TenantID: "7", ExecutionID: req.ExecutionID, Audience: req.Audience, Accesses: req.Accesses, ExpiresAt: time.Now().Add(time.Minute * 10), ActorPrincipalID: "9", TenantMembershipID: "1", IssuedAuthorizationVersion: "1", SourceType: "user"}
			a.issued[id] = issued
			json.NewEncoder(w).Encode(issued)
		case strings.HasPrefix(path, "/api/v1/system/execution-authorizations/") && strings.HasSuffix(path, "/engine-accesses"):
			var req client.ExecutionEngineAccessRequest
			id := strings.Split(path, "/")[5]
			issued, ok := a.issued[id]
			if !ok || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+releaseServiceToken || json.NewDecoder(r.Body).Decode(&req) != nil || req.DevelopWrite != nil || issued.ExecutionID != req.ExecutionID || req.EngineID != issued.Accesses[0].EngineID || strings.Join(req.RequiredEffects, ",") != "read" || a.deny {
				t.Error("unapproved engine read")
				w.WriteHeader(403)
				return
			}
			if proof := req.DevelopAdmission; proof != nil {
				if req.DevelopRead != nil || proof.Attempt != 0 || proof.LeaseToken != "" || a.admitted != "" {
					t.Error("unexpected query admission proof")
					w.WriteHeader(http.StatusForbidden)
					return
				}
				a.admitted = req.ExecutionID
				now := time.Now().UTC()
				json.NewEncoder(w).Encode(client.ExecutionEngineAccess{
					AuthorizationID: id, ExecutionID: req.ExecutionID, EngineID: req.EngineID,
					Effects: req.RequiredEffects, Audience: "develop", ExpiresAt: issued.ExpiresAt,
					DevelopAdmission: &client.DevelopQueryReadObservation{ObservedAt: now, ExpiresAt: now.Add(30 * time.Second)},
				})
				return
			}
			if req.ExecutionID != a.child || (a.parent == "") != (req.DevelopRead != nil) ||
				req.DevelopRead != nil && (req.DevelopRead.Attempt != 1 || req.DevelopRead.LeaseToken != a.lease) {
				t.Error("engine read outside the claimed query lease")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			a.reads[req.ExecutionID]++
			engineID, _ := strconv.Atoi(req.EngineID)
			engine := &common.Engine{ID: uint(engineID), Version: 1, EngineType: "postgresql", Capabilities: &capabilities, ConnectionInfo: conn}
			json.NewEncoder(w).Encode(client.ExecutionEngineAccess{AuthorizationID: id, ExecutionID: req.ExecutionID, EngineID: req.EngineID, Effects: req.RequiredEffects, Audience: "develop", ExpiresAt: issued.ExpiresAt, Engine: engine})
		case path == "/api/v1/system/engine-access/read-observations/develop-query":
			var req client.DevelopQueryReadRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Validate() != nil || req.LeaseToken != a.lease || req.Attempt != 1 || req.ExecutionID != a.child || req.EngineVersion != "1" || len(req.ReadSet.Paths) != 0 || a.deny || r.Header.Get("Authorization") != "Bearer "+releaseServiceToken {
				t.Error("invalid read observation")
				w.WriteHeader(403)
				return
			}
			issued, ok := a.issued[req.AuthorizationID]
			if !ok || issued.ExecutionID != req.ExecutionID || issued.Accesses[0].EngineID != req.EngineID {
				t.Error("read observation changed scope")
				w.WriteHeader(403)
				return
			}
			a.observations++
			now := time.Now().UTC()
			json.NewEncoder(w).Encode(client.DevelopQueryReadObservation{ObservedAt: now, ExpiresAt: now.Add(time.Minute)})
		default:
			t.Errorf("unexpected System request %s", path)
			w.WriteHeader(404)
		}
	}), releaseServiceToken)
}

func TestProductionPairAgainstPostgres(t *testing.T) {
	peer := os.Getenv("ADDP_PAIR_PEER")
	if peer == "" {
		t.Skip("run with make test-develop-postgres")
	}
	for _, kind := range []string{"query", "workflow", "workflow-write"} {
		t.Run(kind, func(t *testing.T) { runProductionPair(t, peer, kind) })
	}
}

func runProductionPair(t *testing.T, peer, kind string) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	dir := t.TempDir()
	db := newNotebookHandlerTestDB(t)
	pool, err := db.DB()
	must(err)
	defer pool.Close()
	must(db.Exec("DETACH DATABASE common").Error)
	must(db.Exec("ATTACH DATABASE ? AS common", dir+"/common.db").Error)
	must(executiontest.EnsureSQLiteStore(db))
	must(execution.EnsureReleaseStore(db))
	must(db.AutoMigrate(&models.DevTaskRevision{}, &models.TaskRelease{}))
	store, err := projectionstore.Migrate(db, "develop", "develop", nil)
	must(err)
	must(store.ApplyBatch(ctx, 7, "", &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1, Changes: []dataprotection.ProjectionChange{}, NextCursor: "empty"}, time.Now().UTC()))
	// These are two logical bindings to one verified test database. A constant
	// query still requires an explicit empty read set at open and before delivery.
	auth := pairAuthorization{issued: map[string]client.IssuedExecutionAuthorization{}, reads: map[string]int{}}
	var system *httptest.Server
	var flow *workflowPair
	var dev *service.DevExecutor
	var sql *service.SQLEngineService
	var post func(string, any, int) map[string]any
	tenant := uint(7)
	if kind != "query" {
		flow = newWorkflowPair(t)
		flow.write = kind == "workflow-write"
		system = httptest.NewServer(flow)
		dev, sql, post = releaseTaskFixture(t, db, system, &tenant, flow.task(), protection.NewGate(store))
	} else {
		system = auth.system(t)
		dev, sql, post = releaseFixture(t, db, system, &tenant)
	}
	defer system.Close()
	sql.SetProtectionGate(protection.NewGate(store))
	queue := repository.NewExecutionRepository(db)
	if flow != nil {
		must(db.AutoMigrate(&models.FileExecution{}))
	}
	worker, err := service.NewExecutionService(dev, queue, repository.NewFileExecutionRepository(db), "develop-pair")
	must(err)
	tasks := repository.NewDevTaskRepository(db)
	executions := execution.NewTaskExecutionRepository(db)
	handler := NewExecutionHandler(dev, nil, nil)
	identity := authtest.NewTenantServiceAuthContextServer(t, "7", map[string]authtest.TenantServiceIdentity{
		"Bearer addp_at_orchestrator": {ClientID: "addp-orchestrator", Permissions: []string{"develop.task_provider.execute", "develop.task_provider.read"}},
	})
	defer identity.Close()
	systemClient := client.NewSystemServiceClient(system.URL, staticDevelopServiceTokens(releaseServiceToken), system.Client())
	svc := service.NewDevTaskService(tasks, systemClient)
	if flow != nil {
		svc.SetOperatorDiscovery(service.NewOperatorDiscoveryService(systemClient))
	}
	router := SetupRouter(&config.Config{SystemServiceURL: identity.URL}, db, &DevTaskHandler{devTaskService: svc}, handler, nil, nil, nil, nil, nil, svc, nil, nil, modulelifecycle.NewStandalone("develop"))
	provider := httptest.NewServer(router)
	defer provider.Close()

	checkResult := func(id string, version int) {
		t.Helper()
		row, err := executions.GetByExecutionID(ctx, id, 7)
		must(err)
		var got struct {
			Result struct {
				Summary struct {
					Rows []struct {
						Value int `json:"value"`
					} `json:"preview_rows"`
				} `json:"summary"`
			} `json:"result"`
		}
		data, err := json.Marshal(row.Metadata)
		must(err)
		must(json.Unmarshal(data, &got))
		rows := got.Result.Summary.Rows
		if row.Status != "success" || len(rows) != 1 || rows[0].Value != version {
			t.Fatalf("V%d result mismatch: status=%s rows=%v code=%v", version, row.Status, rows, row.ErrorDetails["code"])
		}
	}
	taskType := strings.TrimSuffix(kind, "-write")
	run := func(id, parent string, version, release int, denial string) string {
		t.Helper()
		item, lease, err := queue.ClaimNext(taskType, ctx, "develop-pair", time.Now().UTC(), time.Minute, nil)
		must(err)
		if item == nil || lease == nil || item.ExecutionID != id {
			t.Fatal("missing or unexpected claim")
		}
		if parent != "" && (item.ParentExecutionID == nil || *item.ParentExecutionID != parent || item.ActorPrincipalID == nil || *item.ActorPrincipalID != 9) {
			t.Fatal("lost parent identity")
		}
		inputs := item.ExecutionConfig["inputs"].(map[string]any)
		origin := inputs["task_origin"].(map[string]any)
		wantEngine := "7"
		if release != 0 {
			wantEngine = "8"
			if origin["environment"] != "production" || fmt.Sprint(origin["release_number"]) != fmt.Sprint(release) || fmt.Sprint(origin["revision_number"]) != fmt.Sprint(version) {
				t.Fatal("wrong production version")
			}
		} else if origin["environment"] != "development" {
			t.Fatal("test did not use draft")
		}
		if flow != nil {
			flow.before(t, item, *lease, parent, version, release, denial)
			must(worker.Execute(execution.ContextWithLease(ctx, *lease), item, *lease))
			row, err := executions.GetByExecutionID(ctx, id, 7)
			must(err)
			flow.after(t, row)
			return id
		}
		denied := denial != "allow"
		if fmt.Sprint(item.ExecutionConfig["engine_id"]) != wantEngine {
			t.Fatal("wrong engine binding")
		}
		auth.Lock()
		admitted := auth.admitted
		auth.admitted = ""
		auth.observations = 0
		auth.deny, auth.parent, auth.child, auth.lease = denied, parent, id, lease.Token
		auth.Unlock()
		if parent == "" && admitted != id || parent != "" && admitted != "" {
			t.Fatal("standalone admission did not match the claimed query")
		}
		must(worker.Execute(execution.ContextWithLease(ctx, *lease), item, *lease))
		row, err := executions.GetByExecutionID(ctx, id, 7)
		must(err)
		auth.Lock()
		reads, refused, observations := auth.reads[id], auth.refused, auth.observations
		var grant client.IssuedExecutionAuthorization
		if row.ExecutionAuthorizationID != nil {
			grant = auth.issued[fmt.Sprint(*row.ExecutionAuthorizationID)]
		}
		auth.deny = false
		auth.Unlock()
		if denied {
			if row.Status != "failed" || observations != 0 || reads != 0 || refused != 1 || row.ExecutionAuthorizationID != nil {
				t.Fatal("denied run reached engine or failed before authorization")
			}
		} else {
			checkResult(id, version)
			if grant.ExecutionID != id || len(grant.Accesses) != 1 || grant.Accesses[0].EngineID != wantEngine {
				t.Fatal("executed grant did not match frozen engine")
			}
			if reads == 0 || observations != 2 {
				t.Fatalf("reads %d observations %d", reads, observations)
			}
		}
		return id
	}
	publish := func(v int) {
		t.Helper()
		id := post("/42/execute", gin.H{}, 202)["execution_id"].(string)
		run(id, "", v, 0, "allow")
		task, err := tasks.FindByID(42, 7)
		must(err)
		_, err = tasks.SubmitRevision(ctx, 7, 42, 9, models.SubmitTaskRevision{Version: task.Version, Message: "tested"})
		must(err)
		req := gin.H{"action": "publish", "revision_number": v, "expected_head": v - 1, "message": "publish", "test_execution_id": id}
		preview := post("/42/release-checks", req, 200)
		plan := preview["release"].(map[string]any)
		write, ok := preview["table_write"].(map[string]any)
		if kind == "workflow-write" {
			if !ok || write["target"] != pairLocations[v].output() || write["node"] != "result" || write["mode"] != "append" || write["blocker"] != "authorization" {
				t.Fatalf("wrong production target review: %v", write)
			}
		} else if ok {
			t.Fatal("read-only preview exposed a write")
		}

		if (plan["manual_only"] == true) != (kind == "workflow-write") {
			t.Fatal("incorrect publication scope")
		}
		req["plan_hash"] = plan["plan_hash"]
		post("/42/releases", req, 200)
	}
	task, err := tasks.FindByID(42, 7)
	must(err)
	if flow != nil {
		flow.bind(t, svc, 1)
	} else {
		task.Content["query"] = "SELECT 1 AS value"
		must(tasks.Update(task))
	}
	saveV2 := func() {
		task, err := tasks.FindByID(42, 7)
		must(err)
		if flow != nil {
			task.Content = flow.definition(2)
			must(tasks.Update(task))
			flow.bind(t, svc, 2)
			return
		}
		task.Content["query"] = "SELECT 2 AS value"
		must(tasks.Update(task))
	}
	rollback := func() string {
		req := gin.H{"action": "rollback", "rollback_from": 1, "expected_head": 2, "message": "rollback"}
		req["plan_hash"] = post("/42/release-checks", req, 200)["release"].(map[string]any)["plan_hash"]
		post("/42/releases", req, 200)
		return run(post("/42/releases/3/executions", gin.H{}, 202)["execution_id"].(string), "", 1, 3, "allow")
	}
	publish(1)
	if kind == "workflow-write" {
		// Even a parent missing the manual-only flag cannot turn a real table
		// release into a runnable child. Develop recomputes the effective plan.
		row, err := tasks.Release(ctx, 7, 42, 1)
		must(err)
		for _, trigger := range []string{"manual", "scheduled"} {
			step, token := "write", uuid.NewString()
			until := time.Now().UTC().Add(time.Minute)
			principal, membership, version := int64(9), int64(1), int64(1)
			triggered := 9
			plan := execution.ProductionPlan{
				Release: execution.ReleaseRef{Module: "orchestrator", TaskType: "orchestration", TaskID: 18, Number: 1, Revision: 1, Digest: strings.Repeat("d", 64)},
				Steps:   map[string]execution.ReleaseRef{step: {Module: "develop", TaskType: "workflow", TaskID: 42, Number: 1, Revision: 1, Digest: row.PlanHash}},
			}
			parent := &execution.TaskExecution{
				TenantID: 7, ExecutionID: uuid.NewString(), Module: "orchestrator", TaskType: "orchestration",
				Source: "orchestrator", SourceTaskID: execution.NewSourceTaskIDFromUint(18),
				Status: "running", TriggerType: trigger, CurrentStep: &step, LeaseToken: &token, LeaseExpiresAt: &until,
				ActorPrincipalID: &principal, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, TriggeredBy: &triggered,
				ExecutionConfig: common.JSONMap{"schema_version": execution.ProductionSchema, "production": plan},
				Metadata:        common.JSONMap{"step_results": map[string]any{step: gin.H{"phase": "dispatching", "status": "running"}}},
			}
			must(execution.FreezeDisplayLanguage(parent, "zh-cn"))
			must(executions.Create(ctx, parent))
			id, err := dev.ExecuteWithParamsFromParentExecution(ctx, 42, nil, 7, trigger, "orchestrator", parent.ExecutionID, "workflow")
			if id != "" || !errors.Is(err, service.ErrReleasePlan) {
				t.Fatalf("%s write bypassed release validation: %v", trigger, err)
			}
		}
	}
	// Only pass the peer its temporary directory and TaskProvider address.
	// In particular it must not inherit the PostgreSQL DSN.
	cmd := exec.CommandContext(ctx, peer, "-test.run=^TestProductionPairPeer$", "-test.v")
	cmd.Env = []string{"ADDP_PAIR_KIND=" + kind, "ADDP_PAIR_DIR=" + dir, "ADDP_PAIR_PROVIDER=" + provider.URL}
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	must(err)
	out, err := cmd.StdoutPipe()
	must(err)
	must(cmd.Start())
	done := false
	defer func() {
		in.Close()
		if !done {
			cancel()
			_ = cmd.Wait()
		}
	}()
	type savedRun struct{ revision, release int }
	history := map[string]savedRun{}
	var manualRollback string
	withdrawn := false
	scanner := bufio.NewScanner(out)
	for scanner.Scan() {
		line := scanner.Text()
		action, ok := strings.CutPrefix(line, "CHECKPOINT ")
		if !ok {
			t.Log(line)
			continue
		}
		switch action {
		case "save-v2":
			saveV2()
		case "publish-v2":
			publish(2)
		case "rollback":
			manualRollback = rollback()
		case "manual-only":
			if kind != "workflow-write" {
				t.Fatal("wrong scenario")
			}
			manual := func(v int, denial string) string {
				id := post(fmt.Sprintf("/42/releases/%d/executions", v), gin.H{}, 202)["execution_id"].(string)
				return run(id, "", v, v, denial)
			}
			saveV2()
			history[manual(1, "allow")] = savedRun{1, 1}
			publish(2)
			manual(2, "read")
			manual(2, "write")
			history[manual(2, "allow")] = savedRun{2, 2}
			manualRollback = rollback()
			history[manualRollback] = savedRun{1, 3}
			post("/42/release-withdrawals", gin.H{"action": "offline", "message": "stop", "expected_head": 3}, 200)
			withdrawn = true
		case "blocked", "withdraw":
			code := 409
			if action == "withdraw" {
				code = 200
				withdrawn = true
			}
			post("/42/release-withdrawals", gin.H{"action": "offline", "message": "stop", "expected_head": 3}, code)
		default:
			var parent, receipt string
			var version, target int
			var denial string
			_, err := fmt.Sscanf(action, "run %s %s %d %d %s", &parent, &receipt, &version, &target, &denial)
			must(err)
			child := run(receipt, parent, version, target, denial)
			if denial == "allow" {
				history[child] = savedRun{version, target}
			}
		}
		_, err = fmt.Fprintln(in, "ok")
		must(err)
	}
	must(scanner.Err())
	err = cmd.Wait()
	done = true
	must(err)
	// Use the real User router and history scope, even after withdrawal.
	identityReader := authtest.NewTenantUserAuthContextServer(t, "7", map[string][]string{"Bearer reader": {"develop.task.read", "develop.data_read.execute"}, "Bearer limited": {"develop.task.read"}})
	defer identityReader.Close()
	reader := SetupRouter(&config.Config{SystemServiceURL: identityReader.URL}, db, &DevTaskHandler{devTaskService: svc}, handler, nil, nil, nil, nil, nil, svc, nil, nil, modulelifecycle.NewStandalone("develop"))
	for token, status := range map[string]int{"reader": 200, "limited": 403} {
		req := httptest.NewRequest("GET", "/api/v1/develop/task-definitions/42/releases/3/health", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		reader.ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("release health status %d want %d", out.Code, status)
		}
		if status != 200 {
			continue
		}
		var health execution.ReleaseHealth
		must(json.Unmarshal(out.Body.Bytes(), &health))
		if health.Current == nil || health.Previous == nil || health.Current.Number != 3 || health.Current.Revision != 1 || health.Previous.Number != 2 || health.Previous.Revision != 2 || health.Current.First == nil || health.Previous.First == nil {
			t.Fatalf("missing release history: %s", out.Body.String())
		}
		expected := map[string]bool{manualRollback: true}
		for id, run := range history {
			if run.release == 3 {
				expected[id] = true
			}
		}
		if health.Current.First.ExecutionID != manualRollback || len(health.Current.Recent) != len(expected) {
			t.Fatal("incorrect rollback sample size or first execution")
		}
		for _, item := range health.Current.Recent {
			if !expected[item.ExecutionID] || item.Status != "success" {
				t.Fatal("rollback mixed release identities")
			}
			delete(expected, item.ExecutionID)
		}
	}
	manualOnly := kind == "workflow-write"
	wantRuns := 8
	if manualOnly {
		wantRuns = 3
	}
	if !withdrawn || len(history) != wantRuns {
		t.Fatal("incomplete dual release scenario")
	}
	post("/42/releases/3/executions", gin.H{}, 409)
	for id, saved := range history {
		v := saved.revision
		if flow == nil {
			checkResult(id, v)
		}
		row, err := executions.GetByExecutionID(ctx, id, 7)
		must(err)
		inputs := row.ExecutionConfig["inputs"].(map[string]any)
		origin := inputs["task_origin"].(map[string]any)
		if fmt.Sprint(origin["release_number"]) != fmt.Sprint(saved.release) || fmt.Sprint(origin["revision_number"]) != fmt.Sprint(v) {
			t.Fatal("historical version changed")
		}
		release, err := tasks.Release(ctx, 7, 42, int64(saved.release))
		must(err)
		resources := inputs["production_resources"].([]any)
		if (row.ParentExecutionID == nil) != manualOnly || row.Attempt != 1 || origin["plan_hash"] != release.PlanHash || origin["content_hash"] != release.ContentHash {
			t.Fatal("historical release provenance changed")
		}
		if flow != nil {
			flow.history(t, row, v)
		} else if len(resources) != 1 || fmt.Sprint(resources[0].(map[string]any)["engine_id"]) != "8" {
			t.Fatal("historical query binding changed")
		}
	}
	var count int64
	must(db.Model(&execution.TaskExecution{}).Where("module=? AND parent_execution_id IS NOT NULL", "develop").Count(&count).Error)
	want := int64(9)
	if manualOnly {
		want = 0
	}
	if count != want {
		t.Fatalf("unexpected child executions: %d", count)
	}
	t.Logf("%s: %d successful production runs, rollback #3 and final withdrawal verified", kind, wantRuns)
}
