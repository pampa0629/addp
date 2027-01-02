package scanresource

import (
	"context"
	"errors"

	commonmodels "github.com/addp/common/models"
)

type collectionReadCheckKey struct{}
type CollectionReadCheck func(context.Context, *commonmodels.Engine) error

// The task execution owner installs this callback only after proving the
// frozen governance plan. It is never constructed from HTTP request fields.
func WithCollectionReadCheck(ctx context.Context, check CollectionReadCheck) context.Context {
	return context.WithValue(ctx, collectionReadCheckKey{}, check)
}

func CheckCollectionRead(ctx context.Context, resource *commonmodels.Engine) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if check, ok := ctx.Value(collectionReadCheckKey{}).(CollectionReadCheck); ok {
		return check(ctx, resource)
	}
	return nil
}

// HasDelegatedContentScope distinguishes an owner-checked scan with bounded
// file targets from a context that only allows ordinary local catalog work.
func HasDelegatedContentScope(ctx context.Context) bool {
	check, _ := ctx.Value(collectionReadCheckKey{}).(CollectionReadCheck)
	return check != nil && (MetadataRefreshScope(ctx) != nil || hasCommittedContentTargets(ctx))
}

var ErrScanCancellationRequested = errors.New("Meta scan cancellation requested")

type scanCheckpointKey struct{}

// WithScanCheckpoint checks durable stop intent even for work that needs no
// source read. It does not replace the authorization check on source I/O.
func WithScanCheckpoint(ctx context.Context, check func(context.Context) error) context.Context {
	return context.WithValue(ctx, scanCheckpointKey{}, check)
}
func CheckScanContinuation(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if check, ok := ctx.Value(scanCheckpointKey{}).(func(context.Context) error); ok {
		return check(ctx)
	}
	return nil
}
