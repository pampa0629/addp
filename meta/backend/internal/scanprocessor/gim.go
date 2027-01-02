package scanprocessor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/format/plugins/gim"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanresource"
)

func gimCandidate(in *input) bool {
	supported := (in.Resource.EngineType == "nfs" && in.ItemType == plugin.EngineCatalogTermFile) ||
		(in.Resource.EngineType == "minio" && in.ItemType == plugin.EngineCatalogTermObject)
	return supported &&
		strings.EqualFold(path.Ext(in.FullName), ".gim") && in.Detected.Layout == format.LayoutSingle
}

// Inspect exactly one authorized snapshot. The digest, identity and summary
// must never come from separate opens of a mutable file or object.
func (p Processor) inspectGIM(ctx context.Context, in *input, attrs models.JSONMap) error {
	target := in.EngineCatalogPathFor(in.PhysicalPath)
	if in.Resource.ID != in.EngineID || in.Resource.TenantID == nil || *in.Resource.TenantID != in.TenantID || in.TenantID == 0 ||
		in.PhysicalPath != in.FullName || in.ItemName != path.Base(in.FullName) ||
		!gim.MatchesSource(in.EngineID, in.Resource.EngineType, in.ItemType, in.FullName, plugin.GetString(in.ConnInfo, "bucket"), target) || !scanresource.HasDelegatedContentScope(ctx) ||
		in.ContentReader == nil || p.formatSystem == nil || in.Encoding != "" || in.HasHeader != nil {
		return errors.New("GIM inspection requires a scoped NFS file or MinIO object")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	check := func() error {
		if err := scanresource.CheckRefreshContent(ctx, target); err != nil {
			return err
		}
		return scanresource.CheckCollectionRead(ctx, in.Resource)
	}
	if err := check(); err != nil {
		return err
	}
	host, err := gim.Resolve(ctx, p.formatSystem.WithTenantID(in.TenantID), false)
	if err != nil {
		return err
	}
	provider, err := format.GetRuntimeModel3DProvider(format.FormatGIM)
	if err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	stream, err := in.ContentReader.OpenContent(ctx, in.ConnInfo, target, plugin.ReadOptions{})
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(progressContentReader{ctx: ctx, reader: stream}, gim.MaxBytes+1))
	closeErr := stream.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if len(data) > gim.MaxBytes {
		return errors.New("GIM source exceeds limit")
	}
	if err = check(); err != nil {
		return err
	}
	matched, err := provider.ProbeModel3D(ctx, host, bytes.NewReader(data))
	if err != nil {
		return err
	}
	metaattr.ClearContentDerivedAttributes(attrs)
	metaattr.SetStorage(attrs, "engine_type", in.Resource.EngineType)
	in.SizeBytes = int64(len(data))
	metaattr.SetStorage(attrs, "total_size", in.SizeBytes)
	digest := sha256.Sum256(data)
	version := hex.EncodeToString(digest[:])
	setStorageContentHash(attrs, version)
	delete(metaattr.Section(attrs, "item"), "format_plugin")
	delete(metaattr.Section(attrs, "item"), "refs")
	in.Detected.Fields = nil
	in.Detected.Model3D = nil
	in.Detected.Format = string(format.FormatUnknown)
	in.Detected.DataType = datatype.Unknown
	if matched {
		if err = check(); err != nil {
			return err
		}
		result, err := provider.InspectModel3D(ctx, host, bytes.NewReader(data))
		if err != nil {
			return err
		}
		in.Detected.Format = string(format.FormatGIM)
		in.Detected.DataType = datatype.Model3D
		in.Detected.Model3D = result.Model3D
		metaitem.ApplyModel3DInfo(attrs, in.Detected, nil)
		result.FormatInfo["source_sha256"] = version
		metaattr.ReplaceAttributeNamespace(attrs, "format_info", "gim", result.FormatInfo)
		if !gim.ValidFacts(attrs) {
			return errors.New("inconsistent GIM inspection facts")
		}
	}
	metaattr.SetItem(attrs, "format", in.Detected.Format)
	metaattr.SetItem(attrs, "data_type", string(in.Detected.DataType))
	return check()
}
