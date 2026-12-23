package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func developQueryReadFixture(t *testing.T) DevelopQueryReadRequest {
	t.Helper()
	set, err := plugin.NewQueryReadSet(plugin.TabularItemPath(12, "schema", "public", "people"))
	if err != nil {
		t.Fatal(err)
	}
	return DevelopQueryReadRequest{AuthorizationID: "8", ExecutionID: "b26d48a3-74e8-4339-a012-f29767b985ff", EngineID: "12", EngineVersion: "1", ReadSet: set, Attempt: 1, LeaseToken: "5441eed0-1caa-4229-8828-b84ff5c665f2"}
}

func TestDevelopQueryReadRequestBoundary(t *testing.T) {
	for _, scenario := range []string{"execution", "sample", "database-path", "known-empty", "unknown", "omitted-paths", "mixed-mode", "no-claim", "other-engine", "duplicate", "noncanonical-id", "delegate"} {
		t.Run(scenario, func(t *testing.T) {
			request := developQueryReadFixture(t)
			switch scenario {
			case "sample":
				request.Attempt, request.LeaseToken, request.SampleCredential = 0, "", "addp_at_sample"
			case "database-path":
				request.ReadSet, _ = plugin.NewQueryReadSet(plugin.TabularItemPath(12, "database", "business", "people"))
			case "known-empty":
				request.ReadSet, _ = plugin.NewQueryReadSet()
			case "unknown":
				request.ReadSet = nil
			case "omitted-paths":
				request.ReadSet = &plugin.QueryReadSet{}
			case "mixed-mode":
				request.SampleCredential = "addp_at_sample"
			case "no-claim":
				request.Attempt = 0
			case "other-engine":
				request.ReadSet.Paths[0].EngineID++
			case "duplicate":
				request.ReadSet.Paths = append(request.ReadSet.Paths, request.ReadSet.Paths[0])
			case "noncanonical-id":
				request.EngineID = "012"
			case "delegate":
				request.Attempt, request.LeaseToken, request.SampleCredential = 0, "", "addp_dat_sample"
			}
			valid := scenario == "execution" || scenario == "sample" || scenario == "database-path" || scenario == "known-empty"
			if (request.Validate() == nil) != valid {
				t.Fatal("incorrect request boundary", scenario)
			}
		})
	}
}

func TestDevelopWorkflowFileReadBoundary(t *testing.T) {
	for _, scenario := range []string{"exact", "glob", "parent", "sample", "mixed", "foreign", "alias"} {
		t.Run(scenario, func(t *testing.T) {
			r := developQueryReadFixture(t)
			target := plugin.FileItemPath(12, "samples/table.csv")
			r.ReadSet.Paths = []plugin.EngineCatalogPath{target}
			switch scenario {
			case "glob":
				target.Segments[2].Name = "*.csv"
			case "parent":
				target.Segments[1].Name = ".."
			case "sample":
				r.Attempt, r.LeaseToken, r.SampleCredential = 0, "", "addp_at_sample"
			case "mixed":
				r.ReadSet.Paths = append(r.ReadSet.Paths, plugin.TabularItemPath(12, "schema", "public", "table"))
			case "foreign":
				r.ReadSet.Paths = append(r.ReadSet.Paths, plugin.FileItemPath(13, "samples/table.csv"))
			case "alias":
				target.Segments[2].Name = "sub/table.csv"
			}
			if (r.Validate() == nil) != (scenario == "exact") {
				t.Fatal("unexpected workflow file admission")
			}
		})
	}
}

func TestDevelopSparkReadRequiresExactSourceVersions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		versions map[string]string
		valid    bool
	}{
		{"all sources", map[string]string{"12": "4", "13": "7"}, true},
		{"missing source", map[string]string{"12": "4"}, false},
		{"extra source", map[string]string{"12": "4", "13": "7", "14": "1"}, false},
		{"invalid version", map[string]string{"12": "4", "13": "07"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := developQueryReadFixture(t)
			request.EngineID = "90"
			request.SourceVersions = tc.versions
			request.ReadSet.Paths = append(request.ReadSet.Paths, plugin.TabularItemPath(13, "database", "business", "people"))
			if (request.Validate() == nil) != tc.valid {
				t.Fatal("incorrect Spark sources admission")
			}
		})
	}
}

