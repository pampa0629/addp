package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	commonconfig "github.com/addp/common/config"
	"github.com/addp/system/internal/config"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/iamcli"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/testsupport"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const onlineDatabase = "addp_online"

const engineProvisionerRoleKey = "tenant.infrastructure_administrator"
const directPermissionAdministratorRoleKey = "tenant.engine_access_delegation_administrator"
const pgAuthorizationWorkspaceRoleKey = "tenant.source_data_authorizer"
const securityMaskingEligibilityRoleKey = "online.security_masking_eligible"

var securityRoleReaderPermissions = []string{
	"service.definition.read", "service.definition.create", "service.definition.update", "service.definition.publish", "service.definition.offline", "service.definition.delete",
	"service.data_read.execute", "meta.catalog.read",
}

var securityDevelopRoleReaderPermissions = []string{
	"develop.task.execute", "develop.task.read", "develop.data_read.execute",
	"system.execution_authorization.create", "meta.catalog.read", "service.definition.read",
}

var securityTransferRoleReaderPermissions = []string{
	"transfer.task.create", "transfer.task.read", "transfer.task.update", "transfer.task.delete", "transfer.task.execute",
	"develop.task.execute", "develop.task.read", "develop.data_read.execute", "develop.data_write.execute",
	"system.execution_authorization.create", "meta.catalog.read", "service.definition.read",
}

var consumerPermissions = []string{
	"develop.data_read.execute",
	"develop.task.execute",
	"develop.task.read",
	"manager.data_item.read",
	"meta.catalog.read",
	"meta.scan_task.execute",
	"meta.scan_task.read",
	"service.data_read.execute",
	"service.definition.create",
	"service.definition.delete",
	"service.definition.read",
	"system.execution_authorization.create",
	"transfer.task.create",
	"transfer.task.delete",
	"transfer.task.execute",
	"transfer.task.read",
}

var securityPermissions = []string{
	"security.assessment.read", "security.assessment.create", "security.detector.read",
	"security.enrollment.create", "security.enrollment.read", "security.enrollment.update", "security.finding.read", "security.finding.update",
	"security.protection_baseline.read", "security.protection_baseline.update",
	"security.policy.read", "security.policy.create", "security.policy.update", "security.policy.delete",
	"security.sensitive_data_type.create", "security.sensitive_data_type.delete", "security.sensitive_data_type.read",
}

var graphReviewPermissions = []string{
	"graph.graph.read", "graph.review.read", "graph.review.approve", "graph.review.reject", "graph.review.update",
}
var graphProtectionReaderPermissions = []string{"graph.graph.read"}
var graphServiceReaderPermissions = []string{"service.definition.read"}
var graphDevelopReaderPermissions = []string{
	"develop.task.read", "develop.task.execute", "develop.data_read.execute",
	"system.execution_authorization.create", "meta.catalog.read",
}
var graphProtectionPreparerPermissions = []string{
	"graph.build_task.read", "graph.build_task.create", "graph.build_task.update",
	"graph.build_task.execute", "graph.build_task.cancel", "graph.build_task.delete",
	"graph.ontology.create", "graph.ontology.read", "graph.ontology.delete",
	"graph.graph.create", "graph.graph.read", "graph.graph.update", "graph.graph.delete",
	"meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read",
	"security.enrollment.create", "security.enrollment.read", "security.enrollment.update",
	"service.definition.create", "service.definition.read", "service.definition.update", "service.definition.delete",
}
var graphProtectionOutsiderPermissions = []string{"meta.catalog.read"}

var securityInitializerPermissions = []string{
	"security.classification.read", "security.classification.create", "security.grade.read", "security.grade.create",
	"security.sensitive_data_type.read", "security.sensitive_data_type.create", "security.detector.read", "security.detector.create",
}

// Source authorization is preparation-only; the owner consumer receives exact
// DataItem read Grants, never the ability to issue Grants or manage delegations.
var sourceInitializerPermissions = []string{
	"iam.department.read",
	"iam.project_group.read",
	"iam.tenant_membership.read",
	"system.engine.read",
	"system.engine_access_delegation.create",
	"system.engine_access_delegation.read",
	"system.engine_access_delegation.revoke",
	"system.engine_access_grant.create",
	"system.engine_access_grant.read",
	"system.engine_access_grant.revoke",
	"system.engine_catalog.read",
}

func rasterHostedSourcePreparation(suite string) bool {
	switch suite {
	case "raster-sample-points-persistence", "raster-focal-circle-weighted-persistence", "raster-focal-circle-persistence",
		"raster-focal-circle-orthogonal-persistence", "raster-focal-square-seven-persistence",
		"raster-focal-percentiles-persistence", "raster-disk-pressure", "raster-line-of-sight-persistence",
		"raster-statistics-percentile-workflow", "raster-statistics-percentiles-workflow", "raster-viewshed-persistence",
		"raster-stream-shreve-d8-persistence", "raster-spi-persistence", "raster-surface-area-persistence",
		"raster-flow-accumulation-weighted-d8-persistence", "raster-flow-accumulation-area-d8-persistence",
		"raster-distance-to-stream-d8-persistence", "raster-hand-d8-persistence",
		"raster-sieve-persistence", "raster-sieve-protected-persistence", "raster-sieve-area-persistence", "raster-boundary-clean-two-rounds-persistence", "raster-region-group-persistence",
		"raster-proximity-rectangular-persistence", "raster-proximity-orthogonal-persistence",
		"raster-watershed-d8-persistence", "raster-subcatchments-d8-persistence", "raster-stream-link-d8-persistence",
		"raster-snap-pour-points-persistence", "raster-stream-to-vector-d8-persistence",
		"raster-zonal-percentile-persistence", "raster-zonal-percentiles-persistence", "raster-zonal-class-frequency-persistence", "raster-zonal-weighted-persistence", "raster-zonal-weighted-stddev-persistence",
		"raster-focal-variety-persistence", "raster-focal-weighted-mean-persistence", "raster-focal-weighted-stddev-persistence", "raster-focal-weighted-sum-persistence", "raster-focal-percentile-persistence":
		return true
	default:
		return false
	}
}

func suiteSourceInitializerPermissions(suite string) []string {
	if suite == "cleanup-native-effects" && slices.Contains([]string{"transfer-engine", "transfer-capture-unknown"}, os.Getenv("ADDP_ONLINE_NATIVE_CASE")) {
		return append(slices.Clone(sourceInitializerPermissions), "transfer.cdc_target.approve")
	}
	if suite == "raster-sample-points-persistence" {
		return append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read", "system.develop_file_create_approval.create")
	}
	if scheduledFileSelected(suite) || rasterHostedSourcePreparation(suite) {
		return append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read")
	}
	switch suite {
	case "vector-pmtiles-workflow":
		if os.Getenv("ADDP_ONLINE_PMTILES_CASE") == "service-lifecycle" {
			return slices.Clone(sourceInitializerPermissions)
		}
		return nil
	case "trino-consumer-flow", "iceberg-table-read", "gaussdb-consumer-flow", "starrocks-consumer-flow", "doris-consumer-flow", "clickhouse-consumer-flow", "oracle-consumer-flow", "opengauss-source-grants", damengLocalSuite:
		return append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read")
	case "raster-aspect-orthogonal-persistence", "raster-hillshade-orthogonal-persistence":
		return append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read")
	case "raster-slope-orthogonal-persistence", "raster-sight-orthogonal-persistence", "sql-pool-consumer-flow", "transfer-continuous-events", "metric-service-revision-lifecycle":
		permissions := append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read")
		if suite == "transfer-continuous-events" {
			permissions = append(permissions, "transfer.cdc_target.approve")
		}
		return permissions
	case "vector-topology-persistence":
		if topologyLineagePermissions(suite) {
			return append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read")
		}
		switch os.Getenv("ADDP_ONLINE_TOPOLOGY_CASE") {
		case "workflow-process-failure":
			return append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read")
		case "geometry-difference", "polygon-adjacency", "polygon-components", "intersection-overlay", "line-nodes", "vertex-extraction", "polygon-dissolve":
			return append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read", "system.develop_file_create_approval.create")
		}
		return nil
	case "raster-workflow":
		if rasterBranchLineage(suite) {
			return slices.Clone(sourceInitializerPermissions)
		}
		return nil
	case "oceanbase-consumer-flow", "tidb-consumer-flow":
		return append(slices.Clone(sourceInitializerPermissions), "meta.scan_task.execute", "meta.scan_task.read")
	case "redis-consumer-flow", "elasticsearch-consumer-flow", "ontology-agent-protection", "raster-workflow-capacity", "ftp-consumer-flow", "manager-internal-artifact-lineage", "highgo-consumer-flow", "security-mysql-owner-protection", "security-plaintext-access", "hdfs-spark-consumer-flow", "cleanup-native-effects", "opengauss-consumer-flow", "transfer-relational-sql-etl":
		permissions := append([]string{}, sourceInitializerPermissions...)
		if suite == "ontology-agent-protection" || suite == "hdfs-spark-consumer-flow" || suite == "security-mysql-owner-protection" || suite == "transfer-relational-sql-etl" || suite == "highgo-consumer-flow" || (suite == "manager-internal-artifact-lineage" && slices.Contains([]string{"native-envi", "native-grib", "native-raster-media", "native-table-avro", "native-table-feather", "delimited-read-settings", "filegdb-export", "filegdb-mysql-export", "filegdb-authorization", "nfs-tiff-metadata-grant"}, os.Getenv("ADDP_ONLINE_MANAGER_CASE"))) {
			permissions = append(permissions, "meta.scan_task.execute", "meta.scan_task.read")
		}
		if suite == "transfer-relational-sql-etl" {
			permissions = append(permissions, "system.engine_access_grant.approve")
		}
		return permissions
	default:
		return nil
	}
}

func topologyLineagePermissions(suite string) bool {
	return suite == "vector-topology-persistence" && os.Getenv("ADDP_ONLINE_TOPOLOGY_LINEAGE_PERMISSIONS") == "1"
}

func rasterBranchLineage(suite string) bool {
	return suite == "raster-workflow" && os.Getenv("ADDP_ONLINE_RASTER_BRANCH_LINEAGE") == "1"
}

func lineageReaderUsername(suite string) string {
	if rasterBranchLineage(suite) {
		return "external-online-raster-lineage-reader"
	}
	if topologyLineagePermissions(suite) {
		return "external-online-topology-lineage-reader"
	}
	return ""
}

func managerFileGDBOutsiderPermissions(suite string) []string {
	if suite == "manager-internal-artifact-lineage" {
		switch os.Getenv("ADDP_ONLINE_MANAGER_CASE") {
		case "nfs-upload-initial":
			return []string{"manager.data_item.create", "manager.data_item.read", "manager.content.read", "meta.catalog.read"}
		case "filegdb-authorization":
			return []string{"manager.content.read", "manager.data_item.read", "meta.catalog.read"}
		case "filegdb-export", "filegdb-mysql-export":
			return []string{"manager.derived_artifact.read"}
		}
	}
	return nil
}

func sourceInitializerSupplement(effective []string) []string {
	var supplement []string
	for _, key := range effective {
		if !slices.Contains(sourceInitializerPermissions, key) {
			supplement = append(supplement, key)
		}
	}
	return supplement
}

var pgAuthorizationConsumerPermissions = []string{
	"manager.data_item.read", "meta.catalog.read", "meta.lineage.read", "meta.scan_task.execute", "meta.scan_task.read",
	"transfer.task.create", "transfer.task.read", "transfer.task.execute", "transfer.task.delete",
	"system.execution_authorization.create",
}

// The formal authorizer role supplies both handling workflows and their reads.
// This fixture supplements only the commands needed by the isolated PG suite.
var pgAuthorizationOperatorPermissions = []string{
	"catalog.inventory.read",
	"meta.scan_task.create", "meta.scan_task.update", "meta.scan_task.delete",
	"meta.scan_task.read", "meta.scan_task.execute", "meta.scan_task.cancel",
}

var pgAuthorizationConfirmerPermissions = []string{
	"catalog.entry.read", "catalog.entry.update", "catalog.inventory.read", "catalog.sharing_decision.create",
}

// These API users have no browser login in the Iceberg suite. Keep application,
// review and warehouse administration separate from the original reader.
var icebergApplicantPermissions = []string{
	"manager.data_item.read", "meta.catalog.read", "security.protection_access_request.create",
	"develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create",
}
var icebergReviewerPermissions = []string{
	"security.enrollment.create", "security.enrollment.read", "security.enrollment.update",
	"security.finding.read", "security.finding.update", "security.assessment.update",
	"security.protection_access_request.update", "security.protection_exemption.read",
}

var plaintextApplicantPermissions = []string{
	"develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create",
	"manager.data_item.read", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read",
	"security.assessment.read", "security.enrollment.create", "security.enrollment.read",
	"security.finding.read", "security.finding.update", "security.protection_access_request.create",
	"security.protection_access_request.read",
}

