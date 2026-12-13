package s3

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"testing"

	"github.com/addp/common/contentio"
	"github.com/addp/common/infra/objectstore"
	sdk "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func TestPlatformAreaAgainstRustFS(t *testing.T) {
	if os.Getenv("ADDP_RUSTFS_INTEGRATION") != "1" {
		t.Skip("run make test-common-rustfs")
	}
	cfg := Config{
		Endpoint: os.Getenv("ADDP_RUSTFS_TEST_ENDPOINT"), AccessKey: os.Getenv("ADDP_RUSTFS_TEST_ACCESS_KEY"),
		SecretKey: os.Getenv("ADDP_RUSTFS_TEST_SECRET_KEY"),
	}
	client, err := sdk.New(cfg.Endpoint, &sdk.Options{Creds: credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, "")})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	key := "tenant_1/document.bin"
	buckets := [2]string{"platform-standard", "platform-standard-alt"}
	contents := [2][]byte{{0, 1, 2, 3, 255}, {0, 3, 2, 1, 255}}
	var areas [2]objectstore.ContentArea
	for i, bucket := range buckets {
		if err := client.MakeBucket(ctx, bucket, sdk.MakeBucketOptions{}); err != nil {
			t.Fatal(err)
		}
		area, err := Bind(ctx, objectstore.Standard, bucket, cfg)
		if err != nil {
			t.Fatal(err)
		}
		areas[i] = area
		data := contents[i]
		if err := area.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "application/octet-stream"); err != nil {
			t.Fatal(err)
		}
	}
	// A tiny stream must not allocate the SDK's default half-GiB part.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := areas[0].Put(ctx, "tiny", bytes.NewReader(contents[0]), -1, "text/plain"); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("tiny unknown-size upload allocated %d bytes", allocated)
	if allocated >= 32<<20 {
		t.Errorf("tiny upload allocated %d bytes", allocated)
	}
	if err := areas[0].Delete(ctx, "tiny"); err != nil {
		t.Fatal(err)
	}
	// Exercise both single PUT and genuine multipart uploads via the site SDK.
	t.Run("concurrent streams", func(t *testing.T) {
		for _, n := range []int{137, 8 << 20, (17 << 20) + 31} {
			t.Run(fmt.Sprint(n), func(t *testing.T) {
				t.Parallel()
				key := fmt.Sprintf("streams/%d", n)
				payload := make([]byte, n)
				for i := range payload {
					payload[i] = byte(i*31 + i/257)
				}
				if err := areas[0].Put(t.Context(), key, bytes.NewReader(payload), -1, "application/octet-stream"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := areas[0].Delete(ctx, key); err != nil {
						t.Error(err)
					}
				})
				stream, err := areas[0].Open(t.Context(), key)
				if err != nil {
					t.Fatal(err)
				}
				assertBytes(t, stream, payload)
			})
		}
	})
	for i, area := range areas {
		expected := contents[i]
		stat, err := area.Stat(ctx, key)
		if err != nil || stat.Size != int64(len(expected)) || stat.ContentType != "application/octet-stream" {
			t.Fatalf("unexpected Stat: %v, %v", stat, err)
		}
		stream, err := area.Open(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		assertBytes(t, stream, expected)
		stream, err = area.OpenRange(ctx, key, 1, 3)
		if err != nil {
			t.Fatal(err)
		}
		assertBytes(t, stream, expected[1:4])
		items, err := area.List(ctx, "tenant_1/")
		if err != nil || len(items) != 1 || items[0] != stat.Ref {
			t.Fatalf("unexpected listing: %v, %v", items, err)
		}
		if err := area.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
		if _, err := area.Stat(ctx, key); !errors.Is(err, contentio.ErrContentNotFound) {
			t.Fatalf("unexpected missing object error: %v", err)
		}
		if err := client.RemoveBucket(ctx, buckets[i]); err != nil {
			t.Fatal(err)
		}
	}
}

func assertBytes(t *testing.T, stream io.ReadCloser, expected []byte) {
	t.Helper()
	data, err := io.ReadAll(stream)
	closeErr := stream.Close()
	if err != nil || closeErr != nil || !bytes.Equal(data, expected) {
		t.Fatalf("object bytes=%v want=%v, read=%v close=%v", data, expected, err, closeErr)
	}
}
