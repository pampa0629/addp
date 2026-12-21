package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/config"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/google/uuid"
)

func TestPublicGeoPackageWorkflowSubmission(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		saved     bool
		saving    bool
		status    int
		wantState string
		wantCalls int32
	}{
		{"temporary", false, false, 201, "pending", 1},
		{"parent manual", true, false, 201, "pending", 1},
		{"parent scheduled", true, false, 201, "pending", 1},
		{"parent mismatch", true, false, 0, "", 0},
		{"parent expired", true, false, 0, "", 0},
		{"parent scheduled save", true, true, 0, "", 0},
		{"scheduled root", false, false, 0, "", 0},
		{"saved", true, false, 201, "pending", 1},
		{"saved admission rejected", true, false, 201, "pending", 1},
		{"denied", true, false, 403, "rejected", 1},
		{"unknown", false, false, 503, "pending", 1},
		{"wrong layout", false, false, 0, "", 0},
		{"integrity unverified", false, false, 201, "pending", 1},
		{"unknown format", false, false, 0, "", 0},
		{"metadata mismatch", false, false, 0, "", 0},
		{"wrong snapshot identity", false, false, 0, "", 0},
		{"mixed table", false, false, 0, "", 0},
		{"save", false, false, 0, "", 0},
		{"save temporary", false, true, 201, "pending", 1},
		{"single TIFF save", false, true, 201, "pending", 1},
		{"single TIFF save denied", false, true, 403, "rejected", 1},
		{"single TIFF save overwrite", false, true, 0, "", 0},
		{"dual TIFF save", false, true, 201, "pending", 1},
		{"dual TIFF save denied", false, true, 403, "rejected", 1},
		{"dual TIFF save overwrite", false, true, 0, "", 0},
		{"single TIFF save COG direct create", false, true, 201, "pending", 1},
		{"single TIFF save COG saved defaults", true, true, 201, "pending", 1},
		{"single TIFF save COG invalid quality", true, true, 0, "", 0},
		{"single TIFF save COG aliased filename", false, true, 201, "pending", 1},
		{"single TIFF save COG mismatched metadata", false, true, 0, "", 0},
		{"single TIFF save COG revoked", false, true, 201, "pending", 1},
		{"dual TIFF save COG", false, true, 201, "pending", 1},
		{"dual TIFF save COG mixed targets", false, true, 0, "", 0},
		{"dual TIFF save COG replace", false, true, 0, "", 0},
		{"dual TIFF save COG wrong extension", false, true, 0, "", 0},
		{"save task", true, true, 201, "pending", 1},
		{"save denied", false, true, 403, "rejected", 1},
		{"save unknown", true, true, 503, "pending", 1},
		{"save overwrite", false, true, 0, "", 0},
		{"save append", false, true, 0, "", 0},
		{"save multiple", false, true, 0, "", 0},
		{"save traversal", false, true, 0, "", 0},
		{"save nested name", false, true, 0, "", 0},
		{"save wrong format", false, true, 0, "", 0},
		{"save wrong parent", false, true, 0, "", 0},
		{"save missing input", false, true, 0, "", 0},
		{"save connection override", false, true, 0, "", 0},
		{"save mixed source", false, true, 0, "", 0},
		{"save external effect", false, true, 0, "", 0},
		{"other format", false, false, 201, "", 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			db := privateFileSQLiteDB(t)
			if scenario.saved {
				if err := db.Exec(`CREATE TABLE develop.dev_tasks (
            version INTEGER NOT NULL DEFAULT 1, production_bindings TEXT,
 id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL,
 display_name TEXT, dev_type TEXT NOT NULL, content JSON NOT NULL, execution_config JSON,
 editor_layout JSON, timeout INTEGER, description TEXT, tags TEXT, created_by INTEGER,
 updated_by INTEGER, created_at DATETIME, updated_at DATETIME, deleted_at DATETIME,
 status TEXT, last_execution_id TEXT, last_execution_status TEXT, last_run_at DATETIME
 )`).Error; err != nil {
					t.Fatal(err)
				}
			}
			fileRepo := repository.NewFileExecutionRepository(db)
			auth := authtest.NewTenantUserAuthContext("3", "31", []string{"develop.task.execute", "develop.data_read.execute", "develop.data_write.execute"})
			ctx := WithExecutionAuthContext(t.Context(), auth)
			dualTIFF := strings.HasPrefix(scenario.name, "dual TIFF save")
			tiff := dualTIFF || strings.HasPrefix(scenario.name, "single TIFF save")
			const weightsPath = "sources/weights.tif"
			path := "sources/ordinary.bin"
			if tiff {
				path = "sources/reference.tif"
				if scenario.name == "single TIFF save COG aliased filename" {
					path = "sources/reference.bin"
				}
			} else if scenario.name == "metadata mismatch" {
				path = "sources/snapshot.gpkg"
			} else if scenario.name == "other format" {
				path = "sources/snapshot.geojson"
			}

			wantSources := map[string]string{"a": path}
			if dualTIFF {
				wantSources["weights"] = weightsPath
			}

			cog := strings.Contains(scenario.name, "save COG")
			directCreate := scenario.name == "single TIFF save COG direct create"
			revokedCreate := scenario.name == "single TIFF save COG revoked"
			approvalIDs := []string{uuid.NewString()}
			if cog && dualTIFF {
				approvalIDs = append(approvalIDs, uuid.NewString())
			}
			var eaCalls, genericCalls, notifications, admissionCalls atomic.Int32
			server := authtest.NewExecutionServiceServer(t, "3", "addp-develop", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/meta/items/by-catalog-path":
					name := r.URL.Query().Get("catalog_path")
					if r.URL.Query().Get("engine_id") != "11" || (name != path && (!dualTIFF || name != weightsPath)) || r.Header.Get("Authorization") != "Bearer meta-fixture" {
						t.Error("Meta request did not use exact path and tenant service")
					}
					format, kind, layout := "geopackage", "container", "single"
					if tiff {
						format, kind = "tiff", "media"
					}
					switch scenario.name {
					case "wrong layout":
						layout = "multi"
					case "unknown format", "single TIFF save COG mismatched metadata":
						format = "unknown"
					case "metadata mismatch", "other format":
						format, kind = "geojson", "table"
					case "wrong snapshot identity":
						name = "sources/other"
					}
					attributes := map[string]interface{}{"item": map[string]interface{}{"format": format, "layout": layout, "data_type": kind}}
					if scenario.name == "integrity unverified" {
						attributes["format_info"] = map[string]interface{}{"geopackage": map[string]interface{}{"integrity_verified": false}}
					}
					_ = json.NewEncoder(w).Encode(commonModels.MetaItem{ID: 19, TenantID: 3, EngineID: 11, FullName: name, ItemType: "file",
						Attributes: attributes})
				case "/api/v1/system/auth/execution-authorizations/develop-file-workflows", "/api/v1/system/runtime/execution-authorizations/develop-file-workflows":
					eaCalls.Add(1)
					var request struct {
						ExecutionID  string `json:"execution_id"`
						IntentDigest string `json:"intent_digest"`
					}
					credential := "addp_at_user"
					if strings.HasPrefix(scenario.name, "parent ") {
						credential = "addp_at_fixture_service"
						if r.URL.Path != "/api/v1/system/runtime/execution-authorizations/develop-file-workflows" {
							t.Error("child used root credential endpoint")
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || r.Header.Get("Authorization") != "Bearer "+credential {
						t.Error("bad precise issuance request", err)
						w.WriteHeader(500)
						return
					}
					pending, err := fileRepo.Read(r.Context(), 3, request.ExecutionID)
					if err != nil {
						t.Error("issuance occurred before pending was visible", err)
						w.WriteHeader(500)
						return
					}
					digest, _ := pending.Intent.Digest()
					if pending.AdmissionState != "pending" || pending.AuthorizationID != "" || digest != request.IntentDigest ||
						(len(pending.Intent.Targets) != 0) != scenario.saving || len(pending.Intent.Sources) != len(wantSources) {
						t.Error("wrong pending intent")
					}
					if scenario.status != 201 {
						w.WriteHeader(scenario.status)
						return
					}
					var targetVersion []string
					if scenario.saving {
						names := []string{"result.gpkg"}
						if cog {
							names = []string{"direction.tif"}
							if dualTIFF {
								names = append(names, "accumulation.tif")
							}
						}
						if len(pending.Intent.Targets) != len(names) {
							t.Error("wrong number of frozen targets")
						}
						for index, target := range pending.Intent.Targets {
							if index >= len(names) || target.Target.EngineID != 12 ||
								target.Target.StringPath() != "outputs/"+names[index] || target.Mode != "fail" ||
								target.NodeID != []string{"save_result", "second_save"}[index] {
								t.Error("target was not frozen exactly")
							}
							targetVersion = append(targetVersion, "4")
						}
					}
					format := "geopackage"
					if tiff {
						format = "tiff"
					}
					refs := make([]execution.DevelopFileSourceReference, 0, len(wantSources))
					for _, source := range pending.Intent.Sources {
						if source.Target.StringPath() != wantSources[source.NodeID] {
							t.Errorf("unexpected source binding: %s %v", source.NodeID, source.Target)
						}
						refs = append(refs, execution.DevelopFileSourceReference{
							Target: source.Target, ItemFingerprint: commonModels.GenerateItemFingerprint(11, source.Target.StringPath()),
							Format: format, BoundaryHash: strings.Repeat("b", 64), EngineVersion: "2",
						})
					}
					scope, err := execution.NewDevelopBoundFileScope(pending.Intent, refs, targetVersion)
					if err != nil {
						t.Error(err)
						w.WriteHeader(500)
						return
					}
					scopeDigest, _ := scope.Digest()
					w.WriteHeader(201)
					_ = json.NewEncoder(w).Encode(client.IssuedDevelopFileAuthorization{
						Authorization: client.IssuedExecutionAuthorization{ID: "9", ExecutionID: request.ExecutionID, Audience: "develop", TenantID: "3", ActorPrincipalID: "31",
							TenantMembershipID: pending.Actor.TenantMembershipID, IssuedAuthorizationVersion: pending.Actor.AuthorizationVersion,
							SourceType: "user", Accesses: []client.ExecutionEngineAccessScope{{EngineID: "11", Effects: []string{"read"}}}, ExpiresAt: time.Now().Add(time.Hour)},
						Scope: *scope, ScopeDigest: scopeDigest,
					})
				case "/api/v1/system/execution-authorizations/9/develop-file-admission-checks":
					if r.Header.Get("Authorization") != "Bearer addp_at_current_machine" {
						t.Error("admission used a retained user credential")
					}
					var request client.DevelopFileAdmissionRequest
					if json.NewDecoder(r.Body).Decode(&request) != nil {
						t.Error("invalid observation request")
					}
					now := time.Now().UTC()
					reply := map[string]any{"authorization_id": "9", "execution_id": request.ExecutionID,
						"expected_attempt": request.ExpectedAttempt, "scope_digest": request.ScopeDigest,
						"observed_at": now, "expires_at": now.Add(time.Minute)}
					check := admissionCalls.Add(1)
					switch {
					case check == 1 && !directCreate:
						reply["state"] = "awaiting_approval"
						reply["approved_count"] = len(approvalIDs) - 1
						reply["pending_target_indices"] = []int{len(approvalIDs) - 1}
						reply["approval_deadline"] = now.Add(10 * time.Minute)
					case revokedCreate:
						reply["state"] = "rejected"
					default:
						reply["state"], reply["approval_ids"] = "ready", approvalIDs
					}
					_ = json.NewEncoder(w).Encode(reply)
				case "/api/v1/system/auth/execution-authorizations":
					genericCalls.Add(1)
					var req client.IssueExecutionAuthorizationRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
					}
					w.WriteHeader(201)
					_ = json.NewEncoder(w).Encode(client.IssuedExecutionAuthorization{ID: "9", ExecutionID: req.ExecutionID, Audience: "develop", TenantID: "3", ActorPrincipalID: "31",
						TenantMembershipID: *auth.Context.TenantMembershipID, IssuedAuthorizationVersion: auth.Authorization.AuthorizationVersion, SourceType: "user",
						Accesses: req.Accesses, ExpiresAt: time.Now().Add(time.Hour)})
				default:
					t.Error("unexpected request", r.URL.Path)
					w.WriteHeader(500)
				}
			}), "addp_at_current_machine")
			defer server.Close()

			e := NewDevExecutor(repository.NewDevTaskRepository(db), execution.NewTaskExecutionRepository(db), nil,
				fileSubmissionDiscovery(t), client.NewMetaClient(server.URL, staticServiceTokenSource("meta-fixture")),
				NewSQLEngineService(&config.Config{}, client.NewSystemServiceClient(server.URL, staticServiceTokenSource("addp_at_fixture_service"), server.Client()),
					client.NewSystemExecutionAuthorizationClient(server.URL, server.Client())), nil, nil)
			e.fileExecutions = fileRepo
			e.SetExecutionNotifier(func() { notifications.Add(1) })
			load := "load"
			if tiff {
				load = "raster_load"
			}
			nodes := []interface{}{map[string]interface{}{"id": "a", "operator": load, "params": map[string]interface{}{
				"locator": "addp://engine/11/path/" + path + "?type=file&item_id=999",
			}, "depends_on": []interface{}{}}}
			switch scenario.name {
			case "mixed table":
				nodes = append(nodes, map[string]interface{}{"id": "b", "operator": "load", "params": map[string]interface{}{
					"locator": "addp://engine/11/path/public/table?type=table",
				}, "depends_on": []interface{}{}})
			case "save":
				nodes = append(nodes, map[string]interface{}{"id": "b", "operator": "save", "params": map[string]interface{}{
					"target_parent_locator": "addp://engine/11/path/outputs?type=directory", "target_name": "result.gpkg",
				}, "depends_on": []interface{}{"a"}})
			}
			if dualTIFF {
				nodes = append(nodes, map[string]interface{}{"id": "weights", "operator": "raster_load", "params": map[string]interface{}{
					"locator": "addp://engine/11/path/" + weightsPath + "?type=file",
				}, "depends_on": []interface{}{}})
			}
			if scenario.saving {
				params := map[string]interface{}{"input_df": map[string]interface{}{"$ref": "a"}, "mode": "fail", "target_parent_locator": "addp://engine/12/path/outputs?type=directory", "target_name": "result.gpkg"}
				switch scenario.name {
				case "save overwrite", "single TIFF save overwrite", "dual TIFF save overwrite":
					params["mode"] = "replace"
				case "save append":
					params["mode"] = "append"
				case "save traversal":
					params["target_name"] = "../result.gpkg"
				case "save nested name":
					params["target_name"] = "nested/result.gpkg"
				case "save wrong format":
					params["target_name"] = "result.geojson"
				case "save wrong parent":
					params["target_parent_locator"] = "addp://engine/12/path/outputs?type=bucket"
				case "save missing input":
					delete(params, "input_df")
				case "save connection override":
					params["connection_info"] = map[string]interface{}{"host": "forbidden"}
				case "save mixed source":
					nodes = append(nodes, map[string]interface{}{"id": "other", "operator": "load", "params": map[string]interface{}{"locator": "addp://engine/11/path/public/table?type=table"}, "depends_on": []interface{}{}})
				case "save external effect":
					nodes = append(nodes, map[string]interface{}{"id": "external", "operator": "external", "params": map[string]interface{}{}, "depends_on": []interface{}{}})
				}
				operator := "save"
				if cog {
					operator = "raster_save"
					delete(params, "input_df")
					delete(params, "mode")
					params["input_raster"] = map[string]interface{}{"$ref": "a"}
					params["profile"], params["write_mode"], params["target_name"] = "cog", "create", "direction.tif"
					if scenario.saved {
						params["compression"], params["blocksize"], params["overview_resampling"] = "DEFLATE", 512, "nearest"
						params["jpeg_quality"] = 90
						if scenario.name == "single TIFF save COG invalid quality" {
							params["jpeg_quality"] = map[string]interface{}{"$ref": "a"}
						}
					}
					if scenario.name == "dual TIFF save COG replace" {
						params["write_mode"] = "replace"
					}
					if scenario.name == "dual TIFF save COG wrong extension" {
						params["target_name"] = "direction.png"
					}
				}
				nodes = append(nodes, map[string]interface{}{"id": "save_result", "operator": operator, "params": params, "depends_on": []interface{}{"a"}})
				if cog && dualTIFF {
					second := map[string]interface{}{"input_raster": map[string]interface{}{"$ref": "weights"}, "profile": "cog",
						"write_mode": "create", "target_name": "accumulation.tif", "target_parent_locator": params["target_parent_locator"]}
					secondOperator := "raster_save"
					if scenario.name == "dual TIFF save COG mixed targets" {
						secondOperator = "save"
						second = map[string]interface{}{"input_df": map[string]interface{}{"$ref": "weights"}, "mode": "fail",
							"target_name": "mixed.gpkg", "target_parent_locator": params["target_parent_locator"]}
					}
					nodes = append(nodes, map[string]interface{}{"id": "second_save", "operator": secondOperator, "params": second, "depends_on": []interface{}{"weights"}})
				}
				if scenario.name == "save multiple" {
					nodes = append(nodes, map[string]interface{}{"id": "second_save", "operator": "save", "params": params, "depends_on": []interface{}{"a"}})
				}
			}
			content := map[string]interface{}{"workflow_definition": map[string]interface{}{"tasks": nodes}}
			cfg := map[string]interface{}{"engine_id": float64(50)}
			var id string
			var err error
			if scenario.saved {
				task := &models.DevTask{TenantID: 3, Name: "saved", DevType: "workflow", Content: content, ExecutionConfig: cfg, Timeout: 300}
				if err := e.devTaskRepo.Create(task); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(scenario.name, "parent ") {
					pool, _ := db.DB()
					conn, connErr := pool.Conn(ctx)
					if connErr != nil {
						t.Fatal(connErr)
					}
					if regErr := conn.Raw(func(raw any) error {
						return raw.(interface{ RegisterFunc(string, any, bool) error }).RegisterFunc("clock_timestamp", func() string { return time.Now().UTC().Format("2006-01-02 15:04:05") }, false)
					}); regErr != nil {
						t.Fatal(regErr)
					}
					if closeErr := conn.Close(); closeErr != nil {
						t.Fatal(closeErr)
					}
					_, principal, member, version := executionActorIDs(auth)
					by := int(principal)
					stamp := time.Now().UTC()
					expiry := stamp.Add(time.Minute)
					owner, token := "parent-submission", uuid.NewString()
					trigger := "scheduled"
					if scenario.name == "parent manual" {
						trigger = "manual"
					}
					if scenario.name == "parent expired" {
						expiry = stamp.Add(-time.Minute)
					}
					parent := &execution.TaskExecution{TenantID: 3, ExecutionID: uuid.NewString(), Module: "orchestrator", TaskType: "orchestration", Source: "orchestrator", Status: "running", ExecutionBoundary: "bounded", TriggerType: trigger, TriggeredBy: &by, ActorPrincipalID: &principal, ActorTenantMembershipID: &member, IssuedAuthorizationVersion: &version, Attempt: 1, MaxAttempts: 1, StartedAt: &stamp, LeaseOwner: &owner, LeaseToken: &token, LeaseExpiresAt: &expiry, ExecutionConfig: commonModels.JSONMap{}}
					if freezeErr := execution.FreezeDisplayLanguage(parent, "en"); freezeErr != nil {
						t.Fatal(freezeErr)
					}
					if createErr := db.Create(parent).Error; createErr != nil {
						t.Fatal(createErr)
					}
					if scenario.name == "parent mismatch" {
						trigger = "manual"
					}
					id, err = e.ExecuteWithParamsFromParentExecution(t.Context(), task.ID, nil, 3, trigger, "orchestrator", parent.ExecutionID, "workflow")
				} else {
					id, err = e.ExecuteWithParams(ctx, task.ID, nil, 3, 31, "addp_at_user")
				}
				var persisted models.DevTask
				if readErr := db.First(&persisted, task.ID).Error; readErr != nil || persisted.LastExecutionID != nil {
					t.Fatal("an unstarted submission changed the last actual run", readErr)
				}
			} else {
				trigger := "manual"
				if scenario.name == "scheduled root" {
					trigger = "scheduled"
				}
				id, err = e.ExecuteContent(ctx, "workflow", content, cfg, nil, 3, 31, "addp_at_user", trigger, 300, "")
			}
			success := scenario.status == 201
			if success != (err == nil && id != "") {
				t.Fatal("unexpected submission result", id, err)
			}
			expectedPrecise, expectedGeneric := scenario.wantCalls, int32(0)
			if scenario.name == "other format" {
				expectedPrecise, expectedGeneric = 0, 1
			}
			if eaCalls.Load() != expectedPrecise || genericCalls.Load() != expectedGeneric {
				t.Fatal("unexpected authorization path", eaCalls.Load(), genericCalls.Load(), err)
			}
			if (notifications.Load() == 1) != success {
				t.Fatal("unexpected execution wakeup", notifications.Load(), err)
			}
			var rows []models.FileExecution
			if err := db.Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			if scenario.wantState == "" {
				if len(rows) != 0 {
					t.Fatal("unexpected private execution")
				}
				if scenario.name != "other format" {
					var count int64
					if countErr := db.Model(&execution.TaskExecution{}).Where("module=?", "develop").Count(&count).Error; countErr != nil || count != 0 {
						t.Fatal("rejected input left an execution behind", count, countErr)
					}
				}
				return
			}
			if len(rows) != 1 || rows[0].AdmissionState != scenario.wantState || (len(rows[0].IssuedAuthorizationJSON) != 0) != success {
				t.Fatal("wrong durable admission state", len(rows))
			}
			if _, lease, err := repository.NewExecutionRepository(db).ClaimNext("workflow", t.Context(), "fixture", time.Now(), time.Minute, nil); err != nil || lease != nil {
				t.Fatal("private execution was claimable before ready", lease, err)
			}
			if scenario.saving && success {
				sdk := client.NewSystemServiceClient(server.URL, staticServiceTokenSource("addp_at_current_machine"), server.Client())
				e.workflowEngine = NewWorkflowEngineService(sdk)
				service, createErr := NewExecutionService(e, repository.NewExecutionRepository(db), fileRepo, "submission-fixture")
				if createErr != nil {
					t.Fatal(createErr)
				}
				if recoverErr := service.RecoverPrivateFiles(ctx); recoverErr != nil {
					t.Fatal(recoverErr)
				}
				expectedChecks := int32(1)
				if !directCreate {
					pending, readErr := fileRepo.Read(ctx, 3, id)
					if readErr != nil || pending.AdmissionState != "pending" {
						t.Fatal("approval wait activated execution", readErr)
					}
					if _, lease, claimErr := repository.NewExecutionRepository(db).ClaimNext("workflow", ctx, "fixture", time.Now(), time.Minute, nil); claimErr != nil || lease != nil {
						t.Fatal("unapproved save was claimable", claimErr)
					}
					if recoverErr := service.RecoverPrivateFiles(ctx); recoverErr != nil {
						t.Fatal(recoverErr)
					}
					expectedChecks++
				}
				if revokedCreate {
					facts, readErr := fileRepo.Read(ctx, 3, id)
					if readErr != nil || facts.AdmissionState != "rejected" ||
						facts.AuthorizationID != "9" || eaCalls.Load() != 1 || genericCalls.Load() != 0 {
						t.Fatalf("revocation changed the original EA or admitted a fallback: %#v, %v", facts, readErr)
					}
					if _, lease, claimErr := repository.NewExecutionRepository(db).ClaimNext("workflow", ctx, "fixture", time.Now(), time.Minute, nil); claimErr != nil || lease != nil {
						t.Fatal("revoked save was claimable", claimErr)
					}
					return
				}
				ready, readErr := fileRepo.Read(ctx, 3, id)
				if readErr != nil || ready.AdmissionState != "ready" || ready.AuthorizationID != "9" || ready.BoundScope.Targets[0].EngineVersion != "4" {
					t.Fatal("original save scope did not activate", readErr)
				}
				if scenario.name == "single TIFF save COG saved defaults" {
					projected, err := fileWorkflowRuntimeDefinition(ready)
					if err != nil || !strings.Contains(string(ready.ConfigJSON), `"jpeg_quality":90`) ||
						strings.Contains(projected, "jpeg_quality") || !strings.Contains(projected, `"compression":"DEFLATE"`) ||
						!strings.Contains(projected, `"blocksize":512`) || !strings.Contains(projected, `"overview_resampling":"nearest"`) {
						t.Fatalf("saved COG options not projected correctly: %s, %v", projected, err)
					}
				}
				if _, lease, claimErr := repository.NewExecutionRepository(db).ClaimNext("workflow", ctx, "fixture", time.Now(), time.Minute, nil); claimErr != nil || lease == nil || lease.ExecutionID != id || lease.Attempt != 1 {
					t.Fatal("approved original save was not claimable", claimErr)
				}
				if eaCalls.Load() != 1 || genericCalls.Load() != 0 || admissionCalls.Load() != expectedChecks {
					t.Fatal("save reissued or used generic authorization")
				}
			}
			if scenario.name == "saved admission rejected" {
				facts, readErr := fileRepo.Read(ctx, 3, id)
				if readErr != nil {
					t.Fatal(readErr)
				}
				now := time.Now()
				if err := fileRepo.ApplyAdmission(ctx, 3, id, client.DevelopFileAdmissionObservation{
					AuthorizationID: facts.AuthorizationID, ExecutionID: id, ExpectedAttempt: 1, ScopeDigest: facts.ScopeDigest,
					State: "rejected", ObservedAt: now, ExpiresAt: now.Add(time.Minute),
				}); err != nil {
					t.Fatal(err)
				}
				facts, readErr = fileRepo.Read(ctx, 3, id)
				var task models.DevTask
				if readErr != nil || facts.AdmissionState != "rejected" || db.First(&task).Error != nil || task.LastExecutionID != nil {
					t.Fatal("rejected observation changed the last actual run or left admission pending", readErr)
				}
			}
			if scenario.name == "temporary" {
				var old execution.TaskExecution
				if err := db.Where("execution_id = ?", id).First(&old).Error; err != nil {
					t.Fatal(err)
				}
				task, err := devRuntimeTaskFromExecution(&old)
				if err != nil {
					t.Fatal(err)
				}
				worker := &ExecutionService{executor: e}
				if _, err := worker.workflowAuthorization(ctx, &old, execution.Lease{}, task); err == nil {
					t.Fatal("old generic worker accepted a protected GeoPackage route")
				}
				child := uuid.New()
				if _, err := e.prepareWorkflowExecutionAuthorizationFromExecution(ctx, task, 3, uuid.New(), child,
					execution.Lease{ExecutionID: child.String(), TenantID: 3, Attempt: 1, Token: uuid.NewString()}); err == nil {
					t.Fatal("parent authorization accepted a protected GeoPackage route")
				}
				if genericCalls.Load() != 0 || eaCalls.Load() != 1 {
					t.Fatal("generic or parent fallback issued another authorization")
				}
			}

		})
	}
}

