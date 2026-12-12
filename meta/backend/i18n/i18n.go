package i18n

import (
	"embed"

	commoni18n "github.com/addp/common/middleware/i18n"
)

//go:embed locales/*.toml
var localeFS embed.FS

// Meta 模块消息 key 常量
const (
	MsgLakeConflict                  = "meta.scan.lake_conflict"
	MsgLakeExcluded                  = "meta.scan.lake_excluded"
	MsgLakeUnknown                   = "meta.scan.lake_unknown"
	MsgScanManagementFailed          = "meta.scan.management_failed"
	MsgScanExecutionChanged          = "meta.scan.execution_changed"
	MsgAuthorizationFactsInvalid     = "meta.authorization_facts.invalid"
	MsgAuthorizationFactsUnavailable = "meta.authorization_facts.unavailable"
	MsgScanDelimitedOptionsInvalid   = "meta.scan.delimited_options_invalid"
	MsgItemSnapshotNotFound          = "meta.item_snapshot.not_found"
	MsgItemSnapshotReadFailed        = "meta.item_snapshot.read_failed"
	MsgScanRequestInvalid            = "meta.scan.request_invalid"
	MsgScanProvenanceDenied          = "meta.scan.provenance_denied"
	MsgScanProvenanceUnavailable     = "meta.scan.provenance_unavailable"
	MsgScanExecutionNotFound         = "meta.scan.execution_not_found"
	MsgScanTaskNotFound              = "meta.scan.task_not_found"
	MsgScanPlanFactsUnavailable      = "meta.scan.plan_facts_unavailable"
	MsgScanPlanFactsReadFailed       = "meta.scan.plan_facts_read_failed"
	MsgScanExecutionReadFailed       = "meta.scan.execution_read_failed"
	MsgScanScopeActive               = "meta.scan.scope_active"
	MsgCacheCleared                  = "meta.cache.cleared"
	MsgCacheClearedAll               = "meta.cache.cleared_all"
	MsgCacheRefreshed                = "meta.cache.refreshed"
	MsgCacheFailed                   = "meta.cache.failed"
	MsgCacheCleared1                 = "meta.cache.cleared_engine"
	MsgLineageInvalidQuery           = "meta.lineage.invalid_query"
	MsgLineageSubjectNotFound        = "meta.lineage.subject_not_found"
	MsgLineageQueryFailed            = "meta.lineage.query_failed"
	MsgSecuritySampleInvalid         = "meta.security_sample.invalid"
	MsgSecuritySampleUnavailable     = "meta.security_sample.unavailable"
)

func init() {
	commoni18n.RegisterBundle(localeFS, "locales")
}
