package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/addp/common/engine/plugins/objectstore"
	"github.com/addp/common/opaquetoken"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type icebergReadAuthorizer interface {
	AuthorizeIcebergRead(context.Context, int64, string, string, client.IcebergReadIntent) (time.Time, error)
}

type IcebergReadService struct {
	engines   *EngineService
	store     *redis.Client
	authorize icebergReadAuthorizer
}

func NewIcebergReadService(engines *EngineService, store *redis.Client, authorize icebergReadAuthorizer) *IcebergReadService {
	return &IcebergReadService{engines: engines, store: store, authorize: authorize}
}

type icebergReadProof struct {
	RuntimeVersion int64
	ExpiresAt      time.Time
	Owner          string
	Intent         client.IcebergReadIntent
}

var ErrIcebergReadUnavailable = errors.New("Iceberg read delegation is unavailable")

const icebergReadPurpose = "system.iceberg-read/v5"

func icebergReadKey(tenant uint, runtime, execution string, ref string) string {
	return fmt.Sprintf("system:iceberg-read:%d:%s:%s:%x", tenant, runtime, execution, sha256.Sum256([]byte(ref)))
}

func (s *IcebergReadService) runtime(tenant, id uint) (string, int64, error) {
	r, err := s.engines.GetRuntimeDescriptor(id, tenant)
	if err != nil || !r.IsBuiltin || r.LifecycleState != "active" {
		return "", 0, commonapi.ErrForbidden
	}
	switch r.EngineType {
	case "duckdb":
		return "addp-duckdb", r.Version, nil
	case "spark_workflow":
		return "addp-spark", r.Version, nil
	}
	return "", 0, commonapi.ErrForbidden
}

