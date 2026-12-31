package text

import (
	"context"
	"strings"
	"testing"

	"github.com/addp/common/format"
)

func TestTextPluginReadDocumentText(t *testing.T) {
	plugin := NewPlugin(format.FormatText)
	got, truncated, err := plugin.ReadDocumentText(context.Background(), strings.NewReader("hello world"), 5, nil)
	if err != nil {
		t.Fatalf("ReadDocumentText() error = %v", err)
	}
	if got != "hello" {
		t.Fatalf("ReadDocumentText() = %q, want hello", got)
	}
	if !truncated {
		t.Fatal("ReadDocumentText() truncated = false, want true")
	}
}

func TestTextPluginDescribeDocument(t *testing.T) {
	plugin := NewPlugin(format.FormatMarkdown)
	info, err := plugin.DescribeDocument(context.Background(), strings.NewReader("# Title\n\nbody"), nil)
	if err != nil {
		t.Fatalf("DescribeDocument() error = %v", err)
	}
	if info.Encoding != "utf-8" {
		t.Fatalf("Encoding = %q, want utf-8", info.Encoding)
	}
	if info.Title != "" {
		t.Fatalf("Title = %q, want empty", info.Title)
	}
}

func TestTextPluginRemovesBOM(t *testing.T) {
	plugin := NewPlugin(format.FormatText)
	got, _, err := plugin.ReadDocumentText(context.Background(), strings.NewReader("\ufeffhello"), 20, nil)
	if err != nil {
		t.Fatalf("ReadDocumentText() error = %v", err)
	}
	if got != "hello" {
		t.Fatalf("ReadDocumentText() = %q, want hello", got)
	}
}

func TestHTMLIsAnInertDocument(t *testing.T) {
	if format.DetectFormat("viewer.HTML", nil) != format.FormatHTML || format.MIMEToFormat("text/html") != format.FormatHTML {
		t.Fatal("HTML detection mismatch")
	}
	p := NewPlugin(format.FormatHTML)
	if p.Descriptor().Format != format.FormatHTML || p.Descriptor().DataType != "document" {
		t.Fatal("HTML should be a document")
	}
	const content = "<script>alert(1)</script>"
	text, cut, err := p.ReadDocumentText(context.Background(), strings.NewReader(content), 0, nil)
	if err != nil || cut || text != content {
		t.Fatal("preserve untrusted markup only as source text")
	}
}

func TestHTMLOfflineModel3DPreviewPolicyIsAControlledFormatFact(t *testing.T) {
	p := NewPlugin(format.FormatHTML)
	info, err := p.DescribeFormat(context.Background(), strings.NewReader(
		`<!doctype html><meta name="addp-preview-policy" content="offline_model3d/v1">`), nil)
	if err != nil || info["preview_policy"] != format.OfflineModel3DPreviewPolicy {
		t.Fatalf("policy info = %#v, err = %v", info, err)
	}
	info, err = p.DescribeFormat(context.Background(), strings.NewReader(
		`<!doctype html><meta name="addp-preview-policy" content="other/v1">`), nil)
	if err != nil || len(info) != 0 {
		t.Fatalf("unrecognized policy info = %#v, err = %v", info, err)
	}
}
