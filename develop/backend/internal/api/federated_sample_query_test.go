package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/config"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/service"
	"github.com/addp/develop/backend/internal/trino"
	"github.com/gin-gonic/gin"
)

func TestFederatedSampleReportsTableUnavailableInRequestedLanguage(t *testing.T) {
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.GET("/engines/:id/sample-query", func(c *gin.Context) {
		err := fmt.Errorf("private JDBC detail: %w", trino.ErrSourceTableUnavailable)
		(&QueryHandler{}).writeSQLExecutionError(c, err)
	})
	for _, test := range []struct {
		language string
		message  string
	}{
		{"zh-cn", "当前查询连接看不到所选表。请核对表名和来源连接账号的读取权限。"},
		{"en", "The selected table is not visible to the current query connection. Check the table name and the source connection account's read permissions."},
	} {
		t.Run(test.language, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/engines/42/sample-query", nil)
			request.Header.Set("Accept-Language", test.language)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			var body map[string]string
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"error_code": "table_not_found", "error": test.message}
			if response.Code != http.StatusBadRequest || !reflect.DeepEqual(body, want) {
				t.Fatalf("status=%d body=%#v", response.Code, body)
			}
		})
	}
}

type samplePreparedGate struct {
	allowQueryProtectionGate
	deny bool
}

func (g samplePreparedGate) BeginFederatedQuery(ctx context.Context, _ uint, prepare func(context.Context) (plugin.PreparedFederatedQuery, error)) (plugin.PreparedFederatedQuery, func(), error) {
	if g.deny {
		return nil, nil, protection.ErrRequired
	}
	p, err := prepare(ctx)
	if err != nil {
		return nil, nil, err
	}
	return p, func() { _ = p.Close(context.Background()) }, nil
}

