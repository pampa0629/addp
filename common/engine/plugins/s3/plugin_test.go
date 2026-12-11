package s3

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestS3ConnectionDefaults(t *testing.T) {
	p := &S3Plugin{}
	for _, field := range p.ConnectionSpec().Fields {
		if field.Key == "use_ssl" {
			if field.Default != true {
				t.Fatal("Amazon S3 must default to TLS")
			}
			return
		}
	}
	t.Fatal("missing TLS connection field")
}

func TestS3SharedProtocolHonorsExplicitHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/" {
			t.Errorf("unexpected S3 request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<ListAllMyBucketsResult><Buckets></Buckets></ListAllMyBucketsResult>`))
	}))
	defer server.Close()
	p := &S3Plugin{}
	conn := plugin.ConnectionInfo{"endpoint": strings.TrimPrefix(server.URL, "http://"), "access_key": "ak", "secret_key": "sk", "use_ssl": false}
	if err := p.TestConnection(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
}

func TestS3ConfiguredBucketWithSessionCredentials(t *testing.T) {
	p := &S3Plugin{}
	field, ok := p.ConnectionSpec().Field("session_token")
	if !ok || !field.Sensitive || field.Input != plugin.ConnectionFieldPassword || field.Required || field.Identity {
		t.Errorf("session token must be an optional sensitive connection field: %+v", field)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Amz-Security-Token") != "temporary-token" ||
			!strings.Contains(r.Header.Get("Authorization"), "/eu-west-1/s3/aws4_request") {
			t.Error("request did not sign with the configured region and session token")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.Method == http.MethodHead && strings.TrimSuffix(r.URL.Path, "/") == "/warehouse":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && strings.TrimSuffix(r.URL.Path, "/") == "/warehouse" && r.URL.Query().Get("list-type") == "2":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>data.parquet</Key><Size>11</Size></Contents></ListBucketResult>`)
		case r.Method == http.MethodGet && r.URL.Path == "/warehouse/data.parquet":
			w.Header().Set("ETag", `"fixture"`)
			w.Header().Set("Last-Modified", "Thu, 10 Dec 2026 10:00:00 GMT")
			_, _ = io.WriteString(w, "object-body")
		default:
			t.Errorf("unexpected S3 operation: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer server.Close()
	conn := plugin.ConnectionInfo{
		"endpoint": server.URL, "access_key": "fixture", "secret_key": "fixture-secret",
		"session_token": "temporary-token", "region": "eu-west-1", "bucket": "warehouse",
	}
	if err := p.TestConnection(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	root := plugin.EngineCatalogRootPath(p.EngineCatalogModel(), 7)
	buckets, err := p.ListChildren(t.Context(), conn, root, plugin.ListOptions{})
	if err != nil || len(buckets) != 1 || buckets[0].Name != "warehouse" {
		t.Fatalf("expected only the configured bucket: %v, %v", buckets, err)
	}
	objects, err := p.ListChildren(t.Context(), conn, buckets[0].Path, plugin.ListOptions{})
	if err != nil || len(objects) != 1 || objects[0].Name != "data.parquet" {
		t.Fatalf("expected the bucket object: %v, %v", objects, err)
	}
	body, err := p.OpenContent(t.Context(), conn, objects[0].Path, plugin.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	value, err := io.ReadAll(body)
	if err != nil || string(value) != "object-body" {
		t.Fatalf("read under the same session: %q, %v", value, err)
	}
}

func TestS3ConfiguredBucketProbeRejectsDeniedOrMissingBucket(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead || strings.TrimSuffix(r.URL.Path, "/") != "/warehouse" {
					t.Errorf("unexpected S3 operation: %s %s", r.Method, r.URL.RequestURI())
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			conn := plugin.ConnectionInfo{
				"endpoint": server.URL, "access_key": "fixture", "secret_key": "fixture-secret",
				"region": "eu-west-1", "bucket": "warehouse",
			}
			if err := (&S3Plugin{}).TestConnection(t.Context(), conn); err == nil {
				t.Fatal("bucket probe accepted a failed HEAD")
			}
		})
	}
}
