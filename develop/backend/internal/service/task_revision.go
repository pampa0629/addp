package service

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/addp/develop/backend/internal/models"
)

var ErrInvalidRevision = errors.New("invalid task revision request")

func (s *DevTaskService) SubmitRevision(ctx context.Context, tenant, id, user uint, req models.SubmitTaskRevision) (*models.TaskRevisionResult, error) {
	req.Message = strings.TrimSpace(req.Message)
	if user == 0 || req.Version <= 0 || req.Message == "" || utf8.RuneCountInString(req.Message) > 500 {
		return nil, ErrInvalidRevision
	}
	return s.devTaskRepo.SubmitRevision(ctx, tenant, id, user, req)
}

func (s *DevTaskService) ListRevisions(ctx context.Context, tenant, id uint, page, size int) (*models.TaskRevisionList, error) {
	return s.devTaskRepo.ListRevisions(ctx, tenant, id, page, size)
}

func (s *DevTaskService) Revision(ctx context.Context, tenant, id uint, number int64) (*models.TaskRevisionDetail, error) {
	return s.devTaskRepo.Revision(ctx, tenant, id, number)
}

func (s *DevTaskService) RestoreRevision(ctx context.Context, bearer string, tenant, id, user uint, number, version int64) (*models.DevTask, error) {
	if user == 0 || version <= 0 {
		return nil, ErrInvalidRevision
	}
	rev, err := s.Revision(ctx, tenant, id, number)
	if err != nil {
		return nil, err
	}
	draft := rev.Draft
	// Use the same live validation and compare-and-swap as an explicit editor save.
	return s.updateDevTask(ctx, bearer, id, &models.UpdateDevTaskRequest{
		Version: version, Content: draft.Content, ExecutionConfig: draft.ExecutionConfig,
		EditorLayout: draft.EditorLayout, Timeout: draft.Timeout,
	}, tenant, user, &draft)
}