func TestSelectedFederatedSamplePreservesSourceAndUsesAuthorizationProtectionAndOneCandidate(t *testing.T) {
	for _, test := range []struct {
		name         string
		rows         bool
		denied       bool
		protected    bool
		sourceDenied bool
		want         int
	}{
		{"nonempty", true, false, false, false, 200}, {"empty", false, false, false, false, 422},
		{"authorization_denied", true, true, false, false, 403}, {"protected", true, false, true, false, 403},
		{"source_denied", true, false, false, true, 403},
		{"prepare_timeout", false, false, false, false, 504},
		{"unmatched_source", false, false, false, false, 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			spark, _ := plugin.Get("spark")
			encodeCaps := func(c plugin.EngineCapabilities) *commonModels.JSONString {
				raw, _ := json.Marshal(c)
				result := commonModels.JSONString(raw)
				return &result
			}
			target := commonModels.EngineRuntimeDescriptor{ID: 90, Name: "Spark Cluster", EngineType: "spark", LifecycleState: "active", ConnectionStatus: "online", Capabilities: encodeCaps(spark.Capabilities())}
			actorCaps := plugin.NewFederatedQueryCapabilities("spark_workflow", "addp.query-runtime/v1", spark.Capabilities().Compute.Query.Federation.SourceEngineTypes, nil)
			actorCaps.Compute.Query.Federation.ExecutionAudience = "spark"
			actorCaps.Compute.Query.Federation.TargetEngineTypes = []string{"spark"}
			actor := commonModels.EngineRuntimeDescriptor{ID: 99, EngineType: "spark_workflow", IsBuiltin: true, LifecycleState: "active", ConnectionStatus: "online", Capabilities: encodeCaps(actorCaps)}
			rawPG, _ := dbbridge.GenerateCapabilities("postgresql")
			pgCaps := commonModels.JSONString(rawPG)
			source := commonModels.EngineRuntimeDescriptor{ID: 12, Name: "Business PostgreSQL", EngineType: "postgresql", LifecycleState: "active", ConnectionStatus: "online", Capabilities: &pgCaps}
			issued, prepares, executes, closes := 0, 0, 0, 0
			query := "SELECT *\nFROM `Business_PostgreSQL`.` schema.with dot `.` 原名``表 `\nLIMIT 10"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/system/runtime/engine-descriptors/90":
					_ = json.NewEncoder(w).Encode(target)
				case "/api/v1/system/runtime/engine-descriptors/99":
					_ = json.NewEncoder(w).Encode(actor)
				case "/api/v1/system/runtime/engine-descriptors/12":
					_ = json.NewEncoder(w).Encode(source)
				case "/api/v1/system/runtime/engine-descriptors":
					_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": []commonModels.EngineRuntimeDescriptor{actor, source}, "total": 2, "page": 1, "page_size": 100})
				case "/api/v1/meta/items/7/ancestors":
					_ = json.NewEncoder(w).Encode(commonModels.MetaItemAncestors{Item: commonModels.MetaItem{ID: 7, TenantID: 7, EngineID: 12, NodeID: 3, ItemType: "table", Name: " 原名`表 "}, Ancestors: []commonModels.MetaNode{{ID: 3, TenantID: 7, EngineID: 12, NodeType: "schema", Name: " schema.with dot ", FullName: "namespace"}}})
				case "/api/v1/system/auth/execution-authorizations":
					issued++
					var req commonClient.IssueExecutionAuthorizationRequest
					_ = json.NewDecoder(r.Body).Decode(&req)
					if req.Audience != "spark" || !reflect.DeepEqual(req.Accesses, []commonClient.ExecutionEngineAccessScope{{EngineID: "12", Effects: []string{"read"}}, {EngineID: "90", Effects: []string{"read"}}}) {
						t.Errorf("unexpected grant scope: %+v", req)
					}
					if test.denied {
						w.WriteHeader(403)
						_, _ = w.Write([]byte(`{"error_code":"execution_authorization_denied"}`))
						return
					}
					w.WriteHeader(201)
					_ = json.NewEncoder(w).Encode(commonClient.IssuedExecutionAuthorization{ID: "77", TenantID: "7", ActorPrincipalID: "1", TenantMembershipID: "9", IssuedAuthorizationVersion: "3", Audience: "spark", ExecutionID: req.ExecutionID, Accesses: req.Accesses, ExpiresAt: time.Now().Add(time.Minute)})
				case "/api/v1/system/engine-access/read-observations/develop-query":
					var observation commonClient.DevelopQueryReadRequest
					if err := json.NewDecoder(r.Body).Decode(&observation); err != nil || observation.SampleCredential != "addp_at_user" || observation.EngineVersion != "4" || observation.SourceVersions["12"] != "5" {
						t.Error("sample observation did not carry the same user and engine versions")
					}
					if test.sourceDenied {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					_ = json.NewEncoder(w).Encode(commonClient.DevelopQueryReadObservation{ObservedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)})
				case "/api/v1/queries":
					prepares++
					if test.name == "prepare_timeout" || test.name == "unmatched_source" {
						code := "query_timeout"
						if test.name == "unmatched_source" {
							code = "query_source_not_authorized"
						}
						w.WriteHeader(test.want)
						_ = json.NewEncoder(w).Encode(map[string]string{"error_code": code, "error": "private fixture text"})
						return
					}
					var req plugin.FederatedQueryRequest
					_ = json.NewDecoder(r.Body).Decode(&req)
					if req.Query != query || req.TargetEngineID != 90 || !reflect.DeepEqual(req.SourceEngineIDs, []uint{12}) {
						t.Errorf("wrong query or source: %+v", req)
					}
					w.WriteHeader(201)
					_ = json.NewEncoder(w).Encode(map[string]interface{}{"query_id": "9a21ab1a-2900-42a5-ae91-821339b3fcdd", "target_engine_version": "4", "sources": []map[string]interface{}{{"engine_id": 12, "engine_type": "postgresql", "version": "5"}}, "engine_read_scope": map[string]interface{}{"engine_ids": []uint{12}}, "read_set": &plugin.QueryReadSet{Paths: []plugin.EngineCatalogPath{plugin.TabularItemPath(12, "schema", " schema.with dot ", " 原名`表 ")}}})
				case "/api/v1/queries/9a21ab1a-2900-42a5-ae91-821339b3fcdd/execute":
					executes++
					rows := []map[string]interface{}{}
					if test.rows {
						rows = append(rows, map[string]interface{}{"id": 1})
					}
					_ = json.NewEncoder(w).Encode(map[string]interface{}{"columns": []string{"id"}, "fields": []map[string]interface{}{{"name": "id", "type": "int"}}, "rows": rows})
				case "/api/v1/queries/9a21ab1a-2900-42a5-ae91-821339b3fcdd":
					closes++
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected enumeration or fallback: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			endpoint, _ := url.Parse(server.URL)
			port, _ := strconv.Atoi(endpoint.Port())
			actor.RuntimeEndpoint = &commonModels.EngineRuntimeEndpoint{Protocol: "http", Host: endpoint.Hostname(), Port: port}
			system := commonClient.NewSystemServiceClient(server.URL, staticDevelopServiceTokens("fixture"), server.Client())
			federated := service.NewFederatedQueryService(system, commonClient.NewMetaClient(server.URL, staticDevelopServiceTokens("fixture")))
			federated.SetProtectionGate(samplePreparedGate{deny: test.protected})
			sql := service.NewSQLEngineService(&config.Config{}, system, commonClient.NewSystemExecutionAuthorizationClient(server.URL, nil))
			router := gin.New()
			router.Use(commoni18n.I18nMiddleware())
			router.GET("/engines/:id/sample-query", func(c *gin.Context) {
				setTenantAuthContextForTest(c, 7, 1)
				NewQueryHandler(sql, federated).GetSampleQuery(c)
			})
			request := httptest.NewRequest("GET", "/engines/90/sample-query?locator="+url.QueryEscape("addp://engine/12/path/forged/table?type=table&item_id=7"), nil)
			request.Header.Set("Authorization", "Bearer addp_at_user")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != test.want || issued != 1 {
				t.Fatalf("status=%d body=%s issued=%d", response.Code, response.Body.String(), issued)
			}
			if test.denied || test.protected {
				if test.protected && !strings.Contains(response.Body.String(), `"error_code":"data_protection_required"`) {
					t.Fatalf("protection refusal was misclassified: %s", response.Body.String())
				}
				if prepares+executes+closes != 0 {
					t.Fatal("refused query reached Runtime")
				}
				return
			}
			if test.name == "prepare_timeout" || test.name == "unmatched_source" {
				wantCode := "query_preparation_timeout"
				if test.name == "unmatched_source" {
					wantCode = "source_reference_unavailable"
				}
				var body map[string]string
				if json.Unmarshal(response.Body.Bytes(), &body) != nil || body["error_code"] != wantCode || body["error"] == "" || strings.Contains(body["error"], "private") || prepares != 1 || executes != 0 || closes != 0 {
					t.Fatalf("body=%s prepare=%d execute=%d close=%d", response.Body.String(), prepares, executes, closes)
				}
				return
			}
			if test.sourceDenied {
				if prepares != 1 || executes != 0 || closes != 1 || !strings.Contains(response.Body.String(), `"error_code":"query_source_read_denied"`) {
					t.Fatalf("source refusal body=%s prepare=%d execute=%d close=%d", response.Body.String(), prepares, executes, closes)
				}
				return
			}
			if prepares != 1 || executes != 1 || closes != 1 {
				t.Fatalf("prepare=%d execute=%d close=%d", prepares, executes, closes)
			}
			var body map[string]interface{}
			_ = json.Unmarshal(response.Body.Bytes(), &body)
			if test.rows && body["query"] != query {
				t.Fatalf("template=%+v", body)
			}
			if !test.rows && body["error_code"] != "sample_query_resource_empty" {
				t.Fatalf("empty=%+v", body)
			}
		})
	}
}