var plaintextApproverPermissions = []string{
	"develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create",
	"security.enrollment.read", "meta.catalog.read",
	"manager.data_item.read", "security.protection_access_request.update",
	"security.protection_exemption.delete", "security.protection_exemption.read",
}

var transferLineagePermissions = []string{
	"monitor.execution.read",
	"develop.task.create", "develop.task.read", "develop.task.execute", "develop.task.delete",
	"develop.data_read.execute", "develop.data_write.execute", "system.execution_authorization.create",
	"orchestrator.workflow.create", "orchestrator.workflow.read", "orchestrator.workflow.execute", "orchestrator.workflow.delete",
	"manager.content.read", "manager.data_item.read", "manager.data_item.create", "meta.catalog.read", "meta.lineage.read",
	"meta.scan_task.execute", "meta.scan_task.read",
	"transfer.task.create", "transfer.task.delete", "transfer.task.execute", "transfer.task.read",
}

var transferContinuousPermissions = []string{
	"transfer.task.create", "transfer.task.delete", "transfer.task.execute", "transfer.task.read", "transfer.task.update",
	"monitor.execution.read", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read",
	"system.execution_authorization.create",
}

var transferConfigCheckPermissions = []string{"transfer.task.create", "meta.catalog.read"}

var metricPermissions = []string{
	"meta.catalog.read",
	"standard.metric.create", "standard.metric.read", "standard.metric.update", "standard.metric.publish",
	"model.dw_layer.create", "model.logical_model.create", "model.logical_model.read", "model.logical_model.update",
	"model.metric_implementation.create", "model.metric_implementation.read", "model.metric_implementation.update",
	"model.metric_implementation.publish", "model.metric_implementation.offline",
	"service.definition.create", "service.definition.read", "service.definition.update", "service.definition.publish", "service.definition.delete",
	"service.data_read.execute", "system.execution_authorization.create",
}

var ontologyPermissions = []string{
	"ontology.revision.read", "ontology.revision.update", "ontology.revision.publish",
	"system.execution_authorization.create",
}

var ontologyAgentReaderPermissions = []string{
	"agent.session.create", "agent.session.read", "agent.run.create", "agent.run.execute", "agent.run.read",
	"ontology.semantic.read", "service.data_read.execute",
}

var ontologyAgentPreparationPermissions = []string{
	"meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read", "manager.data_item.read",
	"ontology.revision.read", "ontology.revision.update", "ontology.revision.publish", "system.execution_authorization.create",
	"service.definition.create", "service.definition.read", "service.definition.delete", "service.data_read.execute",
	"security.enrollment.create", "security.enrollment.read", "security.assessment.create", "security.assessment.read",
	"security.policy.create", "security.policy.read", "security.policy.delete", "security.sensitive_data_type.read",
}

var orchestratorPermissions = []string{
	"orchestrator.workflow.read", "orchestrator.workflow.create", "orchestrator.workflow.delete", "orchestrator.workflow.execute",
	"meta.scan_task.read", "meta.scan_task.create", "meta.scan_task.delete", "meta.scan_task.execute",
	"monitor.execution.read", "system.execution_authorization.create",
}

var orchestratorScheduledFilePermissions = []string{
	"orchestrator.workflow.create", "orchestrator.workflow.read", "orchestrator.workflow.update",
	"orchestrator.workflow.delete", "orchestrator.workflow.execute", "system.execution_authorization.create",
	"develop.task.create", "develop.task.read", "develop.task.delete", "develop.task.execute", "develop.data_read.execute",
}

const scheduledFileCase = "scheduled-controlled-file"
const orchestratorCaseEnv = "ADDP_ONLINE_ORCHESTRATOR_CASE"

func scheduledFileSelected(suite string) bool {
	return suite == "orchestrator-execution" && os.Getenv(orchestratorCaseEnv) == scheduledFileCase
}

var orchestratorPeerPermissions = []string{"monitor.execution.read", "meta.scan_task.read"}

var transferContinuousPeerPermissions = []string{
	"monitor.execution.read", "transfer.task.read", "transfer.task.update", "transfer.task.execute", "meta.scan_task.read",
}

// This User confirms only this run's exact Engine lifecycle operations. It
// cannot update Engines, execute generic Cleanup or administer authorization.
var cleanupNativeEnginePermissions = []string{
	"system.engine.create", "system.engine.read", "system.engine.delete",
	"system.cleanup.read", "manager.cleanup_result.read", "transfer.cleanup_result.read",
}

const cleanupNativeEngineRoleKey = "tenant.engine_lifecycle_operator"

var cleanupNativeEngineResultPermissions = []string{"manager.cleanup_result.read", "transfer.cleanup_result.read"}

// The real creator and the published-catalog contract tests share these declarations.
var cleanupNativeFixtureSubjects = []struct {
	name, environment string
	permissions       []string
	builtinRoles      []string
}{
	{"external-online-cleanup-native-transfer", "ADDP_ONLINE_CLEANUP_NATIVE_TRANSFER_ACCESS_TOKEN", transferContinuousPermissions, nil},
	{"external-online-cleanup-native-engine", "ADDP_ONLINE_CLEANUP_NATIVE_ENGINE_ACCESS_TOKEN", cleanupNativeEngineResultPermissions, []string{cleanupNativeEngineRoleKey}},
}

var managerArtifactPermissions = []string{
	"manager.content.read",
	"manager.data_item.update",
	"manager.data_item.read", "manager.derived_artifact.create", "manager.derived_artifact.delete", "manager.derived_artifact.read",
	"meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read", "monitor.execution.read",
}

var managerORCPermissions = []string{
	"manager.content.read", "manager.data_item.read", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read", "monitor.execution.read",
	"transfer.task.create", "transfer.task.read", "transfer.task.execute", "transfer.task.delete", "system.execution_authorization.create",
}

var managerFileGDBPermissions = []string{
	"manager.content.read", "manager.data_item.read", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read", "monitor.execution.read",
}

var managerKMLExportPermissions = []string{
	"manager.data_item.read", "manager.derived_artifact.create", "manager.derived_artifact.read",
	"meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read", "monitor.execution.read",
	"transfer.task.read",
}

var catalogConsumerPermissions = []string{
	"system.engine_catalog.read", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read",
	"manager.data_item.read", "manager.content.read",
}

var publicOriginReadPermissions = []string{
	"meta.catalog.read", "manager.content.read", "manager.data_item.read",
	"transfer.task.read", "orchestrator.workflow.read",
}

var publicOriginAssetPublisherPermissions = []string{
	"standard.domain.create",
	"catalog.entry.read", "catalog.entry.update", "catalog.inventory.read",
	"asset.management.read", "asset.entry.read", "asset.entry.update", "asset.entry.publish",
	"asset.entry.offline", "asset.entry.delete",
}

var publicOriginCreatePermissions = []string{
	"meta.scan_task.create", "transfer.task.create",
	"orchestrator.workflow.create", "orchestrator.workflow.execute",
}

var rasterWorkflowPermissions = []string{
	"develop.task.read", "develop.task.execute", "develop.data_read.execute", "develop.data_write.execute",
	"system.execution_authorization.create", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read",
	"meta.lineage.read", "monitor.execution.read",
}

var vectorPMTilesPermissions = []string{
	"develop.task.read", "develop.task.execute", "develop.data_read.execute", "develop.data_write.execute",
	"system.execution_authorization.create", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read",
	"meta.lineage.read", "monitor.execution.read", "manager.data_item.read", "manager.derived_artifact.read", "service.definition.create", "service.definition.read", "service.definition.update",
}

var readWorkflowConsumerPermissions = []string{
	"system.engine_catalog.read", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read",
	"manager.data_item.read", "manager.content.read", "develop.task.read", "develop.task.execute",
	"develop.data_read.execute", "system.execution_authorization.create",
}

func suitePermissions(suite string) ([]string, error) {
	if rasterHostedSourcePreparation(suite) {
		return suitePermissions("raster-workflow")
	}
	switch suite {
	case executionTraceLocalSuite:
		return append([]string(nil), executionTraceLocalPermissions...), nil
	case "execution-events-pagination":
		return []string{"monitor.execution.read", "meta.scan_task.read"}, nil
	case "execution-retention-readonly", "execution-events-retention", "execution-retention-hourly":
		return []string{"monitor.execution.read"}, nil
	case "graph-protection":
		return graphProtectionReaderPermissions, nil
	case "cleanup-execution":
		return append([]string(nil), cleanupExecutionPermissions...), nil
	case "cleanup-native-effects":
		return append([]string(nil), managerArtifactPermissions...), nil
	case "pg-source-authorization":
		return pgAuthorizationConsumerPermissions, nil
	case "platform-node-metrics", "platform-administrator-governance":
		return nil, nil
	case "vector-topology-persistence":
		return append(append([]string{}, rasterWorkflowPermissions...), "manager.data_item.read"), nil
	case "vector-pmtiles-workflow":
		if os.Getenv("ADDP_ONLINE_PMTILES_CASE") == "service-lifecycle" {
			return []string{"meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read", "service.definition.create", "service.definition.read", "service.definition.update"}, nil
		}
		return vectorPMTilesPermissions, nil
	case "raster-aspect-orthogonal-persistence", "raster-hillshade-orthogonal-persistence":
		return suitePermissions("raster-workflow")
	case "raster-workflow", "raster-nibble-capacity", "raster-slope-orthogonal-persistence", "raster-sight-orthogonal-persistence":
		return append(append([]string{}, rasterWorkflowPermissions...), "develop.task.create", "develop.task.delete"), nil
	case "raster-workflow-capacity":
		return append(append([]string{}, rasterWorkflowPermissions...), "manager.derived_artifact.create", "manager.derived_artifact.read"), nil
	case "security-mysql-owner-protection":
		permissions := append(append([]string{}, consumerPermissions...), securityPermissions...)
		return append(permissions, "manager.content.read", "manager.search.execute", "manager.derived_artifact.create", "manager.derived_artifact.read", "monitor.execution.read", "service.definition.update", "service.definition.publish", "service.definition.offline", "develop.data_write.execute", "transfer.task.update"), nil
	case "security-plaintext-access":
		return plaintextApplicantPermissions, nil
	case "oceanbase-consumer-flow", "tidb-consumer-flow", "opengauss-consumer-flow", "kingbase-consumer-flow":
		return consumerPermissions, nil
	case "elasticsearch-consumer-flow":
		return readWorkflowConsumerPermissions, nil
	case "hdfs-spark-consumer-flow":
		return append(append([]string{}, readWorkflowConsumerPermissions...), "develop.data_write.execute", "develop.data_ddl.execute", "meta.lineage.read", "develop.task.create", "develop.task.update"), nil
	case "trino-consumer-flow", "iceberg-table-read", "sql-pool-consumer-flow":
		return []string{"system.engine_catalog.read", "meta.catalog.read", "manager.data_item.read", "manager.content.read",
			"develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create"}, nil
	case "gaussdb-consumer-flow", "starrocks-consumer-flow", "doris-consumer-flow", "clickhouse-consumer-flow", "oracle-consumer-flow", "opengauss-source-grants", damengLocalSuite:
		return []string{"system.engine_catalog.read", "meta.catalog.read", "manager.data_item.read", "manager.content.read", "develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create"}, nil
	case "redis-consumer-flow":
		return catalogConsumerPermissions, nil
	case "ftp-consumer-flow":
		return append(append([]string{}, catalogConsumerPermissions...), "manager.derived_artifact.create", "manager.derived_artifact.read", "manager.derived_artifact.delete", "manager.data_item.update"), nil
	case "highgo-consumer-flow":
		switch os.Getenv("ADDP_ONLINE_HIGHGO_CASE") {
		case "sql-timeout", "source-grants":
			return []string{"system.engine_catalog.read", "meta.catalog.read", "manager.data_item.read", "manager.content.read",
				"develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create"}, nil
		case "", "business":
		default:
			return nil, errors.New("unsupported HighGo Online acceptance case")
		}
		return []string{"system.engine_catalog.read", "meta.catalog.read", "manager.data_item.read", "manager.content.read", "transfer.task.create", "transfer.task.delete", "transfer.task.execute", "transfer.task.read", "system.execution_authorization.create"}, nil
	case "transfer-relational-sql-etl":
		return transferLineagePermissions, nil
	case "transfer-continuous-events":
		if os.Getenv("ADDP_ONLINE_CONTINUOUS_CASE") == "kafka-topic-grants" {
			return []string{"transfer.task.create", "transfer.task.delete", "transfer.task.execute", "transfer.task.read",
				"transfer.task.update", "meta.catalog.read", "system.execution_authorization.create",
				"manager.data_item.read", "manager.content.read"}, nil
		}
		return append(append([]string{}, transferContinuousPermissions...),
			"monitor.alert_rule.read", "monitor.alert_rule.create", "monitor.alert_rule.delete",
			"monitor.alert_incident.read", "monitor.alert_incident.update",
			"monitor.notification_destination.create", "monitor.notification_destination.read", "monitor.notification_destination.delete",
			"monitor.notification_delivery.read"), nil
	case "metric-service-revision-lifecycle":
		return metricPermissions, nil
	case "quality-dynamic-binding":
		return qualityPermissions, nil
	case "catalog-domain-overview":
		return catalogDomainPermissions(), nil
	case "ontology-revision-lifecycle":
		return ontologyPermissions, nil
	case "ontology-agent-protection":
		return ontologyAgentPreparationPermissions, nil
	case "orchestrator-execution":
		switch os.Getenv(orchestratorCaseEnv) {
		case "", "execution":
			return orchestratorPermissions, nil
		case scheduledFileCase:
			return orchestratorScheduledFilePermissions, nil
		default:
			return nil, errors.New("unknown Orchestrator Online case")
		}
	case "manager-internal-artifact-lineage":
		switch os.Getenv("ADDP_ONLINE_MANAGER_CASE") {
		case "nfs-tiff-metadata-grant":
			return []string{"meta.catalog.read"}, nil
		case "minio-node-rescan":
			return []string{"manager.search.execute", "meta.catalog.read", "meta.scan_task.execute", "meta.scan_task.read"}, nil
		case "nfs-upload-initial":
			return []string{"manager.data_item.create", "manager.data_item.read", "manager.content.read", "meta.catalog.read"}, nil
		case "filegdb-authorization":
			return managerFileGDBPermissions, nil
		case "kml-export":
			return managerKMLExportPermissions, nil
		case "filegdb-export", "filegdb-mysql-export":
			return []string{"manager.data_item.read", "manager.derived_artifact.create", "manager.derived_artifact.read",
				"meta.catalog.read", "monitor.execution.read", "transfer.task.read"}, nil
		case "native-grib":
			return append(slices.Clone(managerFileGDBPermissions), "manager.derived_artifact.create", "manager.derived_artifact.read", "manager.derived_artifact.delete"), nil
		case "native-netcdf":
			return managerFileGDBPermissions, nil
		case "native-table-orc", "native-table-avro", "native-table-feather":
			return managerORCPermissions, nil
		case "", "full", "native-raster-media", "native-envi", "delimited-read-settings":
		default:
			return nil, errors.New("unsupported Manager Online acceptance case")
		}
		return managerArtifactPermissions, nil
	case "module-registry-recovery", "compose-public-origin", "workflow-runtime-health-recovery":
		return nil, nil
	default:
		return nil, errors.New("unsupported Online identity fixture suite")
	}
}

