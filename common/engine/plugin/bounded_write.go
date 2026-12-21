package plugin

import (
	"context"
	"errors"
	"reflect"
)

type boundedWriteKey struct{}

// BoundedWrite is scoped to one sequential pipeline. Only the database provider
// can bind the newly created physical identity. The heartbeat owns no SQL state.
type BoundedWrite struct {
	Target         EngineCatalogPath
	Version        int64
	Mode           string
	OriginalDigest string
	CreatedDigest  string
	Recheck        func(context.Context) error
}

var ErrBoundedTargetChanged = errors.New("bounded write target or action changed")

func WithBoundedWrite(ctx context.Context, w *BoundedWrite) context.Context {
	return context.WithValue(ctx, boundedWriteKey{}, w)
}
func CurrentBoundedWrite(ctx context.Context) *BoundedWrite {
	w, _ := ctx.Value(boundedWriteKey{}).(*BoundedWrite)
	return w
}
func (w *BoundedWrite) Match(path EngineCatalogPath, version int64) bool {
	return w != nil && w.Version == version && reflect.DeepEqual(w.Target, path)
}
func (w *BoundedWrite) Creates() bool { return w.OriginalDigest == "" || w.Mode == "replace" }
func (w *BoundedWrite) MatchDigest(path EngineCatalogPath, digest string) bool {
	if digest == "" || !w.Match(path, w.Version) {
		return false
	}
	if w.Creates() {
		return w.CreatedDigest == digest
	}
	return w.OriginalDigest == digest
}
func CheckBoundedWrite(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w := CurrentBoundedWrite(ctx)
	if w == nil {
		return nil
	}
	if w.Recheck == nil {
		return ErrBoundedTargetChanged
	}
	return w.Recheck(ctx)
}