func fileSubmissionDiscovery(t *testing.T) *OperatorDiscoveryService {
	t.Helper()
	capabilities, err := plugin.MarshalEngineCapabilities(plugin.NewWorkflowCapabilities("geopython_workflow", plugin.WorkflowRuntimeAPIAddpV1))
	if err != nil {
		t.Fatal(err)
	}
	capJSON := commonModels.JSONString(capabilities)
	return &OperatorDiscoveryService{
		getRuntimeDescriptor: func(_ context.Context, tenant, engine uint) (*commonModels.EngineRuntimeDescriptor, error) {
			if tenant == 3 && (engine == 11 || engine == 12) {
				return &commonModels.EngineRuntimeDescriptor{ID: engine, EngineType: "nfs", LifecycleState: "active"}, nil
			}
			return &commonModels.EngineRuntimeDescriptor{ID: 50, EngineType: "geopython_workflow", LifecycleState: "active", ConnectionStatus: commonModels.EngineConnectionOnline,
				Capabilities: &capJSON, RuntimeEndpoint: &commonModels.EngineRuntimeEndpoint{Protocol: "http", Host: "fixture", Port: 8099}}, nil
		},
		listWorkflowOperators: func(context.Context, *commonModels.Engine) ([]commonModels.OperatorDescriptor, error) {
			return []commonModels.OperatorDescriptor{
				{ID: "external", Name: "external", EngineType: "geopython_workflow", ExecutionModes: []string{"workflow"}, Effects: []string{"external_effect"}},
				{ID: "load", Name: "load", EngineType: "geopython_workflow", ExecutionModes: []string{"workflow"}, Effects: []string{"read"},
					Parameters: []commonModels.ParameterDescriptor{{Name: "connection_info"}, {Name: "schema"}, {Name: "table"}, {Name: "path"}}},
				{ID: "raster_load", Name: "raster_load", EngineType: "geopython_workflow", ExecutionModes: []string{"workflow"}, Effects: []string{"read"},
					Parameters: []commonModels.ParameterDescriptor{{Name: "access_plan"}}},
				{ID: "raster_save", Name: "raster_save", EngineType: "geopython_workflow", ExecutionModes: []string{"workflow"}, Effects: []string{"write"},
					Parameters: []commonModels.ParameterDescriptor{
						{Name: "access_plan"}, {Name: "input_raster"}, {Name: "profile"},
						{Name: "compression", Type: "string"}, {Name: "blocksize", Type: "integer"},
						{Name: "overview_resampling", Type: "string"}, {Name: "jpeg_quality", Type: "integer"},
					}},
				{ID: "save", Name: "save", EngineType: "geopython_workflow", ExecutionModes: []string{"workflow"}, Effects: []string{"write"},
					Parameters: []commonModels.ParameterDescriptor{{Name: "input_df"}, {Name: "connection_info"}, {Name: "schema"}, {Name: "table"}, {Name: "path"}, {Name: "mode"}}},
			}, nil
		},
	}
}