func needsEngineProvisioner(suite string) bool {
	if suite == "compose-public-origin" {
		return os.Getenv("ADDP_ONLINE_PUBLIC_ORIGIN_PUBLISHED_WORKBENCH") == "1"
	}
	if suite == "graph-protection" {
		return true
	}
	if suite == "pg-source-authorization" || suite == "sql-pool-consumer-flow" || suite == "trino-consumer-flow" || suite == damengLocalSuite {
		return true
	}
	if suite == "quality-dynamic-binding" || rasterHostedSourcePreparation(suite) {
		return true
	}
	return suite == "oceanbase-consumer-flow" || suite == "tidb-consumer-flow" || suite == "raster-hillshade-orthogonal-persistence" || suite == "raster-aspect-orthogonal-persistence" || suite == "ontology-agent-protection" || suite == "vector-topology-persistence" || suite == "vector-pmtiles-workflow" || suite == "highgo-consumer-flow" || suite == "gaussdb-consumer-flow" || suite == "starrocks-consumer-flow" || suite == "doris-consumer-flow" || suite == "clickhouse-consumer-flow" || suite == "oracle-consumer-flow" || suite == "opengauss-source-grants" || suite == "transfer-continuous-events" || suite == "security-plaintext-access" || suite == "hdfs-spark-consumer-flow" || suite == "elasticsearch-consumer-flow" || (suite == "raster-workflow" || suite == "raster-workflow-capacity" || suite == "raster-nibble-capacity" || suite == "raster-slope-orthogonal-persistence" || suite == "raster-sight-orthogonal-persistence") || suite == "redis-consumer-flow" || suite == "ftp-consumer-flow" || suite == "security-mysql-owner-protection" || suite == "transfer-relational-sql-etl" || suite == "manager-internal-artifact-lineage" || suite == "opengauss-consumer-flow" || suite == "kingbase-consumer-flow" || suite == "metric-service-revision-lifecycle" || suite == "orchestrator-execution"
}

func consumerEnvironment(suite string, tenantID int64, accessToken, password string) map[string]string {
	values := map[string]string{
		"ADDP_ONLINE_TEST_TENANT_ID":         fmt.Sprintf("%d", tenantID),
		"ADDP_ONLINE_TEST_USER_ACCESS_TOKEN": accessToken,
	}
	switch suite {
	case "trino-consumer-flow", "iceberg-table-read", "graph-protection", "execution-events-pagination", "sql-pool-consumer-flow", "raster-aspect-orthogonal-persistence", "raster-hillshade-orthogonal-persistence",
		"raster-focal-circle-weighted-persistence", "raster-focal-circle-persistence", "raster-focal-circle-orthogonal-persistence", "raster-focal-square-seven-persistence":
		values["ADDP_ONLINE_TEST_USER_USERNAME"] = "external-online-consumer"
		values["ADDP_ONLINE_TEST_USER_PASSWORD"] = password
	case "vector-topology-persistence", "vector-pmtiles-workflow", "highgo-consumer-flow", "gaussdb-consumer-flow", "starrocks-consumer-flow", "doris-consumer-flow", "clickhouse-consumer-flow", "oracle-consumer-flow", "opengauss-source-grants", "pg-source-authorization", "security-plaintext-access", "hdfs-spark-consumer-flow", "elasticsearch-consumer-flow", "raster-workflow", "raster-workflow-capacity", "raster-nibble-capacity", "raster-slope-orthogonal-persistence", "raster-sight-orthogonal-persistence", "redis-consumer-flow", "ftp-consumer-flow", "manager-internal-artifact-lineage", "transfer-relational-sql-etl", "transfer-continuous-events", "security-mysql-owner-protection":
		values["ADDP_ONLINE_TEST_USER_USERNAME"] = "external-online-consumer"
		values["ADDP_ONLINE_TEST_USER_PASSWORD"] = password
	}
	return values
}

func fixtureSessionConfig(suite string) iam.BrowserSessionConfig {
	config := iam.BrowserSessionConfig{
		AccessTokenTTL:        30 * time.Minute,
		RefreshTokenFamilyTTL: 45 * time.Minute,
		ResourceTicketOwners:  models.BrowserResourceAccessOwners,
	}
	// Long suites and their cleanup can outlast the ordinary fixture session.
	// These identities exist only in the disposable Hosted platform database.
	if suite == "raster-workflow-capacity" || suite == "raster-nibble-capacity" || suite == "security-mysql-owner-protection" {
		config.AccessTokenTTL = 4 * time.Hour
		config.RefreshTokenFamilyTTL = 4 * time.Hour
	}
	return config
}

