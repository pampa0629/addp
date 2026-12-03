package trino

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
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
	for _, test := range []string{"redirect", "next", "error"} {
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
				}
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			c, err := NewCoordinator(server.URL, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, &Callbacks{}, sha256.Sum256(server.Certificate().Raw), testDeployment(t))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second*4)
			defer cancel()
			facts, result, err := c.Run(ctx, "SELECT id FROM pg.public.t", []string{"pg"}, nil, 0)
			if err == nil || strings.Contains(err.Error(), "private database detail") || result != nil || facts != nil {
				t.Fatalf("unexpected delivery: %v %v %v", facts, result, err)
			}
		})
	}
}
