package addpsource

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/types"
)

type fixture struct {
	data      []byte
	denied    error
	reads     int
	afterRead error
}

func (s *fixture) Check(context.Context) error { return s.denied }
func (s *fixture) Read(context.Context) ([]byte, error) {
	s.reads++
	s.denied = s.afterRead
	return s.data, nil
}

type parser func(*types.ReadRequest) *types.ReadResult

func (p parser) Read(_ context.Context, r *types.ReadRequest) (*types.ReadResult, error) {
	return p(r), nil
}

func TestReadOnly(t *testing.T) {
	s := &fixture{data: []byte("original")}
	hash := sha256.Sum256(s.data)
	p := parser(func(r *types.ReadRequest) *types.ReadResult {
		if r.URL != "" || r.FileName != "document.pdf" || r.FileType != "pdf" || string(r.FileContent) != "original" {
			t.Fatalf("unexpected input")
		}
		text := "水库巡查\r\n每周五核对水位"
		return &types.ReadResult{
			MarkdownContent: text,
			SourceBlocks: []types.SourceBlock{{
				Start: 0, End: utf8.RuneCountInString(text),
				Locator: types.SourceLocator{Type: "pdf", Page: 3},
			}},
		}
	})
	chunks, err := Parse(t.Context(), s, hash, "pdf", p)
	if err != nil || s.reads != 1 || len(chunks) != 1 || string(s.data) != "original" {
		t.Fatalf("unexpected parse: %+v %v", chunks, err)
	}
	c := chunks[0]
	if c.Content != "水库巡查\n每周五核对水位" || c.End-c.Start != utf8.RuneCountInString(c.Content) ||
		len(c.SourceLocators) != 1 || c.SourceLocators[0].Page != 3 ||
		c.SourceLocators[0].SourceHash != fmt.Sprintf("%x", hash) {
		t.Fatalf("unexpected citation: %+v", c)
	}
}

func TestReject(t *testing.T) {
	denied := errors.New("access revoked")
	for _, tc := range []struct {
		name          string
		reads, parses int
	}{
		{"metadata only", 0, 0},
		{"bad format", 0, 0},
		{"changed bytes", 1, 0},
		{"revoked during read", 1, 0},
		{"revoked during parsing", 1, 1},
		{"unlinked", 1, 1},
		{"superseded during parsing", 1, 1},
		{"parser error", 1, 1},
		{"empty after normalization", 1, 1},
		{"inline image", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &fixture{data: []byte("original")}
			format := "pdf"
			hash := sha256.Sum256(s.data)
			switch tc.name {
			case "metadata only":
				s.denied = denied
			case "bad format":
				format = "../file.pdf"
			case "changed bytes":
				s.data = []byte("replacement")
			case "revoked during read":
				s.afterRead = denied
			case "inline image":
				format = "docx"
			}
			calls := 0
			p := parser(func(*types.ReadRequest) *types.ReadResult {
				calls++
				r := &types.ReadResult{MarkdownContent: "private"}
				switch tc.name {
				case "revoked during parsing":
					s.denied = denied
				case "unlinked":
					s.denied = errors.New("no longer a member")
				case "superseded during parsing":
					s.denied = errors.New("new source revision")
				case "empty after normalization":
					r.MarkdownContent = " \x00"
				case "parser error":
					r.Error = "failed"
				case "inline image":
					r.ImageRefs = []types.ImageRef{{ImageData: []byte("image")}}
				}
				return r
			})
			chunks, err := Parse(t.Context(), s, hash, format, p)
			if err == nil || chunks != nil || s.reads != tc.reads || calls != tc.parses {
				t.Fatalf("err=%v reads=%d parses=%d", err, s.reads, calls)
			}
		})
	}
}

func TestPDFWithEmbeddedImageKeepsText(t *testing.T) {
	s := &fixture{data: []byte("original")}
	hash := sha256.Sum256(s.data)
	const markdown = "正文第一段\n\n![封面](images/cover.jpg)\n\n正文第二段"
	p := parser(func(r *types.ReadRequest) *types.ReadResult {
		if r.FileType != "pdf" {
			t.Fatalf("unexpected format: %q", r.FileType)
		}
		return &types.ReadResult{
			MarkdownContent: markdown,
			ImageRefs:       []types.ImageRef{{Filename: "cover.jpg", ImageData: []byte("image")}},
			SourceBlocks: []types.SourceBlock{{
				Start: 0, End: utf8.RuneCountInString(markdown),
				Locator: types.SourceLocator{Type: "pdf", Page: 1},
			}},
		}
	})

	chunks, err := Parse(t.Context(), s, hash, "pdf", p)
	if err != nil || len(chunks) != 1 {
		t.Fatalf("embedded PDF image should not block text indexing: chunks=%+v err=%v", chunks, err)
	}
	if strings.Contains(chunks[0].Content, "cover.jpg") ||
		!strings.Contains(chunks[0].Content, "正文第一段") ||
		!strings.Contains(chunks[0].Content, "正文第二段") {
		t.Fatalf("image placeholder leaked into text: %q", chunks[0].Content)
	}
	if len(chunks[0].SourceLocators) != 1 || chunks[0].SourceLocators[0].Page != 1 {
		t.Fatalf("missing PDF citation after image removal: %+v", chunks[0].SourceLocators)
	}
}

// TestDocReader uses only the synthetic samples and loopback server from verify_reader.py.
func TestDocReader(t *testing.T) {
	port := os.Getenv("ADDP_TEST_READER_PORT")
	if port == "" {
		t.Skip("run verify_reader.py for local DocReader")
	}
	reader, err := docparser.NewGRPCDocumentReader("127.0.0.1:" + port)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for format, needle := range map[string]string{"pdf": "every Friday", "docx": "每周核对水位"} {
		t.Run(format, func(t *testing.T) {
			data, err := os.ReadFile(os.Getenv("ADDP_TEST_SAMPLES") + "/sample." + format)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			chunks, err := Parse(ctx, &fixture{data: data}, sha256.Sum256(data), format, reader)
			if err != nil || len(chunks) != 1 || !strings.Contains(chunks[0].Content, needle) || len(chunks[0].SourceLocators) == 0 {
				t.Fatalf("missing citation: %+v %v", chunks, err)
			}
			loc := chunks[0].SourceLocators[0]
			if loc.Type != format || (format == "pdf" && (loc.Page != 1 || len(loc.BBox) != 4)) || (format == "docx" && loc.Block != 1) {
				t.Fatalf("unexpected locator: %+v", loc)
			}
		})
	}
}
