package trino

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRejectUnboundCoordinatorPage(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("continuation or credential reached a second endpoint")
	}))
	defer other.Close()
	for _, test := range []string{"read-denied", "source-login", "relation", "type", "prefix", "wrong-source-code", "redirect", "next", "error", "table-not-found", "no-worker", "some-workers", "resource-error", "wrong-code"} {
		t.Run(test, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, _ := io.ReadAll(req.Body)
				if string(body) != "EXPLAIN (TYPE VALIDATE) SELECT id FROM pg.public.t" || !strings.HasPrefix(req.Header.Get("X-Trino-Extra-Credential"), "addp_phase=") {
					t.Error("incorrect preparation request")
				}
				switch test {
				case "read-denied":
					io.WriteString(w, `{"id":"20261221_163633_00023_2ag6z","error":{"errorName":"JDBC_ERROR","message":"ADDP_SOURCE_READ_DENIED"}}`)
				case "source-login":
					io.WriteString(w, `{"id":"q","error":{"errorName":"JDBC_ERROR","message":"ADDP_SOURCE_CONNECTION_FAILED"}}`)
				case "relation":
					io.WriteString(w, `{"id":"q","error":{"errorName":"JDBC_ERROR","message":"uncertified ordinary table"}}`)
				case "type":
					io.WriteString(w, `{"id":"q","error":{"errorName":"TYPE_MISMATCH","message":"private database detail"}}`)
				case "prefix":
					io.WriteString(w, `{"id":"q","error":{"errorName":"JDBC_ERROR","message":"ADDP_SOURCE_READ_DENIED private database detail"}}`)
				case "wrong-source-code":
					io.WriteString(w, `{"id":"q","error":{"errorName":"GENERIC_INTERNAL_ERROR","message":"ADDP_SOURCE_READ_DENIED"}}`)
				case "redirect":
					http.Redirect(w, req, other.URL, http.StatusTemporaryRedirect)
				case "next":
					io.WriteString(w, `{"id":"q","nextUri":"`+other.URL+`/v1/statement/q"}`)
				case "error":
					io.WriteString(w, `{"id":"private database detail","error":{"message":"private database detail"}}`)
				case "table-not-found":
					io.WriteString(w, `{"id":"q","error":{"errorName":"TABLE_NOT_FOUND","message":"private database detail"}}`)
				case "no-worker":
					io.WriteString(w, `{"id":"q","error":{"errorName":"GENERIC_INSUFFICIENT_RESOURCES","message":"Insufficient active worker nodes. Waited 8.00s for at least 1 workers, but only 0 workers are active"}}`)
				case "some-workers":
					io.WriteString(w, `{"id":"q","error":{"errorName":"GENERIC_INSUFFICIENT_RESOURCES","message":"Insufficient active worker nodes. Waited 8.00s for at least 2 workers, but only 1 workers are active"}}`)
				case "resource-error":
					io.WriteString(w, `{"id":"q","error":{"errorName":"GENERIC_INSUFFICIENT_RESOURCES","message":"private database detail"}}`)
				case "wrong-code":
					io.WriteString(w, `{"id":"q","error":{"errorName":"PERMISSION_DENIED","message":"Insufficient active worker nodes. Waited 8.00s for at least 1 workers, but only 0 workers are active"}}`)
				}
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			c, err := newCoordinator(server.URL, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, &Callbacks{}, sha256.Sum256(server.Certificate().Raw), testDeployment(t))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second*4)
			defer cancel()
			var timings []StatementTiming
			c.OnStatement = func(_ context.Context, timing StatementTiming) { timings = append(timings, timing) }
			plan, err := c.Prepare(ctx, "SELECT id FROM pg.public.t;\n", []string{"pg"}, 1)
			if err == nil || strings.Contains(err.Error(), "private database detail") || plan != nil {
				t.Fatalf("unexpected preparation: %v %v", plan, err)
			}
			wantID := ""
			if test == "read-denied" {
				wantID = "20261221_163633_00023_2ag6z"
			}
			if len(timings) != 1 || !timings[0].Validation || timings[0].Success || timings[0].QueryID != wantID || timings[0].Elapsed <= 0 {
				t.Fatalf("unexpected statement timing: %+v", timings)
			}
			var source SourceError
			errors.As(err, &source)
			if want := map[string]SourceError{"read-denied": SourceReadDenied, "source-login": SourceConnectionFailed, "relation": SourceRelationUnsupported, "type": TypeMismatch}[test]; source != want {
				t.Fatalf("unexpected source error %v for %s", err, test)
			}
			if errors.Is(err, ErrNoAvailableWorker) != (test == "no-worker") || strings.Contains(err.Error(), "Insufficient active worker nodes") {
				t.Fatalf("unexpected worker availability error: %v", err)
			}
			if errors.Is(err, ErrSourceTableUnavailable) != (test == "table-not-found") {
				t.Fatalf("unexpected table lookup error: %v", err)
			}
		})
	}
}

