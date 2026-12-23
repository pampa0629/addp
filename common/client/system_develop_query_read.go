package client

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/google/uuid"
)

// TrinoDorisReplica identifies the sealed read endpoint. It shares the source
// database name but never contributes a grant path or an execution scope.
type TrinoDorisReplica struct {
	EngineID string `json:"engine_id"`
	Version  string `json:"version"`
	Host     string `json:"host"`
	Port     uint16 `json:"port"`
	User     string `json:"user"`
}

// TrinoCatalogSource contains only the routing facts from the verified deployment.
type TrinoCatalogSource struct {
	Replica    *TrinoDorisReplica `json:"replica,omitempty"`
	Catalog    string             `json:"catalog"`
	EngineType string             `json:"engine_type"`
	Host       string             `json:"host"`
	Port       uint16             `json:"port"`
	Database   string             `json:"database"`
	User       string             `json:"user"`
}

// DevelopQueryReadRequest carries Provider facts, never a caller-selected
// permission or principal. ReadSet must be non-nil even for proven empty reads.
// SampleCredential is used only in the current synchronous sample request;
// callers must never persist or log it.
type DevelopQueryReadRequest struct {
	NotebookSessionID string                        `json:"notebook_session_id,omitempty"`
	AuthorizationID   string                        `json:"authorization_id"`
	ExecutionID       string                        `json:"execution_id"`
	EngineID          string                        `json:"engine_id,omitempty"`
	EngineVersion     string                        `json:"engine_version,omitempty"`
	TrinoSources      map[string]TrinoCatalogSource `json:"trino_sources,omitempty"`
	SourceVersions    map[string]string             `json:"source_versions,omitempty"`
	ReadSet           *plugin.QueryReadSet          `json:"read_set"`
	Attempt           int                           `json:"attempt,omitempty"`
	LeaseToken        string                        `json:"lease_token,omitempty"`
	SampleCredential  string                        `json:"sample_credential,omitempty"`
}

// WorkflowFileRead identifies a nonempty file set. Validate requires a
// homogeneous set and a live attempt, never a sample or notebook credential.
func (r DevelopQueryReadRequest) WorkflowFileRead() bool {
	if r.ReadSet == nil || len(r.ReadSet.Paths) == 0 {
		return false
	}
	segments := r.ReadSet.Paths[0].Segments
	return len(segments) > 0 && segments[len(segments)-1].Term == plugin.EngineCatalogTermFile
}

func (r DevelopQueryReadRequest) IndexRead() bool {
	return r.ReadSet != nil && len(r.ReadSet.Paths) > 0 && plugin.IsExactIndexPath(r.ReadSet.Paths[0])
}