func TestTrinoSourceFailureDoesNotExposeDriverDetail(t *testing.T) {
	for reason, status := range map[trino.SourceError]int{
		trino.SourceReadDenied: 502, trino.SourceConnectionFailed: 502, trino.SourceRelationUnsupported: 422, trino.TypeMismatch: 422,
	} {
		router := gin.New()
		router.Use(commoni18n.I18nMiddleware())
		router.GET("/", func(c *gin.Context) {
			(&QueryHandler{}).writeSQLExecutionError(c, fmt.Errorf("private JDBC: %w", reason))
		})
		messages := map[string]bool{}
		for _, lang := range []string{"en", "zh-cn"} {
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("Accept-Language", lang)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			msg := body["error"]
			if w.Code != status || len(body) != 2 || body["error_code"] != string(reason) || msg == "" || messages[msg] || strings.Contains(msg, "private") || strings.HasPrefix(msg, "develop.") {
				t.Fatalf("%s %s: %d %#v", reason, lang, w.Code, body)
			}
			messages[msg] = true
		}
	}
}

func TestSourceAliasErrorIsSafeAndActionable(t *testing.T) {
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.GET("/", func(c *gin.Context) {
		err := plugin.NewQueryError(plugin.QueryErrorCodeSourceReferenceUnavailable, fmt.Errorf("private query"))
		if !writeSourceReferenceError(c, fmt.Errorf("freeze: %w", err)) {
			t.Error("unhandled source error")
		}
	})
	for lang, action := range map[string]string{"zh-cn": "SQL 别名", "en": "SQL alias"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var body map[string]string
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || w.Code != 400 || body["error_code"] != "source_reference_unavailable" || !strings.Contains(body["error"], action) || strings.Contains(w.Body.String(), "private") {
			t.Fatalf("%s: %d %v", lang, w.Code, body)
		}
	}
}

