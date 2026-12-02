package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/events"
	"github.com/addp/common/infra/objectstore"
	"github.com/addp/common/infra/objectstore/bootstrap"
	"github.com/addp/standard/internal/models"
	"github.com/addp/standard/internal/repository"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"gorm.io/gorm"
)

// Physical bucket selected by the gate's remapped deployment.
const documentTestBucket = "project-a-standard-docs"

func TestStandardObjectstoreCutoverAgainstPostgres(t *testing.T) {
	if os.Getenv("ADDP_STANDARD_OBJECTSTORE_CUTOVER") != "1" {
		t.Skip("requires the Standard object-store cutover gate")
	}
	const targetBucket = "project-b-standard-docs"
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	type objectEndpoint struct{ provider, endpoint, accessKey, secretKey, bucket string }
	source := objectEndpoint{"minio", os.Getenv("STANDARD_MINIO_TEST_ENDPOINT"), os.Getenv("STANDARD_MINIO_TEST_ACCESS_KEY"),
		os.Getenv("STANDARD_MINIO_TEST_SECRET_KEY"), documentTestBucket}
	target := objectEndpoint{"rustfs", os.Getenv("ADDP_RUSTFS_TEST_ENDPOINT"), os.Getenv("ADDP_RUSTFS_TEST_ACCESS_KEY"),
		os.Getenv("ADDP_RUSTFS_TEST_SECRET_KEY"), targetBucket}
	if source.endpoint == target.endpoint || source.accessKey == target.accessKey || source.secretKey == target.secretKey {
		t.Fatal("source and target must be independent object-store deployments")
	}
	connect := func(endpoint objectEndpoint) *minio.Client {
		t.Helper()
		if endpoint.endpoint == "" || endpoint.accessKey == "" || endpoint.secretKey == "" {
			t.Fatal("missing owned " + endpoint.provider + " S3 connection")
		}
		client, err := minio.New(endpoint.endpoint, &minio.Options{
			Creds: credentials.NewStaticV4(endpoint.accessKey, endpoint.secretKey, ""),
		})
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	bind := func(endpoint objectEndpoint) objectstore.Area {
		t.Helper()
		t.Setenv("ADDP_INFRA_OBJECTSTORE_PROVIDER", endpoint.provider)
		t.Setenv("ADDP_INFRA_OBJECTSTORE_BINDINGS", "standard="+endpoint.bucket)
		t.Setenv("MINIO_ENDPOINT", endpoint.endpoint)
		t.Setenv("MINIO_ROOT_USER", endpoint.accessKey)
		t.Setenv("MINIO_ROOT_PASSWORD", endpoint.secretKey)
		t.Setenv("MINIO_USE_SSL", "false")
		area, err := bootstrap.OpenObjectArea(ctx, objectstore.Standard)
		if err != nil {
			t.Fatal(err)
		}
		return area
	}
	src, dst := connect(source), connect(target)
	db := openStandardReferenceDeletionPostgres(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	openStandard := func(area objectstore.Area) *DocumentService {
		return NewDocumentService(repository.NewDocumentRepository(db), repository.NewTenantReferenceRepository(db),
			area, DocumentStorageOptions{MaxFileSize: 1024, Timeout: 10 * time.Second})
	}
	sourceArea := bind(source)
	tenant := time.Now().UnixNano()
	const actor int64 = 1
	const name, media = "migration.bin", "application/octet-stream"
	content := []byte("Standard MinIO to RustFS\x00\xff\n")
	var id, revision, version, revisionNo int64
	var key string
	func() {
		// Seal the original uploader before touching the target. All later source reads use new bindings.
		original := openStandard(sourceArea)
		defer original.Stop()
		from := time.Now().UTC().Add(-time.Hour)
		doc, err := original.CreateDocument(&models.CreateDocumentRequest{ScopeType: models.StandardScopeTenantCommon,
			Code: "objectstore_provider_cutover", DocType: "reference", Name: "Object-store cutover", EffectiveFrom: &from}, tenant, actor, "fixture")
		if err != nil {
			t.Fatal(err)
		}
		id, revision = doc.ID, doc.DraftRevision.ID
		version, revisionNo = doc.Version+1, doc.DraftRevision.RevisionNo
		t.Cleanup(func() {
			var count int64
			if err := db.Model(&models.Document{}).Where("id=? AND tenant_id=?", id, tenant).Count(&count).Error; err != nil {
				t.Error(err)
			} else if count != 0 {
				recovery := openStandard(sourceArea)
				defer recovery.Stop()
				if err := recovery.DeleteDocument(id, tenant); err != nil {
					t.Error(err)
				}
			}
			if key != "" {
				cleanupCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
				defer stop()
				for _, owned := range []struct {
					client *minio.Client
					bucket string
				}{{src, source.bucket}, {dst, target.bucket}} {
					if err := owned.client.RemoveObject(cleanupCtx, owned.bucket, key, minio.RemoveObjectOptions{}); err != nil {
						t.Error(err)
					}
				}
			}
		})
		uploaded, err := original.UploadFile(id, revision, tenant, actor, doc.Version, name, bytes.NewReader(content), int64(len(content)), media)
		if err != nil {
			t.Fatal(err)
		}
		key = uploaded.DraftRevision.FileKey
	}()
	type reference struct {
		TenantID, DocumentID, RevisionID, Version, RevisionNo, FileSize int64
		FileKey, FileName, MediaType, ContentSHA256, Status             string
	}
	readReference := func() reference {
		t.Helper()
		var row reference
		query := db.WithContext(ctx).Raw(`SELECT d.tenant_id, d.id AS document_id, r.id AS revision_id,
			d.version, r.revision_no, r.file_size, r.file_key, r.file_name, r.media_type, r.content_sha256, r.status
			FROM standard.documents AS d JOIN standard.document_revisions AS r ON r.document_id = d.id
			WHERE d.id = ? AND d.tenant_id = ? AND d.draft_revision_id = r.id AND r.id = ?`, id, tenant, revision).Scan(&row)
		if query.Error != nil || query.RowsAffected != 1 {
			t.Fatalf("committed document reference missing: %v", query.Error)
		}
		return row
	}
	digest := sha256.Sum256(content)
	frozen := readReference()
	if frozen != (reference{tenant, id, revision, version, revisionNo, int64(len(content)), key, name, media,
		hex.EncodeToString(digest[:]), models.RevisionStatusDraft}) {
		t.Fatalf("unexpected committed source reference: %+v", frozen)
	}
	readObject := func(client *minio.Client, bucket string) []byte {
		t.Helper()
		info, err := client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
		if err != nil || info.Size != frozen.FileSize || info.ContentType != frozen.MediaType {
			t.Fatalf("physical object metadata in %s: bytes=%d media=%q err=%v", bucket, info.Size, info.ContentType, err)
		}
		r, err := client.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		actual, readErr := io.ReadAll(r)
		if closeErr := r.Close(); readErr != nil || closeErr != nil || !bytes.Equal(actual, content) {
			t.Fatalf("physical bytes differ in %s: read=%v close=%v", bucket, readErr, closeErr)
		}
		return actual
	}
	missing := func(client *minio.Client, bucket string) {
		t.Helper()
		_, err := client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
		if minio.ToErrorResponse(err).Code != "NoSuchKey" {
			t.Fatalf("expected no object in %s, got %v", bucket, err)
		}
	}
	originalBytes := readObject(src, source.bucket)
	missing(dst, target.bucket)
	if _, err := dst.PutObject(ctx, target.bucket, key, bytes.NewReader(originalBytes), frozen.FileSize, minio.PutObjectOptions{ContentType: frozen.MediaType}); err != nil {
		t.Fatal(err)
	}
	readObject(dst, target.bucket)
	if after := readReference(); after != frozen {
		t.Fatalf("migration changed the authoritative reference: before=%+v after=%+v", frozen, after)
	}
	assertDownload := func(svc *DocumentService) {
		t.Helper()
		r, fileName, contentType, size, err := svc.DownloadFile(id, revision, tenant)
		if err != nil {
			t.Fatal(err)
		}
		data, readErr := io.ReadAll(r)
		if closeErr := r.Close(); readErr != nil || closeErr != nil || fileName != name || contentType != media || size != frozen.FileSize || !bytes.Equal(data, content) {
			t.Fatalf("original revision download changed: name=%q media=%q size=%d read=%v close=%v", fileName, contentType, size, readErr, closeErr)
		}
	}
	current := openStandard(bind(target))
	defer current.Stop()
	assertDownload(current)
	r, _, _, _, err := current.DownloadFile(id, revision, tenant+1)
	if r != nil {
		_ = r.Close()
	}
	if !errors.Is(err, commonapi.ErrNotFound) || r != nil {
		t.Fatalf("wrong tenant obtained an original revision: %v", err)
	}
	func() {
		rollback := openStandard(bind(source))
		defer rollback.Stop()
		assertDownload(rollback)
	}()
	if after := readReference(); after != frozen {
		t.Fatalf("original reference changed after reads: before=%+v after=%+v", frozen, after)
	}
	if err := current.DeleteDocument(id, tenant); err != nil {
		t.Fatal(err)
	}
	missing(dst, target.bucket)
	readObject(src, source.bucket)
	if err := src.RemoveObject(ctx, source.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	missing(src, source.bucket)
	var remaining int64
	check := db.Raw(`SELECT
		(SELECT count(*) FROM standard.documents WHERE id=? AND tenant_id=?)
		+ (SELECT count(*) FROM standard.document_revisions WHERE document_id=?)
		+ (SELECT count(*) FROM standard.document_file_cleanups WHERE object_key=?)`, id, tenant, id, key).Scan(&remaining)
	if check.Error != nil || remaining != 0 {
		t.Fatalf("cutover residue: rows=%d err=%v", remaining, check.Error)
	}
	t.Logf("MinIO %s -> RustFS %s: tenant=%d document=%d revision=%d key=%s bytes=%d SHA256=%s; same reference, download, wrong-tenant denial, source rollback read, and exact cleanup passed",
		source.bucket, target.bucket, tenant, id, revision, key, frozen.FileSize, frozen.ContentSHA256)
}

func TestDocumentFileLifecycleAgainstPostgresAndS3(t *testing.T) {
	provider := os.Getenv("ADDP_STANDARD_S3_TEST_PROVIDER")
	if provider == "" {
		t.Skip("run the Standard MinIO or RustFS gate")
	}
	if got := os.Getenv("ADDP_INFRA_OBJECTSTORE_PROVIDER"); got != provider {
		t.Fatalf("expected deployed object-store provider %q, got %q", provider, got)
	}
	for _, name := range []string{"STANDARD_POSTGRES_TEST_DSN", "STANDARD_S3_TEST_ENDPOINT", "STANDARD_S3_TEST_ACCESS_KEY", "STANDARD_S3_TEST_SECRET_KEY"} {
		if os.Getenv(name) == "" {
			t.Fatalf("%s is required by the owned object-store gate", name)
		}
	}
	db := openStandardReferenceDeletionPostgres(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close PostgreSQL: %v", err)
		}
	})
	client, err := minio.New(os.Getenv("STANDARD_S3_TEST_ENDPOINT"), &minio.Options{
		Creds: credentials.NewStaticV4(os.Getenv("STANDARD_S3_TEST_ACCESS_KEY"), os.Getenv("STANDARD_S3_TEST_SECRET_KEY"), ""),
	})
	if err != nil {
		t.Fatal(err)
	}

	bindCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	area, err := bootstrap.OpenObjectArea(bindCtx, objectstore.Standard)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("committed document file and conflicting replacement", func(t *testing.T) {
		verifyCommittedDocumentFile(t, db, client, area)
	})

	for _, state := range []string{"draft", "withdrawn"} {
		t.Run(state, func(t *testing.T) {
			// This callback runs after the transaction rollback and object cleanup.
			var prefix string
			t.Cleanup(func() {
				if prefix == "" {
					return
				}
				var pending int64
				if err := db.Model(&models.DocumentFileCleanup{}).Where("starts_with(object_key, ?)", prefix).Count(&pending).Error; err != nil || pending != 0 {
					t.Errorf("file cleanup residue: count=%d err=%v", pending, err)
				}
			})
			f := newRevisionLifecycleFixture(t, db)
			prefix = fmt.Sprintf("tenant_%d/documents/", f.tenantID)
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				for object := range client.ListObjects(ctx, documentTestBucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
					if object.Err != nil {
						t.Errorf("list fixture objects: %v", object.Err)
						continue
					}
					if err := client.RemoveObject(ctx, documentTestBucket, object.Key, minio.RemoveObjectOptions{}); err != nil {
						t.Errorf("remove fixture object: %v", err)
					}
				}
				for object := range client.ListObjects(ctx, documentTestBucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
					t.Errorf("fixture object residue: key=%q err=%v", object.Key, object.Err)
				}
			})
			svc := NewDocumentService(repository.NewDocumentRepository(f.tx), repository.NewTenantReferenceRepository(f.tx), area, DocumentStorageOptions{MaxFileSize: 1024, Timeout: 10 * time.Second})
			t.Cleanup(svc.Stop)
			from := time.Now().UTC().Add(-time.Hour)
			created, err := svc.CreateDocument(&models.CreateDocumentRequest{ScopeType: models.StandardScopeTenantCommon, Code: "object_lifecycle", DocType: "reference", Name: "文档文件联测", Description: "替换、删除和撤回后保留文件", EffectiveFrom: &from}, f.tenantID, 1, "初始创建")
			if err != nil {
				t.Fatal(err)
			}
			f.track(t, "documents", "document_revisions", created)
			id, revisionID := created.ID, created.DraftRevision.ID
			first, err := svc.UploadFile(id, revisionID, f.tenantID, 1, created.Version, "first.md", bytes.NewReader([]byte("first")), 5, "text/markdown")
			if err != nil {
				t.Fatal(err)
			}
			content := []byte("# 联测\n\n发布后撤回仍保留文件。\n")
			second, err := svc.UploadFile(id, revisionID, f.tenantID, 1, first.Version, "second.md", bytes.NewReader(content), int64(len(content)), "text/markdown")
			if err != nil {
				t.Fatal(err)
			}
			assertMissingDocumentObject(t, client, first.LatestRevision.FileKey)
			digest := sha256.Sum256(content)
			if second.LatestRevision.ContentSHA256 != hex.EncodeToString(digest[:]) || second.LatestRevision.MediaType != "text/markdown" {
				t.Fatalf("uploaded file metadata mismatch: %#v", second.LatestRevision)
			}
			if state == "withdrawn" {
				withdrawn := runRevisionLifecycle(t, second, f.tenantID, svc.SubmitRevision, svc.PublishRevision, svc.WithdrawRevision)
				detail, err := svc.GetDocument(id, f.tenantID)
				assertWithdrawnLifecycleRead(t, detail, err, withdrawn)
				list, total, err := svc.ListDocuments(f.tenantID, repository.ListDocumentOptions{Status: models.RevisionStatusWithdrawn})
				assertWithdrawnLifecycleList(t, list, total, err, withdrawn)
				if detail.LatestRevision.FileKey != second.LatestRevision.FileKey || detail.LatestRevision.ContentSHA256 != second.LatestRevision.ContentSHA256 {
					t.Fatalf("withdrawal changed file reference: %#v", detail.LatestRevision)
				}
				if err := svc.DeleteDocument(id, f.tenantID); !errors.Is(err, ErrDocumentPublicationHistory) {
					t.Fatalf("withdrawn document deletion error=%v", err)
				}
			}
			reader, name, mediaType, size, err := svc.DownloadFile(id, revisionID, f.tenantID)
			if err != nil {
				t.Fatal(err)
			}
			actual, readErr := io.ReadAll(reader)
			closeErr := reader.Close()
			if readErr != nil || closeErr != nil || name != "second.md" || mediaType != "text/markdown" || size != int64(len(content)) || !bytes.Equal(actual, content) {
				t.Fatalf("download mismatch: name=%q size=%d read=%v close=%v", name, size, readErr, closeErr)
			}
			if state == "draft" {
				if err := svc.DeleteDocument(id, f.tenantID); err != nil {
					t.Fatal(err)
				}
				assertMissingDocumentObject(t, client, second.LatestRevision.FileKey)
			}
			var pending int64
			if err := f.tx.Model(&models.DocumentFileCleanup{}).Where("starts_with(object_key, ?)", prefix).Count(&pending).Error; err != nil || pending != 0 {
				t.Fatalf("pending file cleanup: count=%d err=%v", pending, err)
			}
		})
	}
}

