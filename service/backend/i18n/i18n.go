package i18n

import (
	"embed"

	commoni18n "github.com/addp/common/middleware/i18n"
)

//go:embed locales/*.toml
var localeFS embed.FS

// Service 模块消息 key 常量
const (
	MsgProtectionChoiceInvalid       = "service.protection.choice_invalid"
	MsgProtectionRolesUnavailable    = "service.protection.roles_unavailable"
	MsgProtectionOptionsUnavailable  = "service.protection.options_unavailable"
	MsgExecutionQueryFailed          = "service.err.execution_query_failed"
	MsgInvalidParameterOptions       = "service.err.invalid_parameter_options"
	MsgInvalidNamedParameterDefaults = "service.err.invalid_named_parameter_defaults"
	MsgMetricPublicationFailed       = "service.metric.publication_failed"
	MsgQueryVersionConflict          = "service.query.version_conflict"
	MsgServiceNameExists             = "service.err.name_exists"
	MsgLayerRequired                 = "service.err.layer_required"
	MsgUnsupportedType               = "service.err.unsupported_type"
	MsgDeleteSuccess                 = "service.success.deleted"
	MsgMissingRef                    = "service.err.missing_ref"
	MsgInvalidRefFormat              = "service.err.invalid_ref_format"
	MsgInvalidRefID                  = "service.err.invalid_ref_id"
	MsgServiceNotFound               = "service.err.not_found"
	MsgServiceLookupFailed           = "service.err.lookup_failed"
	MsgTileProtocolInvalid           = "service.err.invalid_tile_protocol"
	MsgServingUnavailable            = "service.err.serving_unavailable"
	MsgServiceInactive               = "service.err.inactive"
	MsgRESTAPIDisabled               = "service.err.rest_api_disabled"
	MsgSnapshotCheckFailed           = "service.err.snapshot_check_failed"
	MsgSnapshotRefreshFailed         = "service.err.snapshot_refresh_failed"
	MsgSQLOutputContractFailed       = "service.err.sql_output_contract_failed"
	MsgAuthenticationRequired        = "service.err.authentication_required"
	MsgSourceDenied                  = "service.err.source_denied"
	MsgSourceUnavailable             = "service.err.source_unavailable"
	MsgQuerySampleForbidden          = "service.err.query_sample_forbidden"
	MsgQuerySampleUnavailable        = "service.err.query_sample_unavailable"
	MsgQuerySampleFailed             = "service.err.query_sample_failed"
	MsgInvalidQueryRequest           = "service.err.invalid_query_request"
	MsgInvalidQueryFormat            = "service.err.invalid_query_format"
	MsgInvalidQueryIntent            = "service.err.invalid_query_intent"
	MsgInvalidStructuredQuery        = "service.err.invalid_structured_query"
	MsgDataProtectionRequired        = "service.err.data_protection_required"

	MsgQueryExecutionFailed        = "service.err.query_execution_failed"
	MsgQueryFormatFailed           = "service.err.query_format_failed"
	MsgInvalidFeatureID            = "service.err.invalid_feature_id"
	MsgConsumerFilterInvalid       = "service.consumer.filter_invalid"
	MsgConsumerReferenceInvalid    = "service.consumer.reference_invalid"
	MsgConsumerCatalogFailed       = "service.consumer.catalog_failed"
	MsgConfigurationLoadFailed     = "service.configuration.load_failed"
	MsgConfigurationInvalid        = "service.configuration.invalid"
	MsgConfigurationAuthentication = "service.configuration.authentication_required"
	MsgConfigurationConflict       = "service.configuration.version_conflict"
)

const (
	MsgProtectionNotReady                  = "service.err.protection_not_ready"
	MsgProtectionExpired                   = "service.err.protection_expired"
	MsgProtectionNotYetValid               = "service.err.protection_not_yet_valid"
	MsgProtectionSchemaMismatch            = "service.err.protection_schema_mismatch"
	MsgProtectionLineageUnverified         = "service.err.protection_lineage_unverified"
	MsgProtectionComputedOutputUnsupported = "service.err.protection_computed_output_unsupported"
	MsgProtectionOperationUnsupported      = "service.err.protection_operation_unsupported"
)

func init() {
	commoni18n.RegisterBundle(localeFS, "locales")
}