func TestIcebergPreparationErrorMessages(t *testing.T) {
	for _, reason := range []plugin.QueryErrorCode{plugin.QueryErrorCodeIcebergQueryUnsupported, plugin.QueryErrorCodeIcebergMetadataIncomplete} {
		router := gin.New()
		router.Use(commoni18n.I18nMiddleware())
		router.GET("/", func(c *gin.Context) {
			(&QueryHandler{}).writeSQLExecutionError(c, plugin.NewQueryError(reason, fmt.Errorf("private query")))
		})
		for _, lang := range []string{"zh-cn", "en"} {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Language", lang)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusUnprocessableEntity || body["error_code"] != string(reason) || body["error"] == "" || strings.Contains(body["error"], "private") {
				t.Fatalf("lang=%s status=%d body=%#v", lang, w.Code, body)
			}
			if scan := strings.Contains(body["error"], "深度扫描") || strings.Contains(body["error"], "deep scan"); scan != (reason == plugin.QueryErrorCodeIcebergMetadataIncomplete) {
				t.Fatalf("lang=%s unexpected action for %s: %v", lang, reason, body)
			}
		}
	}
}

func TestSampleJoinRequiresCompleteFieldsAndFiniteDistance(t *testing.T) {
	const locator = "addp://engine/12/path/fake?type=table&item_id=7"
	for _, test := range []struct {
		params string
		valid  bool
	}{
		{"join_kind=equal", true}, {"join_kind=contains", true}, {"join_kind=intersects", true}, {"join_kind=distance&distance=2.5", true},
		{"join_kind=equal&distance=2", false}, {"join_kind=distance", false}, {"join_kind=distance&distance=NaN", false}, {"join_kind=distance&distance=Inf", false},
		{"join_kind=distance&distance=-1", false}, {"join_kind=distance&distance=0", false}, {"join_kind=distance&distance=1%20OR%201", false},
		{"join_kind=unknown", false}, {"join_kind=equal&join_kind=contains", false}, {"", false},
	} {
		c := &gin.Context{Request: httptest.NewRequest("GET", "/?join_locator="+url.QueryEscape(locator)+"&left_field=a&right_field=b&left_result=id&right_result=id&"+test.params, nil)}
		join, valid := parseSampleJoin(c)
		if valid != test.valid || (join != nil) != test.valid {
			t.Fatalf("%s: join=%+v valid=%v", test.params, join, valid)
		}
	}
	for _, params := range []string{"left_field=id", "join_kind=equal", "join_locator=" + url.QueryEscape(locator), "distance=1"} {
		c := &gin.Context{Request: httptest.NewRequest("GET", "/?"+params, nil)}
		if _, ok := parseSampleJoin(c); ok {
			t.Fatalf("partial join treated as single: %s", params)
		}
	}
}

func TestSampleJoinCannotFallBackToANativeTemplate(t *testing.T) {
	left := "addp://engine/12/path/public/orders?type=table&item_id=7"
	for _, right := range []string{left, "addp://engine/11/path/business/customers?type=table&item_id=8"} {
		params := url.Values{
			"locator": {left}, "join_locator": {right}, "join_kind": {"equal"},
			"left_field": {"customer_id"}, "right_field": {"id"}, "left_result": {"id"}, "right_result": {"id"},
		}
		response := sampleQueryRequestForTest(&QueryHandler{}, "/engines/12/sample-query?"+params.Encode())
		if response.Code != http.StatusBadRequest || response.Header().Get("Cache-Control") != "no-store" || !strings.Contains(response.Body.String(), "query_template_resource_invalid") {
			t.Fatalf("right=%s status=%d body=%s", right, response.Code, response.Body.String())
		}
	}
}
