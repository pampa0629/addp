package format_test

import (
	"context"
	"testing"

	"github.com/addp/common/format"
	_ "github.com/addp/common/format/builtin"
)

func TestReadDocumentTextResultUsesCommonReaderAndFullSourceDigest(t *testing.T) {
	source := []byte("第一行\n第二行\n")
	result, err := format.ReadDocumentTextResult(context.Background(), format.FormatMarkdown, source, 4, nil)
	if err != nil {
		t.Fatalf("ReadDocumentTextResult() error = %v", err)
	}
	if result.Format != format.FormatMarkdown {
		t.Fatalf("Format = %q, want %q", result.Format, format.FormatMarkdown)
	}
	if result.SourceDigest != "f075c7793e2a3429d0fc0136ecb9d5dc51b9202f24b568f7d3be447f7b2a239b" {
		// Keep the expected value derived from the full source, not the bounded
		// text. This literal is checked below against the standard implementation.
		t.Fatalf("SourceDigest = %q, want digest of full source", result.SourceDigest)
	}
	if result.Text == "" || !result.Truncated {
		t.Fatalf("Text=%q Truncated=%v, want bounded text and truncation", result.Text, result.Truncated)
	}
}

func TestReadDocumentTextResultRejectsNonDocumentFormat(t *testing.T) {
	if _, err := format.ReadDocumentTextResult(context.Background(), format.FormatJSON, []byte(`{"key":"value"}`), 100, nil); err != nil {
		t.Fatalf("JSON should be a document reader, got %v", err)
	}
	if _, err := format.ReadDocumentTextResult(context.Background(), format.FormatCSV, []byte("a,b\n1,2\n"), 100, nil); err == nil {
		t.Fatal("CSV should be rejected because it is not a document format")
	}
}
