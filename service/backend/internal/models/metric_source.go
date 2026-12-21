package models

import "github.com/addp/common/client"

type MetricSourceRequest struct {
	ResultKind       string `json:"result_kind,omitempty" binding:"omitempty,oneof=details"`
	ImplementationID int64  `json:"implementation_id" binding:"required,gt=0"`
	RevisionID       int64  `json:"revision_id" binding:"required,gt=0"`
}
type MetricSourceSnapshot = client.ModelMetricPlan

// RebindMetricSourceRequest replaces an existing metric publication atomically.
type RebindMetricSourceRequest struct {
	MetricSource *MetricSourceRequest `json:"metric_source" binding:"required"`
	Version      int64                `json:"version" binding:"required,gt=0"`
}

// QueryServiceListFilter contains management-list filters; MetricSource is an exact owner reference.
type QueryServiceListFilter struct {
	Actor        ServiceActor
	Search       string
	MetricSource *MetricSourceRequest
}
