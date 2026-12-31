package protection

import (
	"context"
	"testing"
	"time"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
)

type offlinePreviewGate struct {
	result projectionstore.GateResult
}

func (g offlinePreviewGate) Gate(int64, dataprotection.ResourceReference, time.Time) projectionstore.GateResult {
	return g.result
}

func (offlinePreviewGate) RequireUnmanaged(context.Context, int64, []dataprotection.ResourceReference, time.Time) error {
	return dataprotection.ErrDenied
}

func TestAllowOfflineModel3DPreviewRequiresMarkerAndNoPreviewRule(t *testing.T) {
	gate := offlinePreviewGate{result: projectionstore.GateResult{
		Managed: true, State: dataprotection.ProjectionStateActive,
		Projections: []dataprotection.Projection{{Rules: []dataprotection.Rule{{Action: ActionProfile}}}},
	}}
	if !AllowOfflineModel3DPreview(gate, 7, "fingerprint", true, time.Now()) {
		t.Fatal("profile-only projection should allow marked offline model preview")
	}
	if AllowOfflineModel3DPreview(gate, 7, "fingerprint", false, time.Now()) {
		t.Fatal("missing marker must deny offline model preview")
	}
	gate.result.Projections[0].Rules = append(gate.result.Projections[0].Rules, dataprotection.Rule{Action: ActionPreview})
	if AllowOfflineModel3DPreview(gate, 7, "fingerprint", true, time.Now()) {
		t.Fatal("preview rule must close offline model preview exception")
	}
}
