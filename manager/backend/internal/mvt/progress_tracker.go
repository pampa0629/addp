package mvt

import "context"

type ProgressSink interface {
	UpdateProgress(ctx context.Context, progress *QuickViewProgress) error
}