func assertMissingDocumentObject(t *testing.T, client *minio.Client, key string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := client.StatObject(ctx, documentTestBucket, key, minio.StatObjectOptions{})
	if minio.ToErrorResponse(err).Code != "NoSuchKey" {
		t.Fatalf("expected missing object %q, got %v", key, err)
	}
}

// Observe a successful real PUT before the service attempts its PG transaction.
type observedDocumentPut struct {
	objectstore.Area
	afterPut func(context.Context, string) error
}

func (s observedDocumentPut) Put(ctx context.Context, key string, body io.Reader, size int64, mediaType string) error {
	if err := s.Area.Put(ctx, key, body, size, mediaType); err != nil {
		return err
	}
	return s.afterPut(ctx, key)
}

func verifyCommittedDocumentFile(t *testing.T, db *gorm.DB, client *minio.Client, area objectstore.Area) {
	t.Helper()
	tenant := time.Now().UnixNano()
	repo := repository.NewDocumentRepository(db)
	svc := NewDocumentService(repo, repository.NewTenantReferenceRepository(db), area, DocumentStorageOptions{MaxFileSize: 1024, Timeout: 10 * time.Second})
	t.Cleanup(svc.Stop)
	from := time.Now().UTC().Add(-time.Hour)
	doc, err := svc.CreateDocument(&models.CreateDocumentRequest{ScopeType: models.StandardScopeTenantCommon, Code: "file_binding", DocType: "reference", Name: "File binding", EffectiveFrom: &from}, tenant, 1, "create")
	if err != nil {
		t.Fatal(err)
	}
	id, revision := doc.ID, doc.DraftRevision.ID
	// Remove this committed fixture even if an assertion aborts the test.
	t.Cleanup(func() {
		var count int64
		if err := db.Model(&models.Document{}).Where("id=? AND tenant_id=?", id, tenant).Count(&count).Error; err != nil {
			t.Error(err)
			return
		}
		if count != 0 {
			if err := svc.DeleteDocument(id, tenant); err != nil {
				t.Error(err)
			}
		}
	})
	download := func(want []byte) {
		t.Helper()
		r, name, media, size, err := svc.DownloadFile(id, revision, tenant)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := io.ReadAll(r)
		closeErr := r.Close()
		if err != nil || closeErr != nil || name != "document.bin" || media != "application/octet-stream" || size != int64(len(want)) || !bytes.Equal(actual, want) {
			t.Fatalf("download %q (%s, %d): got %x read=%v close=%v", name, media, size, actual, err, closeErr)
		}
	}
	checkCommitted := func(key string, want []byte, version int64) {
		t.Helper()
		saved, err := repo.GetAggregate(id, tenant)
		if err != nil {
			t.Fatal(err)
		}
		r := saved.DraftRevision
		digest := sha256.Sum256(want)
		if r == nil || r.ID != revision || r.FileKey != key || r.ContentSHA256 != hex.EncodeToString(digest[:]) || r.FileSize != int64(len(want)) || r.MediaType != "application/octet-stream" || saved.Version != version {
			t.Fatalf("committed version=%d revision=%+v", saved.Version, r)
		}
	}
	upload := func(version int64, data []byte) (*models.DocumentAggregate, error) {
		return svc.UploadFile(id, revision, tenant, 1, version, "document.bin", bytes.NewReader(data), int64(len(data)), "application/octet-stream")
	}
	first := []byte{0, 1, 2, 255}
	initial, err := upload(doc.Version, first)
	if err != nil {
		t.Fatal(err)
	}
	firstKey := initial.DraftRevision.FileKey
	checkCommitted(firstKey, first, doc.Version+1)
	download(first)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := client.StatObject(ctx, documentTestBucket, firstKey, minio.StatObjectOptions{}); err != nil {
		t.Fatal(err)
	}

	rejected := []byte{9, 0, 8}
	var rejectedKey string
	observed := observedDocumentPut{area, func(ctx context.Context, key string) error {
		obj, err := client.GetObject(ctx, documentTestBucket, key, minio.GetObjectOptions{})
		if err != nil {
			return err
		}
		data, err := io.ReadAll(obj)
		closeErr := obj.Close()
		if err != nil || closeErr != nil || !bytes.Equal(data, rejected) {
			return fmt.Errorf("read new object before PG switch: bytes=%x err=%v close=%v", data, err, closeErr)
		}
		rejectedKey = key
		return nil
	}}
	staleWriter := NewDocumentService(repo, repository.NewTenantReferenceRepository(db), observed, DocumentStorageOptions{MaxFileSize: 1024, Timeout: 10 * time.Second})
	_, err = staleWriter.UploadFile(id, revision, tenant, 1, doc.Version, "document.bin", bytes.NewReader(rejected), int64(len(rejected)), "application/octet-stream")
	staleWriter.Stop()
	if !errors.Is(err, repository.ErrVersionConflict) || rejectedKey == "" || rejectedKey == firstKey {
		t.Fatalf("stale replacement: key=%q err=%v", rejectedKey, err)
	}
	checkCommitted(firstKey, first, initial.Version)
	download(first)
	assertMissingDocumentObject(t, client, rejectedKey)
	assertNoCleanup := func() {
		t.Helper()
		var pending int64
		prefix := fmt.Sprintf("tenant_%d/documents/%d/", tenant, id)
		if err := db.Model(&models.DocumentFileCleanup{}).Where("starts_with(object_key, ?)", prefix).Count(&pending).Error; err != nil || pending != 0 {
			t.Fatalf("pending cleanup=%d err=%v", pending, err)
		}
	}
	assertNoCleanup()

	second := []byte{3, 0, 254, 4}
	replacement, err := upload(initial.Version, second)
	if err != nil {
		t.Fatal(err)
	}
	secondKey := replacement.DraftRevision.FileKey
	if secondKey == firstKey {
		t.Fatal("replacement reused current key")
	}
	checkCommitted(secondKey, second, initial.Version+1)
	download(second)
	assertMissingDocumentObject(t, client, firstKey)
	assertNoCleanup()

	cleanup := NewCleanupService(db, nil, area)
	stats, err := cleanup.ExecuteCleanup(ctx, uint(tenant), events.CleanupModePhysical, map[string]interface{}{"tenant_id": uint(tenant)})
	if err != nil || stats == nil || len(stats.Errors) > 0 || stats.DeletedPhysicalArtifacts != 1 {
		t.Fatalf("tenant cleanup=%+v err=%v", stats, err)
	}
	assertMissingDocumentObject(t, client, secondKey)
}