func TestDevelopQueryReadTransportIsUncachedAndDoesNotRetry(t *testing.T) {
	for _, status := range []int{200, 401, 403, 409, 503, 307} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := 0
			request := developQueryReadFixture(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != "/api/v1/system/engine-access/read-observations/develop-query" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer develop-service" || r.URL.RawQuery != "" {
					t.Error("incorrect fixed transport")
				}
				var actual DevelopQueryReadRequest
				if err := json.NewDecoder(r.Body).Decode(&actual); err != nil || actual.Validate() != nil || actual.ExecutionID != request.ExecutionID || actual.LeaseToken != request.LeaseToken {
					t.Error("lost execution/source binding", err)
				}
				w.Header().Set("Location", "/must-not-follow")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"observed_at":"2026-11-17T01:00:00Z","expires_at":"2026-11-17T01:01:00Z","error":"private source"}`))
			}))
			defer server.Close()
			service := NewSystemServiceClient(server.URL, staticSystemServiceTokenSource("develop-service"), server.Client()).WithTenantID(3)
			for i := 0; i < 2; i++ {
				result, err := service.CheckDevelopQueryRead(context.Background(), request)
				if status == 200 {
					if err != nil || result == nil {
						t.Fatal(result, err)
					}
				} else {
					if result != nil || err == nil || strings.Contains(err.Error(), "private source") {
						t.Fatal("leaked/accepted failed observation", result, err)
					}
					if status == 409 && !errors.Is(err, ErrDevelopQueryReadUnavailable) {
						t.Fatalf("an unrelated conflict was treated as a stale binding: %v", err)
					}
					if (status == 401 || status == 403) && !errors.Is(err, ErrDevelopQueryReadDenied) {
						t.Fatal(err)
					}
				}
			}
			if calls != 2 {
				t.Fatal("cached, retried or redirected source observation", calls)
			}
		})
	}
}

func TestDevelopIndexReadBoundary(t *testing.T) {
	r := developQueryReadFixture(t)
	first := plugin.IndexItemPath(12, "orders.v1")
	r.ReadSet.Paths = []plugin.EngineCatalogPath{first, plugin.IndexItemPath(12, "orders.v2")}
	if !r.IndexRead() || r.Validate() != nil {
		t.Fatal("lost dotted index identity")
	}
	for _, other := range []plugin.EngineCatalogPath{plugin.IndexItemPath(12, "orders.*"), plugin.IndexItemPath(12, ".hidden"), plugin.IndexItemPath(13, "orders.v2"), plugin.TabularItemPath(12, "schema", "public", "orders"), plugin.FileItemPath(12, "orders.csv")} {
		r.ReadSet.Paths[1] = other
		if r.Validate() == nil {
			t.Fatalf("accepted %v", other)
		}
	}
	r.ReadSet.Paths[1] = plugin.IndexItemPath(12, "orders.v2")
	r.SampleCredential, r.Attempt, r.LeaseToken = "addp_at_sample", 0, ""
	if r.Validate() == nil {
		t.Fatal("sample must select exactly one index")
	}
	r.ReadSet.Paths = r.ReadSet.Paths[:1]
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTrinoDorisRequiresSeparateReplica(t *testing.T) {
	r := developQueryReadFixture(t)
	r.EngineID = "88"
	r.ReadSet, _ = plugin.NewQueryReadSet(plugin.TabularItemPath(12, "database", "business", "customers"))
	r.SourceVersions = map[string]string{"12": "3"}
	rep := TrinoDorisReplica{EngineID: "27", Version: "2", Host: "sealed", Port: 9030, User: "reader"}
	source := TrinoCatalogSource{EngineType: "doris", Catalog: "doris_source", Host: "original", Port: 9030, Database: "business", User: "owner", Replica: &rep}
	r.TrinoSources = map[string]TrinoCatalogSource{"12": source}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*TrinoCatalogSource){
		func(s *TrinoCatalogSource) { s.Replica = nil },
		func(s *TrinoCatalogSource) { s.EngineType = "mysql" },
		func(s *TrinoCatalogSource) { s.Replica.EngineID = "12" },
		func(s *TrinoCatalogSource) { s.Replica.EngineID = "88" },
		func(s *TrinoCatalogSource) { s.Replica.Host = "ORIGINAL" },
		func(s *TrinoCatalogSource) { s.Replica.Version = "0" },
		func(s *TrinoCatalogSource) { s.Replica.User = "root" },
		func(s *TrinoCatalogSource) { s.Replica.Port = 0 },
	} {
		bad, copy := source, rep
		bad.Replica = &copy
		mutate(&bad)
		r.TrinoSources["12"] = bad
		if r.Validate() == nil {
			t.Fatalf("invalid binding admitted: %+v", bad)
		}
	}
}