func main() {
	if err := run(os.Args[1:], os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "External Online identity fixture failed: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, environment []string) error {
	flags := flag.NewFlagSet("online-test-fixture", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	suite := flags.String("suite", "", "registered Online suite")
	output := flags.String("output", "", "absolute path for the generated shell environment")
	releaseCatalog := flags.String("catalog-local-release", "", "release preparer or all local Catalog memberships")
	worker := flags.String("cdc-worker-credential", "", "disable or restore the disposable MySQL case credential")
	observe := flags.String("observe-catalog-grant", "", "read-only Catalog issuance observation for the dedicated Online deployment")
	waitOwners := flags.String("wait-protection-owners", "", "comma-separated Owner schemas whose protection initialization must complete before exporting identities")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *worker != "" {
		if len(args) != 4 || *suite != "transfer-continuous-events" || runtime.GOOS != "linux" || !workerFixtureScope(*worker, observationEnvironment(environment)) {
			return errors.New("CDC credential changes require the isolated Hosted MySQL case")
		}
	}
	if *suite == k3sHATenantSuite {
		if len(args) != 2 || args[0] != "--suite" || args[1] != k3sHATenantSuite {
			return errors.New("K3s HA fixture accepts only --suite k3s-ha-tenant")
		}
		return runK3sHATenant()
	}
	if httpQualityLocalSelected(environment, *suite) {
		if flags.NArg() != 0 || *observe != "" || *waitOwners != "" || *releaseCatalog != "" {
			return errors.New("invalid HTTP local fixture arguments")
		}
		return runHTTPQualityLocal(environment, *output, *suite)
	}
	if *suite == catalogBrowserLocalSuite || *releaseCatalog != "" || os.Getenv("ADDP_CATALOG_BROWSER_LOCAL") != "" {
		if flags.NArg() != 0 || *observe != "" || *waitOwners != "" {
			return errors.New("invalid local Catalog fixture arguments")
		}
		return runCatalogBrowserLocal(environment, *suite, *output, *releaseCatalog)
	}
	if *observe != "" {
		if flags.NArg() != 0 || *output != "" || *waitOwners != "" || *suite != "enterprise-catalog-publishing" {
			return errors.New("issuance observation requires only the enterprise-catalog-publishing suite and request UUID")
		}
		return observeCatalogGrant(*observe, environment, os.Stdout)
	}
	if flags.NArg() != 0 || (*worker == "" && strings.TrimSpace(*output) == "") {
		return errors.New("usage: online-test-fixture --suite <suite> --output <absolute-path>")
	}
	if *waitOwners != "" && *suite == executionTraceLocalSuite {
		return errors.New("execution-trace-local uses fixed Develop protection readiness")
	}
	if *waitOwners != "" && *suite == "platform-node-metrics" {
		return errors.New("platform-node-metrics has no Tenant protection initialization")
	}
	permissions, err := suitePermissions(*suite)
	if err != nil {
		return err
	}
	if *worker == "" {
		if err := validateExternalEnvironment(environment, *output, *suite); err != nil {
			return err
		}
	}

	fixtureDatabase := onlineDatabase
	localRun := os.Getenv(sqlPoolLocalRun)
	if *suite == damengLocalSuite {
		localRun = os.Getenv(damengLocalRun)
	}
	if localRun != "" {
		fixtureDatabase = localFixtureDatabase
	} else if *suite != executionTraceLocalSuite {
		commonconfig.LoadEnv()
	}
	cfg := config.Load()
	if cfg.PostgresDB != fixtureDatabase {
		return fmt.Errorf("POSTGRES_DB must be exactly %s", fixtureDatabase)
	}
	db, err := gorm.Open(postgres.Open(cfg.PostgreSQLDSN()), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return fmt.Errorf("connect disposable PostgreSQL: %w", err)
	}
	var database string
	if err := db.Raw("SELECT current_database()").Scan(&database).Error; err != nil {
		return fmt.Errorf("resolve current database: %w", err)
	}
	if database != fixtureDatabase {
		return fmt.Errorf("connected database must be exactly %s", fixtureDatabase)
	}
	if localRun != "" {
		if err := requireLocalFixtureDatabase(db, localRun); err != nil {
			return err
		}
	}
	if *suite == executionTraceLocalSuite {
		if err := requireExecutionTraceLocalDatabase(db, environment); err != nil {
			return err
		}
	}
	if err := iamcli.RequireCurrentMigration(db); err != nil {
		return err
	}
	if *worker != "" {
		if cfg.PostgresHost != "127.0.0.1" || database != onlineDatabase {
			return errors.New("unexpected worker fixture database")
		}
		return changeWorkerCredential(db, cfg.ServiceClientSecrets, *worker)
	}
	var users int64
	if err := db.Table("system.principals").Where("principal_type = ?", iam.PrincipalTypeUser).Count(&users).Error; err != nil {
		return fmt.Errorf("inspect disposable user principals: %w", err)
	}
	if users != 0 {
		return errors.New("disposable External Online database already contains User principals")
	}
	if *suite == executionTraceLocalSuite {
		return prepareExecutionTraceLocalIdentities(db, cfg, *output)
	}
	if *suite == "platform-administrator-governance" {
		return prepareAdministratorGovernanceIdentities(db, cfg, *output)
	}
	if *suite == "platform-node-metrics" {
		return preparePlatformMetricsIdentities(db, cfg, *output)
	}

	var registryPlatformToken string
	if *suite == "module-registry-recovery" {
		var err error
		registryPlatformToken, err = prepareModuleRegistryPlatform(context.Background(), db, cfg)
		if err != nil {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	repository := iam.NewRepository(db)
	clock, err := testsupport.FixtureDatabaseClock(ctx, db)
	if err != nil {
		return fmt.Errorf("read fixture authority clock: %w", err)
	}
	identity := iam.NewIdentityService(repository, nil)
	tenantService := iam.NewPlatformTenantService(repository, clock)
	membershipService := iam.NewTenantMembershipService(repository, clock)
	roleService := iam.NewTenantRoleService(repository, clock)
	tokenService, err := iam.NewTokenFamilyService(repository, fixtureSessionConfig(*suite), nil, nil)
	if err != nil {
		return err
	}
	selectionService, err := iam.NewContextSelectionService(repository, tokenService)
	if err != nil {
		return err
	}

	reserve, err := createUser(ctx, identity, "external-online-reserve")
	if err != nil {
		return err
	}
	reserveTenant, err := tenantService.Create(ctx, iam.CreateTenantInput{
		Code: "external-online-reserve", Name: "External Online Reserve",
		InitialAdministratorPrincipalID: reserve.PrincipalID,
		ActorPrincipalID:                reserve.PrincipalID,
		Audit:                           audit("external-online-reserve-tenant"),
	})
	if err != nil {
		return fmt.Errorf("create reserve tenant: %w", err)
	}

	administrator, err := createUser(ctx, identity, "external-online-administrator")
	if err != nil {
		return err
	}
	tenant, err := tenantService.Create(ctx, iam.CreateTenantInput{
		Code: "external-online", Name: "External Online",
		InitialAdministratorPrincipalID: administrator.PrincipalID,
		ActorPrincipalID:                administrator.PrincipalID,
		Audit:                           audit("external-online-tenant"),
	})
	if err != nil {
		return fmt.Errorf("create External Online tenant: %w", err)
	}
	if tenant.ID <= 1 {
		return errors.New("External Online tenant must not use the default Tenant ID")
	}

	consumer, consumerPassword, err := createUserCredentials(ctx, identity, "external-online-consumer")
	if err != nil {
		return err
	}
	membership, err := membershipService.EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: consumer.PrincipalID,
		SourceType:           iam.TenantMembershipSourceManual,
		CreatedByPrincipalID: &administrator.PrincipalID,
		Audit:                audit("external-online-consumer-membership"),
	})
	if err != nil {
		return fmt.Errorf("establish consumer membership: %w", err)
	}
	if len(permissions) > 0 {
		role, err := roleService.CreateRole(ctx, iam.CreateTenantRoleInput{
			TenantID: tenant.ID, RoleKey: "online." + strings.ReplaceAll(*suite, "-", "_"),
			Name: "Online suite consumer", Description: "Ephemeral external T4 minimum permissions",
			PermissionKeys:   permissions,
			ActorPrincipalID: administrator.PrincipalID,
			Audit:            audit("external-online-consumer-role"),
		})
		if err != nil {
			return fmt.Errorf("create consumer role: %w", err)
		}
		if _, err := roleService.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
			TenantID: tenant.ID, MembershipID: membership.Membership.ID,
			RoleIDs: []int64{role.ID}, Reason: "External T4 acceptance",
			ActorPrincipalID: administrator.PrincipalID,
			Audit:            audit("external-online-consumer-assignment"),
		}); err != nil {
			return fmt.Errorf("assign consumer role: %w", err)
		}
	}

	var pgRecipients map[string]string
	if *suite == "pg-source-authorization" {
		pgRecipients, err = preparePGAuthorizationMemberships(ctx, iam.NewOrganizationService(repository, clock),
			tenant.ID, administrator.PrincipalID, membership.Membership.ID)
		if err != nil {
			return err
		}
	}
	// Organization changes advance authorization versions; issue the reader only
	// after its exact fixture memberships have been committed.
	consumerSession, err := issueSession(ctx, repository, selectionService, consumer.PrincipalID, "external-online-consumer-session")
	if err != nil {
		return err
	}
	values := consumerEnvironment(*suite, tenant.ID, consumerSession.AccessToken, consumerPassword)
	if registryPlatformToken != "" {
		values["ADDP_ONLINE_TEST_PLATFORM_ACCESS_TOKEN"] = registryPlatformToken
	}
	if *suite == "security-mysql-owner-protection" {
		reader, assignmentID, password, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-security-role-reader", securityRoleReaderPermissions)
		if err != nil {
			return err
		}
		reader, eligibilityID, err := grantSecurityMaskingEligibility(ctx, roleService, func(principalID int64) (*iam.IssuedBrowserSession, error) {
			return issueSession(ctx, repository, selectionService, principalID, "external-online-security-role-reader-complete-session")
		}, reader, tenant.ID, administrator.PrincipalID, assignmentID)
		if err != nil {
			return err
		}
		// IAM role management is not tenant-customizable. Reuse the existing
		// disposable Tenant administrator only for the exact assignment command.
		controller, err := issueSession(ctx, repository, selectionService, administrator.PrincipalID, "external-online-security-role-controller-session")
		if err != nil {
			return err
		}
		// A separate consumer prevents the Service expiry audit facts from being
		// changed or reactivated for Develop's independent deadline probe.
		_, _, developPassword, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-security-develop-reader", securityDevelopRoleReaderPermissions)
		if err != nil {
			return err
		}
		_, _, transferPassword, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-security-transfer-reader", securityTransferRoleReaderPermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_SECURITY_TRANSFER_ROLE_USERNAME"] = "external-online-security-transfer-reader"
		values["ADDP_ONLINE_SECURITY_TRANSFER_ROLE_PASSWORD"] = transferPassword
		values["ADDP_ONLINE_SECURITY_DEVELOP_ROLE_USERNAME"] = "external-online-security-develop-reader"
		values["ADDP_ONLINE_SECURITY_DEVELOP_ROLE_PASSWORD"] = developPassword
		values["ADDP_ONLINE_SECURITY_ROLE_USER_ACCESS_TOKEN"] = reader.AccessToken
		values["ADDP_ONLINE_SECURITY_ROLE_USER_USERNAME"] = "external-online-security-role-reader"
		values["ADDP_ONLINE_SECURITY_ROLE_USER_PASSWORD"] = password
		values["ADDP_ONLINE_SECURITY_ROLE_ASSIGNMENT_ID"] = fmt.Sprint(eligibilityID)
		values["ADDP_ONLINE_SECURITY_ROLE_CONTROLLER_ACCESS_TOKEN"] = controller.AccessToken
	}
	if scheduledFileSelected(*suite) {
		values["ADDP_ONLINE_TEST_USER_USERNAME"] = "external-online-consumer"
		values["ADDP_ONLINE_TEST_USER_PASSWORD"] = consumerPassword
	}
	if *suite == "pg-source-authorization" {
		for key, value := range pgRecipients {
			values[key] = value
		}
		operator, _, operatorPassword, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-pg-authorizer", pgAuthorizationOperatorPermissions, pgAuthorizationWorkspaceRoleKey, directPermissionAdministratorRoleKey)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN"] = operator.AccessToken
		values["ADDP_ONLINE_PG_OPERATOR_USERNAME"] = "external-online-pg-authorizer"
		values["ADDP_ONLINE_PG_OPERATOR_PASSWORD"] = operatorPassword
		confirmer, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-pg-business-owner", pgAuthorizationConfirmerPermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_FIXTURE_CONFIRMER_ACCESS_TOKEN"] = confirmer.AccessToken
		outsider, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-pg-outsider", pgAuthorizationConsumerPermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_FIXTURE_OUTSIDER_ACCESS_TOKEN"] = outsider.AccessToken
		organizationOperator, err := issueSession(ctx, repository, selectionService, administrator.PrincipalID, "external-online-pg-membership-operator")
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN"] = organizationOperator.AccessToken
	}
	if permissions := managerFileGDBOutsiderPermissions(*suite); len(permissions) > 0 {
		outsider, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-filegdb-outsider", permissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_FIXTURE_OUTSIDER_ACCESS_TOKEN"] = outsider.AccessToken
	}
	if *suite == "transfer-relational-sql-etl" {
		outsider, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-import-outsider", transferLineagePermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_IMPORT_OUTSIDER_ACCESS_TOKEN"] = outsider.AccessToken

		const username = "external-online-transfer-precheck"
		original, assignmentID, password, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, username, transferConfigCheckPermissions)
		if err != nil {
			return err
		}
		builtin, err := repository.GetActiveBuiltinRoleByKey(ctx, engineProvisionerRoleKey)
		if err != nil {
			return fmt.Errorf("resolve precheck infrastructure role: %w", err)
		}
		checker, err := grantTransferConfigCheckEngineReader(ctx, roleService, func(principalID int64) (*iam.IssuedBrowserSession, error) {
			return issueSession(ctx, repository, selectionService, principalID, username+"-current-session")
		}, original, tenant.ID, administrator.PrincipalID, assignmentID, builtin.ID)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_TRANSFER_CHECK_USER_ACCESS_TOKEN"] = checker.AccessToken
		values["ADDP_ONLINE_TRANSFER_CHECK_USER_USERNAME"] = username
		values["ADDP_ONLINE_TRANSFER_CHECK_USER_PASSWORD"] = password
	}
	if *suite == "raster-workflow" || *suite == "raster-workflow-capacity" || *suite == "raster-nibble-capacity" || *suite == "raster-slope-orthogonal-persistence" || *suite == "raster-sight-orthogonal-persistence" || *suite == "raster-aspect-orthogonal-persistence" || *suite == "raster-hillshade-orthogonal-persistence" {
		policyValues, err := rasterPolicyIdentities(ctx, repository, identity, selectionService, administrator.PrincipalID)
		if err != nil {
			return err
		}
		for key, value := range policyValues {
			values[key] = value
		}
	}
	if *suite == "compose-public-origin" {
		const username = "external-online-public-mfa"
		browserPermissions := []string{"workbench.data_application.execute", "asset.entry.read"}
		publishedWorkbench := os.Getenv("ADDP_ONLINE_PUBLIC_ORIGIN_PUBLISHED_WORKBENCH") == "1"
		if publishedWorkbench {
			browserPermissions = append(browserPermissions,
				"service.definition.read", "service.definition.create", "service.definition.delete", "service.data_read.execute",
				"workbench.data_application.read", "workbench.data_application.create", "workbench.data_application.publish",
			)
		}
		browserSession, assignmentID, password, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, username, browserPermissions)
		if err != nil {
			return err
		}
		assignment, err := roleService.GetAssignment(ctx, tenant.ID, assignmentID)
		if err != nil {
			return err
		}
		secret, err := enrollPublicOriginTOTP(ctx, repository, tokenService, cfg.IAMMFAEncryptionKey, browserSession, password)
		if err != nil {
			return err
		}
		// Enroll while the User has a single context, then give it a second
		// membership with no permissions. Browser login must choose explicitly.
		alternate, err := membershipService.EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
			TenantID: reserveTenant.ID, PrincipalID: assignment.PrincipalID,
			SourceType: iam.TenantMembershipSourceManual, CreatedByPrincipalID: &reserve.PrincipalID,
			Audit: audit("external-online-public-mfa-alternate"),
		})
		if err != nil {
			return fmt.Errorf("establish alternate public-origin membership: %w", err)
		}
		values["ADDP_ONLINE_PUBLIC_MFA_USERNAME"] = username
		values["ADDP_ONLINE_PUBLIC_MFA_PASSWORD"] = password
		values["ADDP_ONLINE_PUBLIC_MFA_TOTP"] = secret
		values["ADDP_ONLINE_PUBLIC_MFA_PRINCIPAL_ID"] = fmt.Sprint(assignment.PrincipalID)
		values["ADDP_ONLINE_PUBLIC_MFA_MEMBERSHIP_ID"] = fmt.Sprint(assignment.MembershipID)
		values["ADDP_ONLINE_PUBLIC_MFA_ALTERNATE_MEMBERSHIP_ID"] = fmt.Sprint(alternate.Membership.ID)
		if publishedWorkbench {
			preparation, err := issueFixtureSession(ctx, repository, selectionService, assignment.PrincipalID,
				"external-online-workbench-preparation", &assignment.MembershipID)
			if err != nil {
				return err
			}
			values["ADDP_ONLINE_PUBLIC_WORKBENCH_PREPARATION_TOKEN"] = preparation.AccessToken
			department, err := iam.NewOrganizationService(repository, clock).CreateDepartment(ctx, iam.CreateDepartmentInput{
				TenantID: tenant.ID, ActorPrincipalID: administrator.PrincipalID,
				Code: "public_origin", Name: "Public origin asset department", Audit: audit("external-online-public-asset-department"),
			})
			if err != nil {
				return fmt.Errorf("create public origin asset department: %w", err)
			}
			values["ADDP_ONLINE_PUBLIC_ASSET_DEPARTMENT_ID"] = strconv.FormatInt(department.ID, 10)
			assetPublisher, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
				tenant.ID, administrator.PrincipalID, "external-online-public-asset-publisher", publicOriginAssetPublisherPermissions)
			if err != nil {
				return err
			}
			values["ADDP_ONLINE_PUBLIC_ASSET_PUBLISHER_TOKEN"] = assetPublisher.AccessToken
		}

		readerSession, _, readerPassword, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-public-reader", publicOriginReadPermissions)
		if err != nil {
			return err
		}
		creatorSession, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-public-creator", publicOriginCreatePermissions)
		if err != nil {
			return err
		}
		administratorSession, err := issueSession(ctx, repository, selectionService, administrator.PrincipalID, "external-online-administrator-session")
		if err != nil {
			return err
		}
		userType := iam.PrincipalTypeUser
		assignmentFilter := iam.TenantRoleAssignmentFilter{PrincipalType: &userType}
		ownAssignments, _, err := roleService.ListAssignments(ctx, tenant.ID, assignmentFilter, 1, 100)
		if err != nil {
			return fmt.Errorf("resolve own Tenant assignment: %w", err)
		}
		ownAssignmentID, err := tenantAdministratorAssignmentID(ownAssignments, tenant.ID, administrator.PrincipalID)
		if err != nil {
			return fmt.Errorf("resolve own Tenant administrator assignment: %w", err)
		}
		reserveAssignments, _, err := roleService.ListAssignments(ctx, reserveTenant.ID, assignmentFilter, 1, 100)
		if err != nil {
			return fmt.Errorf("resolve cross-Tenant assignment: %w", err)
		}
		reserveAssignmentID, err := tenantAdministratorAssignmentID(reserveAssignments, reserveTenant.ID, reserve.PrincipalID)
		if err != nil {
			return fmt.Errorf("resolve cross-Tenant administrator assignment: %w", err)
		}
		values["ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN"] = administratorSession.AccessToken
		values["ADDP_ONLINE_READ_USER_ACCESS_TOKEN"] = readerSession.AccessToken
		values["ADDP_ONLINE_READ_USER_USERNAME"] = "external-online-public-reader"
		values["ADDP_ONLINE_READ_USER_PASSWORD"] = readerPassword
		values["ADDP_ONLINE_CREATE_USER_ACCESS_TOKEN"] = creatorSession.AccessToken
		values["ADDP_ONLINE_OWN_ASSIGNMENT_ID"] = fmt.Sprintf("%d", ownAssignmentID)
		values["ADDP_ONLINE_CROSS_TENANT_ASSIGNMENT_ID"] = fmt.Sprintf("%d", reserveAssignmentID)
	}
	if *suite == "execution-events-pagination" {
		peer, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-events-peer", []string{"monitor.execution.read", "meta.scan_task.read"})
		if err != nil {
			return err
		}
		foreignTenant, err := createOnlineForeignTenant(ctx, tenantService.Create, reserve.PrincipalID, tenant.ID)
		if err != nil {
			return err
		}
		foreign, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			foreignTenant.ID, reserve.PrincipalID, "external-online-events-foreign", []string{"monitor.execution.read", "meta.scan_task.read"})
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_EVENTS_PEER_ACCESS_TOKEN"] = peer.AccessToken
		values["ADDP_ONLINE_EVENTS_FOREIGN_ACCESS_TOKEN"] = foreign.AccessToken
		values["ADDP_ONLINE_EVENTS_FOREIGN_TENANT_ID"] = fmt.Sprintf("%d", foreignTenant.ID)
	}
	if *suite == "execution-retention-readonly" || *suite == "execution-events-retention" || *suite == "execution-retention-hourly" {
		foreignTenant, err := createOnlineForeignTenant(ctx, tenantService.Create, reserve.PrincipalID, tenant.ID)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_RETENTION_FOREIGN_TENANT_ID"] = fmt.Sprintf("%d", foreignTenant.ID)
	}
	if (*suite == "orchestrator-execution" && !scheduledFileSelected(*suite)) || *suite == "transfer-continuous-events" {
		ownerPermission := "orchestrator.workflow.read"
		readerName := "external-online-parent-reader"
		peerName := "external-online-meta-peer"
		peerPermissions := orchestratorPeerPermissions
		foreignPermissions := []string{"monitor.execution.read", "orchestrator.workflow.read", "meta.scan_task.read"}
		if *suite == "transfer-continuous-events" {
			ownerPermission = "transfer.task.read"
			readerName = "external-online-transfer-reader"
			peerName = "external-online-transfer-peer"
			peerPermissions = transferContinuousPeerPermissions
			foreignPermissions = []string{"monitor.execution.read", "transfer.task.read"}
		}
		foreignTenant, err := createOnlineForeignTenant(ctx, tenantService.Create, reserve.PrincipalID, tenant.ID)
		if err != nil {
			return err
		}
		reader, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-monitor-only", []string{"monitor.execution.read"})
		if err != nil {
			return err
		}
		foreign, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			foreignTenant.ID, reserve.PrincipalID, "external-online-foreign-reader",
			foreignPermissions)
		if err != nil {
			return err
		}
		peer, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, peerName, peerPermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_PEER_USER_ACCESS_TOKEN"] = peer.AccessToken
		values["ADDP_ONLINE_READ_USER_ACCESS_TOKEN"] = reader.AccessToken
		values["ADDP_ONLINE_FOREIGN_USER_ACCESS_TOKEN"] = foreign.AccessToken
		parentReader, ownerAssignmentID, password, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, readerName, []string{ownerPermission})
		if err != nil {
			return err
		}
		parentReader, err = grantExecutionMonitorReader(ctx, roleService, func(principalID int64) (*iam.IssuedBrowserSession, error) {
			return issueSession(ctx, repository, selectionService, principalID, "external-online-parent-reader-complete-session")
		}, parentReader, tenant.ID, administrator.PrincipalID, ownerAssignmentID, "online."+strings.ReplaceAll(readerName, "-", "_"))
		if err != nil {
			return err
		}
		administratorSession, err := issueSession(ctx, repository, selectionService, administrator.PrincipalID, "external-online-orchestrator-iam-session")
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN"] = administratorSession.AccessToken
		values["ADDP_ONLINE_PARENT_USER_ACCESS_TOKEN"] = parentReader.AccessToken
		values["ADDP_ONLINE_PARENT_USER_USERNAME"] = readerName
		values["ADDP_ONLINE_PARENT_USER_PASSWORD"] = password
		values["ADDP_ONLINE_PARENT_ASSIGNMENT_ID"] = fmt.Sprintf("%d", ownerAssignmentID)
	}
	if *suite == "cleanup-native-effects" {
		values["ADDP_ONLINE_CLEANUP_NATIVE_MANAGER_ACCESS_TOKEN"] = consumerSession.AccessToken
		for _, subject := range cleanupNativeFixtureSubjects {
			prepared, _, _, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
				tenant.ID, administrator.PrincipalID, subject.name, subject.permissions, subject.builtinRoles...)
			if fixtureErr != nil {
				return fixtureErr
			}
			values[subject.environment] = prepared.AccessToken
		}
	}
	if *suite == "cleanup-execution" {
		values["ADDP_ONLINE_CLEANUP_ACCESS_TOKEN"] = consumerSession.AccessToken
		other, otherAssignmentID, otherPassword, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-cleanup-other", cleanupExecutionPermissions)
		if fixtureErr != nil {
			return fixtureErr
		}
		reader, _, _, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-cleanup-reader", []string{"system.cleanup.read"})
		if fixtureErr != nil {
			return fixtureErr
		}
		values["ADDP_ONLINE_CLEANUP_OTHER_ACCESS_TOKEN"] = other.AccessToken
		values["ADDP_ONLINE_CLEANUP_OTHER_USERNAME"] = "external-online-cleanup-other"
		values["ADDP_ONLINE_CLEANUP_OTHER_PASSWORD"] = otherPassword
		values["ADDP_ONLINE_CLEANUP_OTHER_ASSIGNMENT_ID"] = fmt.Sprintf("%d", otherAssignmentID)
		values["ADDP_ONLINE_CLEANUP_READ_ACCESS_TOKEN"] = reader.AccessToken
		revokee, assignmentID, _, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-cleanup-revokee", cleanupExecutionPermissions)
		if fixtureErr != nil {
			return fixtureErr
		}
		controller, fixtureErr := issueSession(ctx, repository, selectionService, administrator.PrincipalID, "external-online-cleanup-iam-session")
		if fixtureErr != nil {
			return fixtureErr
		}
		values["ADDP_ONLINE_CLEANUP_REVOKEE_ACCESS_TOKEN"] = revokee.AccessToken
		values["ADDP_ONLINE_CLEANUP_ASSIGNMENT_ID"] = fmt.Sprintf("%d", assignmentID)
		values["ADDP_ONLINE_CLEANUP_IAM_ACCESS_TOKEN"] = controller.AccessToken
	}
	if *suite == "graph-protection" {
		if os.Getenv("ADDP_ONLINE_GRAPH_CASE") == "execution-lifecycle" {
			lifecycle, _, _, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
				tenant.ID, administrator.PrincipalID, "external-online-graph-lifecycle", graphExecutionPermissions)
			if fixtureErr != nil {
				return fixtureErr
			}
			values["ADDP_ONLINE_GRAPH_LIFECYCLE_ACCESS_TOKEN"] = lifecycle.AccessToken
		}
		preparer, _, _, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-graph-preparer", graphProtectionPreparerPermissions)
		if fixtureErr != nil {
			return fixtureErr
		}
		outsider, _, _, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-graph-outsider", graphProtectionOutsiderPermissions)
		if fixtureErr != nil {
			return fixtureErr
		}
		reviewer, _, reviewPassword, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-graph-reviewer", graphReviewPermissions)
		if fixtureErr != nil {
			return fixtureErr
		}
		values["ADDP_ONLINE_GRAPH_REVIEW_ACCESS_TOKEN"] = reviewer.AccessToken
		values["ADDP_ONLINE_GRAPH_REVIEW_USERNAME"] = "external-online-graph-reviewer"
		values["ADDP_ONLINE_GRAPH_REVIEW_PASSWORD"] = reviewPassword
		values["ADDP_ONLINE_GRAPH_PREPARER_ACCESS_TOKEN"] = preparer.AccessToken
		values["ADDP_ONLINE_GRAPH_OUTSIDER_ACCESS_TOKEN"] = outsider.AccessToken
		developReader, _, developPassword, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-graph-develop-reader", graphDevelopReaderPermissions)
		if fixtureErr != nil {
			return fixtureErr
		}
		values["ADDP_ONLINE_GRAPH_DEVELOP_ACCESS_TOKEN"] = developReader.AccessToken
		values["ADDP_ONLINE_GRAPH_DEVELOP_USERNAME"] = "external-online-graph-develop-reader"
		values["ADDP_ONLINE_GRAPH_DEVELOP_PASSWORD"] = developPassword
		serviceReader, _, servicePassword, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-graph-service-reader", graphServiceReaderPermissions)
		if fixtureErr != nil {
			return fixtureErr
		}
		values["ADDP_ONLINE_GRAPH_SERVICE_ACCESS_TOKEN"] = serviceReader.AccessToken
		values["ADDP_ONLINE_GRAPH_SERVICE_USERNAME"] = "external-online-graph-service-reader"
		values["ADDP_ONLINE_GRAPH_SERVICE_PASSWORD"] = servicePassword
		if os.Getenv("ADDP_ONLINE_GRAPH_ENGINE") == "neo4j" {
			foreignTenant, fixtureErr := createOnlineForeignTenant(ctx, tenantService.Create, reserve.PrincipalID, tenant.ID)
			if fixtureErr != nil {
				return fixtureErr
			}
			foreignReader, _, _, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
				foreignTenant.ID, reserve.PrincipalID, "external-online-graph-service-foreign-reader", graphServiceReaderPermissions)
			if fixtureErr != nil {
				return fixtureErr
			}
			values["ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_ACCESS_TOKEN"] = foreignReader.AccessToken
			values["ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_TENANT_ID"] = fmt.Sprintf("%d", foreignTenant.ID)
		}
	}
	if *suite == "security-plaintext-access" {
		approver, _, approverPassword, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-plaintext-approver", plaintextApproverPermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_TEST_APPROVER_ACCESS_TOKEN"] = approver.AccessToken
		values["ADDP_ONLINE_TEST_APPROVER_USERNAME"] = "external-online-plaintext-approver"
		values["ADDP_ONLINE_TEST_APPROVER_PASSWORD"] = approverPassword
	}
	icebergSecurity := *suite == "iceberg-table-read" && os.Getenv("ADDP_ONLINE_ICEBERG_STORAGE") == "minio"
	if icebergSecurity {
		for _, role := range []struct {
			name, key   string
			permissions []string
		}{
			{"external-online-iceberg-applicant", "ADDP_ONLINE_ICEBERG_APPLICANT_TOKEN", icebergApplicantPermissions},
			{"external-online-iceberg-reviewer", "ADDP_ONLINE_ICEBERG_REVIEWER_TOKEN", icebergReviewerPermissions},
		} {
			session, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
				tenant.ID, administrator.PrincipalID, role.name, role.permissions)
			if err != nil {
				return err
			}
			values[role.key] = session.AccessToken
		}
	}
	if icebergSecurity || *suite == "ontology-agent-protection" || *suite == "security-mysql-owner-protection" || *suite == "security-plaintext-access" {
		initializer, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-security-initializer", securityInitializerPermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN"] = initializer.AccessToken
	}
	if *suite == "ontology-agent-protection" {
		// Configuration permissions are not tenant-customizable. Only the
		// existing disposable Tenant administrator configures the model/bindings.
		configuration, err := issueSession(ctx, repository, selectionService, administrator.PrincipalID, "external-online-ontology-configuration-session")
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN"] = configuration.AccessToken
		reader, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-ontology-reader", ontologyAgentReaderPermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_ONTOLOGY_READER_ACCESS_TOKEN"] = reader.AccessToken
	}
	if sourcePermissions := suiteSourceInitializerPermissions(*suite); len(sourcePermissions) > 0 {
		roles := []string{directPermissionAdministratorRoleKey}
		if *suite == "iceberg-table-read" {
			// Registering the bound warehouse requires the engine and delegation administrator roles.
			roles = append(roles, engineProvisionerRoleKey)
		}
		sourceInitializer, _, sourcePassword, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-source-initializer", sourceInitializerSupplement(sourcePermissions), roles...)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN"] = sourceInitializer.AccessToken
		if *suite == "iceberg-table-read" {
			values["ADDP_ONLINE_ICEBERG_AUTHORIZER_USERNAME"] = "external-online-source-initializer"
			values["ADDP_ONLINE_ICEBERG_AUTHORIZER_PASSWORD"] = sourcePassword
			policy, err := fixturePolicyPlatformSession(ctx, repository, identity, selectionService, "iceberg")
			if err != nil {
				return err
			}
			values["ADDP_ONLINE_ICEBERG_POLICY_TOKEN"] = policy.AccessToken
		}
		if *suite == "manager-internal-artifact-lineage" && os.Getenv("ADDP_ONLINE_MANAGER_CASE") == "native-envi" {
			values["ADDP_ONLINE_MANAGER_AUTHORIZER_USERNAME"] = "external-online-source-initializer"
			values["ADDP_ONLINE_MANAGER_AUTHORIZER_PASSWORD"] = sourcePassword
		}
	}
	if username := lineageReaderUsername(*suite); username != "" {
		reader, _, password, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, username,
			[]string{"manager.data_item.read", "meta.catalog.read", "meta.lineage.read"})
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_READ_USER_ACCESS_TOKEN"] = reader.AccessToken
		values["ADDP_ONLINE_READ_USER_USERNAME"] = username
		values["ADDP_ONLINE_READ_USER_PASSWORD"] = password
	}
	if *suite == "catalog-domain-overview" {
		for _, fixture := range []struct {
			name        string
			key         string
			permissions []string
		}{
			{"external-online-catalog-reader", "ADDP_ONLINE_CATALOG_READER_ACCESS_TOKEN", []string{"catalog.entry.read"}},
			{"external-online-catalog-preparer", "ADDP_ONLINE_CATALOG_PREPARER_ACCESS_TOKEN", catalogDomainPreparerPermissions},
		} {
			session, _, _, fixtureErr := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
				tenant.ID, administrator.PrincipalID, fixture.name, fixture.permissions)
			if fixtureErr != nil {
				return fixtureErr
			}
			values[fixture.key] = session.AccessToken
		}
	}
	if *suite == "quality-dynamic-binding" {
		preparer, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-quality-preparer", qualityPreparationPermissions)
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_FIXTURE_QUALITY_ACCESS_TOKEN"] = preparer.AccessToken
		reader, _, _, err := createPermissionFixture(ctx, repository, identity, membershipService, roleService, selectionService,
			tenant.ID, administrator.PrincipalID, "external-online-quality-monitor-only", []string{"monitor.execution.read"})
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_READ_USER_ACCESS_TOKEN"] = reader.AccessToken
	}
	if needsEngineProvisioner(*suite) {
		const username = "external-online-engine-provisioner"
		provisioner, password, err := createUserCredentials(ctx, identity, username)
		if err != nil {
			return err
		}
		provisionerMembership, err := membershipService.EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
			TenantID: tenant.ID, PrincipalID: provisioner.PrincipalID,
			SourceType:           iam.TenantMembershipSourceManual,
			CreatedByPrincipalID: &administrator.PrincipalID,
			Audit:                audit("external-online-engine-provisioner-membership"),
		})
		if err != nil {
			return fmt.Errorf("establish engine provisioner membership: %w", err)
		}
		provisionerRole, err := repository.GetActiveBuiltinRoleByKey(ctx, engineProvisionerRoleKey)
		if err != nil {
			return fmt.Errorf("resolve engine provisioner role: %w", err)
		}
		if _, err := roleService.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
			TenantID: tenant.ID, MembershipID: provisionerMembership.Membership.ID,
			RoleIDs: []int64{provisionerRole.ID}, Reason: "External T4 Engine registration",
			ActorPrincipalID: administrator.PrincipalID,
			Audit:            audit("external-online-engine-provisioner-assignment"),
		}); err != nil {
			return fmt.Errorf("assign engine provisioner role: %w", err)
		}
		provisionerSession, err := issueSession(ctx, repository, selectionService, provisioner.PrincipalID, "external-online-engine-provisioner-session")
		if err != nil {
			return err
		}
		values["ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN"] = provisionerSession.AccessToken
		if *suite == "sql-pool-consumer-flow" {
			values["ADDP_ONLINE_POOL_OPERATOR_USERNAME"] = username
			values["ADDP_ONLINE_POOL_OPERATOR_PASSWORD"] = password
		}
	}
	if *waitOwners != "" {
		if err := waitForOwnerProtection(ctx, db, strings.Split(*waitOwners, ","), tenant.ID); err != nil {
			return err
		}
	}
	if err := writeEnvironmentFile(*output, values); err != nil {
		return err
	}
	fmt.Printf("External Online identity fixture created for Tenant %d\n", tenant.ID)
	return nil
}

