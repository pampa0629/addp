package nfs

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/addp/common/engine/plugin"
)

// fileRevision tracks object identity for mutable data. Only a definition
// must also retain its scanned content. Access time is never part of either.
func fileRevision(ctx context.Context, conn plugin.ConnectionInfo, target plugin.EngineCatalogPath, definition bool) (string, error) {
	name, err := plugin.RequireFileLeafPath(target)
	if err != nil {
		return "", err
	}
	attr, err := (&NFSPlugin{}).statRegularFile(ctx, conn, name)
	if err != nil {
		return "", err
	}
	if !definition {
		return fmt.Sprintf("%d/%d", attr.FSID, attr.Fileid), nil
	}
	return fmt.Sprintf("%d/%d/%d/%d.%09d/%d.%09d", attr.FSID, attr.Fileid, attr.Filesize, attr.Mtime.Seconds, attr.Mtime.Nseconds, attr.Ctime.Seconds, attr.Ctime.Nseconds), nil
}

// VerifiedFileRevision pins the inspected definition to its native revision
// at issuance. Data files without a definition digest can be updated in place.
func VerifiedFileRevision(ctx context.Context, conn plugin.ConnectionInfo, target plugin.EngineCatalogPath, expected string, issue bool) (string, error) {
	before, err := fileRevision(ctx, conn, target, expected != "")
	if err != nil || expected == "" || !issue {
		return before, err
	}
	rc, err := (&NFSPlugin{}).OpenContent(ctx, conn, target, plugin.ReadOptions{})
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(h, rc)
	if err = errors.Join(err, rc.Close(), ctx.Err()); err != nil {
		return "", err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return "", ErrRevisionChanged
	}
	after, err := fileRevision(ctx, conn, target, true)
	if err != nil {
		return "", err
	}
	if before != after {
		return "", ErrRevisionChanged
	}
	return before, nil
}

var ErrRevisionChanged = errors.New("NFS file revision changed")
