package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/addp/common/catalogfeed"
	"github.com/addp/workbench/internal/models"
	"github.com/google/uuid"
)

const (
	defaultCatalogChangeLimit = 200
	maxCatalogChangeLimit     = 500
	maxCatalogReferences      = 200
)

var ErrInvalidCatalogResourceRequest = errors.New("invalid Workbench catalog resource request")

type CatalogResourceRepository interface {
	ListChanges(context.Context, int64, int64, int) ([]models.CatalogResourceChangeRow, error)
	ListDataApplicationsWithVersions(context.Context, int64, []string) ([]models.CatalogDataApplicationRecord, map[string]int64, error)
}

type CatalogResourceService struct{ repository CatalogResourceRepository }

func NewCatalogResourceService(repository CatalogResourceRepository) *CatalogResourceService {
	return &CatalogResourceService{repository: repository}
}

func (s *CatalogResourceService) ListChanges(ctx context.Context, tenantID int64, afterCursor string, limit int) (*models.CatalogResourceChangesResponse, error) {
	if tenantID <= 0 || s == nil || s.repository == nil {
		return nil, ErrInvalidCatalogResourceRequest
	}
	afterSeq, err := catalogfeed.Decode(afterCursor)
	if err != nil {
		return nil, ErrInvalidCatalogResourceRequest
	}
	if limit == 0 {
		limit = defaultCatalogChangeLimit
	}
	if limit < 1 || limit > maxCatalogChangeLimit {
		return nil, ErrInvalidCatalogResourceRequest
	}
	rows, err := s.repository.ListChanges(ctx, tenantID, afterSeq, limit+1)
	if err != nil {
		return nil, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	changes := make([]models.CatalogResourceChange, 0, len(rows))
	nextSeq := afterSeq
	for _, row := range rows {
		changes = append(changes, models.CatalogResourceChange{
			ChangeID: catalogfeed.Encode(row.ID), SourceType: row.SourceType,
			SourceIdentity: row.SourceIdentity, Operation: row.Operation,
			SourceVersion: catalogfeed.Version(row.FeedSeq), ObservedAt: row.ObservedAt,
			Snapshot: map[string]any(row.Snapshot),
		})
		nextSeq = row.FeedSeq
	}
	return &models.CatalogResourceChangesResponse{
		SchemaVersion: models.CatalogResourceChangesSchemaVersion,
		Changes:       changes, NextCursor: catalogfeed.Encode(nextSeq), HasMore: hasMore,
	}, nil
}

func (s *CatalogResourceService) Resolve(ctx context.Context, tenantID int64, references []models.CatalogReference) (*models.ResolveCatalogReferencesResponse, error) {
	if tenantID <= 0 || s == nil || s.repository == nil || len(references) == 0 || len(references) > maxCatalogReferences {
		return nil, ErrInvalidCatalogResourceRequest
	}
	ids := make([]string, len(references))
	for index, reference := range references {
		if reference.SourceType != models.CatalogSourceTypeDataApplication {
			return nil, ErrInvalidCatalogResourceRequest
		}
		id, err := parseCanonicalUUID(reference.SourceIdentity)
		if err != nil {
			return nil, ErrInvalidCatalogResourceRequest
		}
		ids[index] = id
	}
	applications, versions, err := s.repository.ListDataApplicationsWithVersions(ctx, tenantID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]models.CatalogDataApplicationRecord, len(applications))
	for _, application := range applications {
		byID[application.ID] = application
	}
	results := make([]models.CatalogReferenceResolution, 0, len(references))
	for index, reference := range references {
		result := models.CatalogReferenceResolution{SourceType: reference.SourceType, SourceIdentity: reference.SourceIdentity}
		if application, exists := byID[ids[index]]; exists {
			version := versions[ids[index]]
			if version <= 0 {
				return nil, fmt.Errorf("Workbench catalog Data Application %s has no change version", ids[index])
			}
			result.Found, result.Status, result.Version = true, application.PublicationStatus, version
			result.Summary = dataApplicationCatalogSummary(application)
			result.DetailPath = "/data-apps/" + ids[index]
		}
		results = append(results, result)
	}
	return &models.ResolveCatalogReferencesResponse{Results: results}, nil
}

func dataApplicationCatalogSummary(application models.CatalogDataApplicationRecord) map[string]any {
	return map[string]any{
		"name":               application.RevisionName,
		"description":        application.RevisionDescription,
		"object_kind":        models.CatalogSourceTypeDataApplication,
		"publication_status": application.PublicationStatus,
		"revision_number":    application.CurrentRevisionNumber,
		"runtime_path":       "/data-apps/" + application.ID,
	}
}

func parseCanonicalUUID(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	id, err := uuid.Parse(trimmed)
	if err != nil || id == uuid.Nil || value != trimmed || id.String() != trimmed {
		return "", ErrInvalidCatalogResourceRequest
	}
	return id.String(), nil
}
