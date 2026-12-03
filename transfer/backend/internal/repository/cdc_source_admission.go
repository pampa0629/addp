package repository

import (
	"context"

	"github.com/addp/common/client"
)

type CDCSourceAdmission struct {
	Connection *client.CDCCaptureSourceConnection
	CaptureID  uint
	Generation uint64
}

type cdcSourceAdmissionKey struct{}

func WithCDCSourceAdmission(ctx context.Context, admission CDCSourceAdmission) context.Context {
	return context.WithValue(ctx, cdcSourceAdmissionKey{}, admission)
}

func CDCSourceAdmissionFromContext(ctx context.Context) (CDCSourceAdmission, bool) {
	admission, ok := ctx.Value(cdcSourceAdmissionKey{}).(CDCSourceAdmission)
	return admission, ok
}