func validateExternalEnvironment(environment []string, output, suite string) error {
	localTrace := suite == executionTraceLocalSuite
	for _, entry := range environment {
		if key, value, ok := strings.Cut(entry, "="); ok && key == "ADDP_EXECUTION_TRACE_LOCAL" && value != "" {
			localTrace = true
		}
	}
	if localTrace {
		return validateExecutionTraceLocalEnvironment(environment, output, suite)
	}
	values := make(map[string]string, len(environment))
	for _, entry := range environment {
		key, value, found := strings.Cut(entry, "=")
		if found {
			values[key] = value
		}
	}
	if suite == damengLocalSuite || values[damengLocalRun] != "" {
		return validateDamengLocalEnvironment(values, suite, output)
	}
	if values[sqlPoolLocalRun] != "" {
		return validateSQLPoolLocalEnvironment(values, suite, output)
	}
	profileCount := 0
	for _, key := range []string{"ADDP_ONLINE_HOSTED", "ADDP_ONLINE_OWNER_MANAGED"} {
		if values[key] == "1" {
			profileCount++
		}
	}
	if values["ADDP_ONLINE_LOCAL_SGM"] == "1" {
		if suite != "manager-internal-artifact-lineage" {
			return errors.New("local SGM fixture only supports the existing Manager permissions")
		}
		if values["GITHUB_ACTIONS"] != "" || profileCount != 0 || runtime.GOARCH != "arm64" ||
			(runtime.GOOS != "darwin" && runtime.GOOS != "linux") || values["POSTGRES_DB"] != onlineDatabase ||
			(values["POSTGRES_HOST"] != "127.0.0.1" && values["POSTGRES_HOST"] != "localhost") {
			return errors.New("local SGM fixture requires isolated loopback PostgreSQL on a local ARM64 host without GitHub profiles")
		}
	} else if values["GITHUB_ACTIONS"] != "true" || values["RUNNER_OS"] != "Linux" || profileCount != 1 {
		return errors.New("fixture requires exactly one GitHub Hosted or owner-managed Linux Online profile")
	}
	if suite == "orchestrator-execution" && values[orchestratorCaseEnv] == scheduledFileCase && values["ADDP_ONLINE_HOSTED"] != "1" {
		return errors.New("scheduled file fixture requires disposable GitHub Hosted Linux")
	}
	if (suite == "trino-consumer-flow" || suite == "iceberg-table-read" || suite == "compose-public-origin" || suite == "oceanbase-consumer-flow" || suite == "tidb-consumer-flow" || rasterHostedSourcePreparation(suite)) && values["ADDP_ONLINE_HOSTED"] != "1" {
		return fmt.Errorf("%s fixture requires disposable GitHub Hosted Linux", suite)
	}
	if !filepath.IsAbs(output) {
		return errors.New("output path must be absolute")
	}
	return nil
}