func (s *IcebergReadService) Issue(ctx context.Context, tenant uint, owner string, request client.IcebergReadIntent) (*client.IcebergReadReference, error) {
	id, err := uuid.Parse(request.ExecutionID)
	table, tableErr := uuid.Parse(request.TableUUID)
	if err != nil || id == uuid.Nil || id.String() != request.ExecutionID || tableErr != nil || table == uuid.Nil || table.String() != request.TableUUID || request.EngineVersion <= 0 || !authorizationfacts.IsIcebergTarget(request.Target) {
		return nil, commonapi.ErrBadRequest
	}
	if _, _, err := authorizationfacts.MetadataTargetIdentity(request.Target); err != nil {
		return nil, commonapi.ErrBadRequest
	}
	runtime, runtimeVersion, err := s.runtime(tenant, request.RuntimeEngineID)
	if err != nil {
		return nil, err
	}
	deadline, err := s.authorize.AuthorizeIcebergRead(ctx, int64(tenant), owner, runtime, request)
	if err != nil {
		return nil, err
	}
	ttl := min(45*time.Second, time.Until(deadline))
	if ttl <= 0 {
		return nil, commonapi.ErrForbidden
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	salt := base64.RawURLEncoding.EncodeToString(secret)
	sealed, err := opaquetoken.New(s.engines.encryptionKey, icebergReadPurpose+salt).Encode("intent", icebergReadProof{RuntimeVersion: runtimeVersion, Owner: owner, Intent: request, ExpiresAt: time.Now().Add(ttl)})
	if err != nil {
		return nil, err
	}
	// Leave room for the execution, owner and paging envelope at both HTTP boundaries.
	if len(sealed) > (512<<10)-256 {
		return nil, commonapi.ErrBadRequest
	}
	if s.store == nil {
		return nil, ErrIcebergReadUnavailable
	}
	if err := s.store.Set(ctx, icebergReadKey(tenant, runtime, request.ExecutionID, sealed), salt, ttl).Err(); err != nil {
		return nil, ErrIcebergReadUnavailable
	}
	return &client.IcebergReadReference{ExecutionID: request.ExecutionID, Reference: sealed}, nil
}

func (s *IcebergReadService) Redeem(ctx context.Context, tenant uint, runtime string, ref client.IcebergReadRedemption) (*client.IcebergRuntimeRead, error) {
	id, err := uuid.Parse(ref.ExecutionID)

	if err != nil || id == uuid.Nil || id.String() != ref.ExecutionID || len(ref.Reference) < 32 || len(ref.Reference) > 512<<10 {
		return nil, commonapi.ErrBadRequest
	}
	if runtime != "addp-duckdb" && runtime != "addp-spark" {
		return nil, commonapi.ErrForbidden
	}
	if s.store == nil {
		return nil, ErrIcebergReadUnavailable
	}
	salt, err := s.store.GetDel(ctx, icebergReadKey(tenant, runtime, ref.ExecutionID, ref.Reference)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, commonapi.ErrForbidden
	}
	if err != nil {
		return nil, ErrIcebergReadUnavailable
	}
	var proof icebergReadProof
	if err := opaquetoken.New(s.engines.encryptionKey, icebergReadPurpose+salt).Decode("intent", ref.Reference, &proof); err != nil || proof.Intent.ExecutionID != ref.ExecutionID || proof.Owner != ref.OwnerClientID || !proof.ExpiresAt.After(time.Now()) {
		return nil, commonapi.ErrForbidden
	}
	req := proof.Intent
	// Check grouping and WHERE independently before contacting the Catalog.
	if req.Aggregate != nil && (!ref.SupportsAggregation || uint(len(req.Aggregate.Keys)) > ref.MaxGroupKeys ||
		req.Aggregate.IntegerStats != "" && req.Aggregate.IntegerStats != ref.IntegerStats ||
		req.Aggregate.DecimalStats != "" && req.Aggregate.DecimalStats != ref.DecimalStats) {
		return nil, commonapi.ErrForbidden
	}
	if req.Filter != nil && (len(req.Filter.Groups) == 0 || uint(len(req.Filter.Groups)) > ref.MaxFilterGroups) {
		return nil, commonapi.ErrForbidden
	}
	if req.ExplicitProjection && !ref.SupportsFieldSelection ||
		(req.Aggregate != nil || req.ExplicitProjection || req.Filter != nil) && (proof.Owner != "addp-develop" || req.Develop == nil) {
		return nil, commonapi.ErrForbidden
	}
	currentRuntime, currentVersion, err := s.runtime(tenant, req.RuntimeEngineID)
	if err != nil || currentRuntime != runtime || currentVersion != proof.RuntimeVersion {
		return nil, commonapi.ErrForbidden
	}
	deadline, err := s.authorize.AuthorizeIcebergRead(ctx, int64(tenant), proof.Owner, runtime, req)
	if err != nil {
		return nil, err
	}
	engine, err := s.engines.GetForConnection(req.Target.EngineID, tenant)
	if err != nil || engine.EngineType != icebergrest.Type || engine.LifecycleState != "active" || engine.Version != req.EngineVersion {
		return nil, commonapi.ErrConflict
	}
	info := plugin.ConnectionInfo(engine.ConnectionInfo)
	binding, err := icebergrest.Binding(info)
	if err != nil {
		return nil, commonapi.ErrConflict
	}
	// Only the endpoint and region are needed. Keep the stored S3 credentials encrypted.
	store, err := s.engines.GetByID(binding.StorageEngineID, tenant)
	if err != nil || store.TenantID == nil || *store.TenantID != tenant || store.LifecycleState != "active" || !icebergrest.SupportsStorage(store.EngineType) {
		return nil, commonapi.ErrForbidden
	}
	storage := plugin.ConnectionInfo(store.ConnectionInfo)
	endpoint, tls := objectstore.ParseEndpoint(plugin.GetString(storage, "endpoint"), store.EngineType == "s3")
	if _, ok := storage["use_ssl"]; ok {
		tls = plugin.GetBool(storage, "use_ssl")
	}
	if endpoint == "" {
		return nil, commonapi.ErrConflict
	}
	lease, err := (&icebergrest.Plugin{}).ReadTableLease(ctx, info, req.Target, uuid.MustParse(req.TableUUID), req.Version)
	if errors.Is(err, icebergrest.ErrReadVersionChanged) {
		return nil, commonapi.ErrConflict
	}
	if err != nil {
		return nil, ErrIcebergReadUnavailable
	}
	// Meta may still hold the schema from before a Catalog commit. Check the
	// live table in this very lease response before exposing credentials.
	current, err := lease.Table.CurrentFields()
	fields, ok := datatype.FreezeIcebergFields(req.TableUUID, current)
	if err != nil || !ok || !slices.Equal(fields, req.SourceSchema()) {
		return nil, commonapi.ErrConflict
	}
	expiry := lease.ExpiresAt
	if deadline.Before(expiry) {
		expiry = deadline
	}
	if !expiry.After(time.Now()) {
		return nil, commonapi.ErrForbidden
	}
	access, key, token := lease.S3Credentials()
	region := plugin.GetString(storage, "region")
	if region == "" {
		region = lease.Region
	}
	if region == "" {
		region = "us-east-1"
	}
	read := &client.IcebergRuntimeRead{Aggregate: req.Aggregate, GroupLimit: req.GroupLimit, Filter: req.Filter, FieldSelection: req.FieldSelection, ExplicitProjection: req.ExplicitProjection, TableUUID: req.TableUUID, Version: lease.Version, Location: lease.Table.Metadata.Location, Endpoint: endpoint, Region: region, TLS: tls, ExpiresAt: expiry, AccessKey: access, SecretKey: key, SessionToken: token}
	if runtime == "addp-spark" {
		read.TargetVersion = req.Develop.EngineVersion
		read.TargetEngineID = req.Develop.EngineID
		read.AuthorizationID = req.Develop.AuthorizationID
	}
	return read, nil
}
