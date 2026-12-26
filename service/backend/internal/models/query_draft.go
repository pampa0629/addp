package models

// The tenant/service pair has at most one pending publication. A new opaque
// revision on every write prevents a discarded draft being replayed.
type QueryDraft struct {
	TenantID       uint   `gorm:"primaryKey;autoIncrement:false"`
	QueryServiceID uint   `gorm:"primaryKey;autoIncrement:false"`
	Revision       string `gorm:"size:36;not null"`
	Payload        string `gorm:"type:text;not null"`
}

func (QueryDraft) TableName() string { return "service.query_service_drafts" }

// LiveQueryRequest is the complete allowlist for the live management endpoint.
type LiveQueryRequest struct {
	Version     int64    `json:"version" binding:"required,gt=0"`
	Title       *string  `json:"title,omitempty"`
	Description *string  `json:"description,omitempty"`
	Keywords    []string `json:"keywords,omitempty"`
	Status      *string  `json:"status,omitempty" binding:"omitempty,oneof=active inactive error"`
}

type SaveQueryDraftRequest struct {
	UpdateQueryServiceRequest
	DraftRevision string `json:"draft_revision,omitempty"`
}

type QueryDraftView struct {
	Revision       string                     `json:"revision"`
	Version        int64                      `json:"version"`
	Changes        *UpdateQueryServiceRequest `json:"changes,omitempty"`
	Refresh        bool                       `json:"refresh,omitempty"`
	Metric         *MetricSourceRequest       `json:"metric_source,omitempty"`
	DependencyHash string                     `json:"dependency_hash,omitempty"`
}

type QueryDraftRequest struct {
	Version  int64  `json:"version" binding:"required,gt=0"`
	Revision string `json:"revision" binding:"required"`
}

// QueryDraftContractImpact describes the part of a draft that can invalidate
// a consumer's saved configuration.  It deliberately reports the public
// contract only and does not expose source or execution details.
type QueryDraftContractImpact struct {
	ContractChanged         bool     `json:"contract_changed"`
	WorkbenchReviewRequired bool     `json:"workbench_review_required"`
	OGCFeaturesChanged      bool     `json:"ogc_features_changed"`
	AddedOutputFields       []string `json:"added_output_fields,omitempty"`
	RemovedOutputFields     []string `json:"removed_output_fields,omitempty"`
}

type QueryDraftReview struct {
	Expanded     bool                     `json:"expanded"`
	Public       bool                     `json:"public"`
	Members      int                      `json:"members"`
	Applications int                      `json:"applications"`
	Token        string                   `json:"token"`
	Impact       QueryDraftContractImpact `json:"impact"`
}
type PublishQueryDraftRequest struct {
	QueryDraftRequest
	Token               string `json:"token" binding:"required"`
	ConfirmScope        bool   `json:"confirm_scope"`
	ConfirmPublic       bool   `json:"confirm_public"`
	ConfirmMembers      bool   `json:"confirm_members"`
	ConfirmApplications bool   `json:"confirm_applications"`
}