// The reserve Tenant occupies ID 1 on a fresh database; it cannot serve as
// the nondefault foreign Tenant required by execution isolation acceptance.
func createOnlineForeignTenant(ctx context.Context, create func(context.Context, iam.CreateTenantInput) (*iam.ManagedTenant, error), administratorID, consumerTenantID int64) (*iam.ManagedTenant, error) {
	tenant, err := create(ctx, iam.CreateTenantInput{
		Code: "external-online-foreign", Name: "External Online Foreign",
		InitialAdministratorPrincipalID: administratorID,
		ActorPrincipalID:                administratorID,
		Audit:                           audit("external-online-foreign-tenant"),
	})
	if err != nil {
		return nil, fmt.Errorf("create foreign execution Tenant: %w", err)
	}
	if tenant == nil || tenant.ID <= 1 || tenant.ID == consumerTenantID {
		return nil, errors.New("foreign execution Tenant must be distinct and nondefault")
	}
	return tenant, nil
}

func tenantAdministratorAssignmentID(assignments []iam.ManagedTenantRoleAssignment, tenantID, principalID int64) (int64, error) {
	var id int64
	for _, assignment := range assignments {
		if assignment.PrincipalID != principalID || assignment.PrincipalType != iam.PrincipalTypeUser ||
			assignment.RoleKey != "tenant.administrator" || assignment.ScopeType != "tenant" ||
			assignment.TenantID == nil || *assignment.TenantID != tenantID || assignment.ID <= 0 ||
			assignment.EffectiveState != "effective" {
			continue
		}
		if id != 0 {
			return 0, errors.New("Tenant administrator assignment is ambiguous")
		}
		id = assignment.ID
	}
	if id == 0 {
		return 0, errors.New("Tenant administrator assignment is missing")
	}
	return id, nil
}

func createUser(ctx context.Context, service *iam.IdentityService, username string) (*iam.CreatedLocalUser, error) {
	created, _, err := createUserCredentials(ctx, service, username)
	return created, err
}

func enrollPublicOriginTOTP(ctx context.Context, repo *iam.Repository, tokens *iam.TokenFamilyService, key []byte, session *iam.IssuedBrowserSession, password string) (string, error) {
	cipher, err := iam.NewMFACredentialCipher(key)
	if err != nil {
		return "", err
	}
	service, err := iam.NewMFASessionService(repo, cipher, tokens, iam.MFAServiceConfig{}, nil, nil)
	if err != nil {
		return "", err
	}
	enrollment, err := service.BeginEnrollment(ctx, iam.BeginMFAEnrollmentInput{
		AccessToken: session.AccessToken, RefreshToken: session.RefreshToken, CurrentPassword: password,
		Audit: audit("external-online-public-mfa-enrollment"),
	})
	if err != nil {
		return "", err
	}
	code, err := totp.GenerateCode(enrollment.Secret, time.Now())
	if err != nil {
		return "", err
	}
	_, err = service.CompleteEnrollment(ctx, iam.CompleteMFAEnrollmentInput{
		AccessToken: session.AccessToken, RefreshToken: session.RefreshToken, EnrollmentToken: enrollment.EnrollmentToken,
		Code: code, Audit: audit("external-online-public-mfa-enrolled"),
	})
	if err != nil {
		return "", err
	}
	return enrollment.Secret, nil
}

func createUserCredentials(ctx context.Context, service *iam.IdentityService, username string) (*iam.CreatedLocalUser, string, error) {
	passwordBytes := make([]byte, 32)
	if _, err := rand.Read(passwordBytes); err != nil {
		return nil, "", fmt.Errorf("generate disposable password: %w", err)
	}
	password := "External-" + base64.RawURLEncoding.EncodeToString(passwordBytes)
	created, err := service.CreateLocalUser(ctx, iam.CreateLocalUserInput{
		Username: username, Password: password, DisplayName: username,
		Audit: audit(username),
	})
	if err != nil {
		return nil, "", fmt.Errorf("create %s: %w", username, err)
	}
	return created, password, nil
}