func TestStatementTimingSpansAllPages(t *testing.T) {
	const validationID, executionID = "20261221_163633_00023_2ag6z", "20261221_163633_00024_2ag6z"
	cb := &Callbacks{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprintf(w, `{"id":%q,"columns":[{"name":"id","type":"bigint"}],"data":[[17]]}`, strings.TrimPrefix(r.URL.Path, "/"))
			return
		}
		id := executionID
		body, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(string(body), "EXPLAIN") {
			id = validationID
		}
		key := strings.TrimPrefix(r.Header.Get("X-Trino-Extra-Credential"), "addp_phase=")
		cb.mu.RLock()
		phase := cb.phases[key]
		cb.mu.RUnlock()
		var resource Resource
		resource.Table.Catalog, resource.Table.Schema, resource.Table.Name, resource.Table.Columns = "pg", "public", "orders", []string{"id"}
		if phase == nil || !phase.decide("SelectFromColumns", id, resource) {
			t.Error("missing or rejected callback")
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"id":%q,"nextUri":%q}`, id, "https://"+r.Host+"/"+id)
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	c, err := newCoordinator(server.URL, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, cb, sha256.Sum256(server.Certificate().Raw), testDeployment(t))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var timings []StatementTiming
	c.OnStatement = func(_ context.Context, timing StatementTiming) { timings = append(timings, timing) }
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	plan, err := c.Prepare(ctx, "SELECT id FROM pg.public.orders", []string{"pg"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	result, err := plan.Execute(ctx)
	if err != nil || len(result.Rows) != 1 || string(result.Rows[0][0]) != "17" {
		t.Fatalf("unexpected result: %v %v", result, err)
	}
	if len(timings) != 2 || !timings[0].Validation || timings[1].Validation || !timings[0].Success || !timings[1].Success ||
		timings[0].QueryID != validationID || timings[1].QueryID != executionID {
		t.Fatalf("unexpected timings: %+v", timings)
	}
}

func TestWarmValidationIsSourceFree(t *testing.T) {
	cb := &Callbacks{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			io.WriteString(w, `{"id":"warm","data":[[true]]}`)
			return
		}
		sql, _ := io.ReadAll(r.Body)
		key := strings.TrimPrefix(r.Header.Get("X-Trino-Extra-Credential"), "addp_phase=")
		cb.mu.RLock()
		p := cb.phases[key]
		cb.mu.RUnlock()
		var resource Resource
		resource.Catalog.Name = "pg"
		resource.Table.Catalog, resource.Table.Schema, resource.Table.Name, resource.Table.Columns = "pg", "public", "orders", []string{"id"}
		if string(sql) != "EXPLAIN (TYPE VALIDATE) SELECT 1" || p == nil || !p.decide("ExecuteQuery", "", Resource{}) || p.decide("AccessCatalog", "warm", resource) || p.decide("SelectFromColumns", "warm", resource) {
			t.Error("warmup exceeded fixed statement scope")
		}
		fmt.Fprintf(w, `{"id":"warm","nextUri":%q}`, "https://"+r.Host+"/warm")
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	c, err := newCoordinator(server.URL, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, cb, sha256.Sum256(server.Certificate().Raw), testDeployment(t))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.WarmValidation(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(cb.phases) != 0 {
		t.Fatal("warmup phase survived completion")
	}
}
