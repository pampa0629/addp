package scanprocessor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/format/external"
	"github.com/addp/common/format/plugins/shared/lasfamily"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/metaenrich"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanresource"
)

type scanFormatResult struct {
	examined bool // content evidence supersedes an earlier suffix-based identity
	finished bool // no built-in deep enrichment applies
}

// The scan owner opens the source. The table reader only sees the prefix for
// identification; schema inspection is a separate operation of a deep scan.
func (p Processor) identifyTableCandidate(ctx context.Context, in *input, attrs models.JSONMap, deep bool) (scanFormatResult, error) {
	var result scanFormatResult
	if in.Detected.Layout != format.LayoutSingle {
		return result, nil
	}
	name := strings.ToLower(path.Base(in.PhysicalPath))
	las := path.Ext(name) == ".las"
	delegated := p.formatSystem != nil && scanresource.HasDelegatedContentScope(ctx)
	var releases []format.ExternalTableRelease
	if delegated {
		system := p.formatSystem.WithTenantID(in.TenantID)
		for i := strings.IndexByte(name, '.'); i >= 0 && i < len(name)-1; {
			candidates, err := system.ExternalFormatCandidates(ctx, name[i:])
			if err != nil {
				return result, err
			}
			for _, candidate := range candidates {
				release, err := format.ParseExternalTableRelease(bytes.NewReader(candidate.Manifest))
				if err != nil {
					return result, err
				}
				if !slices.ContainsFunc(releases, func(r format.ExternalTableRelease) bool { return r.Descriptor.Format == release.Descriptor.Format }) {
					releases = append(releases, release)
				}
			}
			next := strings.IndexByte(name[i+1:], '.')
			if next < 0 {
				break
			}
			i += 1 + next
		}
	}
	if !las && len(releases) == 0 && commonJSON.String(attrs, "item.format_plugin", "id") == "" {
		return result, nil
	}
	target := in.EngineCatalogPathFor(in.PhysicalPath)
	check := func() error {
		if err := scanresource.CheckRefreshContent(ctx, target); err != nil {
			return err
		}
		return scanresource.CheckCollectionRead(ctx, in.Resource)
	}
	if err := check(); err != nil {
		return result, err
	}
	if in.ContentReader == nil {
		return result, fmt.Errorf("file reader unavailable for format identification")
	}
	var prefix []byte
	var body io.ReadCloser
	var err error
	if deep && len(releases) != 0 {
		body, err = in.ContentReader.OpenContent(ctx, in.ConnInfo, target, plugin.ReadOptions{})
		if err == nil {
			defer body.Close()
			prefix, err = io.ReadAll(io.LimitReader(body, metaenrich.SingleFileFormatPeekBytes))
		}
	} else {
		prefix, err = metaenrich.ReadSingleFilePeek(ctx, in.ContentReader, in.ConnInfo, target)
	}
	if err != nil {
		return result, err
	}
	result.examined = true
	detected := format.FormatUnknown
	typ := datatype.Unknown
	matches := 0
	nativeDetected := format.FormatUnknown
	if las {
		if _, err := lasfamily.ReadHeader(bytes.NewReader(prefix)); err == nil {
			detected = format.FormatLAS
			nativeDetected = format.FormatLAS
			typ = datatype.PointCloud
			matches++
		}
	} else if native := format.DetectFormat("", prefix); native != format.FormatUnknown && native != format.FormatText {
		if d, ok := format.GetFormatDescriptor(native); ok {
			detected = native
			nativeDetected = native
			typ = d.DataType
			matches++
		}
	}
	var selected *external.TableClient
	var owner format.FormatDescriptor
	for _, release := range releases {
		reader, current, err := external.OpenTenantTable(ctx, p.formatSystem, in.TenantID, release.Descriptor.Format)
		if err != nil {
			return result, err
		}
		if current.Descriptor.ID != release.Descriptor.ID || current.Descriptor.Version != release.Descriptor.Version {
			return result, fmt.Errorf("format release changed during scan")
		}
		if err := check(); err != nil {
			return result, err
		}
		matched, err := reader.Probe(ctx, prefix)
		if err != nil {
			return result, err
		}
		if matched {
			// An explicitly activated Runtime-bound single-file table may use
			// the same canonical format ID as its built-in provider. Keep the
			// native and external match as one identity, then select the external
			// reader. Any second external match still makes the result ambiguous.
			if externalMatchAddsIdentity(nativeDetected, current.Descriptor.Format, selected != nil) {
				matches++
			}
			detected = current.Descriptor.Format
			typ = current.Descriptor.DataType
			owner = current.Descriptor
			selected = reader
		}
	}
	if matches == 0 {
		// A disabled reader cannot disprove its previously observed identity.
		existing, found, err := p.repo.FindItemByFullName(in.TenantID, in.EngineID, in.FullName)
		if err != nil {
			return result, err
		}
		if found {
			id := commonJSON.String(existing.Attributes, "item.format_plugin", "id")
			if id != "" && !slices.ContainsFunc(releases, func(r format.ExternalTableRelease) bool { return r.Descriptor.ID == id }) {
				return result, fmt.Errorf("format reader %s unavailable for rescan", id)
			}
		}
	}
	if matches != 1 {
		detected = format.FormatUnknown
		typ = datatype.Unknown
		selected = nil
	}
	if in.Detected.Format != string(detected) || in.Detected.DataType != typ {
		metaattr.ClearContentDerivedAttributes(attrs)
		metaattr.ClearContentDerivedAttributes(in.Detected.Attributes)
		in.Detected.Fields = nil
	}
	in.Detected.Format = string(detected)
	in.Detected.DataType = typ
	metaattr.SetItem(attrs, "format", string(detected))
	metaattr.SetItem(attrs, "data_type", string(typ))
	delete(metaattr.Section(attrs, "item"), "format_plugin")
	result.finished = detected == format.FormatUnknown || selected != nil
	if selected == nil {
		return result, nil
	}
	metaattr.SetItem(attrs, "format_plugin", map[string]any{"id": owner.ID, "version": owner.Version})
	// Authorization facts need the physical storage type to admit an exact
	// Runtime-backed file read. Keep it with newly identified external tables so
	// later projections do not depend on a fresh System lookup.
	if in.Resource != nil && in.ItemType == plugin.EngineCatalogTermFile && in.Resource.EngineType == "nfs" {
		metaattr.SetStorage(attrs, "engine_type", in.Resource.EngineType)
	}
	if !deep {
		return result, nil
	}
	version := commonJSON.String(attrs, "storage", "etag")
	if version == "" && in.DataUpdatedAt != nil {
		version = fmt.Sprintf("%d/%s", in.SizeBytes, in.DataUpdatedAt.UTC().Format(time.RFC3339Nano))
	}
	if version == "" {
		return result, fmt.Errorf("cannot inspect external table without a source version")
	}
	if err := check(); err != nil {
		return result, err
	}
	table, err := selected.Inspect(ctx, external.Source{TenantID: in.TenantID, Locator: in.FullName, Version: version, Content: io.MultiReader(bytes.NewReader(prefix), body)})
	if err != nil {
		return result, err
	}
	in.Detected.Fields = table.Facts.Table.Fields
	applyExternalTableFacts(attrs, detected, table.Facts)
	return result, nil
}

func applyExternalTableFacts(attrs models.JSONMap, detected format.FormatType, facts format.TableDescribeResult) {
	metaattr.MergeStandardAttributes(attrs, metaattr.TableDescribeAttributes(metaattr.TableDescribeAttributesInput{Table: facts.Table}))

	// Some readers already scope their inspect facts to the format ID.
	// Replace only the selected namespace, including on a refresh of an older scan.
	name := string(detected)
	info := facts.FormatInfo
	if scoped, ok := info[name].(map[string]any); ok && len(info) == 1 {
		info = scoped
	}
	metaattr.ReplaceAttributeNamespace(attrs, "format_info", name, info)
}

func externalMatchAddsIdentity(nativeDetected, candidate format.FormatType, anotherExternalMatch bool) bool {
	return nativeDetected != candidate || !format.AllowsExternalTableRuntimeOverride(candidate) || anotherExternalMatch
}