func preparePGAuthorizationMemberships(ctx context.Context, organizations *iam.OrganizationService, tenantID, actorID, membershipID int64) (map[string]string, error) {
	department, err := organizations.CreateDepartment(ctx, iam.CreateDepartmentInput{TenantID: tenantID,
		ActorPrincipalID: actorID, Code: "pg_authorization", Name: "PG authorization department", Audit: audit("pg-department")})
	if err != nil {
		return nil, err
	}
	if _, err := organizations.CreateDepartmentMembership(ctx, iam.CreateDepartmentMembershipInput{TenantID: tenantID,
		DepartmentID: department.ID, TenantMembershipID: membershipID, ActorPrincipalID: actorID,
		MembershipType: "primary", RelationRole: "member", Audit: audit("pg-department-member")}); err != nil {
		return nil, err
	}
	group, err := organizations.CreateProjectGroup(ctx, iam.CreateProjectGroupInput{TenantID: tenantID,
		ActorPrincipalID: actorID, Code: "pg_authorization", Name: "PG authorization project", Audit: audit("pg-project")})
	if err != nil {
		return nil, err
	}
	if _, err := organizations.CreateProjectGroupMembership(ctx, iam.CreateProjectGroupMembershipInput{TenantID: tenantID,
		ProjectGroupID: group.ID, TenantMembershipID: membershipID, ActorPrincipalID: actorID,
		RelationRole: "member", Audit: audit("pg-project-member")}); err != nil {
		return nil, err
	}
	return map[string]string{"ADDP_ONLINE_FIXTURE_DEPARTMENT_ID": strconv.FormatInt(department.ID, 10),
		"ADDP_ONLINE_FIXTURE_PROJECT_GROUP_ID": strconv.FormatInt(group.ID, 10)}, nil
}

func createPermissionFixture(
	ctx context.Context,
	repository *iam.Repository,
	identity *iam.IdentityService,
	memberships *iam.TenantMembershipService,
	roles *iam.TenantRoleService,
	selection *iam.ContextSelectionService,
	tenantID, actorPrincipalID int64,
	username string,
	permissions []string,
	builtinRoleKeys ...string,
) (*iam.IssuedBrowserSession, int64, string, error) {
	user, password, err := createUserCredentials(ctx, identity, username)
	if err != nil {
		return nil, 0, "", err
	}
	membership, err := memberships.EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
		TenantID: tenantID, PrincipalID: user.PrincipalID,
		SourceType:           iam.TenantMembershipSourceManual,
		CreatedByPrincipalID: &actorPrincipalID,
		Audit:                audit(username + "-membership"),
	})
	if err != nil {
		return nil, 0, "", fmt.Errorf("establish %s membership: %w", username, err)
	}
	var roleIDs []int64
	if len(permissions) > 0 {
		role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
			TenantID: tenantID, RoleKey: "online." + strings.ReplaceAll(username, "-", "_"),
			Name: username, PermissionKeys: permissions,
			ActorPrincipalID: actorPrincipalID,
			Audit:            audit(username + "-role"),
		})
		if err != nil {
			return nil, 0, "", fmt.Errorf("create %s role: %w", username, err)
		}
		roleIDs = append(roleIDs, role.ID)
	}
	for _, key := range builtinRoleKeys {
		builtin, err := repository.GetActiveBuiltinRoleByKey(ctx, key)
		if err != nil {
			return nil, 0, "", fmt.Errorf("resolve %s fixture role: %w", key, err)
		}
		roleIDs = append(roleIDs, builtin.ID)
	}
	assignments, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID: tenantID, MembershipID: membership.Membership.ID,
		RoleIDs: roleIDs, Reason: "Disposable Online permission acceptance",
		ActorPrincipalID: actorPrincipalID,
		Audit:            audit(username + "-assignment"),
	})
	if err != nil {
		return nil, 0, "", fmt.Errorf("assign %s role: %w", username, err)
	}
	if len(assignments) != len(roleIDs) || assignments[0].ID <= 0 {
		return nil, 0, "", fmt.Errorf("%s role assignment was not persisted", username)
	}
	session, err := issueSession(ctx, repository, selection, user.PrincipalID, username+"-session")
	if err != nil {
		return nil, 0, "", err
	}
	return session, assignments[0].ID, password, nil
}

// Keep Monitor access in a separate assignment so revoking Owner access still
// exercises Monitor's per-execution authorization with a newly logged-in User.
type executionReaderRoles interface {
	GetAssignment(context.Context, int64, int64) (*iam.ManagedTenantRoleAssignment, error)
	CreateRole(context.Context, iam.CreateTenantRoleInput) (*iam.TenantRole, error)
	CreateAssignments(context.Context, iam.CreateTenantRoleAssignmentsInput) ([]iam.ManagedTenantRoleAssignment, error)
}

type transferConfigCheckRoles interface {
	GetAssignment(context.Context, int64, int64) (*iam.ManagedTenantRoleAssignment, error)
	CreateAssignments(context.Context, iam.CreateTenantRoleAssignmentsInput) ([]iam.ManagedTenantRoleAssignment, error)
}

func grantSecurityMaskingEligibility(ctx context.Context, roles executionReaderRoles, issue func(int64) (*iam.IssuedBrowserSession, error), original *iam.IssuedBrowserSession, tenantID, actorID, baseAssignmentID int64) (*iam.IssuedBrowserSession, int64, error) {
	if original == nil || original.Context.Type != iam.ContextTypeTenant || original.Context.TenantID == nil || *original.Context.TenantID != tenantID ||
		original.Context.TenantMembershipID == nil || tenantID <= 1 || baseAssignmentID <= 0 {
		return nil, 0, errors.New("Security role reader requires its dedicated Tenant session")
	}
	base, err := roles.GetAssignment(ctx, tenantID, baseAssignmentID)
	if err != nil {
		return nil, 0, err
	}
	if base == nil || base.ID != baseAssignmentID || base.PrincipalID <= 0 || base.MembershipID != *original.Context.TenantMembershipID ||
		base.RoleKey != "online.external_online_security_role_reader" || base.PrincipalType != iam.PrincipalTypeUser {
		return nil, 0, errors.New("Security role reader assignment does not match its User")
	}
	// Custom roles require a Permission. Duplicate an existing read instead of
	// granting a new functional capability; its union remains after revocation.
	role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
		TenantID: tenantID, RoleKey: securityMaskingEligibilityRoleKey, Name: "Online masking eligibility",
		PermissionKeys: []string{"service.definition.read"}, ActorPrincipalID: actorID,
		Audit: audit("external-online-security-masking-role"),
	})
	if err != nil {
		return nil, 0, err
	}
	if role == nil || role.ID <= 0 || role.RoleKey != securityMaskingEligibilityRoleKey {
		return nil, 0, errors.New("Security masking eligibility role was not persisted")
	}
	grants, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID: tenantID, MembershipID: base.MembershipID, RoleIDs: []int64{role.ID},
		Reason: "Disposable masking role eligibility acceptance", ActorPrincipalID: actorID,
		Audit: audit("external-online-security-masking-assignment"),
	})
	if err != nil {
		return nil, 0, err
	}
	if len(grants) != 1 || grants[0].ID <= 0 || grants[0].ID == baseAssignmentID || grants[0].PrincipalID != base.PrincipalID || grants[0].MembershipID != base.MembershipID {
		return nil, 0, errors.New("Security masking eligibility assignment was not persisted separately")
	}
	fresh, err := issue(base.PrincipalID)
	return fresh, grants[0].ID, err
}

func grantTransferConfigCheckEngineReader(ctx context.Context, roles transferConfigCheckRoles, issue func(int64) (*iam.IssuedBrowserSession, error), original *iam.IssuedBrowserSession, tenantID, actorID, assignmentID, builtinRoleID int64) (*iam.IssuedBrowserSession, error) {
	if original == nil || original.Context.Type != iam.ContextTypeTenant || original.Context.TenantID == nil || *original.Context.TenantID != tenantID ||
		original.Context.TenantMembershipID == nil || *original.Context.TenantMembershipID <= 0 || tenantID <= 1 || assignmentID <= 0 || builtinRoleID <= 0 {
		return nil, errors.New("precheck reader requires its dedicated Tenant session and role")
	}
	assignment, err := roles.GetAssignment(ctx, tenantID, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("resolve precheck role assignment: %w", err)
	}
	if assignment == nil || assignment.ID != assignmentID || assignment.PrincipalID <= 0 || assignment.MembershipID != *original.Context.TenantMembershipID ||
		assignment.RoleKey != "online.external_online_transfer_precheck" || assignment.PrincipalType != iam.PrincipalTypeUser {
		return nil, errors.New("precheck role assignment does not match its dedicated user")
	}
	grants, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID: tenantID, MembershipID: assignment.MembershipID, RoleIDs: []int64{builtinRoleID}, Reason: "Disposable Online read-only configuration check", ActorPrincipalID: actorID,
		Audit: audit("external-online-precheck-engine-reader-assignment"),
	})
	if err != nil {
		return nil, fmt.Errorf("assign precheck infrastructure role: %w", err)
	}
	if len(grants) != 1 || grants[0].ID <= 0 || grants[0].ID == assignmentID || grants[0].PrincipalID != assignment.PrincipalID || grants[0].MembershipID != assignment.MembershipID {
		return nil, errors.New("precheck infrastructure assignment was not persisted separately")
	}
	// The additional role changes authorization_version; never reuse the old token.
	return issue(assignment.PrincipalID)
}

func grantExecutionMonitorReader(ctx context.Context, roles executionReaderRoles, issue func(int64) (*iam.IssuedBrowserSession, error), original *iam.IssuedBrowserSession, tenantID, actorID, ownerAssignmentID int64, ownerRoleKey string) (*iam.IssuedBrowserSession, error) {
	if original == nil || original.Context.Type != iam.ContextTypeTenant || original.Context.TenantID == nil || *original.Context.TenantID != tenantID ||
		original.Context.TenantMembershipID == nil || *original.Context.TenantMembershipID <= 0 || tenantID <= 1 || ownerAssignmentID <= 0 {
		return nil, errors.New("execution reader requires its dedicated Tenant session and Owner assignment")
	}
	assignment, err := roles.GetAssignment(ctx, tenantID, ownerAssignmentID)
	if err != nil {
		return nil, fmt.Errorf("resolve execution reader Owner assignment: %w", err)
	}
	if assignment == nil || assignment.ID != ownerAssignmentID || assignment.PrincipalID <= 0 || assignment.MembershipID != *original.Context.TenantMembershipID ||
		assignment.RoleKey != ownerRoleKey || assignment.PrincipalType != iam.PrincipalTypeUser {
		return nil, errors.New("execution reader Owner assignment does not match the session")
	}
	role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
		TenantID: tenantID, RoleKey: "online.execution_monitor_reader", Name: "Execution Monitor reader",
		PermissionKeys:   []string{"monitor.execution.read"},
		ActorPrincipalID: actorID, Audit: audit("external-online-parent-monitor-role"),
	})
	if err != nil {
		return nil, fmt.Errorf("create execution reader Monitor role: %w", err)
	}
	if role == nil || role.ID <= 0 {
		return nil, errors.New("execution reader Monitor role was not persisted")
	}
	assignments, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID: tenantID, MembershipID: assignment.MembershipID, RoleIDs: []int64{role.ID}, Reason: "Disposable Online independent Monitor access", ActorPrincipalID: actorID,
		Audit: audit("external-online-parent-monitor-assignment"),
	})
	if err != nil {
		return nil, fmt.Errorf("assign execution reader Monitor role: %w", err)
	}
	if len(assignments) != 1 || assignments[0].ID <= 0 || assignments[0].ID == ownerAssignmentID || assignments[0].PrincipalID != assignment.PrincipalID || assignments[0].MembershipID != assignment.MembershipID {
		return nil, errors.New("execution reader Monitor assignment was not persisted separately")
	}
	// Role changes invalidate the previous authorization-version-bound session.
	return issue(assignment.PrincipalID)
}

func issueSession(ctx context.Context, repository *iam.Repository, service *iam.ContextSelectionService, principalID int64, requestID string) (*iam.IssuedBrowserSession, error) {
	return issueFixtureSession(ctx, repository, service, principalID, requestID, nil)
}

func issueFixtureSession(ctx context.Context, repository *iam.Repository, service *iam.ContextSelectionService, principalID int64, requestID string, membershipID *int64) (*iam.IssuedBrowserSession, error) {
	// Session authentication and validation must use the same IAM authority clock.
	now, err := repository.CurrentDatabaseTime(ctx)
	if err != nil {
		return nil, fmt.Errorf("read %s authentication time: %w", requestID, err)
	}
	result, err := service.BeginContextSelection(ctx, iam.BeginContextSelectionInput{
		PrincipalID: principalID,
		Authentication: iam.SessionAuthentication{
			Methods: []string{"password"}, AssuranceLevel: iam.AssuranceLevelAAL1,
			AuthenticatedAt: now,
		},
		Audit: audit(requestID),
	})
	if err != nil {
		return nil, fmt.Errorf("issue %s: %w", requestID, err)
	}
	if membershipID != nil {
		if result.NextAction != iam.ContextSelectionNextActionSelectContext || result.Challenge == nil {
			return nil, fmt.Errorf("%s did not offer explicit Tenant selection", requestID)
		}
		return service.ConsumeContextSelection(ctx, iam.ConsumeContextSelectionInput{
			SelectionTicket: result.Challenge.SelectionTicket,
			Choice:          iam.ContextSelectionChoice{Type: iam.ContextTypeTenant, TenantMembershipID: membershipID},
			Audit:           audit(requestID),
		})
	}
	if result.NextAction != iam.ContextSelectionNextActionSessionIssued || result.Session == nil {
		return nil, fmt.Errorf("%s did not resolve to one Tenant Context", requestID)
	}
	return result.Session, nil
}

