package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/addp/common/client"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
)

type executableSampleQueryProvider struct {
	query       string
	language    string
	result      *plugin.QueryResult
	executeErr  error
	sampleOpts  *plugin.SampleQueryOptions
	executedReq *plugin.QueryRequest
}

type sampleQueryProtectionGate struct {
	preparedCalled bool
	catalogCalled  bool
	protected      bool
}

func (g *sampleQueryProtectionGate) BeginPreparedQuery(context.Context, uint, plugin.EnginePlugin, plugin.PreparedQuery) (func(*plugin.QueryResult) error, func(), error) {
	g.preparedCalled = true
	return func(result *plugin.QueryResult) error {
		g.protected = true
		for _, row := range result.Rows {
			delete(row, "email")
		}
		return nil
	}, func() {}, nil
}

func (g *sampleQueryProtectionGate) BeginCatalogPath(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error) {
	g.catalogCalled = true
	return nil, errors.New("sample query must not use catalog-path unmanaged gate")
}

func (g *sampleQueryProtectionGate) BeginUnresolvedRead(context.Context, uint) (func(), error) {
	return func() {}, nil
}

func (p *executableSampleQueryProvider) Type() string { return "develop_sample_query_test" }

func (p *executableSampleQueryProvider) DisplayName() string { return "Develop Sample Query Test" }

func (p *executableSampleQueryProvider) EngineOrigin() string { return "general" }

func (p *executableSampleQueryProvider) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}

func (p *executableSampleQueryProvider) ValidateConnectionInfo(plugin.ConnectionInfo) error {
	return nil
}

func (p *executableSampleQueryProvider) DefaultPort() int { return 0 }

func (p *executableSampleQueryProvider) RequiredFields() []string { return nil }

func (p *executableSampleQueryProvider) SensitiveFields() []string { return nil }

func (p *executableSampleQueryProvider) ConnectionIdentityFields() []string {
	return []string{"endpoint"}
}

func (p *executableSampleQueryProvider) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{}
}

func (p *executableSampleQueryProvider) QueryLanguages() []string { return []string{"mql"} }

func (p *executableSampleQueryProvider) GenerateSampleQuery(_ context.Context, _ plugin.ConnectionInfo, opts plugin.SampleQueryOptions) (string, string) {
	p.sampleOpts = &opts
	return p.query, p.language
}

func (p *executableSampleQueryProvider) PrepareQuery(_ context.Context, _ plugin.ConnectionInfo, req plugin.QueryRequest) (plugin.PreparedQuery, error) {
	p.executedReq = &req
	analysis, err := plugin.NewQueryAnalysis(req.Language, plugin.QuerySchemaCoverageUnknown)
	if err != nil {
		return nil, err
	}
	return plugin.NewPreparedQuery(analysis, nil, nil, nil, func(context.Context) (*plugin.QueryResult, error) {
		return p.result, p.executeErr
	})
}

