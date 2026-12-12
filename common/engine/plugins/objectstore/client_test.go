package objectstore

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestSplitBucketPrefixKeepsObjectKey(t *testing.T) {
	bucket, prefix := SplitBucketPrefix("addp/contain/shapefile.zip")
	if bucket != "addp" || prefix != "contain/shapefile.zip" {
		t.Fatalf("SplitBucketPrefix() = %q, %q", bucket, prefix)
	}
}

func TestSplitBucketDirectoryNormalizesPrefix(t *testing.T) {
	tests := []struct {
		path       string
		wantBucket string
		wantPrefix string
	}{
		{path: "addp/contain", wantBucket: "addp", wantPrefix: "contain/"},
		{path: "addp/contain/", wantBucket: "addp", wantPrefix: "contain/"},
		{path: "addp", wantBucket: "addp", wantPrefix: ""},
	}

	for _, tt := range tests {
		bucket, prefix := SplitBucketDirectory(tt.path)
		if bucket != tt.wantBucket || prefix != tt.wantPrefix {
			t.Fatalf("SplitBucketDirectory(%q) = %q, %q; want %q, %q",
				tt.path, bucket, prefix, tt.wantBucket, tt.wantPrefix)
		}
	}
}

func TestCreateContentRejectsInvalidPath(t *testing.T) {
	_, err := CreateContent(nil, nil, "bucket-only", plugin.WriteOptions{Overwrite: true})
	if err == nil {
		t.Fatal("CreateContent succeeded, want invalid path error")
	}
	if !strings.Contains(err.Error(), "object store client is required") {
		t.Fatalf("error = %q, want client error", err)
	}
}

func TestDirectoryMarkerChecksOnlyExactPrefix(t *testing.T) {
	for _, code := range []int{200, 204, 403} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				q := r.URL.Query()
				if r.Method != "GET" || strings.TrimSuffix(r.URL.Path, "/") != "/audit" || q.Get("prefix") != "orders/_delta_log/" || q.Get("max-keys") != "1" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if code == 403 {
					w.WriteHeader(403)
					return
				}
				fmt.Fprint(w, "<ListBucketResult>")
				if code == 200 {
					fmt.Fprint(w, "<IsTruncated>true</IsTruncated><NextContinuationToken>ignored</NextContinuationToken><Contents><Key>orders/_delta_log/commit</Key></Contents>")
				}
				fmt.Fprint(w, "</ListBucketResult>")
			}))
			defer s.Close()
			info := plugin.ConnectionInfo{"endpoint": strings.TrimPrefix(s.URL, "http://"), "region": "us-east-1", "access_key": "test", "secret_key": "test"}
			p := Protocol{}
			for _, bad := range []plugin.EngineCatalogPath{plugin.ObjectDirectoryPath(9, "audit", "orders"), plugin.ObjectItemPath(9, "audit", "orders/_delta_log"), plugin.ObjectDirectoryPath(9, "audit", "orders/../.hoodie")} {
				if _, err := p.HasDirectoryMarker(t.Context(), info, bad); err == nil {
					t.Fatal("unexpected marker accepted")
				}
			}
			ok, err := p.HasDirectoryMarker(t.Context(), info, plugin.ObjectDirectoryPath(9, "audit", "orders/_delta_log"))
			if (err != nil) != (code == 403) || ok != (code == 200) || calls.Load() != 1 {
				t.Fatalf("marker=%v error=%v calls=%d", ok, err, calls.Load())
			}
		})
	}
}
