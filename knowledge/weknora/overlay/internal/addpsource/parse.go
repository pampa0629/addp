// Package addpsource parses an authorized business document without registering
// an owned file in WeKnora. The caller owns the source and its access policy.
package addpsource

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/sourceloc"
	"github.com/Tencent/WeKnora/internal/types"
)

// Source is bound to a single caller, tenant, data item and immutable revision.
// Check must verify current content access, membership and revision every time.
// Read must perform its own authorization at the point of access.
type Source interface {
	Check(context.Context) error
	Read(context.Context) ([]byte, error)
}

type Reader interface {
	Read(context.Context, *types.ReadRequest) (*types.ReadResult, error)
}

// Parse accepts a trusted content digest, not a path, URL, or storage key.
// The caller must recheck access before indexing or disclosing these chunks.
func Parse(ctx context.Context, source Source, digest [sha256.Size]byte, format string, reader Reader) ([]types.ParsedChunk, error) {
	if format != "pdf" && format != "docx" {
		return nil, errors.New("unsupported document format")
	}
	if err := source.Check(ctx); err != nil {
		return nil, err
	}
	data, err := source.Read(ctx)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || sha256.Sum256(data) != digest {
		return nil, errors.New("empty or changed document")
	}
	if err := source.Check(ctx); err != nil {
		return nil, err
	}
	result, err := reader.Read(ctx, &types.ReadRequest{
		FileContent: data,
		FileType:    format,
		FileName:    "document." + format,
	})
	if err != nil {
		return nil, err
	}
	if result == nil || result.Error != "" {
		return nil, errors.New("document parsing failed")
	}
	if result.IsAudio || docparser.HasUnresolvedInlineImagePayload(result.MarkdownContent) {
		return nil, errors.New("only text documents are supported")
	}
	original := result.MarkdownContent
	if len(result.ImageRefs) > 0 {
		if format != "pdf" {
			return nil, errors.New("only text documents are supported")
		}
		// A PDF may contain a cover or embedded figures while still carrying a
		// usable text layer.  The Knowledge source contract indexes text and
		// keeps the original PDF in business storage, so discard image
		// placeholders before chunking.  Unresolved inline image payloads were
		// rejected above because they could expose non-text parser output.
		original = docparser.StripMarkdownImages(original)
	}
	blocks := result.SourceBlocks
	if len(blocks) == 0 && sourceloc.SupportsStructure(format) {
		blocks, err = sourceloc.AlignStructure(format, data, original)
		if err != nil {
			return nil, fmt.Errorf("align document structure: %w", err)
		}
	}
	hash := fmt.Sprintf("%x", digest)
	for i := range blocks {
		blocks[i].Locator.SourceHash = hash
	}
	text := docparser.NormalizeHTMLTables(chunker.NormalizeLineEndings(common.CleanInvalidUTF8(original)))
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("empty normalized document")
	}
	index := sourceloc.NewIndex(text, sourceloc.RemapBlocks(blocks, original, text))
	var chunks []types.ParsedChunk
	for _, part := range chunker.Split(text, chunker.DefaultConfig()) {
		chunks = append(chunks, types.ParsedChunk{
			Content: part.Content, ContextHeader: part.ContextHeader,
			Seq: part.Seq, Start: part.Start, End: part.End,
			SourceLocators: index.Locators(part.Start, part.End),
		})
	}
	if len(chunks) == 0 {
		return nil, errors.New("no document chunks")
	}
	if err := source.Check(ctx); err != nil {
		return nil, err
	}
	return chunks, nil
}
