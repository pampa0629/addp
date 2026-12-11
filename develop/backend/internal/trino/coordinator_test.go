package trino

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/engine/plugin"
)

func TestRejectUnboundCoordinatorPage(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("continuation or credential reached a second endpoint")
	}))
	defer other.Close()
	for _, test := range []string{"redirect", "next", "error", "table-not-found", "no-worker", "some-workers", "resource-error", "wrong-code"} {
		t.Run(test, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, _ := io.ReadAll(req.Body)
				if string(body) != "EXPLAIN (TYPE VALIDATE) SELECT id FROM pg.public.t" || !strings.HasPrefix(req.Header.Get("X-Trino-Extra-Credential"), "addp_phase=") {
					t.Error("incorrect preparation request")
				}
				switch test {
				case "redirect":
					http.Redirect(w, req, other.URL, http.StatusTemporaryRedirect)
				case "next":
					io.WriteString(w, `{"id":"q","nextUri":"`+other.URL+`/v1/statement/q"}`)
				case "error":
					io.WriteString(w, `{"id":"q","error":{"message":"private database detail"}}`)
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
			plan, err := c.Prepare(ctx, "SELECT id FROM pg.public.t", []string{"pg"}, 1)
			if err == nil || strings.Contains(err.Error(), "private database detail") || plan != nil {
				t.Fatalf("unexpected preparation: %v %v", plan, err)
			}
			if errors.Is(err, ErrNoAvailableWorker) != (test == "no-worker") || strings.Contains(err.Error(), "Insufficient active worker nodes") {
				t.Fatalf("unexpected worker availability error: %v", err)
			}
			if (plugin.QueryErrorCodeOf(err) == plugin.QueryErrorCodeTableNotFound) != (test == "table-not-found") {
				t.Fatalf("unexpected table lookup error: %v", err)
			}
		})
	}
}
