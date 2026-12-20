package engineaccess

import (
	"context"
	"encoding/json"
	"strings"

	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
)

// create is also used for a nonrecursive, time-bounded NFS directory.
// It must never pass the table checks by changing only the action.
func isTableWrite(action string, p plugin.EngineCatalogPath) bool {
	switch action {
	case "insert", "update", "delete", "overwrite", "alter_schema", "drop":
		return true
	case "create":
		return len(p.Segments) > 0 && p.Segments[0].Term == "server"
	}
	return false
}

func validTableWriteGrant(p plugin.EngineCatalogPath, recursive *bool, action, recipient string) bool {
	if !isTableWrite(action, p) || (recipient != "user" && action != "insert" && action != "update") {
		return false
	}
	if !validWritePath("postgresql", p) && !validWritePath("mysql", p) {
		return false
	}
	if recursive != nil {
		return *recursive && len(p.Segments) <= 2
	}
	return action != "create" && len(p.Segments) == 3
}

func validWritePath(kind string, p plugin.EngineCatalogPath) bool {
	parts := p.Segments
	if len(parts) < 1 || len(parts) > 3 || (kind != "postgresql" && kind != "mysql") {
		return false
	}
	parent := p
	if len(parts) == 3 {
		if parts[2].Term != "table" || parts[2].Kind != "table" {
			return false
		}
		if _, err := shared.EncodeSharingTarget(p); err != nil {
			return false
		}
		parent.Segments = parts[:2]
		if strings.HasPrefix(strings.ToLower(parts[2].Name), "_addp_transfer_") {
			return false
		}
	}
	if !authorizationfacts.ValidNodeIdentityTarget(parent) || parts[0].Term != "server" {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	ns := strings.ToLower(parts[1].Name)
	if ns == "information_schema" || ns == "addp_transfer" || ns == "addp_transfer_cdc_stage" {
		return false
	}
	if kind == "mysql" {
		return parts[1].Term == "database" && ns != "mysql" && ns != "performance_schema" && ns != "sys"
	}
	return parts[1].Term == "schema" && !strings.HasPrefix(ns, "pg_")
}

// The immutable boundary of a write combines the canonical Meta binding
// and the database object. A retry is compared with the original command,
// without re-authorizing a replacement table or consulting a live engine.
func sameWriteConfirmation(prior, command *sourceGrant) bool {
	var p plugin.EngineCatalogPath
	if command.NodeRecursive != nil || json.Unmarshal(command.CatalogPath, &p) != nil ||
		!isTableWrite(command.Action, p) || !authorizationfacts.ValidItemFingerprint(prior.BoundaryHash) {
		return false
	}
	b, err := authorizationfacts.NativeCandidateBinding(p)
	return err == nil && b.ItemFingerprint == command.ItemFingerprint && b.BoundaryHash == command.BoundaryHash
}

type tableWriteVerifier interface {
	VerifyTableWriteTarget(context.Context, int64, plugin.EngineCatalogPath, string) (int64, string, error)
}

func (s *Service) tableWriteBoundary(ctx context.Context, tenant int64, path plugin.EngineCatalogPath, fingerprint, expected string) (int64, string, error) {
	if err := s.verifyApprovedBoundary(ctx, tenant, path, fingerprint, expected); err != nil {
		return 0, "", err
	}
	verifier, ok := s.independentTarget.(tableWriteVerifier)
	if !ok {
		return 0, "", ErrIndependentGrantSourceUnavailable
	}
	version, hash, err := verifier.VerifyTableWriteTarget(ctx, tenant, path, expected)
	if err != nil {
		return 0, "", err
	}
	if version <= 0 || !authorizationfacts.ValidItemFingerprint(hash) || hash == expected {
		return 0, "", ErrIndependentGrantSourceUnavailable
	}
	return version, hash, nil
}