func audit(requestID string) iam.AuditMetadata {
	return iam.AuditMetadata{RequestID: &requestID}
}

func writeEnvironmentFile(path string, values map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create fixture output directory: %w", err)
	}
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create fixture environment: %w", err)
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return fmt.Errorf("protect fixture environment: %w", err)
	}
	for _, key := range []string{
		"ADDP_ONLINE_CLEANUP_ACCESS_TOKEN",
		"ADDP_ONLINE_CLEANUP_ASSIGNMENT_ID",
		"ADDP_ONLINE_CLEANUP_IAM_ACCESS_TOKEN",
		"ADDP_ONLINE_CLEANUP_NATIVE_ENGINE_ACCESS_TOKEN",
		"ADDP_ONLINE_CLEANUP_NATIVE_MANAGER_ACCESS_TOKEN",
		"ADDP_ONLINE_CLEANUP_NATIVE_TRANSFER_ACCESS_TOKEN",
		"ADDP_ONLINE_CLEANUP_OTHER_ACCESS_TOKEN",
		"ADDP_ONLINE_CLEANUP_OTHER_ASSIGNMENT_ID",
		"ADDP_ONLINE_CLEANUP_OTHER_PASSWORD",
		"ADDP_ONLINE_CLEANUP_OTHER_USERNAME",
		"ADDP_ONLINE_CLEANUP_READ_ACCESS_TOKEN",
		"ADDP_ONLINE_CLEANUP_REVOKEE_ACCESS_TOKEN",
		"ADDP_ONLINE_GRAPH_DEVELOP_ACCESS_TOKEN",
		"ADDP_ONLINE_GRAPH_DEVELOP_PASSWORD",
		"ADDP_ONLINE_GRAPH_DEVELOP_USERNAME",
		"ADDP_ONLINE_GRAPH_LIFECYCLE_ACCESS_TOKEN",
		"ADDP_ONLINE_GRAPH_OUTSIDER_ACCESS_TOKEN",
		"ADDP_ONLINE_GRAPH_PREPARER_ACCESS_TOKEN",
		"ADDP_ONLINE_GRAPH_REVIEW_ACCESS_TOKEN",
		"ADDP_ONLINE_GRAPH_REVIEW_PASSWORD",
		"ADDP_ONLINE_GRAPH_REVIEW_USERNAME",
		"ADDP_ONLINE_GRAPH_SERVICE_ACCESS_TOKEN",
		"ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_ACCESS_TOKEN",
		"ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_TENANT_ID",
		"ADDP_ONLINE_GRAPH_SERVICE_PASSWORD",
		"ADDP_ONLINE_GRAPH_SERVICE_USERNAME",
		"ADDP_ONLINE_GOV_TARGET_FAMILY_ID",
		"ADDP_ONLINE_GOV_TARGET_ACCESS_TOKEN",
		"ADDP_ONLINE_GOV_TARGET_OTHER_ACCESS_TOKEN",
		"ADDP_ONLINE_GOV_SYSTEM_ID",
		"ADDP_ONLINE_GOV_SYSTEM_USERNAME",
		"ADDP_ONLINE_GOV_SYSTEM_PASSWORD",
		"ADDP_ONLINE_GOV_SYSTEM_TOTP",
		"ADDP_ONLINE_GOV_SECURITY_ID",
		"ADDP_ONLINE_GOV_SECURITY_USERNAME",
		"ADDP_ONLINE_GOV_SECURITY_PASSWORD",
		"ADDP_ONLINE_GOV_SECURITY_TOTP",
		"ADDP_ONLINE_GOV_AUDIT_ID",
		"ADDP_ONLINE_GOV_AUDIT_USERNAME",
		"ADDP_ONLINE_GOV_AUDIT_PASSWORD",
		"ADDP_ONLINE_GOV_AUDIT_TOTP",
		"ADDP_ONLINE_GOV_SUCCESSOR_ID",
		"ADDP_ONLINE_GOV_SUCCESSOR_USERNAME",
		"ADDP_ONLINE_GOV_SUCCESSOR_PASSWORD",
		"ADDP_ONLINE_GOV_SUCCESSOR_TOTP",
		"ADDP_ONLINE_TEST_PLATFORM_ACCESS_TOKEN",
		"ADDP_ONLINE_METRICS_ADMIN_USERNAME",
		"ADDP_ONLINE_METRICS_ADMIN_PASSWORD",
		"ADDP_ONLINE_METRICS_ADMIN_TOTP",
		"ADDP_ONLINE_METRICS_SECURITY_USERNAME",
		"ADDP_ONLINE_METRICS_SECURITY_PASSWORD",
		"ADDP_ONLINE_METRICS_SECURITY_TOTP",
		"ADDP_ONLINE_METRICS_FOREIGN_TENANT_ID",
		"ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_CATALOG_READER_ACCESS_TOKEN",
		"ADDP_ONLINE_CATALOG_PREPARER_ACCESS_TOKEN",
		"ADDP_ONLINE_CREATE_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_CROSS_TENANT_ASSIGNMENT_ID",
		"ADDP_ONLINE_EVENTS_PEER_ACCESS_TOKEN",
		"ADDP_ONLINE_EVENTS_FOREIGN_ACCESS_TOKEN",
		"ADDP_ONLINE_EVENTS_FOREIGN_TENANT_ID",
		"ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN",
		"ADDP_ONLINE_PUBLIC_WORKBENCH_PREPARATION_TOKEN",
		"ADDP_ONLINE_PUBLIC_ASSET_PUBLISHER_TOKEN",
		"ADDP_ONLINE_PUBLIC_ASSET_DEPARTMENT_ID",
		"ADDP_ONLINE_FIXTURE_QUALITY_ACCESS_TOKEN",
		"ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN",
		"ADDP_ONLINE_ONTOLOGY_READER_ACCESS_TOKEN",
		"ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN",
		"ADDP_ONLINE_ICEBERG_APPLICANT_TOKEN",
		"ADDP_ONLINE_ICEBERG_REVIEWER_TOKEN",
		"ADDP_ONLINE_ICEBERG_AUTHORIZER_USERNAME",
		"ADDP_ONLINE_ICEBERG_AUTHORIZER_PASSWORD",
		"ADDP_ONLINE_MANAGER_AUTHORIZER_USERNAME",
		"ADDP_ONLINE_MANAGER_AUTHORIZER_PASSWORD",
		"ADDP_ONLINE_SECURITY_TRANSFER_ROLE_USERNAME",
		"ADDP_ONLINE_SECURITY_TRANSFER_ROLE_PASSWORD",
		"ADDP_ONLINE_SECURITY_DEVELOP_ROLE_USERNAME",
		"ADDP_ONLINE_SECURITY_DEVELOP_ROLE_PASSWORD",
		"ADDP_ONLINE_SECURITY_ROLE_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_SECURITY_ROLE_USER_USERNAME",
		"ADDP_ONLINE_SECURITY_ROLE_USER_PASSWORD",
		"ADDP_ONLINE_SECURITY_ROLE_ASSIGNMENT_ID",
		"ADDP_ONLINE_SECURITY_ROLE_CONTROLLER_ACCESS_TOKEN",
		"ADDP_ONLINE_POOL_OPERATOR_USERNAME",
		"ADDP_ONLINE_POOL_OPERATOR_PASSWORD",
		"ADDP_ONLINE_PG_OPERATOR_USERNAME",
		"ADDP_ONLINE_PG_OPERATOR_PASSWORD",
		"ADDP_ONLINE_FIXTURE_OUTSIDER_ACCESS_TOKEN",
		"ADDP_ONLINE_FIXTURE_CONFIRMER_ACCESS_TOKEN",
		"ADDP_ONLINE_FIXTURE_DEPARTMENT_ID",
		"ADDP_ONLINE_FIXTURE_PROJECT_GROUP_ID",
		"ADDP_ONLINE_FOREIGN_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_IMPORT_OUTSIDER_ACCESS_TOKEN",
		"ADDP_ONLINE_OWN_ASSIGNMENT_ID",
		"ADDP_ONLINE_PARENT_ASSIGNMENT_ID",
		"ADDP_ONLINE_PARENT_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_PARENT_USER_USERNAME",
		"ADDP_ONLINE_PARENT_USER_PASSWORD",
		"ADDP_ONLINE_PEER_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_RASTER_POLICY_PLATFORM_TOKEN",
		"ADDP_ONLINE_ICEBERG_POLICY_TOKEN",
		"ADDP_ONLINE_RASTER_POLICY_TENANT_TOKEN",
		"ADDP_ONLINE_READ_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_READ_USER_USERNAME",
		"ADDP_ONLINE_READ_USER_PASSWORD",
		"ADDP_ONLINE_PUBLIC_MFA_USERNAME",
		"ADDP_ONLINE_PUBLIC_MFA_PASSWORD",
		"ADDP_ONLINE_PUBLIC_MFA_TOTP",
		"ADDP_ONLINE_PUBLIC_MFA_PRINCIPAL_ID",
		"ADDP_ONLINE_PUBLIC_MFA_MEMBERSHIP_ID",
		"ADDP_ONLINE_PUBLIC_MFA_ALTERNATE_MEMBERSHIP_ID",
		"ADDP_ONLINE_TEST_TENANT_ID",
		"ADDP_ONLINE_RETENTION_FOREIGN_TENANT_ID",
		"ADDP_ONLINE_TEST_APPROVER_ACCESS_TOKEN",
		"ADDP_ONLINE_TEST_APPROVER_USERNAME",
		"ADDP_ONLINE_TEST_APPROVER_PASSWORD",
		"ADDP_ONLINE_TEST_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_TEST_USER_USERNAME",
		"ADDP_ONLINE_TEST_USER_PASSWORD",
		"ADDP_ONLINE_TRANSFER_CHECK_USER_ACCESS_TOKEN",
		"ADDP_ONLINE_TRANSFER_CHECK_USER_USERNAME",
		"ADDP_ONLINE_TRANSFER_CHECK_USER_PASSWORD",
	} {
		raw, exists := values[key]
		if !exists {
			continue
		}
		value := strings.ReplaceAll(raw, "'", "'\"'\"'")
		if _, err := fmt.Fprintf(file, "export %s='%s'\n", key, value); err != nil {
			file.Close()
			return fmt.Errorf("write fixture environment: %w", err)
		}
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close fixture environment: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("publish fixture environment: %w", err)
	}
	return nil
}

func workerFixtureScope(action string, v map[string]string) bool {
	return (action == "disable" || action == "restore") && v["GITHUB_ACTIONS"] == "true" && v["RUNNER_OS"] == "Linux" &&
		v["ADDP_ONLINE_HOSTED"] == "1" && v["ADDP_ONLINE_OWNER_MANAGED"] == "" && v["ADDP_ONLINE_HOST"] == "1" &&
		v["ADDP_ONLINE_TEST"] == "1" && v["ONLINE_SUITE"] == "transfer-continuous-events" &&
		v["ADDP_ONLINE_CONTINUOUS_CASE"] == "mysql-target" && v["GITHUB_RUN_ID"] != "" && v["GITHUB_RUN_ATTEMPT"] != "" &&
		v["ADDP_ONLINE_TEST_RUN_ID"] == "cdc-mysql-"+v["GITHUB_RUN_ID"]+"-"+v["GITHUB_RUN_ATTEMPT"] &&
		v["POSTGRES_DB"] == onlineDatabase && v["POSTGRES_HOST"] == "127.0.0.1" && v["TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET"] != ""
}

// Exercise the same reconciliation as System startup, without interrupting
// System or Worker. Roll back if any other OAuth client would change.
func changeWorkerCredential(db *gorm.DB, secrets map[string]string, action string) error {
	const worker = "addp-transfer-continuous-worker"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row struct{ Status, ClientSecretHash string }
		if err := tx.Raw("SELECT status,client_secret_hash FROM system.oauth_clients WHERE client_id=? FOR UPDATE", worker).Scan(&row).Error; err != nil {
			return err
		}
		if bcrypt.CompareHashAndPassword([]byte(row.ClientSecretHash), []byte(secrets[worker])) != nil ||
			(action == "disable" && row.Status != "active") || (action == "restore" && row.Status != "disabled") {
			return errors.New("worker does not match the active deployment")
		}
		if action == "disable" {
			secrets[worker] = ""
		}
		const others = "SELECT md5(jsonb_agg(to_jsonb(c) ORDER BY client_id)::text) FROM system.oauth_clients c WHERE client_id<>?"
		var before, after string
		if err := tx.Raw(others, worker).Scan(&before).Error; err != nil {
			return err
		}
		p, err := iam.NewServiceCredentialProvisioner(iam.NewRepository(tx), nil)
		if err != nil {
			return err
		}
		if err = p.Apply(ctx, secrets); err != nil {
			return err
		}
		if err = tx.Raw(others, worker).Scan(&after).Error; err != nil {
			return err
		}
		if before == "" || before != after {
			return errors.New("other clients changed during worker fixture")
		}
		return nil
	})
}
