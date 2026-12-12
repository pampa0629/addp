package iam

import (
	"context"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// DevelopFileReadPreparer reads Meta facts outside IAM locks. Its verifier
// consumes only that exact immutable boundary in the caller's IAM transaction.
// Neither preparation nor its scope is an Allow or an issued source Grant.
type DevelopFileReadPreparer func(context.Context, *ExecutionAuthorization, execution.DevelopFileIntent) (*DevelopFileReadPreparation, error)

// The target index is the key. Grant identity is immutable and cannot be
// substituted after a credential has been bound to an execution.
type DevelopFileCreateGrant struct {
	RequestID                    uuid.UUID
	OperatorPrincipalID          int64
	OperatorMembershipID         int64
	OperatorAuthorizationVersion int64
	ExpiresAt                    time.Time
}

type DevelopFileReadPreparation struct {
	CreateGrants   map[int]DevelopFileCreateGrant
	Scope          execution.DevelopBoundFileScope
	Verify         func(context.Context, *gorm.DB, *ExecutionAuthorization, *plugin.EngineCatalogPath) (*DevelopFileReadObservation, error)
	TargetSnapshot func(context.Context, *gorm.DB, execution.DevelopBoundFileTarget) (*models.Engine, error)
}

type DevelopFileReadObservation struct {
	CurrentCreateGrants map[uuid.UUID]bool
	ObservedAt          time.Time
	ExpiresAt           *time.Time
	Engine              *models.Engine
}
