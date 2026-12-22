package engineaccess

import (
	"context"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/system/internal/iam"
	"gorm.io/gorm"
)

// CheckDevelopQueryRead accepts facts only from the fixed Develop machine
// route. System resolves Meta itself, outside the final IAM/rule transaction.
func (s *Service) CheckDevelopQueryRead(ctx context.Context, tenantID int64, request client.DevelopQueryReadRequest) (*client.DevelopQueryReadObservation, error) {
	return s.checkDevelopQueryRead(ctx, tenantID, request, nil)
}

func (s *Service) checkDevelopQueryRead(ctx context.Context, tenantID int64, request client.DevelopQueryReadRequest, iceberg *client.IcebergReadIntent) (*client.DevelopQueryReadObservation, error) {
	service, err := iam.NewExecutionAuthorizationService(iam.NewRepository(s.repository.db))
	if err != nil {
		return nil, err
	}
	return service.ObserveDevelopQueryRead(ctx, tenantID, request, func(ctx context.Context, original *iam.ExecutionAuthorization) (iam.DevelopQueryReadVerifier, error) {
		read := sourceReadRequest{Action: "read", TenantID: tenantID,
			Source:  userProvenance{PrincipalID: original.ActorPrincipalID, MembershipID: original.TenantMembershipID, AuthorizationVersion: original.IssuedAuthorizationVersion},
			Targets: request.ReadSet.Clone().Paths}
		if len(read.Targets) > 0 || iceberg != nil {
			var err error
			read.NativeObjectFormats = make(map[string]string)
			if iceberg != nil {
				read.Bindings, err = s.icebergReadBindings(ctx, tenantID, read.Targets, *iceberg)
			} else {
				read.Bindings, err = s.resolveReadBindingFacts(ctx, tenantID, read.Targets, read.NativeObjectFormats, false)
			}
			if err != nil {
				return nil, err
			}
		}
		return func(ctx context.Context, db *gorm.DB, current *iam.ExecutionAuthorization) (*client.DevelopQueryReadObservation, error) {
			if current.ActorPrincipalID != read.Source.PrincipalID || current.TenantMembershipID != read.Source.MembershipID || current.IssuedAuthorizationVersion != read.Source.AuthorizationVersion || current.TenantID != read.TenantID {
				return nil, commonapi.ErrForbidden
			}
			repository := NewRepository(db)
			if len(read.Targets) == 0 {
				// Only a proven empty set can reach this branch; a nil/unknown set
				// was rejected at the fixed operation's boundary.
				now, err := repository.wallClock(ctx)
				return &client.DevelopQueryReadObservation{ObservedAt: now}, err
			}
			// qualifyDevelopQueryRead has checked the original EA against this
			// same repeatable-read snapshot. Rules require its current principal version.
			principal, err := repository.identity().GetPrincipal(ctx, current.ActorPrincipalID)
			if err != nil {
				return nil, err
			}
			read.Source.AuthorizationVersion = principal.AuthorizationVersion
			paths, batch, err := read.encode()
			if err != nil {
				return nil, err
			}
			observation, err := repository.queryCurrentSourceRules(ctx, read, paths, batch)
			if err != nil {
				return nil, err
			}
			if observation == nil || !observation.Covered {
				return nil, commonapi.ErrForbidden
			}
			result := &client.DevelopQueryReadObservation{ObservedAt: observation.ObservedAt}
			if observation.ExpiresAt != nil {
				result.ExpiresAt = *observation.ExpiresAt
			}
			return result, nil
		}, nil
	})
}
