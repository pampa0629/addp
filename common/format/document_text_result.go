package format

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// DocumentTextReadResult is the stable value returned by the Common document
// reader adapter. The adapter only binds a canonical format to the existing
// DocumentTextReader capability and records the digest of the exact source
// bytes supplied by its caller. It does not discover storage, perform
// authorization, or add format-specific parsing rules.
type DocumentTextReadResult struct {
	Format       FormatType `json:"format"`
	SourceDigest string     `json:"source_digest"`
	Text         string     `json:"text"`
	Truncated    bool       `json:"truncated"`
}

// ReadDocumentTextResult invokes the registered Common DocumentTextReader for
// formatType and returns its bounded text together with a digest of source.
//
// The caller must obtain source from an already authorized, version-bound
// read. This helper never opens a storage engine and never grants access. The
// source is copied into a reader because the capability interface consumes an
// io.Reader, while the digest must cover the complete byte sequence rather
// than the bounded text returned by the reader.
func ReadDocumentTextResult(ctx context.Context, formatType FormatType, source []byte, limit int64, options *ParseOptions) (DocumentTextReadResult, error) {
	if err := ctx.Err(); err != nil {
		return DocumentTextReadResult{}, err
	}
	descriptor, ok := GetFormatDescriptor(formatType)
	if !ok {
		return DocumentTextReadResult{}, fmt.Errorf("format %s has no descriptor", formatType)
	}
	if descriptor.DataType != "document" {
		return DocumentTextReadResult{}, fmt.Errorf("format %s is not a document", formatType)
	}
	if !HasLayout(descriptor.Layouts, LayoutSingle) {
		return DocumentTextReadResult{}, fmt.Errorf("format %s does not declare single layout", formatType)
	}
	reader, err := GetDocumentTextReader(formatType)
	if err != nil {
		return DocumentTextReadResult{}, err
	}
	text, truncated, err := reader.ReadDocumentText(ctx, bytes.NewReader(source), limit, options)
	if err != nil {
		return DocumentTextReadResult{}, err
	}
	digest := sha256.Sum256(source)
	return DocumentTextReadResult{
		Format:       formatType,
		SourceDigest: hex.EncodeToString(digest[:]),
		Text:         text,
		Truncated:    truncated,
	}, nil
}