func TestPrivateMixedRasterFreezesExactInputsAndCOGTarget(t *testing.T) {
	raw := json.RawMessage(`{"content":{"workflow_definition":{"tasks":[
		{"id":"points","operator":"load","params":{"locator":"addp://engine/11/path/source/points.gpkg?type=file"},"depends_on":[]},
		{"id":"grid","operator":"raster_load","params":{"locator":"addp://engine/12/path/source/grid.tif?type=file","source_crs":"EPSG:3857"},"depends_on":[]},
		{"id":"sample","operator":"raster_interpolate_idw","params":{"input_gdf":{"$ref":"points"},"reference_raster":{"$ref":"grid"},"field":"weight","radius_metres":10},"depends_on":["points","grid"]},
		{"id":"save","operator":"raster_save","params":{"input_raster":{"$ref":"sample"},"profile":"cog","write_mode":"create","target_parent_locator":"addp://engine/13/path/outputs?type=directory","target_name":"result.tif","blocksize":128},"depends_on":["sample"]}
	]}}}`)
	facts := client.DevelopFileExecutionFacts{ConfigJSON: raw, Intent: execution.DevelopFileIntent{
		Sources: []execution.DevelopFileSourceIntent{{NodeID: "points", Target: plugin.FileItemPath(11, "source/points.gpkg")}, {NodeID: "grid", Target: plugin.FileItemPath(12, "source/grid.tif")}},
		Targets: []execution.DevelopFileTargetIntent{{NodeID: "save", Target: plugin.FileItemPath(13, "outputs/result.tif"), Mode: "fail"}},
	}}
	projected, err := fileWorkflowRuntimeDefinition(&facts)
	if err != nil || strings.Contains(projected, "addp://") || strings.Contains(projected, "write_mode") ||
		!strings.Contains(projected, `"source_crs":"EPSG:3857"`) || !strings.Contains(projected, `"blocksize":128`) {
		t.Fatalf("unexpected private projection: %s; %v", projected, err)
	}
	for _, quality := range []string{"1", "100", "0", "101", "90.5", `"90"`, "null"} {
		facts.ConfigJSON = json.RawMessage(strings.Replace(string(raw), `"blocksize":128`, `"blocksize":128,"jpeg_quality":`+quality, 1))
		got, err := fileWorkflowRuntimeDefinition(&facts)
		valid := quality == "1" || quality == "100"
		if (err == nil) != valid || valid && got != projected {
			t.Fatalf("unexpected COG projection for jpeg_quality=%s: %s, %v", quality, got, err)
		}
	}
	for _, changed := range []string{
		strings.Replace(string(raw), "source/grid.tif", "source/elsewhere.tif", 1),
		strings.Replace(string(raw), `"profile":"cog"`, `"profile":"geotiff"`, 1),
		strings.Replace(string(raw), `"write_mode":"create"`, `"write_mode":"replace"`, 1),
		strings.Replace(string(raw), `"source_crs":"EPSG:3857"`, `"access_plan":{}`, 1),
		strings.Replace(string(raw), "result.tif", "existing.tif", 1),
	} {
		facts.ConfigJSON = json.RawMessage(changed)
		if _, err := fileWorkflowRuntimeDefinition(&facts); err == nil {
			t.Fatal("changed or unbound I/O was accepted")
		}
	}
}
