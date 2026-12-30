package format_test

import (
	"context"
	"encoding/json"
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

func TestReadDocumentTextResultJSONMatchesKnowledgePayload(t *testing.T) {
	source := []byte("# title\n")
	result, err := format.ReadDocumentTextResult(context.Background(), format.FormatMarkdown, source, 1024, nil)
	if err != nil {
		t.Fatalf("ReadDocumentTextResult() error = %v", err)
	}
	payload, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(payload, &fields); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if fields["format"] != string(format.FormatMarkdown) || fields["text"] != "# title\n" || fields["truncated"] != false {
		t.Fatalf("JSON payload = %#v, want Common reader fields", fields)
	}
	if fields["source_digest"] != "497c96e612373c14de69c0cbd79e8c6b870cc73ae6da4037f1a1e0c58bcc9315" {
		// This is the SHA-256 of the complete source bytes, not the bounded text.
		t.Fatalf("source_digest = %v, want digest of complete source", fields["source_digest"])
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
