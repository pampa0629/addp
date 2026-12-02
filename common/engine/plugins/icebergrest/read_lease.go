package icebergrest

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ReadLease is transient and never part of a Meta projection or API response.
// Polaris must authenticate an identity provisioned for table reads only.
type ReadLease struct {
	Table                              *Table
	Version                            ReadVersion
	ExpiresAt                          time.Time
	accessKey, secretKey, sessionToken string
}

func (l *ReadLease) S3Credentials() (string, string, string) {
	return l.accessKey, l.secretKey, l.sessionToken
}

// ReadVersion is established by the service on the first read and retained
// for later pages. Empty tables have no snapshot. MetadataLocation preserves
// the field names and field IDs that were observed for this version.
type ReadVersion struct {
	MetadataLocation string
	SnapshotID       int64
}

func (t *Table) bindReadVersion(approved uuid.UUID, pinned *ReadVersion) (ReadVersion, error) {
	m := &t.Metadata
	if approved == uuid.Nil || approved != m.UUID {
		return ReadVersion{}, errors.New("Iceberg table identity changed")
	}
	version := ReadVersion{MetadataLocation: t.MetadataLocation, SnapshotID: -1}
	if m.Snapshot != nil {
		version.SnapshotID = *m.Snapshot
	}
	if pinned != nil {
		version = *pinned
		if version.MetadataLocation != t.MetadataLocation && !slices.ContainsFunc(m.MetadataLog, func(e metadataLogEntry) bool { return e.Location == version.MetadataLocation }) {
			return ReadVersion{}, errors.New("pinned Iceberg metadata is no longer available")
		}
	}
	if !strings.HasPrefix(version.MetadataLocation, strings.TrimSuffix(m.Location, "/")+"/") ||
		(version.SnapshotID != -1 && !slices.ContainsFunc(m.Snapshots, func(s snapshotRef) bool { return s.ID == version.SnapshotID })) {
		return ReadVersion{}, errors.New("pinned Iceberg snapshot is unavailable")
	}
	return version, nil
}

func (c *Catalog) LoadReadLease(ctx context.Context, id Identifier, approved uuid.UUID, pinned *ReadVersion) (*ReadLease, error) {
	var response struct {
		Table
		Credentials []struct {
			Prefix string            `json:"prefix"`
			Config map[string]string `json:"config"`
		} `json:"storage-credentials"`
	}
	if err := c.load(ctx, id, &response, "vended-credentials"); err != nil {
		return nil, err
	}
	if err := c.validateTable(&response.Table); err != nil {
		return nil, err
	}
	version, err := response.Table.bindReadVersion(approved, pinned)
	if err != nil {
		return nil, err
	}
	if len(response.Credentials) != 1 {
		return nil, errors.New("Iceberg requires one table-scoped storage credential")
	}
	credential := response.Credentials[0]
	location := strings.TrimSuffix(response.Metadata.Location, "/")
	if strings.TrimSuffix(credential.Prefix, "/") != location || !strings.HasPrefix(response.MetadataLocation, location+"/") {
		return nil, errors.New("Iceberg credential scope does not match the selected table")
	}
	config := credential.Config
	ms, err := strconv.ParseInt(config["s3.session-token-expires-at-ms"], 10, 64)
	expires := time.UnixMilli(ms)
	remaining := time.Until(expires)
	if err != nil || remaining <= 0 || remaining > time.Hour || config["s3.access-key-id"] == "" || config["s3.secret-access-key"] == "" || config["s3.session-token"] == "" {
		return nil, errors.New("Iceberg requires expiring S3 session credentials")
	}
	return &ReadLease{Table: &response.Table, Version: version, ExpiresAt: expires, accessKey: config["s3.access-key-id"], secretKey: config["s3.secret-access-key"], sessionToken: config["s3.session-token"]}, nil
}