func TestGenerateExecutableSampleQueryRequiresSuccessfulNonEmptyExecution(t *testing.T) {
	selectedPath := sampleQueryCatalogPath("places")
	tests := []struct {
		name       string
		result     *plugin.QueryResult
		executeErr error
		wantOK     bool
		wantErr    error
	}{
		{
			name:   "successful query with rows",
			result: &plugin.QueryResult{Rows: []map[string]interface{}{{"name": "Beijing"}}},
			wantOK: true,
		},
		{
			name:       "runtime execution failure",
			executeErr: errors.New("collection no longer exists"),
			wantErr:    ErrSampleQueryUnavailable,
		},
		{
			name:    "empty result",
			result:  &plugin.QueryResult{Rows: []map[string]interface{}{}},
			wantErr: ErrSampleQueryResourceEmpty,
		},
		{
			name:    "nil runtime result",
			wantErr: ErrSampleQueryResourceEmpty,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := &executableSampleQueryProvider{
				query: "db.places.find({}).limit(10)", language: "mql",
				result: tt.result, executeErr: tt.executeErr,
			}
			plugin.Register(provider)
			t.Cleanup(func() { plugin.Unregister(provider.Type()) })
			service := &SQLEngineService{protectionGate: &sampleQueryProtectionGate{}}

			query, language, err := service.generateProtectedExecutableSampleQuery(context.Background(), 7, &commonModels.Engine{
				ID: 42, EngineType: provider.Type(), ConnectionInfo: map[string]interface{}{"endpoint": "test"},
			}, provider, &selectedPath)
			if provider.executedReq == nil {
				t.Fatal("generated sample query was not executed")
			}
			if provider.executedReq.Query != provider.query || provider.executedReq.Language != provider.language {
				t.Fatalf("executed request = %#v", provider.executedReq)
			}
			if !provider.executedReq.Options.ReadOnly {
				t.Fatal("sample query execution was not read-only")
			}

			if tt.wantOK {
				if err != nil || query != provider.query || language != provider.language {
					t.Fatalf("generateProtectedExecutableSampleQuery() = (%q, %q, %v)", query, language, err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) || query != "" || language != "" {
				t.Fatalf("generateProtectedExecutableSampleQuery() = (%q, %q, %v), want %v", query, language, err, tt.wantErr)
			}
		})
	}
}

func TestGenerateExecutableSampleQueryUsesSelectedCatalogPath(t *testing.T) {
	selectedPath := sampleQueryCatalogPath("orders")
	provider := &executableSampleQueryProvider{
		query:    `{"find":"orders","filter":{},"limit":10}`,
		language: "mql",
		result:   &plugin.QueryResult{Rows: []map[string]interface{}{{"id": 1}}},
	}
	plugin.Register(provider)
	t.Cleanup(func() { plugin.Unregister(provider.Type()) })
	gate := &sampleQueryProtectionGate{}
	service := &SQLEngineService{protectionGate: gate}

	query, language, err := service.generateProtectedExecutableSampleQuery(context.Background(), 7, &commonModels.Engine{
		ID: 42, EngineType: provider.Type(), ConnectionInfo: map[string]interface{}{"endpoint": "test"},
	}, provider, &selectedPath)
	if err != nil || query != provider.query || language != provider.language {
		t.Fatalf("generateProtectedExecutableSampleQuery() = (%q, %q, %v)", query, language, err)
	}
	if provider.sampleOpts == nil || provider.sampleOpts.Path.StringPath() != "business/orders" {
		t.Fatalf("sample options = %#v", provider.sampleOpts)
	}
	if provider.executedReq == nil || !provider.executedReq.Options.ReadOnly {
		t.Fatalf("executed request = %#v", provider.executedReq)
	}
	if provider.executedReq.TargetPath == nil || provider.executedReq.TargetPath.StringPath() != "business/orders" {
		t.Fatalf("executed target path = %#v", provider.executedReq.TargetPath)
	}
	if !gate.preparedCalled || !gate.protected || gate.catalogCalled {
		t.Fatalf("protection gate calls = prepared:%v protected:%v catalog:%v", gate.preparedCalled, gate.protected, gate.catalogCalled)
	}
}

func TestGenerateExecutableSampleQueryReportsSelectedResourceEmpty(t *testing.T) {
	selectedPath := sampleQueryCatalogPath("empty_orders")
	provider := &executableSampleQueryProvider{
		query:    `{"find":"empty_orders","filter":{},"limit":10}`,
		language: "mql",
		result:   &plugin.QueryResult{Rows: []map[string]interface{}{}},
	}
	plugin.Register(provider)
	t.Cleanup(func() { plugin.Unregister(provider.Type()) })
	service := &SQLEngineService{protectionGate: &sampleQueryProtectionGate{}}

	query, language, err := service.generateProtectedExecutableSampleQuery(context.Background(), 7, &commonModels.Engine{
		ID: 42, EngineType: provider.Type(), ConnectionInfo: map[string]interface{}{"endpoint": "test"},
	}, provider, &selectedPath)
	if !errors.Is(err, ErrSampleQueryResourceEmpty) || query != "" || language != "" {
		t.Fatalf("generateProtectedExecutableSampleQuery() = (%q, %q, %v), want selected resource empty", query, language, err)
	}
	if errors.Is(err, ErrSampleQueryUnavailable) {
		t.Fatalf("selected resource empty must not collapse into generic unavailable: %v", err)
	}
}

func sampleQueryCatalogPath(collection string) plugin.EngineCatalogPath {
	return plugin.EngineCatalogPath{
		Version:  plugin.EngineCatalogPathVersion,
		EngineID: 42,
		Segments: []plugin.EngineCatalogSegment{
			{Term: plugin.EngineCatalogTermServer, Kind: plugin.EngineCatalogTermServer},
			{Term: plugin.EngineCatalogTermDatabase, Kind: plugin.EngineCatalogKindNamespace, Name: "business"},
			{Term: plugin.EngineCatalogTermCollection, Kind: plugin.EngineCatalogKindCollection, Name: collection},
		},
	}
}

func (*sampleQueryProtectionGate) BeginPreparedGraphQuery(context.Context, uint, plugin.EnginePlugin, plugin.PreparedGraphQuery) (func(), error) {
	return func() {}, nil
}

func TestExecuteIndexReadRechecksSamePlan(t *testing.T) {
	target := plugin.IndexItemPath(9, "orders.v1")
	denied := client.ErrDevelopQueryReadDenied
	for _, fail := range []int{0, 1, 2} {
		checks, reads := 0, 0
		analysis, err := plugin.NewQueryAnalysis("es_dsl", plugin.QuerySchemaCoverageUnknown)
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := plugin.NewPreparedQuery(analysis, nil, func(context.Context) (*plugin.QueryReadSet, error) { return plugin.NewQueryReadSet(target) }, nil, func(context.Context) (*plugin.QueryResult, error) { reads++; return &plugin.QueryResult{}, nil })
		if err != nil {
			t.Fatal(err)
		}
		result, err := executeIndexRead(t.Context(), prepared, &target, func(_ context.Context, s *plugin.QueryReadSet) (*client.DevelopQueryReadObservation, error) {
			if len(s.Paths) != 1 || s.Paths[0].StringPath() != "orders.v1" {
				t.Fatal("wrong index")
			}
			checks++
			if checks == fail {
				return nil, denied
			}
			return &client.DevelopQueryReadObservation{ExpiresAt: time.Now().Add(time.Minute)}, nil
		}, func(*plugin.QueryResult) error { return nil })
		if (fail == 0) != (result != nil && err == nil) || fail != 0 && (!errors.Is(err, denied) || result != nil) || reads != map[int]int{0: 1, 1: 0, 2: 1}[fail] || checks != map[int]int{0: 2, 1: 1, 2: 2}[fail] {
			t.Fatalf("fail=%d checks=%d reads=%d result=%v err=%v", fail, checks, reads, result, err)
		}
		if fail != 0 {
			cause := fmt.Errorf("execute query: %w", err)
			code := queryErrorCode(cause)
			diagnostic := queryFailureDiagnostic(code, cause.Error(), cause)
			if code != "develop.query.source_read_denied" || diagnostic == nil || diagnostic.Stage != "authorization" || diagnostic.Reason != "permission_denied" {
				t.Errorf("source check %d: code=%s diagnostic=%+v", fail, code, diagnostic)
			}
		}
	}
}

func TestQuerySourceUnavailableIsNotDenial(t *testing.T) {
	for _, cause := range []error{client.ErrDevelopQueryReadUnavailable, errors.New(client.ErrDevelopQueryReadDenied.Error())} {
		if queryErrorCode(cause) == "develop.query.source_read_denied" {
			t.Fatalf("unexpected authorization denial for %T", cause)
		}
	}
}
