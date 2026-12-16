package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	sdk "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Track the API actually used, including aborts. A multipart initiation for a
// tiny stream means we are back on the SDK's unknown-size allocation path.
func TestPlatformStream(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		fail bool
		want string
	}{
		{"empty", 0, false, "put"}, {"small", 320, false, "put"},
		{"boundary", 8 << 20, false, "put"}, {"multi", 17 << 20, false, "start part part part complete"},
		{"read failure", 300, true, ""}, {"failure after part", 9 << 20, true, "start part abort"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var ops []string
			var actual bytes.Buffer
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				q := r.URL.Query()
				w.Header().Set("ETag", `"abcdef"`)
				switch {
				case q.Has("uploads"):
					ops = append(ops, "start")
					fmt.Fprint(w, "<InitiateMultipartUploadResult><UploadId>abc</UploadId></InitiateMultipartUploadResult>")
				case r.Method == "DELETE":
					ops = append(ops, "abort")
					w.WriteHeader(204)
				case r.Method == "POST":
					ops = append(ops, "complete")
					fmt.Fprint(w, "<CompleteMultipartUploadResult><Bucket>platform-tests</Bucket><Key>test.csv</Key><ETag>abc</ETag></CompleteMultipartUploadResult>")
				case r.Method == "PUT":
					op := "put"
					if q.Has("partNumber") {
						op = "part"
					}
					ops = append(ops, op)
					if _, err := io.Copy(&actual, r.Body); err != nil {
						t.Error(err)
					}
				default:
					t.Errorf("unexpected %s", r.Method)
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			client, err := sdk.New(strings.TrimPrefix(server.URL, "http://"), &sdk.Options{Region: "us-east-1", Creds: credentials.NewStaticV4("", "", "")})
			if err != nil {
				t.Fatal(err)
			}
			data := bytes.Repeat([]byte("abcd"), tc.size/4)
			var body io.Reader = bytes.NewReader(data)
			if tc.fail {
				body = io.MultiReader(body, brokenStream{})
			}
			err = New(client, "platform-tests").Put(context.Background(), "test.csv", body, -1, "text/csv")
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, io.ErrClosedPipe) != tc.fail || !tc.fail && err != nil {
				t.Fatalf("upload error: %v", err)
			}
			if got := strings.Join(ops, " "); got != tc.want {
				t.Errorf("operations %q, want %q", got, tc.want)
			}
			if !tc.fail && !bytes.Equal(data, actual.Bytes()) {
				t.Fatalf("got %d bytes, expected %d", actual.Len(), len(data))
			}
		})
	}
}

type brokenStream struct{}

func (brokenStream) Read([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPartBudget(t *testing.T) {
	var capacity int64
	for i := 0; i < 10000; i++ {
		sz := streamPartSize(i)
		if sz < 5<<20 || sz > 768<<20 {
			t.Fatal(i, sz)
		}
		capacity += int64(sz)
	}
	if capacity < 5<<40 {
		t.Fatal("stream part budget below 5 TiB")
	}
}

func TestCreateUsesConditionalPut(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := calls.Add(1)
		if r.Method != "PUT" || r.Header.Get("If-None-Match") != "*" || r.URL.RawQuery != "" {
			t.Errorf("expected a single conditional PUT, got %s %s", r.Method, r.URL)
		}
		io.Copy(io.Discard, r.Body)
		if call > 1 {
			w.WriteHeader(http.StatusPreconditionFailed)
			fmt.Fprint(w, "<Error><Code>PreconditionFailed</Code></Error>")
			return
		}
		w.Header().Set("ETag", `"abcdef"`)
	}))
	defer server.Close()
	client, err := sdk.New(strings.TrimPrefix(server.URL, "http://"), &sdk.Options{Region: "us-east-1", Creds: credentials.NewStaticV4("", "", "")})
	if err != nil {
		t.Fatal(err)
	}
	area := New(client, "private-models").(*areaStore)
	write := func() error {
		return area.Create(context.Background(), "model.zip", strings.NewReader("abc"), 3, "application/zip")
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	if err := write(); err == nil || calls.Load() != 2 {
		t.Fatalf("conflict: %v calls=%d", err, calls.Load())
	}
}

func TestRequireNoBucketPolicy(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		allowed bool
	}{
		{404, "<Error><Code>NoSuchBucketPolicy</Code></Error>", true},
		{403, "<Error><Code>AccessDenied</Code></Error>", false},
		{200, `{"Statement":[{"Effect":"Allow","Principal":"*"}]}`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || !r.URL.Query().Has("policy") {
				t.Errorf("unexpected request %s", r.URL)
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		client, err := sdk.New(strings.TrimPrefix(server.URL, "http://"), &sdk.Options{Region: "us-east-1", Creds: credentials.NewStaticV4("", "", "")})
		if err != nil {
			t.Fatal(err)
		}
		err = New(client, "private-models").(*areaStore).RequireNoBucketPolicy(context.Background())
		server.Close()
		if (err == nil) != tc.allowed {
			t.Errorf("policy response %d: %v", tc.status, err)
		}
	}
}
