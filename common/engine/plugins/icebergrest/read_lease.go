package icebergrest

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// ReadLease is transient and never part of a Meta projection or API response.
// Polaris must authenticate an identity provisioned for table reads only.
type ReadLease struct {
	Table                              *Table
	ExpiresAt                          time.Time
	accessKey, secretKey, sessionToken string
}

func (l *ReadLease) S3Credentials() (string, string, string) {
	return l.accessKey, l.secretKey, l.sessionToken
}

func (c *Catalog) LoadReadLease(ctx context.Context, id Identifier) (*ReadLease, error) {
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
	if err != nil || !expires.After(time.Now()) || config["s3.access-key-id"] == "" || config["s3.secret-access-key"] == "" || config["s3.session-token"] == "" {
		return nil, errors.New("Iceberg requires expiring S3 session credentials")
	}
	return &ReadLease{Table: &response.Table, ExpiresAt: expires, accessKey: config["s3.access-key-id"], secretKey: config["s3.secret-access-key"], sessionToken: config["s3.session-token"]}, nil
}
