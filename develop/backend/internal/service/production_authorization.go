package service

import (
	"context"
	"time"

	"github.com/addp/common/client"
)

// ContinueProductionAuthorization returns the next persisted deadline, or zero
// when idle. After a delivery, immediately check for other due results.
func (s *ExecutionService) ContinueProductionAuthorization(ctx context.Context, now time.Time) (time.Time, error) {
	f := s.privateFiles
	if f.productionRuntime == nil {
		return time.Time{}, nil
	}
	step, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	claim, next, err := f.repository.ClaimProductionAuthorization(step, now)
	if err != nil || claim == nil {
		return next, err
	}
	state := claim.State
	result, code, deliveryErr := client.ContinueInitialProduction(step, claim.TenantID, claim.Reference, f.productionRuntime(claim.TenantID), f.productionScanner)
	if deliveryErr == nil && result != nil {
		state.Status, state.Code = result.Outcome, result.DenialCode
		if result.Grant != nil {
			state.GrantRequestID = result.Grant.RequestID.String()
		}
	} else {
		state.Code = code
	}
	return now, f.repository.RecordProductionAuthorization(step, *claim, state)
}
