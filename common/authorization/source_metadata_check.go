package authorization

import (
	"encoding/hex"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
)

// SourceMetadataCheckRequest carries candidates, never identity or permission
// evidence. The fixed Meta query operation determines the requested action.
type SourceMetadataCheckRequest struct {
	Targets []plugin.EngineCatalogPath `json:"targets"`
}

func (r SourceMetadataCheckRequest) Valid() bool {
	if len(r.Targets) == 0 || len(r.Targets) > 200 {
		return false
	}
	seen := make(map[string]bool, len(r.Targets))
	for _, target := range r.Targets {
		key, err := EncodeSharingTarget(target)
		if err != nil || seen[string(key)] {
			return false
		}
		seen[string(key)] = true
	}
	return true
}

type SourceMetadataTargetCheck struct {
	Target  plugin.EngineCatalogPath `json:"target"`
	Visible bool                     `json:"visible"`
}

// A current observation, not a cacheable Allow or an authorization to refresh.
type SourceMetadataCheck struct {
	ObservedAt time.Time                   `json:"observed_at"`
	Targets    []SourceMetadataTargetCheck `json:"targets"`
}

// Matches binds every decision to the original ordered candidates.
func (r *SourceMetadataCheck) Matches(request SourceMetadataCheckRequest) bool {
	if r == nil || r.ObservedAt.IsZero() || !request.Valid() || len(r.Targets) != len(request.Targets) {
		return false
	}
	for i, result := range r.Targets {
		actual, err := EncodeSharingTarget(result.Target)
		expected, expectedErr := EncodeSharingTarget(request.Targets[i])
		if err != nil || expectedErr != nil || string(actual) != string(expected) {
			return false
		}
	}
	return true
}

// SourceSearchCheck is a point-in-time observation for the fixed Manager search operation.
type SourceSearchCheck struct {
	ObservedAt     time.Time                     `json:"observed_at"`
	Targets        []SourceVisibilityTargetCheck `json:"targets"`
	ObservationTag string                        `json:"observation_tag"`
}

type SourceVisibilityTargetCheck struct {
	SourceMetadataTargetCheck
	ContentReadable        bool   `json:"content_readable"`
	ItemFingerprint        string `json:"item_fingerprint,omitempty"`
	AfterDeleteOperationID string `json:"after_delete_operation_id,omitempty" format:"uuid"`
}

func (r *SourceSearchCheck) Matches(request SourceSearchCheckRequest) bool {
	if r == nil || r.ObservedAt.IsZero() || !request.Valid() || !ValidSearchObservationTag(r.ObservationTag) || request.ExpectedObservationTag != nil && *request.ExpectedObservationTag != r.ObservationTag {
		return false
	}
	return visibilityTargetsMatch(r.Targets, request.Targets)
}

// SourceObjectPreviewCheck observes visibility for one fixed Manager preview.
// It carries no reusable authorization or source content facts.
type SourceObjectPreviewCheck struct {
	ObservedAt time.Time                     `json:"observed_at"`
	Targets    []SourceVisibilityTargetCheck `json:"targets"`
}

func (r SourceMetadataCheckRequest) ValidObjectPreview() bool {
	if !r.Valid() || len(r.Targets) != 1 {
		return false
	}
	target := r.Targets[0]
	leaf := target.Segments[len(target.Segments)-1]
	return plugin.IsExactIndexPath(target) || leaf.Term == plugin.EngineCatalogTermFile && leaf.Kind == plugin.EngineCatalogKindFile ||
		leaf.Term == plugin.EngineCatalogTermObject && leaf.Kind == plugin.EngineCatalogKindObject
}

func (r *SourceObjectPreviewCheck) Matches(request SourceMetadataCheckRequest) bool {
	return r != nil && !r.ObservedAt.IsZero() && request.ValidObjectPreview() && visibilityTargetsMatch(r.Targets, request.Targets)
}

func visibilityTargetsMatch(targets []SourceVisibilityTargetCheck, expectedTargets []plugin.EngineCatalogPath) bool {
	if len(targets) != len(expectedTargets) {
		return false
	}
	for i, target := range targets {
		if target.ContentReadable && !target.Visible {
			return false
		}
		actual, err := EncodeSharingTarget(target.Target)
		expected, expectedErr := EncodeSharingTarget(expectedTargets[i])
		if err != nil || expectedErr != nil || string(actual) != string(expected) {
			return false
		}
		if target.Visible {
			fp, err := hex.DecodeString(target.ItemFingerprint)
			if err != nil || len(fp) != 32 || strings.ToLower(target.ItemFingerprint) != target.ItemFingerprint {
				return false
			}
		} else if target.ItemFingerprint != "" || target.AfterDeleteOperationID != "" {
			return false
		}
	}
	return true
}
