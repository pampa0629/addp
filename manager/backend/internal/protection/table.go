package protection

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/datatype"
)

const (
	ConsumerOwner     = "manager"
	ActionPreview     = "preview"
	ActionProfile     = "profile"
	ActionSearchIndex = "search_index"
)

var ErrRequired = errors.New("manager data protection is required")

// LocalProjectionGate is the Manager request-time view of Security projection
// state. Implementations must be local; request paths must not call Security.
type LocalProjectionGate interface {
	Gate(int64, dataprotection.ResourceReference, time.Time) projectionstore.GateResult
}

type UnmanagedDataItemGate interface {
	RequireUnmanaged(context.Context, int64, []dataprotection.ResourceReference, time.Time) error
}

func DataItemTarget(itemFingerprint string) dataprotection.ResourceReference {
	return dataprotection.ResourceReference{
		OwnerModule:      "meta",
		ResourceType:     "data_item",
		ResourceIdentity: strings.TrimSpace(itemFingerprint),
	}
}

// RequireUnmanagedDataItem is used by raw-content outlets that do not have a
// component-level protection executor. Any managed state is denied.
func RequireUnmanagedDataItem(ctx context.Context, gate UnmanagedDataItemGate, tenantID uint, itemFingerprint string, now time.Time) error {
	if err := RequireUnmanagedDataItemDetailed(ctx, gate, tenantID, itemFingerprint, now); err != nil {
		return ErrRequired
	}
	return nil
}

// RequireUnmanagedDataItemDetailed preserves the distinction between a
// managed resource and an unavailable/stale protection index for callers that
// have a narrowly scoped managed-artifact policy. It is not a public bypass.
func RequireUnmanagedDataItemDetailed(ctx context.Context, gate UnmanagedDataItemGate, tenantID uint, itemFingerprint string, now time.Time) error {
	itemFingerprint = strings.TrimSpace(itemFingerprint)
	if gate == nil || tenantID == 0 || itemFingerprint == "" {
		return ErrRequired
	}
	return gate.RequireUnmanaged(ctx, int64(tenantID), []dataprotection.ResourceReference{DataItemTarget(itemFingerprint)}, now)
}

func IsManagedReadUnsupported(err error) bool {
	return errors.Is(err, dataprotection.ErrOperationUnsupported)
}

// AllowOfflineModel3DPreview is the narrow exception for a workflow-generated
// self-contained HTML scene. It is usable only when Meta has positively
// identified the artifact and the current Security projection is active but
// has no preview rule. Source authorization is still checked by the storage
// service, and adding or revoking a preview rule immediately closes this path.
func AllowOfflineModel3DPreview(gate LocalProjectionGate, tenantID uint, itemFingerprint string, policy bool, now time.Time) bool {
	if gate == nil || tenantID == 0 || strings.TrimSpace(itemFingerprint) == "" || !policy {
		return false
	}
	result := DataItemGate(gate, tenantID, itemFingerprint, now)
	if !result.Managed || result.Err != nil || result.State != dataprotection.ProjectionStateActive || len(result.Projections) == 0 {
		return false
	}
	for _, projection := range result.Projections {
		for _, rule := range projection.Rules {
			if strings.TrimSpace(rule.Action) == ActionPreview {
				return false
			}
		}
	}
	return true
}

func DataItemGate(
	gate LocalProjectionGate,
	tenantID uint,
	itemFingerprint string,
	now time.Time,
) projectionstore.GateResult {
	itemFingerprint = strings.TrimSpace(itemFingerprint)
	if gate == nil || tenantID == 0 || itemFingerprint == "" {
		return projectionstore.GateResult{Managed: true, Err: ErrRequired}
	}
	return gate.Gate(int64(tenantID), DataItemTarget(itemFingerprint), now)
}

// TableRules validates locally installed rules for one Manager action against
// the exact Meta table snapshot used by the caller. Unmanaged resources return
// no rules and stay on the original path. Missing or invalid managed rules fail
// closed.
func TableRules(
	itemFingerprint string,
	fields []datatype.FieldInfo,
	gate projectionstore.GateResult,
	action string,
	now time.Time,
) ([]dataprotection.Rule, error) {
	if !gate.Managed {
		return nil, nil
	}
	itemFingerprint = strings.TrimSpace(itemFingerprint)
	action = strings.TrimSpace(action)
	if itemFingerprint == "" || action == "" || gate.Err != nil || gate.State != dataprotection.ProjectionStateActive || len(gate.Projections) == 0 || len(fields) == 0 {
		return nil, ErrRequired
	}

	rules := make([]dataprotection.Rule, 0)
	seen := make(map[string]struct{})
	for _, projection := range gate.Projections {
		if projection.ConsumerOwner != ConsumerOwner ||
			projection.Target.OwnerModule != "meta" ||
			projection.Target.ResourceType != "data_item" ||
			projection.Target.ResourceIdentity != itemFingerprint {
			return nil, ErrRequired
		}
		projectionRules, err := dataprotection.ValidateTableProjection(projection, action, fields, now)
		if err != nil {
			return nil, ErrRequired
		}
		for _, rule := range projectionRules {
			key := strings.TrimSpace(rule.Action) + "\x00" + strings.TrimSpace(rule.Component.Key)
			if _, exists := seen[key]; exists {
				return nil, ErrRequired
			}
			seen[key] = struct{}{}
			rules = append(rules, rule)
		}
	}
	if len(rules) == 0 {
		return nil, ErrRequired
	}
	return rules, nil
}
