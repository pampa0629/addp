package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	commonmodels "github.com/addp/common/models"
	commonquery "github.com/addp/common/query"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/protection"
	"github.com/addp/service/internal/repository"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSQLRoleSelectionAgainstPostgres(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("SERVICE_POSTGRES_TEST_DSN"))
	if dsn == "" {
		t.Skip("SERVICE_POSTGRES_TEST_DSN is not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := fmt.Sprintf("service_sql_roles_%d", time.Now().UnixNano())
	if _, err = db.Exec(`CREATE SCHEMA "` + schema + `"`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`); err != nil {
			t.Error(err)
		}
	}()
	qualified := `"` + schema + `"."persons"`
	if _, err = db.Exec(`CREATE TABLE ` + qualified + ` (id bigint PRIMARY KEY,phone text); INSERT INTO ` + qualified + ` VALUES(1,'13661384499'),(2,NULL)`); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	password, _ := u.User.Password()
	conn := plugin.ConnectionInfo{"host": u.Hostname(), "port": port, "database": strings.TrimPrefix(u.Path, "/"), "user": u.User.Username(), "password": password, "sslmode": "disable"}
	engineID, tenant := uint(91), uint(7)
	engine, err := plugin.Get("postgresql")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("source grant for item 53", func(t *testing.T) {
		if _, err := db.Exec(`CREATE EXTENSION IF NOT EXISTS postgis;
          CREATE TABLE "` + schema + `".source53(id bigint PRIMARY KEY,geom geometry(Point,4326),private_note text);
          INSERT INTO "` + schema + `".source53 VALUES(1,ST_SetSRID(ST_Point(120,35),4326),'excluded-value')`); err != nil {
			t.Fatal(err)
		}
		exerciseQuerySource(t, schema, conn)
	})
	baseSQL := `SELECT id,phone AS phone_alias,phone AS phone_copy FROM ` + qualified + ` WHERE id >= :minimum`
	probe, err := engine.(plugin.QueryRuntimeProvider).PrepareQuery(t.Context(), conn, plugin.QueryRequest{EngineID: engineID, Language: "sql", Query: `SELECT id,phone FROM ` + qualified, Options: plugin.QueryOptions{EngineID: engineID, EngineType: "postgresql", ReadOnly: true}})
	if err != nil {
		t.Fatal(err)
	}
	lineage, err := probe.OutputLineage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fields := lineage.Sources[0].Fields
	pdb, err := gorm.Open(sqlite.Open("file:"+t.Name()+"-projection?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = pdb.Exec("ATTACH DATABASE ':memory:' AS service").Error; err != nil {
		t.Fatal(err)
	}
	if err := pdb.Exec("CREATE TABLE service.protection_reads(read_id TEXT PRIMARY KEY,tenant_id INTEGER,process_instance_id TEXT,started_at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	store, err := projectionstore.Migrate(pdb, "service", "service", nil)
	if err != nil {
		t.Fatal(err)
	}
	component := dataprotection.Component{Key: "phone", Path: []dataprotection.PathSegment{{Name: "phone", Container: "scalar"}}, ValueType: "string"}
	component.SchemaFingerprint, err = dataprotection.ComponentSchemaFingerprint(fields, component)
	if err != nil {
		t.Fatal(err)
	}
	snapshotHash, err := dataprotection.TableSchemaSnapshotHash(fields)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	option := dataprotection.RoleMaskingOption{ID: "c5024432-a0a1-498c-b320-5cb4547515a3", Name: "Full mask", RoleKeys: []string{"custom.analytics"}, Decision: dataprotection.Decision{Effect: "mask", Algorithm: dataprotection.AlgorithmKeepPrefixSuffixV2, Parameters: map[string]any{"prefix_runes": 0, "suffix_runes": 0, "mask_rune": "*"}, InvalidValueEffect: "suppress"}}
	policyID := "c4d8478d-5a76-49de-a073-0c107c34b0fd"
	projection := dataprotection.Projection{SchemaVersion: dataprotection.ProjectionSchemaV5, ProjectionID: "sql-role-projection", Revision: "00000000000000000001", ConsumerOwner: "service", State: dataprotection.ProjectionStateActive, TargetEngineID: engineID, Target: dataprotection.ResourceReference{OwnerModule: "meta", ResourceType: "data_item", ResourceIdentity: commonmodels.GenerateItemFingerprint(engineID, schema+".persons")}, SourceSnapshotHash: snapshotHash, ValidFrom: now.Add(-time.Minute), ExpiresAt: dataprotection.ProjectionDeadline(now.Add(time.Hour)), Rules: []dataprotection.Rule{{Action: "service_execute", Component: component, Decision: dataprotection.Decision{Effect: "mask", Algorithm: dataprotection.AlgorithmKeepPrefixSuffixV2, Parameters: map[string]any{"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}, InvalidValueEffect: "suppress"}, RoleOptions: &dataprotection.RoleMaskingOptions{PolicyID: policyID, PolicyRevision: 1, AssessmentRevision: 1, Options: []dataprotection.RoleMaskingOption{option}}}}}
	apply := func(previous, next string) {
		t.Helper()
		if err := projection.Seal(); err != nil {
			t.Fatal(err)
		}
		if err := store.ApplyBatch(t.Context(), 7, previous, &dataprotection.ProjectionChangesResponse{SchemaVersion: dataprotection.ProjectionChangesSchemaV1, Changes: []dataprotection.ProjectionChange{{ChangeID: next, Operation: dataprotection.ChangeOperationUpsert, Projection: &projection}}, NextCursor: next}, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	apply("", "sql-role-1")
	facts := authtest.NewTenantUserAuthContext("7", "9", []string{"service.definition.read", "service.definition.update", "service.data_read.execute"})
	var ineligible, expired atomic.Bool
	var observations atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/system/service-applications/query/") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]"))
			return
		}
		switch r.URL.Path {
		case "/api/v1/system/engines/91":
			json.NewEncoder(w).Encode(commonmodels.Engine{ID: engineID, TenantID: &tenant, EngineType: "postgresql", ConnectionInfo: commonmodels.ConnectionInfo(conn)})
		case "/api/v1/system/auth/subject-roles":
			observations.Add(1)
			keys := []string{"custom.analytics"}
			if ineligible.Load() {
				keys = []string{}
			}
			until := time.Now().Add(time.Minute)
			if expired.Load() {
				until = time.Now().Add(-time.Second)
			}
			json.NewEncoder(w).Encode(authorization.CurrentSubjectRoles{TenantID: "7", ActorPrincipalID: "9", TenantMembershipID: *facts.Context.TenantMembershipID, AuthorizationVersion: facts.Authorization.AuthorizationVersion, RoleKeys: keys, ObservedAt: time.Now().UTC(), ExpiresAt: until})
		default:
			t.Errorf("unexpected System path: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	tokens := client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "addp_at_fixture", nil })
	executor := NewQueryExecutorService(client.NewSystemClient(server.URL, tokens), client.NewSystemServiceClient(server.URL, querySampleTokenSource{}, server.Client()), []byte("0123456789abcdef0123456789abcdef"))
	executor.SetProtectionGate(protection.NewGate(store, pdb, "roles"))
	t.Run("dynamic-tiles-across-replicas", func(t *testing.T) {
		if _, err := db.Exec("CREATE EXTENSION IF NOT EXISTS postgis; CREATE TABLE " + schema + ".points(geom geometry(Point,3857)); INSERT INTO " + schema + ".points VALUES(ST_SetSRID(ST_Point(0,0),3857))"); err != nil {
			t.Fatal(err)
		}
		defer dbbridge.ClosePool(engineID)
		source := map[string]any{"engine_id": float64(engineID), "schema": schema, "table": "points", "geometry_column": "geom", "srid": float64(3857)}
		layer := models.TileServiceLayer{ID: 2, ServiceID: 1, LayerType: "dynamic", LayerName: "points", LayerConfig: models.JSONB{"source": source}}
		var previous []byte
		for _, instance := range []string{"service-a", "service-b"} {
			svc := NewDynamicTileService(client.NewSystemClient(server.URL, tokens))
			svc.SetProtectionGate(protection.NewGate(store, pdb, instance))
			source["table"] = "persons"
			if r, err := svc.BeginProtectedRead(t.Context(), tenant, &layer); err == nil || r != nil || !errors.Is(err, dataprotection.ErrDenied) {
				t.Fatalf("protected source: %v", err)
			}
			source["table"] = "points"
			read, err := svc.BeginProtectedRead(t.Context(), tenant, &layer)
			if err != nil {
				t.Fatal(err)
			}
			data, err := svc.GetDynamicTile(t.Context(), read, 0, 0, 0)
			read.End()
			if err != nil || len(data) == 0 || (previous != nil && !bytes.Equal(previous, data)) {
				t.Fatalf("%s generated %d bytes: %v", instance, len(data), err)
			}
			previous = data
		}
	})
	ctx := WithQueryProtectionUser(t.Context(), facts, "addp_at_current")
	q := roleTestService()
	q.ID = 0
	q.TenantID = tenant
	q.EngineID = &engineID
	q.ConfigType = "sql"
	q.SchemaName = ""
	q.TargetTable = ""
	q.SqlQuery = baseSQL
	q.Version = 1
	q.NamedParameters = []models.QueryServiceNamedParameter{{Name: "minimum", Type: datatype.FieldTypeBigInt, Required: true}}
	contract := &models.QueryServiceOutputContract{Table: &datatype.TableInfo{Fields: []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt, Nullable: false}, {Name: "phone_alias", Type: datatype.FieldTypeString, Nullable: true}, {Name: "phone_copy", Type: datatype.FieldTypeString, Nullable: true}}, PrimaryKey: []string{"id"}}}
	q.DataConfig[models.QueryServiceSourceSnapshotKey] = queryServiceSnapshotPayload(buildSQLDependencySnapshot(baseSQL, contract, now))
	q.DataConfig["default_fields"] = []string{"id", "phone_alias", "phone_copy"}
	q.DataConfig["filterable_fields"] = []string{"id"}
	choices := []dataprotection.FieldRoleChoice{{Target: projection.Target, ComponentKey: "phone", Selection: dataprotection.RoleOptionSelection{PolicyID: policyID, PolicyRevision: 1, AssessmentRevision: 1, OptionID: option.ID}}}
	q.DataConfig[models.QueryProtectionChoicesKey] = choices
	candidates, err := executor.QueryProtectionOptions(ctx, tenant, &models.QueryProtectionOptionsRequest{ConfigType: "sql", EngineID: engineID, SQL: baseSQL, Parameters: map[string]any{"minimum": int64(1)}})
	if err != nil || len(candidates.Fields) != 1 || candidates.Fields[0].ComponentKey != "phone" || len(candidates.Fields[0].Options) != 1 {
		t.Fatalf("SQL candidates: %+v %v", candidates, err)
	}
	ownerDB := openQueryServiceCreateTestDB(t)
	if err := ownerDB.Create(q).Error; err != nil {
		t.Fatal(err)
	}
	owner := NewQueryServiceService(repository.NewQueryServiceRepository(ownerDB), nil, nil, "")
	owner.SetRoleProtection(executor)
	title := "SQL selected method"
	if _, err := owner.UpdateService(ctx, q.ID, tenant, &models.UpdateQueryServiceRequest{Version: 1, Title: &title}); err != nil {
		t.Fatalf("save with required parameter must only prepare metadata: %v", err)
	}
	q, err = owner.repo.GetByIDAndTenant(q.ID, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if q.SourceSnapshot().Source != nil {
		t.Fatal("SQL invented a Meta source snapshot")
	}
	t.Run("two-table-join-separates-same-named-fields", func(t *testing.T) {
		right := "\"" + schema + "\".\"contacts\""
		if _, err := db.Exec(`CREATE TABLE ` + right + ` (id bigint PRIMARY KEY,phone text); INSERT INTO ` + right + ` VALUES(1,'13512348888'),(2,'13912347777')`); err != nil {
			t.Fatal(err)
		}
		join := ` FROM ` + qualified + ` AS p JOIN ` + right + ` AS c ON p.id=c.id`
		sql := `SELECT p.id,p.phone AS person_phone,p.phone AS person_copy,c.phone AS contact_phone` + join
		joinDB, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		if err := joinDB.Exec("ATTACH DATABASE ':memory:' AS service").Error; err != nil {
			t.Fatal(err)
		}
		if err := joinDB.Exec("CREATE TABLE service.protection_reads(read_id TEXT PRIMARY KEY,tenant_id INTEGER,process_instance_id TEXT,started_at DATETIME)").Error; err != nil {
			t.Fatal(err)
		}
		joinStore, err := projectionstore.Migrate(joinDB, "service", "service", nil)
		if err != nil {
			t.Fatal(err)
		}
		leftPolicy := projection
		rightPolicy := projection
		rightPolicy.ProjectionID = "sql-role-contacts"
		rightPolicy.Target.ResourceIdentity = commonmodels.GenerateItemFingerprint(engineID, schema+".contacts")
		rightPolicy.Rules = append([]dataprotection.Rule(nil), projection.Rules...)
		rightOptions := *projection.Rules[0].RoleOptions
		rightOptions.PolicyID = "c4d8478d-5a76-49de-a073-0c107c34b0fe"
		rightPolicy.Rules[0].RoleOptions = &rightOptions
		applyPolicies := func(previous, next string, policies ...*dataprotection.Projection) {
			t.Helper()
			var changes []dataprotection.ProjectionChange
			for _, policy := range policies {
				if err := policy.Seal(); err != nil {
					t.Fatal(err)
				}
				changes = append(changes, dataprotection.ProjectionChange{ChangeID: next + "-" + policy.ProjectionID, Operation: dataprotection.ChangeOperationUpsert, Projection: policy})
			}
			if err := joinStore.ApplyBatch(t.Context(), int64(tenant), previous, &dataprotection.ProjectionChangesResponse{
				SchemaVersion: dataprotection.ProjectionChangesSchemaV1, NextCursor: next, Changes: changes,
			}, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		}
		applyPolicies("", "join-1", &leftPolicy, &rightPolicy)
		joinExecutor := *executor
		joinExecutor.SetProtectionGate(protection.NewGate(joinStore, joinDB, "roles"))
		options := func(sql string) (*models.QueryProtectionOptionsResponse, error) {
			return joinExecutor.QueryProtectionOptions(ctx, tenant, &models.QueryProtectionOptionsRequest{ConfigType: "sql", EngineID: engineID, SQL: sql})
		}
		candidates, err := options(sql)
		if err != nil || len(candidates.Fields) != 2 {
			t.Fatalf("join candidates: %+v %v", candidates, err)
		}
		for _, candidate := range candidates.Fields {
			want := map[dataprotection.ResourceReference]string{leftPolicy.Target: "person_copy,person_phone", rightPolicy.Target: "contact_phone"}[candidate.Target]
			if want == "" || strings.Join(candidate.OutputFields, ",") != want || candidate.ComponentKey != "phone" || len(candidate.Options) != 1 {
				t.Fatalf("incorrect join candidate: %+v", candidate)
			}
		}
		for _, denied := range []string{
			`SELECT p.*,c.phone AS contact_phone` + join,
			`SELECT p.id,lower(p.phone) AS person_phone,c.phone AS contact_phone` + join,
			`SELECT p.id,p.phone,c.phone` + join,
			`WITH q AS (SELECT * FROM ` + qualified + `) SELECT q.id,q.phone AS p,c.phone AS c FROM q JOIN ` + right + ` AS c ON q.id=c.id`,
		} {
			if _, err := options(denied); !errors.Is(err, dataprotection.ErrRoleOptionUnavailable) {
				t.Fatalf("unapproved JOIN shape admitted: %v", err)
			}
		}

		joined := *q
		joined.ID, joined.Version, joined.ServiceName = 0, 1, "sql-joined-role"
		joined.SqlQuery, joined.NamedParameters = sql, nil
		table := &datatype.TableInfo{Fields: []datatype.FieldInfo{
			{Name: "id", Type: datatype.FieldTypeBigInt},
			{Name: "person_phone", Type: datatype.FieldTypeString, Nullable: true},
			{Name: "person_copy", Type: datatype.FieldTypeString, Nullable: true},
			{Name: "contact_phone", Type: datatype.FieldTypeString, Nullable: true},
		}, PrimaryKey: []string{"id"}}
		joined.DataConfig = models.JSONB{
			models.QueryServiceSourceSnapshotKey: queryServiceSnapshotPayload(buildSQLDependencySnapshot(sql, &models.QueryServiceOutputContract{Table: table}, now)),
			"default_fields":                     []string{"id", "person_phone", "person_copy", "contact_phone"},
			"stable_key":                         []string{"id"},
		}
		if err := ownerDB.Create(&joined).Error; err != nil {
			t.Fatal(err)
		}
		joinOwner := NewQueryServiceService(repository.NewQueryServiceRepository(ownerDB), nil, nil, "")
		joinOwner.SetRoleProtection(&joinExecutor)
		save := func(choices []dataprotection.FieldRoleChoice) error {
			_, err := publishTestEdit(t, joinOwner, ctx, joined.ID, tenant, &models.UpdateQueryServiceRequest{
				Version: joined.Version, DataConfig: map[string]any{models.QueryProtectionChoicesKey: choices},
			})
			return err
		}
		choice := choices[0]
		wrong := choice
		wrong.Target = rightPolicy.Target
		if err := save([]dataprotection.FieldRoleChoice{wrong}); !errors.Is(err, dataprotection.ErrRoleOptionUnavailable) {
			t.Fatalf("accepted policy from the other source: %v", err)
		}
		if err := save([]dataprotection.FieldRoleChoice{choice}); err != nil {
			t.Fatal(err)
		}
		saved, err := joinOwner.repo.GetByIDAndTenant(joined.ID, tenant)
		if err != nil {
			t.Fatal(err)
		}
		request := &models.QueryExecutionRequest{Page: models.QueryPageRequest{Limit: 1}}
		first, err := joinExecutor.ExecuteQuery(ctx, saved, request)
		if err != nil || len(first.Data) != 1 || first.Page.NextCursor == "" ||
			first.Data[0]["person_phone"] != "***********" || first.Data[0]["person_copy"] != "***********" ||
			first.Data[0]["contact_phone"] != "135****8888" {
			t.Fatalf("first joined page: %+v %v", first, err)
		}
		request.Page.Cursor = first.Page.NextCursor
		second, err := joinExecutor.ExecuteQuery(ctx, saved, request)
		if err != nil || len(second.Data) != 1 || second.Page.HasMore ||
			second.Data[0]["person_phone"] != nil || second.Data[0]["person_copy"] != nil ||
			second.Data[0]["contact_phone"] != "139****7777" {
			t.Fatalf("second joined page: %+v %v", second, err)
		}
		csv, err := joinExecutor.FormatAsCSV(second)
		if err != nil || !strings.Contains(string(csv), "2,,,139****7777") {
			t.Fatalf("joined CSV did not preserve empty fields and default mask: %v", err)
		}
		ineligible.Store(true)
		_, err = joinExecutor.ExecuteQuery(ctx, saved, request)
		ineligible.Store(false)
		if !errors.Is(err, dataprotection.ErrRoleOptionIneligible) {
			t.Fatalf("joined cursor accepted lost eligibility: %v", err)
		}
		leftPolicy.Revision = "00000000000000000002"
		leftOptions := *leftPolicy.Rules[0].RoleOptions
		leftOptions.PolicyRevision++
		leftPolicy.Rules = append([]dataprotection.Rule(nil), leftPolicy.Rules...)
		leftPolicy.Rules[0].RoleOptions = &leftOptions
		applyPolicies("join-1", "join-2", &leftPolicy)
		if _, err := joinExecutor.ExecuteQuery(ctx, saved, request); !errors.Is(err, dataprotection.ErrRoleOptionUnavailable) {
			t.Fatalf("joined cursor accepted stale method: %v", err)
		}
		joined.Version = saved.Version
		if err := save([]dataprotection.FieldRoleChoice{}); err != nil {
			t.Fatal(err)
		}
		saved, err = joinOwner.repo.GetByIDAndTenant(joined.ID, tenant)
		if err != nil {
			t.Fatal(err)
		}
		request.Page.Cursor = ""
		restored, err := joinExecutor.ExecuteQuery(ctx, saved, request)
		if err != nil || len(restored.Data) != 1 || restored.Data[0]["person_phone"] != "136****4499" ||
			restored.Data[0]["person_copy"] != "136****4499" || restored.Data[0]["contact_phone"] != "135****8888" {
			t.Fatalf("default joined output not restored: %+v %v", restored, err)
		}
	})

	t.Run("optional-default-revision-preserves-masking", func(t *testing.T) {
		optional := *q
		optional.ID = 0
		optional.Version = 1
		optional.ServiceName = "sql-default-role-revision"
		optional.NamedParameters = []models.QueryServiceNamedParameter{{Name: "minimum", Type: datatype.FieldTypeBigInt, Default: float64(1), Options: []commonquery.ParameterOption{{Value: float64(1), Labels: map[string]string{"zh-cn": "第一组", "en": "First"}}, {Value: float64(2), Labels: map[string]string{"zh-cn": "第二组", "en": "Second"}}}}}
		if err := ownerDB.Create(&optional).Error; err != nil {
			t.Fatal(err)
		}
		original, err := owner.repo.GetByIDAndTenant(optional.ID, tenant)
		if err != nil {
			t.Fatal(err)
		}
		first, err := executor.ExecuteQuery(ctx, original, &models.QueryExecutionRequest{Page: models.QueryPageRequest{Limit: 1}})
		if err != nil || len(first.Data) != 1 || first.Data[0]["phone_alias"] != "***********" || !first.Page.HasMore {
			t.Fatalf("optional baseline: %+v %v", first, err)
		}
		if _, err := publishTestEdit(t, owner, ctx, original.ID, tenant, &models.UpdateQueryServiceRequest{Version: 1, NamedParameterDefaults: map[string]interface{}{"minimum": float64(3)}}); !errors.Is(err, ErrInvalidNamedParameterDefaults) {
			t.Fatalf("out-of-options default: %v", err)
		}
		unchanged, err := owner.repo.GetByIDAndTenant(optional.ID, tenant)
		if err != nil || unchanged.Version != original.Version || unchanged.NamedParameters[0].Default != float64(1) {
			t.Fatal("rejected default mutated state", err)
		}
		continuation, err := executor.ExecuteQuery(ctx, unchanged, &models.QueryExecutionRequest{Page: models.QueryPageRequest{Limit: 1, Cursor: first.Page.NextCursor}})
		if err != nil || len(continuation.Data) != 1 || fmt.Sprint(continuation.Data[0]["id"]) != "2" || continuation.Data[0]["phone_alias"] != nil || continuation.ServiceVersion != first.ServiceVersion {
			t.Fatalf("rejected option update invalidated the original protected cursor: %+v %v", continuation, err)
		}
		updated, err := publishTestEdit(t, owner, ctx, original.ID, tenant, &models.UpdateQueryServiceRequest{Version: 1, NamedParameterDefaults: map[string]interface{}{"minimum": float64(2)}})
		if err != nil || updated.Version != 2 {
			t.Fatalf("role default edit: %+v %v", updated, err)
		}
		current, err := owner.repo.GetByIDAndTenant(optional.ID, tenant)
		if err != nil {
			t.Fatal(err)
		}
		for _, parameters := range []map[string]interface{}{nil, {"minimum": int64(1)}} {
			if _, err := executor.ExecuteQuery(ctx, current, &models.QueryExecutionRequest{Parameters: parameters, Page: models.QueryPageRequest{Limit: 1, Cursor: first.Page.NextCursor}}); !errors.Is(err, ErrInvalidQueryCursor) {
				t.Fatalf("old cursor survived default revision: %v", err)
			}
		}
		next, err := executor.ExecuteQuery(ctx, current, &models.QueryExecutionRequest{Page: models.QueryPageRequest{Limit: 1}})
		if err != nil || len(next.Data) != 1 || fmt.Sprint(next.Data[0]["id"]) != "2" || next.Data[0]["phone_alias"] != nil || next.Data[0]["phone_copy"] != nil || next.ServiceVersion == first.ServiceVersion {
			t.Fatalf("new default SQL: %+v %v", next, err)
		}
		explicit, err := executor.ExecuteQuery(ctx, current, &models.QueryExecutionRequest{Parameters: map[string]interface{}{"minimum": int64(1)}, Page: models.QueryPageRequest{Limit: 1}})
		if err != nil || explicit.Data[0]["phone_alias"] != "***********" || explicit.Data[0]["phone_copy"] != "***********" {
			t.Fatalf("role protection after revision: %+v %v", explicit, err)
		}
		ineligible.Store(true)
		_, err = publishTestEdit(t, owner, ctx, current.ID, tenant, &models.UpdateQueryServiceRequest{Version: 2, NamedParameterDefaults: map[string]interface{}{"minimum": float64(1)}})
		ineligible.Store(false)
		if !errors.Is(err, dataprotection.ErrRoleOptionIneligible) {
			t.Fatalf("ineligible default edit: %v", err)
		}
		persisted, _ := owner.repo.GetByID(current.ID)
		if persisted.Version != 2 || persisted.NamedParameters[0].Default != float64(2) {
			t.Fatal("role refusal mutated default/version")
		}
	})
	if _, err := db.Exec(`ALTER TABLE ` + qualified + ` ADD COLUMN note text`); err != nil {
		t.Fatal(err)
	}
	changedTitle := "must not save stale structure"
	if _, err := owner.UpdateService(ctx, q.ID, tenant, &models.UpdateQueryServiceRequest{Version: q.Version, Title: &changedTitle}); !errors.Is(err, dataprotection.ErrSchemaMismatch) {
		t.Fatalf("save accepted changed source structure: %v", err)
	}
	unchanged, err := owner.repo.GetByIDAndTenant(q.ID, tenant)
	if err != nil || unchanged.Version != q.Version || unchanged.Title != q.Title {
		t.Fatal("rejected schema change mutated the definition", err)
	}
	if _, err := db.Exec(`ALTER TABLE ` + qualified + ` DROP COLUMN note`); err != nil {
		t.Fatal(err)
	}
	request := &models.QueryExecutionRequest{Parameters: map[string]any{"minimum": int64(1)}, Page: models.QueryPageRequest{Limit: 1}}
	first, err := executor.ExecuteQuery(ctx, q, request)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Data) != 1 || first.Data[0]["phone_alias"] != "***********" || first.Data[0]["phone_copy"] != "***********" || !first.Page.HasMore {
		t.Fatalf("SQL alias/copy output: %+v", first)
	}
	request.Page.Cursor = first.Page.NextCursor
	second, err := executor.ExecuteQuery(ctx, q, request)
	if err != nil || len(second.Data) != 1 || second.Data[0]["phone_alias"] != nil || second.Data[0]["phone_copy"] != nil {
		t.Fatalf("SQL NULL/cursor: %+v %v", second, err)
	}
	ineligible.Store(true)
	if _, err := executor.ExecuteQuery(ctx, q, request); !errors.Is(err, dataprotection.ErrRoleOptionIneligible) {
		t.Fatalf("revoked role accepted: %v", err)
	}
	ineligible.Store(false)
	expired.Store(true)
	if _, err := executor.ExecuteQuery(ctx, q, request); !errors.Is(err, dataprotection.ErrRoleOptionIneligible) {
		t.Fatalf("expired role accepted: %v", err)
	}
	expired.Store(false)
	projection.Revision = "00000000000000000002"
	projection.Rules[0].RoleOptions.PolicyRevision = 2
	apply("sql-role-1", "sql-role-2")
	if _, err := executor.ExecuteQuery(ctx, q, request); !errors.Is(err, dataprotection.ErrRoleOptionUnavailable) {
		t.Fatalf("revised method accepted: %v", err)
	}
	inactive := "inactive"
	if _, err := owner.UpdateService(ctx, q.ID, tenant, &models.UpdateQueryServiceRequest{Version: q.Version, Status: &inactive}); err != nil {
		t.Fatalf("stop stale method: %v", err)
	}
	q, err = owner.repo.GetByIDAndTenant(q.ID, tenant)
	if err != nil {
		t.Fatal(err)
	}
	activeWithStaleChoice := "active"
	if _, err := owner.UpdateService(ctx, q.ID, tenant, &models.UpdateQueryServiceRequest{Version: q.Version, Status: &activeWithStaleChoice}); !errors.Is(err, dataprotection.ErrRoleOptionUnavailable) {
		t.Fatalf("re-enable accepted a stale SQL method: %v", err)
	}
	if _, err := publishTestEdit(t, owner, ctx, q.ID, tenant, &models.UpdateQueryServiceRequest{Version: q.Version, DataConfig: map[string]any{models.QueryProtectionChoicesKey: []any{}}}); err != nil {
		t.Fatal(err)
	}
	q, err = owner.repo.GetByIDAndTenant(q.ID, tenant)
	if err != nil {
		t.Fatal(err)
	}
	active := "active"
	if _, err := owner.UpdateService(ctx, q.ID, tenant, &models.UpdateQueryServiceRequest{Version: q.Version, Status: &active}); err != nil {
		t.Fatal(err)
	}
	q, err = owner.repo.GetByIDAndTenant(q.ID, tenant)
	if err != nil {
		t.Fatal(err)
	}
	request.Page.Cursor = ""
	before := observations.Load()
	restored, err := executor.ExecuteQuery(ctx, q, request)
	if err != nil || restored.Data[0]["phone_alias"] != "136****4499" || restored.Data[0]["phone_copy"] != "136****4499" || observations.Load() != before {
		t.Fatalf("default restore added role dependency: %+v %v", restored, err)
	}

	t.Run("protected-sort-and-stable-key-use-original-token-values", func(t *testing.T) {
		if _, err := db.Exec(`INSERT INTO ` + qualified + ` VALUES(3,'19976540000')`); err != nil {
			t.Fatal(err)
		}
		query := baseSQL + " AND phone IS NOT NULL"
		output := *contract.Table
		output.Fields = append([]datatype.FieldInfo(nil), output.Fields...)
		output.Fields[1].Nullable = false
		ordered := *q
		ordered.SqlQuery = query
		ordered.DataConfig = models.JSONB{
			models.QueryServiceSourceSnapshotKey: queryServiceSnapshotPayload(buildSQLDependencySnapshot(query, &models.QueryServiceOutputContract{Table: &output}, now)),
			"stable_key":                         []string{"phone_alias"},
		}
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("hidden_%t", hidden), func(t *testing.T) {
				request := &models.QueryExecutionRequest{
					Parameters: map[string]any{"minimum": int64(1)},
					Select:     []string{"id", "phone_alias", "phone_copy"},
					Page:       models.QueryPageRequest{Limit: 1},
				}
				if hidden {
					request.Select = []string{"id", "phone_copy"}
				}
				first, err := executor.ExecuteQuery(ctx, &ordered, request)
				if err != nil || len(first.Data) != 1 || !first.Page.HasMore || fmt.Sprint(first.Data[0]["id"]) != "1" {
					t.Fatalf("first page: %+v %v", first, err)
				}
				cursor, err := executor.tokenCodec.decodeCursor(first.Page.NextCursor)
				if err != nil || len(cursor.Values) != 1 || cursor.Values[0] != "13661384499" {
					t.Fatal("cursor lost its original sort value")
				}
				feature, err := executor.tokenCodec.decodeFeatureID(first.FeatureIDs[0])
				if err != nil || len(feature.Values) != 1 || feature.Values[0] != "13661384499" {
					t.Fatal("feature ID lost its original stable key")
				}
				request.Page.Cursor = first.Page.NextCursor
				second, err := executor.ExecuteQuery(ctx, &ordered, request)
				if err != nil || len(second.Data) != 1 || second.Page.HasMore || second.Page.NextCursor != "" || fmt.Sprint(second.Data[0]["id"]) != "3" {
					t.Fatalf("second page: %+v %v", second, err)
				}
				for index, page := range []*models.QueryExecutionResult{first, second} {
					want := []string{"136****4499", "199****0000"}[index]
					alias, present := page.Data[0]["phone_alias"]
					if present == hidden || (!hidden && alias != want) || page.Data[0]["phone_copy"] != want {
						t.Fatal("published output contains an unprotected or hidden field")
					}
					csv, err := executor.FormatAsCSV(page)
					if err != nil || strings.Contains(string(csv), "13661384499") || strings.Contains(string(csv), "19976540000") || strings.Contains(string(csv), "phone_alias") == hidden {
						t.Fatal("CSV contains an unprotected or hidden field", err)
					}
				}
			})
		}
	})

	t.Run("private-activity-lookup", func(t *testing.T) {
		activities := `"` + schema + `"."activities"`
		_, err := db.Exec(`CREATE TABLE ` + activities + ` (
			activity_id text NOT NULL, activity_status text NOT NULL, activity_date date,
			PRIMARY KEY (activity_id, activity_status)
		); INSERT INTO ` + activities + ` VALUES
			('unique','published','2026-01-02'),('undated','published',NULL),
			('duplicate','published','2026-01-02'),('duplicate','draft','2026-01-02')`)
		if err != nil {
			t.Fatal(err)
		}
		lookupSQL := `SELECT activity_id,activity_status,activity_date FROM ` + activities + ` WHERE activity_id = :activity_id`
		output := &datatype.TableInfo{Fields: []datatype.FieldInfo{
			{Name: "activity_id", Type: datatype.FieldTypeString},
			{Name: "activity_status", Type: datatype.FieldTypeString},
			{Name: "activity_date", Type: datatype.FieldTypeDate, Nullable: true},
		}, PrimaryKey: []string{"activity_id", "activity_status"}}
		lookup := &models.QueryService{
			ID: 42, TenantID: tenant, EngineID: &engineID, ServiceName: "private-activity-lookup",
			Version: 1, Status: "active", ConfigType: "sql", SqlQuery: lookupSQL,
			Protocols:       models.JSONB{"rest_api": map[string]any{"enabled": true, "formats": []any{"json"}}},
			NamedParameters: []models.QueryServiceNamedParameter{{Name: "activity_id", Type: datatype.FieldTypeString, Required: true}},
			DataConfig: models.JSONB{
				models.QueryServiceSourceSnapshotKey: queryServiceSnapshotPayload(buildSQLDependencySnapshot(lookupSQL, &models.QueryServiceOutputContract{Table: output}, now)),
				"default_fields":                     []string{"activity_id", "activity_status", "activity_date"},
				"stable_key":                         output.PrimaryKey,
			},
		}
		query := func(id string, count int, factStatus string) *models.QueryExecutionResult {
			t.Helper()
			request := &models.QueryExecutionRequest{
				Parameters:           map[string]any{"activity_id": id},
				Page:                 models.QueryPageRequest{Limit: 2},
				Select:               []string{"activity_id", "activity_status", "activity_date"},
				RequireUntransformed: factStatus != "",
			}
			if request.RequireUntransformed {
				request.ExpectedServiceID, request.ExpectedServiceVersion = lookup.ID, QueryServiceVersion(lookup)
			}
			result, err := executor.ExecuteQuery(ctx, lookup, request)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Data) != count || result.Page.HasMore || result.Page.NextCursor != "" ||
				result.ServiceVersion != QueryServiceVersion(lookup) || result.FactStatus != factStatus {
				t.Fatalf("lookup %q: %+v", id, result)
			}
			for _, row := range result.Data {
				if row["activity_id"] != id {
					t.Fatalf("lookup %q returned a different ID: %v", id, row)
				}
			}
			return result
		}
		unique := query("unique", 1, models.QueryFactsVerified)
		row, err := json.Marshal(unique.Data[0])
		if err != nil || !strings.Contains(string(row), `"activity_date":"2026-01-02`) || unique.Data[0]["activity_status"] != "published" {
			t.Fatalf("unique lookup did not preserve status and date: %s %v", row, err)
		}
		if value, present := query("undated", 1, models.QueryFactsVerified).Data[0]["activity_date"]; !present || value != nil {
			t.Fatalf("SQL NULL is expected to be an explicit null in JSON: %v (present=%t)", value, present)
		}
		query("duplicate", 2, models.QueryFactsVerified)
		query("missing", 0, models.QueryFactsVerified)
		for _, pin := range []struct {
			id      uint
			version string
		}{{lookup.ID + 1, QueryServiceVersion(lookup)}, {lookup.ID, strings.Repeat("0", 64)}} {
			// A mismatched binding must be rejected before resolving any engine or SQL.
			detached := NewQueryExecutorService(nil, nil, nil)
			got, err := detached.ExecuteQuery(ctx, lookup, &models.QueryExecutionRequest{
				Select: []string{"activity_id", "activity_status", "activity_date"}, Page: models.QueryPageRequest{Limit: 2},
				RequireUntransformed: true, ExpectedServiceID: pin.id, ExpectedServiceVersion: pin.version,
			})
			if err != nil || got.FactStatus != models.QueryFactsUnknown || len(got.Data) != 0 {
				t.Fatalf("stale identity delivered facts: %+v %v", got, err)
			}
		}

		prepared, err := engine.(plugin.QueryRuntimeProvider).PrepareQuery(t.Context(), conn, plugin.QueryRequest{
			EngineID: engineID, Language: "sql", Query: `SELECT activity_id,activity_status,activity_date FROM ` + activities,
			Options: plugin.QueryOptions{EngineID: engineID, EngineType: "postgresql", ReadOnly: true},
		})
		if err != nil {
			t.Fatal(err)
		}
		lineage, err := prepared.OutputLineage(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		fields := lineage.Sources[0].Fields
		date := dataprotection.Component{Key: "activity_date", Path: []dataprotection.PathSegment{{Name: "activity_date", Container: "scalar"}}, ValueType: "date"}
		date.SchemaFingerprint, err = dataprotection.ComponentSchemaFingerprint(fields, date)
		if err != nil {
			t.Fatal(err)
		}
		activityProjection := projection
		activityProjection.ProjectionID = "activity-date-projection"
		activityProjection.Revision = "00000000000000000001"
		activityProjection.Target.ResourceIdentity = commonmodels.GenerateItemFingerprint(engineID, schema+".activities")
		activityProjection.SourceSnapshotHash, err = dataprotection.TableSchemaSnapshotHash(fields)
		if err != nil {
			t.Fatal(err)
		}
		activityProjection.Rules = []dataprotection.Rule{{
			Action: "service_execute", Component: date, Decision: dataprotection.Decision{Effect: dataprotection.EffectSuppress},
		}}
		applyActivityProjection := func(previous, next string) {
			t.Helper()
			if err := activityProjection.Seal(); err != nil {
				t.Fatal(err)
			}
			if err := store.ApplyBatch(t.Context(), int64(tenant), previous, &dataprotection.ProjectionChangesResponse{
				SchemaVersion: dataprotection.ProjectionChangesSchemaV1, NextCursor: next,
				Changes: []dataprotection.ProjectionChange{{ChangeID: next, Operation: dataprotection.ChangeOperationUpsert, Projection: &activityProjection}},
			}, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		}
		applyActivityProjection("sql-role-2", "activity-protection-1")
		protected := query("unique", 1, "")
		if _, present := protected.Data[0]["activity_date"]; present || protected.Data[0]["activity_status"] != "published" {
			t.Fatalf("date suppression did not preserve the other fields: %+v", protected.Data)
		}
		query("unique", 0, models.QueryFactsUnknown)
		status := dataprotection.Component{Key: "activity_status", Path: []dataprotection.PathSegment{{Name: "activity_status", Container: "scalar"}}, ValueType: "string"}
		status.SchemaFingerprint, err = dataprotection.ComponentSchemaFingerprint(fields, status)
		if err != nil {
			t.Fatal(err)
		}
		activityProjection.Revision = "00000000000000000002"
		activityProjection.Rules = []dataprotection.Rule{{
			Action: "service_execute", Component: status, Decision: dataprotection.Decision{
				Effect: dataprotection.EffectMask, Algorithm: dataprotection.AlgorithmConstantV1,
				Parameters: map[string]any{"value": "draft"}, InvalidValueEffect: dataprotection.EffectSuppress,
			},
		}}
		applyActivityProjection("activity-protection-1", "activity-protection-2")
		masked := query("unique", 1, "")
		maskedRow, err := json.Marshal(masked.Data[0])
		if err != nil || !strings.Contains(string(maskedRow), `"activity_date":"2026-01-02`) || masked.Data[0]["activity_status"] != "draft" {
			t.Fatalf("typed status mask did not preserve the date: %s %v", maskedRow, err)
		}
		query("unique", 0, models.QueryFactsUnknown)
	})
}
