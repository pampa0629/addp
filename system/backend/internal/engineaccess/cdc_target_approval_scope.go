package engineaccess

import (
	"context"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/system/internal/models"
)

func (s *Service) GetCDCTargetApprovalScope(ctx context.Context, actor Actor, engineID int64) (*authorization.CDCTargetApprovalScope, error) {
	var result *authorization.CDCTargetApprovalScope
	err := s.withEngineManagementScope(ctx, actor, engineID, "transfer.cdc_target.approve", false, func(tx *Repository, check func() error) error {
		engine, err := tx.engine(ctx, actor.TenantID, engineID, false)
		if err != nil {
			return err
		}
		if engine == nil || engine.Version <= 0 || engine.LifecycleState != models.EngineLifecycleActive {
			return commonapi.ErrForbidden
		}
		switch engine.EngineType {
		case "postgresql", "mysql", "oracle":
		default:
			return commonapi.ErrForbidden
		}
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		result = &authorization.CDCTargetApprovalScope{
			EngineVersion: engine.Version,
			EngineAccessHandlingScope: authorization.EngineAccessHandlingScope{
				TenantID: actor.TenantID, EngineID: engineID, VerifiedAt: now,
				Operator: authorization.SharingFulfillmentOperator{PrincipalID: actor.PrincipalID, MembershipID: actor.MembershipID, AuthorizationVersion: actor.AuthorizationVersion},
			},
		}
		return nil
	})
	return result, err
}