func (r DevelopQueryReadRequest) Validate() error {
	invalid := errors.New("invalid Develop query read observation")
	positiveID := func(value string) bool {
		id, err := strconv.ParseInt(value, 10, 64)
		return err == nil && id > 0 && strconv.FormatInt(id, 10) == value
	}
	if !positiveID(r.AuthorizationID) {
		return invalid
	}
	if r.EngineID == "" {
		if r.EngineVersion != "" || len(r.SourceVersions) == 0 {
			return invalid
		}
	} else if !positiveID(r.EngineID) || !positiveID(r.EngineVersion) {
		return invalid
	}
	id, err := uuid.Parse(r.ExecutionID)
	if err != nil || id == uuid.Nil || id.String() != r.ExecutionID || r.ReadSet == nil || r.ReadSet.Paths == nil || len(r.ReadSet.Paths) > 200 {
		return invalid
	}
	if r.NotebookSessionID != "" {
		session, err := uuid.Parse(r.NotebookSessionID)
		if err != nil || session == uuid.Nil || session.String() != r.NotebookSessionID || r.Attempt != 0 || r.LeaseToken != "" || r.SampleCredential != "" || r.EngineID == "" || len(r.SourceVersions) != 0 {
			return invalid
		}
	} else if r.SampleCredential != "" {
		if r.Attempt != 0 || r.LeaseToken != "" || !strings.HasPrefix(r.SampleCredential, "addp_at_") || r.SampleCredential == "addp_at_" || strings.ContainsAny(r.SampleCredential, " \t\r\n") {
			return invalid
		}
	} else {
		lease, err := uuid.Parse(r.LeaseToken)
		if err != nil || lease == uuid.Nil || lease.String() != r.LeaseToken || r.Attempt <= 0 {
			return invalid
		}
	}
	seen := make(map[string]bool, len(r.ReadSet.Paths))
	referenced := make(map[string]bool)
	for _, path := range r.ReadSet.Paths {
		source := strconv.FormatUint(uint64(path.EngineID), 10)
		if r.IndexRead() {
			if !plugin.IsExactIndexPath(path) || (r.SampleCredential != "" && len(r.ReadSet.Paths) != 1) || r.NotebookSessionID != "" || len(r.SourceVersions) != 0 || r.TrinoSources != nil {
				return invalid
			}
		} else if r.WorkflowFileRead() {
			if r.SampleCredential != "" || r.NotebookSessionID != "" || len(r.SourceVersions) != 0 || r.TrinoSources != nil {
				return invalid
			}
			if !authorizationfacts.IsExactWorkflowFile(path) {
				return invalid
			}
		} else if authorizationfacts.IsIcebergTarget(path) {
			if _, _, err := authorizationfacts.MetadataTargetIdentity(path); err != nil {
				return invalid
			}
		} else if len(path.Segments) != 3 || (path.Segments[1].Term != plugin.EngineCatalogTermSchema && path.Segments[1].Term != plugin.EngineCatalogTermDatabase) || path.Segments[2].Term != plugin.EngineCatalogTermTable {
			return invalid
		}
		if len(r.SourceVersions) == 0 {
			if source != r.EngineID {
				return invalid
			}
		} else if source == r.EngineID || !positiveID(source) || !positiveID(r.SourceVersions[source]) {
			return invalid
		}
		referenced[source] = true
		encoded, err := authorization.EncodeSharingTarget(path)
		if err != nil || seen[string(encoded)] {
			return invalid
		}
		seen[string(encoded)] = true
	}
	if r.TrinoSources != nil {
		if r.EngineID == "" || len(r.TrinoSources) == 0 || len(r.TrinoSources) != len(referenced) {
			return invalid
		}
		catalogs := make(map[string]bool, len(r.TrinoSources))
		replicas := make(map[string]bool)
		for id, source := range r.TrinoSources {
			replica := source.Replica
			if (source.EngineType == "doris") != (replica != nil) {
				return invalid
			}
			if replica != nil {
				if !positiveID(replica.EngineID) || !positiveID(replica.Version) ||
					replica.EngineID == r.EngineID || referenced[replica.EngineID] || replicas[replica.EngineID] ||
					replica.Host == "" || replica.Port == 0 || replica.User == "" ||
					(strings.EqualFold(replica.Host, source.Host) && replica.Port == source.Port) ||
					strings.EqualFold(replica.User, "root") || strings.EqualFold(replica.User, "admin") {
					return invalid
				}
				replicas[replica.EngineID] = true
			}
			if !referenced[id] || r.SourceVersions[id] == "" || (source.EngineType != "postgresql" && source.EngineType != "mysql" && source.EngineType != "clickhouse" && source.EngineType != "starrocks" && source.EngineType != "doris") ||
				source.Catalog == "" || catalogs[source.Catalog] || source.Host == "" || source.Database == "" || source.User == "" || source.Port == 0 {
				return invalid
			}
			catalogs[source.Catalog] = true
		}
	}
	if len(r.SourceVersions) > 0 && len(referenced) != len(r.SourceVersions) {
		return invalid
	}
	return nil
}

// ExpiresAt bounds this observation, not permission validity for a later read.
// Each next batch and delivery must make a fresh observation.
type DevelopQueryReadObservation struct {
	ObservedAt time.Time `json:"observed_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

const TrinoSourceBindingStaleCode = "trino_source_binding_stale"

var (
	ErrTrinoSourceBindingStale     = errors.New("Trino source binding is stale")
	ErrDevelopQueryReadDenied      = errors.New("Develop query source read is not permitted")
	ErrDevelopQueryReadUnavailable = errors.New("Develop query source authorization is unavailable")
)

func (c *SystemServiceClient) CheckDevelopQueryRead(ctx context.Context, request DevelopQueryReadRequest) (*DevelopQueryReadObservation, error) {
	if request.Validate() != nil {
		return nil, ErrDevelopQueryReadDenied
	}
	if c == nil || c.tenantID == nil || c.httpClient == nil {
		return nil, ErrDevelopQueryReadUnavailable
	}
	token, err := c.TenantServiceAccessToken(ctx, *c.tenantID)
	if err != nil {
		return nil, ErrDevelopQueryReadUnavailable
	}
	bound, transport := *c, *c.httpClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	bound.httpClient = &transport
	var result DevelopQueryReadObservation
	// Do not retry a POST or forward a sample credential to a redirect target.
	status, err := bound.doJSON(ctx, http.MethodPost, "/api/v1/system/engine-access/read-observations/develop-query", token, request, &result, 4096)
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound {
		return nil, ErrDevelopQueryReadDenied
	}
	if status == http.StatusConflict {
		if code, _ := SystemAPIErrorCode(err); code == TrinoSourceBindingStaleCode {
			return nil, ErrTrinoSourceBindingStale
		}
	}
	if err != nil || status != http.StatusOK || result.ObservedAt.IsZero() || !result.ExpiresAt.After(result.ObservedAt) {
		return nil, ErrDevelopQueryReadUnavailable
	}
	return &result, nil
}
