.PHONY: test-raster-online-runner test-frontend-ci-registration help build build-images select-image-services local-ci test test-changed test-module test-platform test-local-ci-runner test-node-dependencies test-infra-postgresql-init test-book test-engine-plugin-registration test-engine-startup-isolation test-integration test-integration-hosted test-online test-online-runner test-release test-release-runner test-go test-agent-frontend test-asset-frontend test-catalog-frontend test-common-frontend test-console-frontend test-copilot test-knowledge test-document-workflow test-pointcloud-workflow test-pointcloud-native test-develop-frontend test-graph-frontend test-inference-frontend test-manager-frontend test-model-frontend test-quality-frontend test-security-frontend test-meta-frontend test-monitor-frontend test-orchestrator-frontend test-portal-frontend test-service-frontend test-standard-frontend test-system-frontend test-transfer-frontend test-workbench-frontend test-execution-fixtures test-projection-store-ownership test-authorization authorization-generate test-agent-eval test-agent-eval-release compare-agent-eval compare-agent-eval-release test-common-python test-common-python-cli-release test-common-postgres test-common-mysql-data-protection test-manager-postgres test-manager-mongodb-security test-system-iam-postgres test-asset-postgres test-meta-postgres test-catalog-postgres test-develop-postgres test-model-postgres test-quality-postgres test-security-postgres test-service-postgres test-standard-postgres test-transfer-postgres test-workbench-postgres test-arcgis-open-formats \
        build-iam-bootstrap build-iam-recovery build-iam-migration-repair \
        dev-start dev-restart dev-stop infra-up infra-down infra-restart infra-status infra-backup infra-restore-drill infra-cloud-backup test-infra-backup prod-start prod-restart prod-stop prod-health ports-validate

.PHONY: test-business-config test-common-oceanbase test-common-oceanbase-cluster test-common-opengauss test-common-tidb test-common-elasticsearch test-common-elasticsearch-unit test-common-kingbase test-common-dameng test-common-oracle-decimal test-common-doris-decimal test-common-clickhouse-decimal test-opengauss-official-media-release test-kingbase-official-media-release test-dameng-official-media-release test-integration-owner-managed

# 默认目标
.DEFAULT_GOAL := help

# 颜色定义
RED := \033[0;31m
GREEN := \033[0;32m
YELLOW := \033[0;33m
NC := \033[0m # No Color

help: ## 显示帮助信息
	@echo "$(GREEN)全域数据平台 (ADDP) - Makefile 命令$(NC)"
	@echo ""
	@echo "$(YELLOW)可用命令:$(NC)"
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  $(GREEN)%-20s$(NC) %s\n", $$1, $$2}'

# ===== 统一构建产物目录与变量 =====
# 扁平化输出目录：dist/{type}-{build}-{os}-{arch}/
OUT_DIR ?= dist
BUILD_TYPE ?= release
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
# Utility targets must remain usable before Go has been installed.
BIN_SUFFIX = $(if $(filter windows,$(GOOS)),.exe,)

# 本地 Go 构建缓存目录，避免写入系统 GOPATH 并降低权限/网络问题
LOCAL_GOMODCACHE := $(abspath .gomodcache)
LOCAL_GOPATH := $(abspath .gopath)
LOCAL_GOCACHE := $(abspath .cache/go-build)
# 优先使用本机 Go 工具链，避免自动拉取 toolchain
GOTOOLCHAIN ?= local

# 一次性 IAM CLI 使用 release 精简符号
GOFLAGS_RELEASE := -ldflags "-s -w"

# 内部函数用于独立 CLI（IAM、审计归档和 Knowledge）；平台服务统一由 scripts/build/compile.sh 编译。
define build_one_service
  @if [ -d $(1)/cmd ]; then \
    name=$(2); \
    cmd_path=$(if $(3),$(3),cmd/server/main.go); \
    outdir=$(CURDIR)/$(OUT_DIR)/$(BUILD_TYPE)-$(GOOS)-$(GOARCH); \
    mkdir -p $$outdir $(LOCAL_GOCACHE); \
    echo "$(GREEN)编译 $$name ($(BUILD_TYPE)) → $$outdir/$$name$(NC)"; \
    (GOMODCACHE=$(LOCAL_GOMODCACHE) GOPATH=$(LOCAL_GOPATH) GOCACHE=$(LOCAL_GOCACHE) GOTOOLCHAIN=$(GOTOOLCHAIN) \
     cd $(1) && GOOS=$(GOOS) GOARCH=$(GOARCH) go build $(GOFLAGS_RELEASE) -o $$outdir/$$name$(BIN_SUFFIX) $$cmd_path 2>&1) || exit 1; \
  else \
    true; \
  fi
endef

.PHONY: build-knowledge-executor
build-knowledge-executor: export GOWORK := off
build-knowledge-executor: ## 从同一工作树构建 Knowledge 批次准入与单次执行命令
	@test -d knowledge/backend/executor/cmd
	$(call build_one_service,knowledge/backend/executor,knowledge-admit,./cmd/knowledge-admit)
	$(call build_one_service,knowledge/backend/executor,knowledge-run-once,./cmd/knowledge-run-once)

build-iam-bootstrap: ## 构建一次性离线 IAM Bootstrap CLI
	$(call build_one_service,system/backend,addp-iam-bootstrap,cmd/iam-bootstrap/main.go)

build-iam-recovery: ## 构建离线 IAM 三员凭据恢复 CLI
	$(call build_one_service,system/backend,addp-iam-recovery,cmd/iam-recovery/main.go)

build-audit-archive: ## 构建独立域审计归档采集和只读核验 CLI
	$(call build_one_service,system/backend,addp-audit-archive,cmd/audit-archive/main.go)

build-iam-migration-repair: ## 构建精确状态校验的 IAM 定向迁移恢复 CLI
	$(call build_one_service,system/backend,addp-iam-migration-repair,cmd/iam-migration-repair/main.go)

.PHONY: dev-doctor test-dev-environment
dev-doctor: ## 只读诊断新机器 Node/npm 的版本与实际路径，不安装或启停服务
	@bash scripts/dev/doctor.sh

test-dev-environment: ## 验证新机器 Node/npm 诊断、无副作用边界和文档/CI 登记
	@python3 scripts/test/dev-environment_test.py

.PHONY: test-dev-platform-database
test-dev-platform-database: ## 用独占 PostgreSQL 验证开发启动的数据库准备与历史恢复边界
	@bash scripts/test/dev-platform-database-gate.sh

dev-start: ## 开发模式启动所有服务（按正确顺序）
	@bash scripts/dev/start.sh

dev-restart: ## 重启开发环境；参数使用 ARGS="-<模块名>"
	@bash scripts/dev/restart.sh $(ARGS)

dev-stop: ## 停止所有开发模式服务
	@bash scripts/dev/stop.sh

build: ## 编译全部正式 Go 服务与 Worker；附加参数使用 BUILD_ARGS="..."
	@bash scripts/build/compile.sh $(BUILD_ARGS)

.PHONY: package-monolith-site
package-monolith-site: package-monolith ## 组合独占站点首次安装与同版本回切所需的离线镜像及工具
	@python3 monolith/deployment.py package

.PHONY: package-monolith-release
package-monolith-release: package-monolith-site ## 生成含核心站点、扩展和统一入口的正式单体发行包
	@python3 monolith/deployment.py release

.PHONY: package-monolith
package-monolith: ## 将已编译的本机架构 Linux 单体打包为独立的离线运行包
	@set -eu; \
	arch=$$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/'); \
	test -s "dist/release-linux-$$arch/monolith" || { echo 'Run make build BUILD_ARGS="--services monolith" first' >&2; exit 1; }; \
	tmp=$$(mktemp -d dist/.monolith.XXXXXXXX); trap 'rm -rf "$$tmp"' EXIT; \
	docker build --platform "linux/$$arch" --network none --iidfile "$$tmp/id" -f monolith/Dockerfile.prebuilt .; \
	id=$$(cat "$$tmp/id"); tag="addp-monolith:$${id#sha256:}"; \
	docker image tag "$$id" "$$tag"; \
	docker compose --env-file /dev/null -f docker-compose.yml config --no-interpolate --no-env-resolution --format json > "$$tmp/template"; \
	docker run --rm --network none -i "$$id" compose "$$tag" < "$$tmp/template" > "$$tmp/compose.json"; \
	docker image save -o "$$tmp/image.tar" "$$tag"; \
	(cd "$$tmp" && shasum -a 256 compose.json image.tar > SHA256SUMS); \
	tar -czf "$$tmp/package.tgz" -C "$$tmp" SHA256SUMS compose.json image.tar; \
	dest="dist/addp-monolith-linux-$$arch.tgz"; mv "$$tmp/package.tgz" "$$dest"; echo "$$dest"

build-images: ## 构建全部正式 ADDP 镜像；附加参数使用 IMAGE_BUILD_ARGS="..."
	@bash scripts/build/build-images.sh $(IMAGE_BUILD_ARGS)

select-image-services: ## 输出当前差异影响的 CI 镜像服务列表
	@python3 scripts/ci/select-image-services.py --repository "$(CURDIR)"

.PHONY: prepare-cli-release check-cli-release
prepare-cli-release: ## 一致更新 CLI 版本事实（需 RELEASE_VERSION=X.Y.Z；不提交、不打 Tag）
	@test -n "$(RELEASE_VERSION)" || (echo "RELEASE_VERSION is required" >&2; exit 2)
	@python3 scripts/ci/update-cli-version.py --repository "$(CURDIR)" --version "$(RELEASE_VERSION)"

check-cli-release: ## 创建 Tag 前校验 CLI 版本、main HEAD 和 Platform CI（需 RELEASE_TAG=v<version>）
	@test -n "$(RELEASE_TAG)" || (echo "RELEASE_TAG is required" >&2; exit 2)
	@git fetch origin main --tags
	@python3 scripts/ci/check-release-eligibility.py --repository "$(CURDIR)" --pre-tag --tag "$(RELEASE_TAG)" --sha "$$(git rev-parse HEAD)"

# ===== 基础设施脚本入口 =====
infra-up: ## 启动系统库基础设施（带端口预检与健康检查）
	@bash scripts/infra/up.sh

infra-down: ## 停止系统库基础设施（保留数据卷；删除数据卷需交互确认）
	@bash scripts/infra/down.sh $(ARGS)

infra-restart: ## 重启系统库基础设施（先停再启）
	@bash scripts/infra/down.sh || true
	@bash scripts/infra/up.sh

infra-status: ## 查看系统库基础设施状态与健康
	@bash scripts/infra/status.sh

INFRA_BACKUP_PYTHON ?= python3

infra-backup: ## 只读备份本地 ADDP Infra；需 BACKUP_ROOT=/绝对路径
	@test -n "$(BACKUP_ROOT)" || (echo "BACKUP_ROOT is required" >&2; exit 2)
	@"$(INFRA_BACKUP_PYTHON)" scripts/infra/backup.py create --output-root "$(BACKUP_ROOT)" $(if $(MEILISEARCH_DUMP),--meilisearch-dump "$(MEILISEARCH_DUMP)") $(if $(MEILISEARCH_DUMP_TASK),--meilisearch-dump-task "$(MEILISEARCH_DUMP_TASK)") $(if $(BACKUP_MYSQL_CONTAINER),--mysql-container "$(BACKUP_MYSQL_CONTAINER)") $(if $(BACKUP_MYSQL_SCHEMAS),--mysql-schemas "$(BACKUP_MYSQL_SCHEMAS)") $(if $(BACKUP_RUSTFS_BUCKETS),--rustfs-buckets "$(BACKUP_RUSTFS_BUCKETS)")

infra-restore-drill: ## 从私有备份演练恢复；需 BACKUP_DIR=/绝对路径
	@test -n "$(BACKUP_DIR)" || (echo "BACKUP_DIR is required" >&2; exit 2)
	@"$(INFRA_BACKUP_PYTHON)" scripts/infra/backup.py drill --backup-dir "$(BACKUP_DIR)" $(if $(MEILISEARCH_RESTORE_IMAGE),--meilisearch-restore-image "$(MEILISEARCH_RESTORE_IMAGE)") $(if $(filter 1,$(MEILISEARCH_ACCEPT_CONTENT_DRIFT)),--accept-meilisearch-content-drift) $(if $(RESTORE_MYSQL_CONTAINER),--mysql-target "$(RESTORE_MYSQL_CONTAINER)") $(if $(RESTORE_RUSTFS_CONTAINER),--rustfs-target "$(RESTORE_RUSTFS_CONTAINER)")

infra-cloud-backup: ## 备份并隔离演练后加密到本地网盘监视目录；需 BACKUP_ROOT、EXPORT_ROOT、PRIVATE_ROOT
	@test -n "$(BACKUP_ROOT)" -a -n "$(EXPORT_ROOT)" -a -n "$(PRIVATE_ROOT)" || (echo "BACKUP_ROOT, EXPORT_ROOT and PRIVATE_ROOT are required" >&2; exit 2)
	@python3 scripts/infra/backup-to-netdisk.py daily --backup-root "$(BACKUP_ROOT)" --export-root "$(EXPORT_ROOT)" --private-root "$(PRIVATE_ROOT)"

ports-validate: ## 校验 System/Business 端口分配是否符合策略
	@bash scripts/utils/ports-validate.sh

.PHONY: test-agent-postgres
.PHONY: test-agent-platform-database
test-agent-platform-database: ## 在独占 PG 与 MySQL 核对 Agent 和 Copilot 部署、启动与业务读写
	@bash scripts/test/agent-platform-database-gate.sh

test-agent-postgres: ## 验证 Agent 版本化迁移、会话版本与租户隔离，测试事务退出回滚
	@bash scripts/test/agent-postgres-gate.sh

test-agent-eval: ## 运行 Agent 统一离线评测门禁
	@bash scripts/test/agent-evaluation-gate.sh offline

.PHONY: test-agent-model
test-agent-model: ## 显式运行真实模型回归；工具事实受控，不创建或运行业务任务
	@bash scripts/test/agent-evaluation-gate.sh model

# T5 owner 内部目标；公共入口统一由 test-release 分发。
test-agent-eval-release:
	@bash scripts/test/agent-evaluation-gate.sh release

COMMON_PYTHON ?= common-python/.venv/bin/python
test-common-python: ## 运行 common-python 全量测试
	@cd common-python && $(abspath $(COMMON_PYTHON)) -m pytest -q

POINTCLOUD_WORKFLOW_PYTHON ?= engines/pointcloud-workflow/.venv/bin/python
POINTCLOUD_NATIVE_PYTHON ?= engines/pointcloud-workflow/venv/bin/python
test-pointcloud-workflow: ## 运行 PointCloud HTTP/算子确定性测试
	@cd engines/pointcloud-workflow && $(abspath $(POINTCLOUD_WORKFLOW_PYTHON)) -m pytest -q tests

test-pointcloud-native: ## 验证独立 PDAL 原生环境与五种格式真实 COPC 转换
	@ROOT_DIR="$(CURDIR)" POINTCLOUD_NATIVE_PYTHON="$(abspath $(POINTCLOUD_NATIVE_PYTHON))" bash -c 'set -e; source scripts/dev/pointcloud-workflow.sh; prefix=$$(dirname "$$(dirname "$$POINTCLOUD_NATIVE_PYTHON")"); addp_pointcloud_native_environment "$$prefix"; "$$POINTCLOUD_NATIVE_PYTHON" engines/pointcloud-workflow/native_check.py "$$prefix"; cd engines/pointcloud-workflow; exec "$$POINTCLOUD_NATIVE_PYTHON" -m pytest -q native_tests'

DOCUMENT_WORKFLOW_PYTHON ?= engines/document-workflow/.venv/bin/python
test-document-workflow: ## 运行 Document Workflow Engine 确定性测试
	@cd engines/document-workflow && $(abspath $(DOCUMENT_WORKFLOW_PYTHON)) -m pytest -q tests

DOCUMENT_NATIVE_PYTHON ?= engines/document-workflow/venv/bin/python
.PHONY: test-document-native
test-document-native: ## 使用已准备的私有 LibreOffice 与中文字体验证三页 PDF 转换
	@ROOT_DIR="$(CURDIR)" DOCUMENT_NATIVE_PYTHON="$(abspath $(DOCUMENT_NATIVE_PYTHON))" bash -c 'set -e; source scripts/dev/document-workflow.sh; addp_document_native_environment; "$$DOCUMENT_NATIVE_PYTHON" engines/document-workflow/native_setup.py check "$$ROOT_DIR/.dev-state/document-native"; cd engines/document-workflow; exec "$$DOCUMENT_NATIVE_PYTHON" -m unittest discover -s native_tests -p "test_*.py" -v'

JUPYTER_PYTHON ?= engines/jupyter/venv/bin/python
.PHONY: test-jupyter
test-jupyter: ## 验证 Notebook Runtime 身份、内容摘要与隔离会话
	@bash -c 'source scripts/dev/jupyter-env.sh; jupyter_runtime_imports_available "$$1"' _ "$(abspath $(JUPYTER_PYTHON))"
	@cd engines/jupyter && $(abspath $(JUPYTER_PYTHON)) -m unittest discover -p 'test_*.py'

MATH_WORKFLOW_PYTHON ?= engines/math-workflow/venv/bin/python
.PHONY: test-jupyter-container
test-jupyter-container: ## 在本次构建的镜像中验证交互与批量 Kernel 的运行身份和隔离
	@bash scripts/test/jupyter-isolation.sh

.PHONY: test-math-workflow
test-math-workflow: ## 运行 Math Workflow 算子、公共 DAG 执行与进程内 API 测试
	@cd engines/math-workflow && $(abspath $(MATH_WORKFLOW_PYTHON)) -m pytest -q tests

MODEL3D_WORKFLOW_PYTHON ?= engines/model3d-workflow/.venv/bin/python
.PHONY: test-supermap-workflow
test-supermap-workflow: ## 运行不加载厂商 SDK 的 SuperMap 协议、算子目录和资源主机测试
	@python3 -m unittest scripts/test/supermap-sgm-gate_test.py
	@set -eu; work_dir=$$(mktemp -d "$${TMPDIR:-/tmp}/addp-supermap-unit.XXXXXX"); \
		trap 'rm -rf "$$work_dir"' EXIT; \
		cmake -S engines/supermap-workflow -B "$$work_dir" -DSUPERMAP_SDK_ROOT= -DBUILD_TESTING=ON; \
		cmake --build "$$work_dir" --parallel; \
		ctest --test-dir "$$work_dir" --output-on-failure

.PHONY: test-engines-supermap-sgm
test-engines-supermap-sgm: ## 人工运行私有 SDK、独立 MinIO 和双 Runtime 的本机 SGM T2
	@bash scripts/test/engines-supermap-sgm-gate.sh

.PHONY: test-manager-sgm-local
test-manager-sgm-local: ## 人工运行本机隔离 ARM64 SGM 页面验收（非正式 T4）
	@python3 scripts/test/manager-sgm-local-gate.py $(SGM_LOCAL_ARGS)

.PHONY: test-manager-sgm-local-runner
test-manager-sgm-local-runner: test-online-go-fixture-unit ## 验证 SGM 本机隔离准入、Compose 所有权及清理契约
	@node --check --input-type=module < console/frontend/e2e/online/manager-sgm-local.spec.js
	@python3 -m unittest scripts/test/manager-sgm-local-gate_test.py

.PHONY: test-model3d-workflow
test-model3d-workflow: ## 运行 Model3D Runtime 格式边界和 GLB 发布校验测试
	@$(abspath $(MODEL3D_WORKFLOW_PYTHON)) engines/model3d-workflow/skp_dependency.py verify
	@cd engines/model3d-workflow && $(abspath $(MODEL3D_WORKFLOW_PYTHON)) -m pytest -q tests

SPARK_WORKFLOW_PYTHON ?= engines/spark-workflow/venv/bin/python
.PHONY: test-spark-workflow
test-spark-workflow: ## 运行 Spark Workflow 元数据、租户身份和存储适配确定性测试
	@cd engines/spark-workflow && PYTHONPATH="$(CURDIR)/common-python" $(abspath $(SPARK_WORKFLOW_PYTHON)) -m unittest discover -s . -p 'test_*.py' -v

.PHONY: test-common-spark-table
test-common-spark-table: ## 使用独占 MySQL/Doris 与真实 Spark Worker 验证暂存发布
	@bash scripts/test/common-spark-table-gate.sh

.PHONY: test-common-spark-federation
test-common-spark-federation: ## 独占 PG/MySQL 与真实 Spark Worker 联邦查询技术准入
	@bash scripts/test/common-spark-federation-gate.sh

RASTER_MOSAIC_RUNTIME_PYTHON ?= manager/raster-mosaic-runtime/venv/bin/python
.PHONY: test-raster-mosaic-runtime
test-raster-mosaic-runtime: ## 运行 Manager 栅格镶嵌单测及真实 GDAL/COG 验证
	@ROOT_DIR="$(CURDIR)" RASTER_MOSAIC_RUNTIME_PYTHON="$(abspath $(RASTER_MOSAIC_RUNTIME_PYTHON))" bash -c 'source scripts/dev/gdal-env.sh; addp_gdal_native_environment || exit 1; export ADDP_GDAL_VERSION=$$(gdal-config --version); cd manager/raster-mosaic-runtime; exec "$$RASTER_MOSAIC_RUNTIME_PYTHON" -m unittest -v test_runtime_units test_native_gdal'

AI_WORKFLOW_PYTHON ?= engines/ai-workflow/venv/bin/python
.PHONY: test-ai-workflow
test-ai-workflow: ## 校验 AI 工作流协议、分块推理和分类栅格发布
	@bash -ec 'source scripts/dev/gdal-env.sh; addp_gdal_native_environment; cd engines/ai-workflow; PYTHONPATH="$(CURDIR)/common-python:$(CURDIR)/engines/docs" exec "$(abspath $(AI_WORKFLOW_PYTHON))" -m pytest -q tests'

GEOPYTHON_WORKFLOW_PYTHON ?= engines/geopython-workflow/venv/bin/python
.PHONY: test-geopython-workflow
test-geopython-workflow: ## 运行 GeoPython GDAL 确定性回归测试
	@ROOT_DIR="$(CURDIR)" GEOPYTHON_WORKFLOW_PYTHON="$(abspath $(GEOPYTHON_WORKFLOW_PYTHON))" bash -c 'source scripts/dev/geopython-workflow.sh; addp_geopython_native_environment || exit 1; cd engines/geopython-workflow; PYTHONPATH="$(CURDIR)/common-python" exec "$$GEOPYTHON_WORKFLOW_PYTHON" -m pytest -q -n 4 --dist worksteal --max-worker-restart 0 test_orc_table.py test_feather_table.py test_online_feather_fixture.py test_online_avro_fixture.py test_netcdf.py test_grib.py test_online_grib_fixture.py test_gdal_vector_dataset.py test_raster_compute.py test_raster_vector_zonal_frequency.py test_raster_sample_lines.py test_online_vector_zonal_class_frequency_fixture.py test_online_raster_sample_lines_fixture.py test_online_interpolate_idw_fixture.py test_online_interpolate_idw_min_points_fixture.py test_online_interpolate_idw_max_points_fixture.py test_online_interpolate_idw_power_fixture.py test_online_point_density_fixture.py test_online_line_density_fixture.py test_online_line_density_weighted_fixture.py test_online_line_kernel_density_fixture.py test_online_point_kernel_density_fixture.py test_online_point_density_weighted_fixture.py test_online_focal_percentiles_fixture.py test_online_focal_square_seven_fixture.py test_raster_image_export.py test_raster_surfer.py test_raster_envi.py test_online_envi_fixture.py test_online_raster_fixture.py test_online_focal_mode_fixture.py test_online_boundary_clean_fixture.py test_online_thin_fixture.py test_online_fill_depressions_fixture.py test_online_flow_direction_d8_fixture.py test_online_flow_accumulation_d8_fixture.py test_online_flow_accumulation_area_d8_fixture.py test_online_distance_to_stream_d8_fixture.py test_online_hand_d8_fixture.py test_online_curvature_fixture.py test_online_profile_curvature_fixture.py test_online_cut_fill_fixture.py test_online_surface_area_fixture.py test_online_line_of_sight_fixture.py test_online_viewshed_fixture.py test_online_sight_orthogonal_fixture.py test_online_slope_orthogonal_fixture.py test_online_aspect_orthogonal_fixture.py test_online_hillshade_orthogonal_fixture.py test_online_tangential_curvature_fixture.py test_online_plan_curvature_fixture.py test_online_tpi_fixture.py test_online_tri_fixture.py test_online_roughness_fixture.py test_online_twi_fixture.py test_online_spi_fixture.py test_online_sieve_fixture.py test_online_focal_percentile_fixture.py test_online_focal_variety_fixture.py test_online_focal_circle_fixture.py test_online_focal_circle_orthogonal_fixture.py test_online_focal_circle_weighted_fixture.py test_online_boundary_clean_two_rounds_fixture.py test_online_region_group_fixture.py test_online_focal_weighted_mean_fixture.py test_online_focal_weighted_stddev_fixture.py test_online_focal_weighted_sum_fixture.py test_online_proximity_rectangular_fixture.py test_online_proximity_orthogonal_fixture.py test_online_sieve_protected_fixture.py test_online_sieve_area_fixture.py test_online_drainage_basins_d8_fixture.py test_online_flow_length_d8_fixture.py test_online_flow_length_upstream_d8_fixture.py test_online_stream_order_d8_fixture.py test_online_stream_shreve_d8_fixture.py test_online_stream_to_vector_d8_fixture.py test_online_stream_link_d8_fixture.py test_online_flow_accumulation_weighted_d8_fixture.py test_online_watershed_d8_fixture.py test_online_subcatchments_d8_fixture.py test_online_snap_pour_points_fixture.py test_raster_band_recommendation.py test_raster_nibble.py test_online_band_recommendation_fixture.py test_online_statistics_percentile_fixture.py test_online_statistics_percentiles_fixture.py test_online_zonal_percentile_fixture.py test_online_zonal_percentiles_fixture.py test_online_zonal_class_frequency_fixture.py test_online_zonal_weighted_fixture.py test_online_zonal_weighted_stddev_fixture.py test_online_vector_zonal_percentile_fixture.py test_online_vector_zonal_percentiles_fixture.py test_online_sample_points_fixture.py test_online_sample_points_bilinear_fixture.py test_online_vector_zonal_weighted_fixture.py test_online_vector_zonal_weighted_stddev_fixture.py test_online_vector_zonal_area_weighted_fixture.py test_online_vector_zonal_area_weighted_stddev_fixture.py test_online_nibble_fixture.py test_online_nibble_capacity_fixture.py test_online_disk_pressure_fixture.py test_online_pmtiles_fixture.py test_engine.py test_private_execution.py test_private_files.py test_private_file_api.py test_format_plugin_host.py test_multiport.py test_topology_operators.py test_operator_metadata.py test_runtime_registration.py test_io_operators.py test_non_spatial_operators.py test_topology_capacity.py ../docs $(GEOPYTHON_WORKFLOW_TEST_ARGS)'

.PHONY: test-vector-topology-capacity test-vector-topology-capacity-runner
test-vector-topology-capacity: ## 手工 Linux 容量基线，4 CPU/2 GiB/无 swap/每档180秒，不计业务T4
	@python3 -m scripts.test.vector-topology-capacity

test-vector-topology-capacity-runner: test-online-dispatcher-unit test-online-engine-registration-unit test-online-go-fixture-unit ## 验证容量矩阵、资源限制、镶嵌重扫和隔离生命周期，不执行大规模负载
	@python3 -m unittest scripts/test/vector-topology-capacity_test.py scripts/test/raster-workflow-capacity-online_test.py scripts/test/online-raster-capacity-fixture_test.py scripts/test/online-hosted-raster-capacity-gate_test.py scripts.ci.check-online-ci-registration_test.OnlineCIRegistrationTest.test_capacity_requires_full_scene_resource_profile_and_owner_regressions
	@python3 scripts/ci/check-python-ci-registration.py --repository "$(CURDIR)"
	@python3 scripts/ci/check-online-ci-registration.py --repository "$(CURDIR)"

.PHONY: test-knowledge-git-sync-chain
test-knowledge-git-sync-chain: ## 隔离验证 Meta 扫描、Git 来源许可与 Knowledge 后台重建
	@bash scripts/test/knowledge-git-sync-chain.sh

test-knowledge: ## Knowledge 请求授权、文档版本与离线批次事务验证
	@bash scripts/test/knowledge-executor-gate.sh
	@cd knowledge/backend && venv/bin/python -m unittest discover -s tests -v

COPILOT_PYTHON ?= copilot/backend/venv/bin/python
test-copilot: ## 运行 Copilot 后端全量确定性测试
	@if [ -n "$${COPILOT_POSTGRES_TEST_DSN:-}" ]; then bash -c 'source scripts/infra/ports.sh && addp_infra_verify_test_postgres_dsn "$$COPILOT_POSTGRES_TEST_DSN"'; fi
	@cd copilot/backend && $(abspath $(COPILOT_PYTHON)) -m pytest -q tests

test-common-python-cli-release:
	@bash scripts/test/common-python-cli-release-gate.sh

test-opengauss-official-media-release:
	@bash scripts/test/opengauss-official-media-release-gate.sh

test-kingbase-official-media-release:
	@bash scripts/test/kingbase-official-media-release-gate.sh

test-dameng-official-media-release:
	@bash scripts/test/dameng-official-media-release-gate.sh

test-module: check-node-runtime ## 运行指定模块的 T0-T3 门禁；用法：make test-module MODULE=standard
	@python3 scripts/test/module-gate.py --repository "$(CURDIR)" --module "$(MODULE)" $(if $(filter 1,$(GO_ONLY)),--go-only,)

test-changed: ## 根据相对 HEAD 或 BASE_REF 的改动运行受影响 T0-T3 门禁
	@python3 scripts/test/changed-gate.py --repository "$(CURDIR)" $(if $(BASE_REF),--base-ref "$(BASE_REF)",)

local-ci: ## 在专用 macOS checkout 运行辅助 T0-T3 巡检；无拉取全量用 LOCAL_CI_ARGS="--no-fetch --full"
	@bash scripts/test/local-macos-ci.sh $(LOCAL_CI_ARGS)

test-local-ci-runner: ## 运行辅助 macOS 巡检器的确定性测试
	@python3 scripts/test/local-macos-ci_test.py

.PHONY: check-node-runtime test-node-runtime
check-node-runtime: ## 校验当前 Node 与根 .node-version 的稳定主版本一致
	@bash scripts/utils/node-runtime.sh

test-node-runtime: ## 验证 Node 版本策略及副作用前拒绝边界（不启动服务）
	@python3 scripts/test/node-runtime_test.py

test-node-dependencies: ## 校验开发生命周期不会改写已锁定的 Node 依赖
	@bash scripts/test/node-dependencies_test.sh

test-infra-postgresql-init: ## 校验本地 PostgreSQL 保留测试库及扩展的幂等初始化
	@python3 scripts/infra/init-postgresql_test.py

.PHONY: test-deployment-discovery
test-deployment-discovery: ## 校验 Infra/Business 只读部署发现与原子发布（不启动容器）
	@python3 scripts/test/business-deployments_test.py
	@python3 scripts/test/container-proofs_test.py
	@bash -n scripts/infra/up.sh scripts/infra/down.sh scripts/dev/start.sh business/scripts/start.sh business/scripts/stop.sh

COMMON_ICEBERG_REST_TEST_ARGS ?=
.PHONY: test-common-iceberg-rest
test-common-iceberg-rest: ## 独占 Polaris REST Catalog 与 MinIO 的持久化协议验证
	@bash scripts/test/common-iceberg-rest-gate.sh $(COMMON_ICEBERG_REST_TEST_ARGS)

.PHONY: test-common-rustfs test-common-rustfs-unit
test-common-rustfs-unit: ## RustFS 连接、部署与独立插件契约
	@bash -n business/scripts/rustfs.sh scripts/test/common-rustfs-gate.sh
	@python3 -m unittest scripts/test/business-rustfs_test.py
	@cd common && GOWORK=off go test ./engine/plugins/objectstore ./engine/plugins/s3 ./engine/plugins/rustfs

test-common-rustfs: ## 独占 RustFS 验证对象 Provider、持久化及 Meta/Manager 消费
	@bash scripts/test/common-rustfs-gate.sh $(COMMON_RUSTFS_TEST_ARGS)

.PHONY: test-business-readme
test-business-readme: ## 校验 Business 说明文档中的标准服务命令
	@grep -Fq 'bash scripts/start.sh -kingbase' business/README.md

test-business-config: test-business-readme ## 校验 Business Compose 和服务管理脚本（不启动容器）
	@bash -n business/scripts/k3s-kingbase-trial.sh
	@python3 scripts/test/k3s-kingbase-trial_test.py
	@$(MAKE) test-common-rustfs-unit
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --format json | python3 -c 'import json,sys; s=json.load(sys.stdin)["services"]["spark-master"]; assert {p["target"] for p in s["ports"]} == {7077,8080}; assert "start-master.sh" in str(s["command"]); assert "thrift" not in str(s["command"]).lower(); assert "init-test-data" not in str(s["command"])'
	@test ! -e business/spark/init-test-data.sh
	@$(MAKE) test-deployment-discovery
	@$(MAKE) test-common-ftp-unit
	@$(MAKE) test-common-starrocks-unit
	@bash -n business/starrocks/entrypoint.sh business/scripts/starrocks.sh
	@python3 -m unittest scripts/test/business-starrocks_test.py
	@bash -n business/gaussdb/entrypoint.sh business/scripts/gaussdb.sh
	@python3 scripts/test/business-gaussdb_test.py
	@bash business/scripts/start.sh --help | grep -Fq -- '-gaussdb'
	@! bash business/scripts/start.sh -gaussdb -postgres >/dev/null 2>&1
	@! bash business/scripts/stop.sh -gaussdb -postgres >/dev/null 2>&1
	@bash business/scripts/start.sh --help | grep -Fq -- '-falkordb'
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --format json | python3 -c 'import json,sys; s=json.load(sys.stdin)["services"]["falkordb"]; assert s["container_name"] == "business-falkordb"; assert s["ports"][0]["host_ip"] == "127.0.0.1"; assert "v4.20.6@sha256:" in s["image"]; assert s["volumes"][0]["source"] == "falkordb_data"; assert "INFRA_FALKORDB" not in str(s); assert "test -n" in s["command"][0]; assert "--requirepass" in s["command"][0]; assert "GRAPH.CONFIG" in str(s["healthcheck"])'
	@bash -n business/highgo/entrypoint.sh business/highgo/init/01-business.sh business/scripts/highgo.sh
	@python3 scripts/test/business-highgo_test.py
	@bash business/scripts/start.sh --help | grep -Fq -- '-highgo'
	@! bash business/scripts/start.sh -highgo -postgres >/dev/null 2>&1
	@! bash business/scripts/stop.sh -highgo -postgres >/dev/null 2>&1
	@bash -n business/hdfs/start.sh scripts/test/common-hdfs-gate.sh
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --format json | python3 -c 'import json,sys; services=json.load(sys.stdin)["services"]; nn=services["hdfs-namenode"]; dn=services["hdfs-datanode"]; assert "@sha256:" in nn["image"] and nn["image"] == dn["image"]; assert all(p["host_ip"] == "127.0.0.1" for s in (nn,dn) for p in s["ports"]); assert all(s["environment"]["HDFS_DATANODE_HOST"] == "host.docker.internal" for s in (nn,dn)); assert all(str(p["target"]) == p["published"] for p in dn["ports"]); assert nn["volumes"][1]["source"] != dn["volumes"][1]["source"]'
	@! rg -q 'HDFS_SHARED_HOST|ipconfig getifaddr|ip route get' business/docker-compose.yml business/scripts/start.sh business/.env.example
	@sh -n business/redis/start.sh business/redis/init.sh scripts/infra/redis-authentication.sh
	@bash -n scripts/test/business-redis-gate.sh scripts/test/common-redis-gate.sh scripts/test/redis-owned-fixture.sh scripts/test/common-redis-contract.sh
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --format json | python3 -c 'import json,sys; s=json.load(sys.stdin)["services"]["redis"]; assert s["ports"][0]["host_ip"] == "127.0.0.1"; assert "@sha256:" in s["image"]; assert "redis_data" == s["volumes"][0]["source"]'
	@bash -n business/scripts/start.sh business/scripts/stop.sh business/scripts/restart.sh business/scripts/ports.sh scripts/test/common-elasticsearch-gate.sh
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --services | grep -Fxq elasticsearch
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --format json | python3 -c 'import json,sys; s=json.load(sys.stdin)["services"]["elasticsearch"]; assert s["environment"]["xpack.security.enabled"] == "true"; assert s["ports"][0]["host_ip"] == "127.0.0.1"; assert "@sha256:" in s["image"]'
	@bash -n scripts/utils/register-business.sh scripts/infra/status.sh scripts/test/certify-infra-kafka.sh scripts/test/certify-infra-kafka-ha.sh
	@! rg -q '^BUSINESS_(PG|MINIO|ORACLE)_' .env.example
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --quiet
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --services | grep -Fxq oceanbase
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --images | grep -Fxq oceanbase/oceanbase-ce:4.4.2-lts
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --format json | python3 -c 'import json, sys; assert json.load(sys.stdin)["services"]["oceanbase"]["tmpfs"] == ["/root/ob/observer/run:mode=0755"]'
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --services | grep -Fxq tidb-pd
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --services | grep -Fxq tidb-tikv
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --services | grep -Fxq tidb
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --images | grep -Fxq pingcap/pd:v8.5.8@sha256:424e896800e42e1b7eb585b604c8daa3454110d0f0df5ab41f7c5f49164d3aef
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --images | grep -Fxq pingcap/tikv:v8.5.8@sha256:ab84580b6795868940231aa778a34b082d19e4417e6d66f755c609bebdbbfd69
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --format json | python3 -c 'import json, sys; nofile = json.load(sys.stdin)["services"]["tidb-tikv"]["ulimits"]["nofile"]; assert nofile == {"soft": 1000000, "hard": 1000000}'
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --images | grep -Fxq pingcap/tidb:v8.5.8@sha256:df168c764bf2dfdb166dc37a5c3b0e210d29d5f3ab2d33317fd0fdf7b32037f5
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --services | grep -Fxq opengauss
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config --images | grep -Fxq opengauss:6.0.6
	@! docker compose --env-file /dev/null -f business/docker-compose.yml config --services | grep -Fxq kingbase
	@docker compose --env-file /dev/null -f business/docker-compose.yml --profile kingbase config --services | grep -Fxq kingbase
	@docker compose --env-file /dev/null -f business/docker-compose.yml --profile kingbase config --images | grep -Fxq addp/kingbase:v009r001c010b0004
	@docker compose --env-file /dev/null -f business/docker-compose.yml --profile kingbase config --format json | python3 -c 'import json, sys; service = json.load(sys.stdin)["services"]["kingbase"]; assert service["container_name"] == "business-kingbase"; assert service["profiles"] == ["kingbase"]; assert "platform" not in service; assert service["environment"] == {"DB_MODE": "pg", "DB_PASSWORD": "", "DB_USER": "system"}; assert service["ports"] == [{"mode": "ingress", "host_ip": "127.0.0.1", "target": 54321, "published": "5436", "protocol": "tcp"}]; assert "volumes" not in service; assert service["labels"] == {"com.addp.business-fixture": "kingbase"}'
	@! docker compose --env-file /dev/null -f business/docker-compose.yml config --services | grep -Fxq dameng
	@docker compose --env-file /dev/null -f business/docker-compose.yml --profile dameng config --services | grep -Fxq dameng
	@docker compose --env-file /dev/null -f business/docker-compose.yml --profile dameng config --images | grep -Fxq addp/dameng:dm8-20260708-arm64
	@docker compose --env-file /dev/null -f business/docker-compose.yml --profile dameng config --format json | python3 -c 'import json, sys; service = json.load(sys.stdin)["services"]["dameng"]; assert service["container_name"] == "business-dameng"; assert service["profiles"] == ["dameng"]; assert service["platform"] == "linux/arm64"; assert service["ports"] == [{"mode": "ingress", "host_ip": "127.0.0.1", "target": 5236, "published": "5236", "protocol": "tcp"}]; assert "volumes" not in service; assert service["labels"] == {"com.addp.business-fixture": "dameng"}'
	@docker compose --env-file business/.env.example -f business/docker-compose.yml config | grep -Fq '/root/boot/init.d/01-addp-business.sql'
	@test -f business/oceanbase/init.sql
	@test -f business/tidb/init.sql
	@test -f business/opengauss/init.sql
	@test -f business/kingbase/init.sql
	@test -f business/dameng/init.sql
	@grep -Fq "TABLE_NAME = 'ADDP_ENGINE_PROBE'" business/dameng/init.sql
	@grep -Fq 'TIMESTAMP '\''2026-09-13 08:00:00.000003'\''' business/dameng/init.sql
	@grep -Fq 'SET NAMES utf8mb4;' business/oceanbase/init.sql
	@grep -Fq 'CREATE TABLE IF NOT EXISTS addp_engine_probe' business/tidb/init.sql
	@grep -Fq 'docker run --rm -i --network business_business-network' business/scripts/start.sh
	@grep -Fq 'CREATE TABLE IF NOT EXISTS addp_engine_probe' business/opengauss/init.sql
	@grep -Fq 'CREATE TABLE IF NOT EXISTS addp_engine_probe' business/kingbase/init.sql
	@grep -Fq 'FROM pg_database' business/scripts/kingbase.sh
	@! grep -Fq 'sys_database' business/scripts/kingbase.sh
	@grep -Fq 'compose create "$$COMPOSE_SERVICE"' business/scripts/kingbase.sh
	@grep -Fq 'compose start "$$COMPOSE_SERVICE"' business/scripts/kingbase.sh
	@grep -Fq 'compose rm --stop --force "$$COMPOSE_SERVICE"' business/scripts/kingbase.sh
	@grep -Fq 'com.docker.compose.project' business/scripts/kingbase.sh
	@! grep -Eq '(^|[[:space:]])docker create([[:space:]]|$$)' business/scripts/kingbase.sh
	@grep -Fq 'exec bash "$$SCRIPT_DIR/kingbase.sh" start' business/scripts/start.sh
	@grep -Fq 'exec bash "$$SCRIPT_DIR/kingbase.sh" stop' business/scripts/stop.sh
	@grep -Fq 'exec bash "$$SCRIPT_DIR/dameng.sh" start' business/scripts/start.sh
	@grep -Fq 'exec bash "$$SCRIPT_DIR/dameng.sh" stop' business/scripts/stop.sh
	@grep -Fq 'd6871147cd4a04e1595d9dedf9d05245c55b17bff2ae738dded37fe568df9824' scripts/lib/dameng-official-media.sh
	@grep -Fq '2a8a4844527e901718a88b4c747d7fd44460bcb2a862956bba98146760b8423e' scripts/lib/dameng-official-media.sh
	@grep -Fq 'V009R001C010B0004' scripts/lib/kingbase-official-media.sh
	@grep -Fq '16a436608cc204349e510cb136b8fc1fcbdf6874aee7b204cdac20a3522282da' scripts/lib/kingbase-official-media.sh
	@grep -Fq '3d08f5a99f5659723c34315b71d49f783847cba19c7a0c61c2628bf9f131c8ee' scripts/lib/kingbase-official-media.sh
	@grep -Fq 'openGauss-Docker-6.0.6-x86_64.tar' scripts/lib/opengauss-official-media.sh
	@grep -Fq 'openGauss-Docker-6.0.6-aarch64.tar' scripts/lib/opengauss-official-media.sh
	@grep -Fq '00ad2206ac93cf28c7702cd624b7c59dc1a146f9dca1f81ed19eeac430416c0b' scripts/lib/opengauss-official-media.sh
	@grep -Fq 'opengauss_official_container_ready business-opengauss opengauss_gsql' business/scripts/start.sh
	@test "$$(grep -c -- '--default-character-set=utf8mb4' business/scripts/start.sh)" -ge 4
	@bash -n business/scripts/start.sh business/scripts/ports.sh business/scripts/stop.sh business/scripts/restart.sh business/scripts/kingbase.sh business/scripts/dameng.sh scripts/utils/register-business.sh scripts/lib/opengauss-official-media.sh scripts/lib/kingbase-official-media.sh scripts/lib/dameng-official-media.sh scripts/test/business-port-resolution.sh scripts/test/common-kingbase-gate.sh scripts/test/common-dameng-gate.sh scripts/test/kingbase-official-media-release-gate.sh scripts/test/dameng-official-media-release-gate.sh
	@bash scripts/test/business-port-resolution.sh
	@bash business/scripts/start.sh --help | grep -Fq -- '-oceanbase'
	@bash business/scripts/start.sh --help | grep -Fq -- '-tidb'
	@bash business/scripts/start.sh --help | grep -Fq -- '-opengauss'
	@bash business/scripts/start.sh --help | grep -Fq -- '-kingbase'
	@! bash business/scripts/start.sh -kingbase -postgres >/dev/null 2>&1
	@bash business/scripts/start.sh --help | grep -Fq -- '-dameng'
	@! bash business/scripts/start.sh -dameng -postgres >/dev/null 2>&1
	@bash business/scripts/stop.sh --help | grep -Fq -- '-oceanbase'
	@bash business/scripts/stop.sh --help | grep -Fq -- '-opengauss'
	@bash business/scripts/stop.sh --help | grep -Fq -- '-kingbase'
	@! bash business/scripts/stop.sh -kingbase -postgres >/dev/null 2>&1
	@bash business/scripts/stop.sh --help | grep -Fq -- '-dameng'
	@! bash business/scripts/stop.sh -dameng -postgres >/dev/null 2>&1
	@bash business/scripts/restart.sh --help | grep -Fq -- '-kingbase'
	@! bash business/scripts/restart.sh -kingbase -postgres >/dev/null 2>&1
	@bash business/scripts/restart.sh --help | grep -Fq -- '-dameng'
	@! bash business/scripts/restart.sh -dameng -postgres >/dev/null 2>&1
	@bash business/scripts/kingbase.sh --help | grep -Fq -- 'start|stop|status'
	@bash business/scripts/dameng.sh --help | grep -Fq -- 'start|stop|status'
	@python3 -m unittest scripts/test/dameng-official-media-release-gate_test.py
	@python3 -m unittest scripts/test/common-doris-decimal-gate_test.py scripts/test/common-oracle-decimal-gate_test.py
	@python3 -m unittest scripts/test/common-spark-table-gate_test.py
	@python3 -m unittest business/doris/init_test.py

test-integration: ## 严格串行运行所有本地可执行的 disposable 基础设施集成门禁
	@$(MAKE) test-common-rustfs
	@$(MAKE) test-common-iceberg-rest
	@$(MAKE) test-agent-postgres
	@$(MAKE) test-agent-platform-database
	@$(MAKE) test-business-redis
	@$(MAKE) test-common-redis
	@$(MAKE) test-common-redis-core
	@$(MAKE) test-monitor-redis-source
	@$(MAKE) test-monitor-minio-observation
	@$(MAKE) test-common-postgres
	@$(MAKE) test-monitor-postgres
	@$(MAKE) test-orchestrator-postgres
	@$(MAKE) test-common-mysql-data-protection
	@$(MAKE) test-model-mysql
	@$(MAKE) test-common-oceanbase
	@$(MAKE) test-common-tidb
	@$(MAKE) test-common-elasticsearch
	@$(MAKE) test-common-neo4j
	@$(MAKE) test-common-falkordb
	@$(MAKE) test-common-hdfs
	@$(MAKE) test-common-spark-federation
	@$(MAKE) test-engines-duckdb-postgres-scanner
	@$(MAKE) test-manager-postgres
	@$(MAKE) test-manager-mongodb-security
	@$(MAKE) test-system-iam-postgres
	@$(MAKE) test-system-cleanup
	@$(MAKE) test-system-runtime-log
	@$(MAKE) test-system-infra-configuration
	@$(MAKE) test-monitor-metrics
	@$(MAKE) test-monitor-traces
	@$(MAKE) test-asset-postgres
	@$(MAKE) test-meta-postgres
	@$(MAKE) test-catalog-postgres
	@$(MAKE) test-develop-postgres
	@$(MAKE) test-inference-postgres
	@$(MAKE) test-model-postgres
	@$(MAKE) test-quality-postgres
	@$(MAKE) test-security-postgres
	@$(MAKE) test-service-postgres
	@$(MAKE) test-standard-postgres
	@$(MAKE) test-ontology-postgres
	@$(MAKE) test-ontology-falkor
	@$(MAKE) test-transfer-postgres
	@$(MAKE) test-workbench-postgres

test-integration-hosted: test-integration ## 严格串行追加 hosted-only disposable 基础设施门禁
	@$(MAKE) test-common-apache-kafka
	@$(MAKE) test-common-spark-table
	@$(MAKE) test-common-opengauss
	@$(MAKE) test-common-oracle-decimal
	@$(MAKE) test-common-doris-decimal
	@$(MAKE) test-common-clickhouse-decimal
	@$(MAKE) test-common-gaussdb
	@$(MAKE) test-common-ftp
	@$(MAKE) test-common-starrocks
	@$(MAKE) test-common-nfs-publication
	@$(MAKE) test-system-audit-archive

test-integration-owner-managed: ## 仅在满足各产品许可及平台要求的 owner 受控主机人工串行运行门禁
	@$(MAKE) test-common-kingbase
	@$(MAKE) test-engines-supermap-sgm

.PHONY: test-orchestrator-postgres
test-orchestrator-postgres: ## 使用隔离 PostgreSQL 验证 Orchestrator 领取、调度事务及失联收敛
	@bash scripts/test/orchestrator-postgres-gate.sh

.PHONY: test-monitor-postgres
test-monitor-postgres: ## 使用隔离 PostgreSQL 验证 Monitor 读取隔离、执行聚合及通知链路
	@bash scripts/test/monitor-postgres-gate.sh $(MONITOR_POSTGRES_TEST_ARGS)

test-common-postgres: ## 使用一次性 PostgreSQL 数据库运行 Common Engine Provider、execution store 与保护投影存储集成门禁
	@bash scripts/test/common-postgres-gate.sh $(COMMON_POSTGRES_TEST_ARGS)

test-common-mysql-data-protection: ## 使用一次性 MySQL database 验证 Provider 与四个 Owner 的数据保护契约
	@bash scripts/test/common-mysql-data-protection-gate.sh $(COMMON_MYSQL_TEST_ARGS)

.PHONY: test-model-mysql
test-model-mysql: ## 使用一次性 MySQL database 验证数据库无关指标逻辑及 Provider 查询
	@bash scripts/test/model-mysql-gate.sh

test-common-oceanbase: ## 使用一次性 OceanBase database 验证 Engine Provider 契约
	@bash scripts/test/common-oceanbase-gate.sh

test-common-oceanbase-cluster: ## 在专用 Runner 的三节点 OceanBase 实库验证 Common/Meta 并发扫描
	@bash scripts/test/common-oceanbase-cluster-gate.sh

.PHONY: test-platform-oceanbase-cluster test-platform-oceanbase-cluster-runner test-platform-oceanbase-local-vm-runner
test-platform-oceanbase-cluster: ## 在独占三区 OceanBase 实库验证副本、索引和选主
	@bash scripts/test/platform-oceanbase-cluster.sh

test-platform-oceanbase-cluster-runner: ## 验证 OceanBase 三节点实库入口的脚本和固定镜像
	@bash -n scripts/test/platform-oceanbase-cluster.sh
	@bash -n scripts/test/common-oceanbase-cluster-gate.sh
	@set +e; ADDP_OCEANBASE_3NODE_RUNNER=0 bash scripts/test/common-oceanbase-cluster-gate.sh >/dev/null 2>&1; test $$? -eq 2
	@python3 -m unittest scripts/test/platform-oceanbase-cluster_test.py

test-platform-oceanbase-local-vm-runner: ## 验证本机 Linux VM OceanBase 备用入口的参数和清理契约
	@bash -n scripts/test/platform-oceanbase-local-vm.sh
	@bash -n scripts/test/platform-oceanbase-local-vm-package.sh
	@python3 -m unittest scripts/test/platform-oceanbase-local-vm_test.py

test-common-tidb: ## 使用一次性 TiDB 验证 Provider、Meta、Model、Service 和 Transfer 契约
	@bash scripts/test/common-tidb-gate.sh

.PHONY: test-common-nfs-integration
test-common-nfs-integration: ## Hosted 独占 NFSv3 实库：普通文件、范围读取与软链接拒绝
	@test -n "$$ADDP_NFS_TEST_EXPORT"
	@cd common && ADDP_NFS_INTEGRATION=1 GOWORK=off go test ./engine/plugins/nfs -run "^TestIntegrationNFS" -count=1 -v

.PHONY: test-common-nfs-unit
test-common-nfs-unit: ## NFS 普通文件、软链接拒绝与句柄绑定读取回归
	@python3 -m unittest scripts/test/common-nfs-publication-gate_test.py
	@cd common && GOWORK=off go test ./engine/plugins/nfs -count=1

.PHONY: test-common-nfs-publication
test-common-nfs-publication: ## Hosted 独占原生 NFSv3：完整暂存、无覆盖发布及未知结果核清
	@bash scripts/test/common-nfs-publication-gate.sh

.PHONY: test-common-apache-kafka
test-common-apache-kafka: ## 独占 Apache Kafka 验证 CDC 消费位置、身份边界及 Transfer 死信
	@bash scripts/test/common-apache-kafka-gate.sh

.PHONY: test-common-ftp test-common-ftp-unit
test-common-ftp-unit: ## FTP 配置、路径、取消和生命周期静态验证
	@python3 scripts/ci/check-t2-ci-registration.py --repository "$(CURDIR)"
	@bash -n scripts/test/common-ftp-gate.sh business/scripts/ftp.sh business/ftp/entrypoint.sh
	@python3 -m unittest scripts/test/ftp-admission_test.py
	@cd common && GOWORK=off go test ./engine/internal/ftpclient ./engine/certification/ftp ./engine/plugins/ftp -count=1

test-common-ftp: test-common-ftp-unit ## 独占官方 FTP/FTPS 协议准入与零残留清理
	@bash scripts/test/common-ftp-gate.sh

.PHONY: test-ftp-online-runner
test-ftp-online-runner: test-online-dispatcher-unit test-online-registration-unit test-online-go-fixture-unit ## FTP 普通 User 页面验收与 Hosted 隔离生命周期回归
	@python3 -m unittest scripts/test/ftp-consumer-flow-online_test.py scripts/test/online-hosted-ftp-gate_test.py scripts/test/online-file-model-nfs-fixture_test.py scripts/test/online-file-model-minio-fixture_test.py
	@node --check console/frontend/e2e/online/ftp-consumer-flow.spec.js
	@bash -n scripts/test/online-hosted-ftp-gate.sh

.PHONY: test-common-starrocks test-common-starrocks-unit
test-common-starrocks-unit: ## StarRocks 准入夹具归属、脱敏、清理及共享只读拒绝边界
	@python3 -m unittest scripts/test/starrocks-admission_test.py
	@bash -n scripts/test/common-starrocks-gate.sh
	@cd common && GOWORK=off go test ./engine/certification/starrocks -run '^TestAdmissionGuard'
	@cd common && GOWORK=off go test ./engine/plugins/starrocks -run '^Test(ReadOnly|PrimaryKey|Certified)'

test-common-starrocks: ## 独占官方 StarRocks 验证原生目录、精度及受控只读边界
	@bash scripts/test/common-starrocks-gate.sh

.PHONY: test-starrocks-online-runner
test-starrocks-online-runner: test-online-dispatcher-unit test-online-registration-unit test-online-go-fixture-unit ## 验证 StarRocks 只读页面验收、原生边界及 Hosted 隔离清理
	@python3 -m unittest scripts/test/starrocks-consumer-flow-online_test.py scripts/test/online-hosted-starrocks-gate_test.py
	@node --check console/frontend/e2e/online/readonly-sql-consumer-flow.spec.js
	@bash -n scripts/test/online-hosted-analytic-sql-gate.sh

.PHONY: test-common-gaussdb test-common-gaussdb-unit
test-common-gaussdb-unit: ## GaussDB 只读能力、独立驱动与标准入口确定性验证
	@cd common && GOWORK=off go test ./engine/plugins/gaussdb
	@python3 -m unittest scripts/test/gaussdb-consumer-flow-online_test.py scripts/test/online-hosted-gaussdb-gate_test.py
	@node --check console/frontend/e2e/online/readonly-sql-consumer-flow.spec.js
	@bash -n scripts/test/common-gaussdb-gate.sh scripts/test/online-hosted-gaussdb-gate.sh

test-common-gaussdb: ## 独占官方 GaussDB 验证 SELECT-only Provider 和读取集合
	@bash scripts/test/common-gaussdb-gate.sh

test-common-opengauss: ## 在 Linux x86_64 hosted runner 使用一次性 openGauss database 验证 Provider 契约
	@bash scripts/test/common-opengauss-gate.sh

test-common-kingbase: ## 在 owner 受控 Linux x86_64 主机使用正规 License 人工验证 KingbaseES Provider 契约
	@bash scripts/test/common-kingbase-gate.sh

test-common-dameng: ## 在本机 Linux ARM64 Docker 使用 Business 试用实例验证 DM8 Provider 契约
	@bash scripts/test/common-dameng-gate.sh

test-common-oracle-decimal: ## 验证 Oracle Provider；ORACLE_SPATIAL=1 验证原生空间删除，ORACLE_READONLY=1 只读检查现有实例
	@bash scripts/test/common-oracle-decimal-gate.sh $(if $(filter 1,$(ORACLE_READONLY)),--read-only,) $(if $(filter 1,$(ORACLE_SPATIAL)),--spatial,)

test-common-doris-decimal: ## 使用一次性 Doris database 验证 Decimal 与 JSON 写入 Provider 契约
	@bash scripts/test/common-doris-decimal-gate.sh

test-common-clickhouse-decimal: ## 使用一次性 ClickHouse database 验证 Decimal 和类型感知 JSON 写入
	@bash scripts/test/common-clickhouse-decimal-gate.sh

test-manager-postgres: ## 使用测试 PostGIS 与独占 MinIO 运行 Manager 任务、对象区域、导出和清理集成门禁
	@bash scripts/test/manager-search-redis-gate.sh bash scripts/test/manager-postgres-gate.sh $(MANAGER_POSTGRES_TEST_ARGS)

test-manager-mongodb-security: ## 使用 MongoDB Outdoor/Persons 运行 Manager 数据保护集成门禁
	@bash scripts/test/manager-mongodb-security-gate.sh

test-system-iam-postgres: ## 使用一次性 PostgreSQL 运行 System IAM 与真实浏览器登录门禁
	@bash scripts/test/system-iam-postgres-gate.sh $(SYSTEM_IAM_POSTGRES_TEST_ARGS)

.PHONY: test-system-iam-runner
test-system-iam-runner: ## 验证 System IAM PostgreSQL 门禁跨进程互斥
	@python3 -m unittest scripts/test/system-iam-postgres-gate_test.py

.PHONY: test-system-cleanup test-t2-ci-registration
test-system-cleanup: ## 验证 System Cleanup 准入、父子协调与只读快照的 PostgreSQL 契约
	@bash scripts/test/system-cleanup-gate.sh

test-t2-ci-registration: test-redis-core-runner ## 验证 T2 入口、选择、服务登记及 PostgreSQL runner 契约
	@python3 scripts/ci/check-platform-database-startup.py
	@python3 scripts/ci/check-t2-ci-registration_test.py
	@python3 scripts/test/manager-postgres-gate_test.py
	@python3 scripts/ci/check-t2-ci-registration.py --repository "$(CURDIR)"

test-asset-postgres: ## 使用一次性 PostgreSQL 数据库运行 Asset 授权履约迁移门禁
	@bash scripts/test/asset-postgres-gate.sh

.PHONY: test-meta-postgres-fact-authority
test-meta-postgres-fact-authority: ## 用独占 PG 核对 Meta 扫描写入与触发器权限
	@bash scripts/test/meta-pg-installation-gate.sh $(META_POSTGRES_INSTALL_ARGS)

test-meta-postgres: ## 使用测试 PostgreSQL 数据库运行 Meta 迁移、目录统计与字段血缘取证集成门禁
	@bash scripts/test/meta-postgres-gate.sh $(META_POSTGRES_TEST_ARGS)

test-catalog-postgres: ## 使用一次性 PostgreSQL 数据库运行 Catalog 约束集成门禁
	@bash scripts/test/catalog-postgres-gate.sh

test-develop-postgres: ## 使用测试 PostgreSQL 数据库运行 Develop schema 与目录变化集成门禁
	@bash scripts/test/develop-postgres-gate.sh $(DEVELOP_POSTGRES_TEST_ARGS)

.PHONY: rebuild-deepforest
DEEPFOREST_PYTHON ?= python3
rebuild-deepforest: ## 从本地原件或固定上游复现 DeepForest 待审包
	@"$(DEEPFOREST_PYTHON)" -I scripts/build/deepforest/rebuild.py $(DEEPFOREST_ARGS)

.PHONY: test-inference-postgres
test-inference-postgres: ## 在独占 PostgreSQL 验证 Inference 部署、受限启动和领域存储
	@bash scripts/test/inference-postgres-gate.sh

test-model-postgres: ## 使用一次性 PostgreSQL 数据库运行 Model 物化与事务集成门禁
	@bash scripts/test/model-postgres-gate.sh

.PHONY: test-manager-backend
test-manager-backend: ## 运行 Manager 后端单元与契约测试（不依赖平台 T0）
	@cd manager/backend && go test ./...

.PHONY: test-orchestrator-backend
test-orchestrator-backend: ## 运行 Orchestrator 后端单元与契约测试（不依赖平台 T0）
	@cd orchestrator/backend && go test ./...

.PHONY: test-transfer-backend
test-transfer-backend: ## 运行 Transfer 后端单元与契约测试（不依赖平台 T0）
	@cd transfer/backend && GOWORK=off go test ./...

.PHONY: test-quality-backend
test-quality-backend: ## 运行 Quality 后端单元与契约测试（不依赖平台 T0）
	@cd quality/backend && go test ./...
	@cd orchestrator/backend && go test ./internal/service -run 'TestQualityPlanReceivesResolvedUpstreamTargets' -count=1

test-quality-postgres: ## 使用测试 PostgreSQL 运行 Quality 及 Orchestrator 方案引用集成门禁
	@bash scripts/test/quality-postgres-gate.sh

test-security-postgres: ## 使用一次性 PostgreSQL 数据库运行 Security 集成门禁
	@bash scripts/test/security-postgres-gate.sh

test-service-postgres: ## 使用一次性 PostgreSQL 数据库运行 Service 数据保护与 Consumer Catalog 集成门禁
	@bash scripts/test/service-postgres-gate.sh

test-standard-postgres: ## 使用测试 PostgreSQL 与独占对象存储运行 Standard 集成门禁
	@bash scripts/test/standard-postgres-gate.sh $(STANDARD_POSTGRES_TEST_ARGS)

.PHONY: test-ontology-postgres
test-ontology-postgres: ## 验证 Ontology 修订、发布事务、并发与撤回
	@bash scripts/test/ontology-postgres-gate.sh

.PHONY: test-ontology-postgres-cleanup test-ontology-postgres-policy
test-ontology-postgres-cleanup: ## 持锁恢复显式指定 Run ID 的 Ontology 测试资源（仅安全测试库）
	@bash scripts/test/ontology-postgres-gate.sh --cleanup-run "$(ONTOLOGY_POSTGRES_CLEANUP_RUN_ID)"

test-ontology-postgres-policy: ## 验证 Ontology PostgreSQL 门禁参数、退出及恢复拒绝策略
	@python3 scripts/test/ontology-postgres-gate_test.py

.PHONY: test-ontology-infra-config
test-ontology-infra-config: ## 验证 FalkorDB 部署、独立 Secret、持久化契约与门禁清理
	@bash -n scripts/infra/up.sh scripts/infra/down.sh scripts/infra/status.sh scripts/prod/setup-env.sh scripts/prod/wait-infra.sh scripts/test/ontology-falkor-gate.sh
	@python3 scripts/test/ontology-falkor-gate_test.py

.PHONY: test-ontology-falkor
test-ontology-falkor: test-ontology-infra-config ## 验证独占 FalkorDB 适配及 PG 投影执行/激活/清理
	@bash scripts/test/ontology-falkor-gate.sh

test-transfer-postgres: ## 使用普通 PostgreSQL 测试库运行 Transfer schema、受保护导出与非空间目标覆盖门禁（无需 PostGIS）
	@bash scripts/test/transfer-postgres-gate.sh $(TRANSFER_POSTGRES_TEST_ARGS)

test-workbench-postgres: ## 使用一次性 PostgreSQL 数据库运行 Workbench Data Application 集成门禁
	@bash scripts/test/workbench-postgres-gate.sh

test-arcgis-open-formats: ## 使用真实 Access/PGeo 样本和 Oracle Spatial 运行集成门禁
	@GEOPYTHON_WORKFLOW_PYTHON="$(abspath $(GEOPYTHON_WORKFLOW_PYTHON))" bash scripts/test/arcgis-open-formats-integration-gate.sh $(ARCGIS_OPEN_FORMATS_ARGS)

test-execution-fixtures: ## 校验统一执行存储测试夹具
	@python3 scripts/test/schema-ownership-gates_test.py ExecutionFixtureGateTest
	@bash scripts/test/check-execution-test-fixtures.sh

test-projection-store-ownership: ## 校验保护投影存储 DDL 的 Common 唯一归属
	@python3 scripts/test/schema-ownership-gates_test.py ProjectionStoreGateTest
	@bash scripts/test/check-protection-projection-store-ownership.sh

test-online: ## 运行指定 Online suite（必须设置 ONLINE_SUITE 和 ADDP_ONLINE_TEST=1）
	@test -n "$(ONLINE_SUITE)" || (echo "ONLINE_SUITE is required" >&2; exit 2)
	@python3 scripts/test/online-gate.py --repository "$(CURDIR)" --suite "$(ONLINE_SUITE)"

.PHONY: test-orchestrator-online-runner
test-orchestrator-online-runner: ## 验证 Orchestrator Online 故障、权限和隔离生命周期
	@python3 -m unittest scripts/test/orchestrator-execution-online_test.py scripts/test/orchestrator-execution-faults_test.py scripts/test/online-hosted-orchestrator-gate_test.py scripts/test/orchestrator-scheduled-file-online_test.py

.PHONY: test-vector-pmtiles-online-runner
.PHONY: test-vector-pmtiles-online-syntax
test-vector-pmtiles-online-syntax:
	@node --check console/frontend/e2e/online/vector-pmtiles-workflow.spec.js

test-vector-pmtiles-online-runner: test-vector-pmtiles-online-syntax test-online-dispatcher-unit test-online-registration-unit test-online-go-fixture-unit ## 验证 PMTiles T4 场景、物理夹具与隔离生命周期
	@bash -n scripts/test/online-hosted-vector-pmtiles-gate.sh
	@python3 -m unittest scripts/test/vector-pmtiles-workflow-online_test.py scripts/test/online-vector-pmtiles-fixture_test.py scripts/test/online-hosted-vector-pmtiles-gate_test.py

.PHONY: test-raster-contour-fixture-unit
test-raster-contour-fixture-unit:
	@python3 -m unittest scripts/test/online-raster-contour-fixture_test.py scripts/test/online-hosted-raster-contour-gate_test.py

.PHONY: test-vector-topology-online-runner
.PHONY: test-vector-topology-online-syntax
test-vector-topology-online-syntax:
	@node --check console/frontend/e2e/online/vector-topology-persistence.spec.js

test-vector-topology-online-runner: test-vector-topology-online-syntax test-online-dispatcher-unit test-online-registration-unit test-raster-contour-fixture-unit test-online-go-fixture-unit ## 验证构面、几何修复、严格吸附、面叠面缝悬点线叠自叠及普通User的Hosted隔离生命周期
	@bash -n scripts/test/online-hosted-topology-gate.sh
	@python3 -m unittest scripts/test/vector-topology-persistence-online_test.py scripts/test/online-vector-topology-fixture_test.py scripts/test/online-hosted-topology-gate_test.py

.PHONY: test-vector-zonal-statistics-online-runner
test-vector-zonal-statistics-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证矢量分区统计独立 T4、完整 GeoPackage 与隔离生命周期
	@bash -n scripts/test/online-hosted-vector-zonal-statistics-gate.sh
	@python3 -m unittest scripts/test/vector-zonal-statistics-persistence-online_test.py scripts/test/online-vector-zonal-statistics-fixture_test.py scripts/test/online-hosted-vector-zonal-statistics-gate_test.py

.PHONY: test-raster-proximity-online-runner
test-raster-proximity-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证邻近距离独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-proximity-gate.sh
	@python3 -m unittest scripts/test/raster-proximity-persistence-online_test.py scripts/test/online-raster-proximity-fixture_test.py scripts/test/online-hosted-raster-proximity-gate_test.py

.PHONY: test-raster-focal-mode-online-runner
test-raster-focal-mode-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证分类众数滤波独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-focal-mode-gate.sh
	@python3 -m unittest scripts/test/raster-focal-mode-persistence-online_test.py scripts/test/online-raster-focal-mode-fixture_test.py scripts/test/online-hosted-raster-focal-mode-gate_test.py

.PHONY: test-raster-boundary-clean-online-runner
test-raster-boundary-clean-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证分类边界清理独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-boundary-clean-gate.sh
	@python3 -m unittest scripts/test/raster-boundary-clean-persistence-online_test.py scripts/test/online-raster-boundary-clean-fixture_test.py scripts/test/online-hosted-raster-boundary-clean-gate_test.py

.PHONY: test-raster-thin-online-runner
test-raster-thin-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证分类栅格细化独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-thin-gate.sh
	@python3 -m unittest scripts/test/raster-thin-persistence-online_test.py scripts/test/online-raster-thin-fixture_test.py scripts/test/online-hosted-raster-thin-gate_test.py

.PHONY: test-raster-fill-depressions-online-runner
test-raster-fill-depressions-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证DEM 填洼独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-fill-depressions-gate.sh
	@python3 -m unittest scripts/test/raster-fill-depressions-persistence-online_test.py scripts/test/online-raster-fill-depressions-fixture_test.py scripts/test/online-hosted-raster-fill-depressions-gate_test.py

.PHONY: test-raster-flow-direction-d8-online-runner
test-raster-flow-direction-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证DEM D8 流向独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-flow-direction-d8-gate.sh
	@python3 -m unittest scripts/test/raster-flow-direction-d8-persistence-online_test.py scripts/test/online-raster-flow-direction-d8-fixture_test.py scripts/test/online-hosted-raster-flow-direction-d8-gate_test.py

.PHONY: test-raster-flow-accumulation-d8-online-runner
test-raster-flow-accumulation-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证D8 汇流累积独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-flow-accumulation-d8-gate.sh
	@python3 -m unittest scripts/test/raster-flow-accumulation-d8-persistence-online_test.py scripts/test/online-raster-flow-accumulation-d8-fixture_test.py scripts/test/online-hosted-raster-flow-accumulation-d8-gate_test.py

.PHONY: test-raster-drainage-basins-d8-online-runner
test-raster-drainage-basins-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证D8 汇水分区独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-drainage-basins-d8-gate.sh
	@python3 -m unittest scripts/test/raster-drainage-basins-d8-persistence-online_test.py scripts/test/online-raster-drainage-basins-d8-fixture_test.py scripts/test/online-hosted-raster-drainage-basins-d8-gate_test.py

.PHONY: test-raster-flow-length-d8-online-runner
test-raster-flow-length-d8-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证D8 下游流长独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-flow-length-d8-gate.sh
	@python3 -m unittest scripts/test/raster-flow-length-d8-persistence-online_test.py scripts/test/online-raster-flow-length-d8-fixture_test.py scripts/test/online-hosted-raster-flow-length-d8-gate_test.py

.PHONY: test-raster-flow-accumulation-area-d8-online-runner
test-raster-flow-accumulation-area-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-flow-accumulation-area-d8-preparation ## 验证D8 汇流面积独立 T4、完整 COG 与隔离生命周期

# Execution and both Online aggregates run the parent in test-raster-focal-neighborhood-preparation.
# Focused targets still run their own permission subtest.
override raster_source_subtest = $(if $(filter test-execution-online-ci-runner test-online-core-runner test-online-runner,$(MAKECMDGOALS)),,cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run '$(1)' -count=1)

.PHONY: test-raster-flow-accumulation-area-d8-preparation
test-raster-flow-accumulation-area-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-flow-accumulation-area-d8-gate.sh
	@python3 -m unittest scripts/test/raster-flow-accumulation-area-d8-persistence-online_test.py scripts/test/online-raster-flow-accumulation-area-d8-fixture_test.py scripts/test/online-hosted-raster-flow-accumulation-area-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-flow-accumulation-area-d8-persistence)

.PHONY: test-raster-distance-to-stream-d8-online-runner
test-raster-distance-to-stream-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-distance-to-stream-d8-preparation ## 验证D8 到河网沿流距离独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-distance-to-stream-d8-preparation
test-raster-distance-to-stream-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-distance-to-stream-d8-gate.sh
	@python3 -m unittest scripts/test/raster-distance-to-stream-d8-persistence-online_test.py scripts/test/online-raster-distance-to-stream-d8-fixture_test.py scripts/test/online-hosted-raster-distance-to-stream-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-distance-to-stream-d8-persistence)

.PHONY: test-raster-curvature-online-runner
test-raster-curvature-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证DEM 平均曲率独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-curvature-gate.sh
	@python3 -m unittest scripts/test/raster-curvature-persistence-online_test.py scripts/test/online-raster-curvature-fixture_test.py scripts/test/online-hosted-raster-curvature-gate_test.py

.PHONY: test-raster-profile-curvature-online-runner
test-raster-profile-curvature-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证DEM 剖面曲率独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-profile-curvature-gate.sh
	@python3 -m unittest scripts/test/raster-profile-curvature-persistence-online_test.py scripts/test/online-raster-profile-curvature-fixture_test.py scripts/test/online-hosted-raster-profile-curvature-gate_test.py
.PHONY: test-raster-cut-fill-online-runner
test-raster-cut-fill-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit ## 验证DEM 双DEM填挖方独立 T4、完整 CSV 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-cut-fill-gate.sh
	@python3 -m unittest scripts/test/raster-cut-fill-persistence-online_test.py scripts/test/online-raster-cut-fill-fixture_test.py scripts/test/online-hosted-raster-cut-fill-gate_test.py

.PHONY: test-raster-surface-area-online-runner
test-raster-surface-area-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-surface-area-preparation ## 验证 DEM 三维表面积统计独立 T4、完整 CSV 与隔离生命周期

.PHONY: test-raster-surface-area-preparation
test-raster-surface-area-preparation:
	@bash -n scripts/test/online-hosted-raster-surface-area-gate.sh
	@python3 -m unittest scripts/test/raster-surface-area-persistence-online_test.py scripts/test/online-raster-surface-area-fixture_test.py scripts/test/online-hosted-raster-surface-area-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-surface-area-persistence)

.PHONY: test-raster-sight-orthogonal-online-runner
test-raster-sight-orthogonal-online-runner: test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-sight-orthogonal-scenario-unit ## 验证16成功、40双语拒绝、776次CSV/COG全检与600秒生命周期

.PHONY: test-raster-sight-orthogonal-scenario-unit
test-raster-sight-orthogonal-scenario-unit: test-online-go-fixture-unit
	@bash -n scripts/test/online-hosted-raster-sight-orthogonal-gate.sh
	@python3 -m unittest scripts/test/raster-sight-orthogonal-persistence-online_test.py scripts/test/online-raster-sight-orthogonal-fixture_test.py scripts/test/online-hosted-raster-sight-orthogonal-gate_test.py scripts/test/raster-viewshed-persistence-online_test.py

.PHONY: test-raster-viewshed-online-runner
test-raster-viewshed-online-runner: test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-viewshed-preparation ## 验证16条三态COG、36次双语拒绝、712次全检与600秒生命周期

.PHONY: test-raster-viewshed-preparation
test-raster-viewshed-preparation:
	@bash -n scripts/test/online-hosted-raster-viewshed-gate.sh
	@python3 -m unittest scripts/test/raster-viewshed-persistence-online_test.py scripts/test/online-raster-viewshed-fixture_test.py scripts/test/online-hosted-raster-viewshed-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-viewshed-persistence)

.PHONY: test-raster-line-of-sight-online-runner
test-raster-line-of-sight-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-line-of-sight-preparation ## 验证 DEM 两点通视独立 Hosted Runner

.PHONY: test-raster-line-of-sight-preparation
test-raster-line-of-sight-preparation:
	@bash -n scripts/test/online-hosted-raster-line-of-sight-gate.sh
	@python3 -m unittest scripts/test/raster-line-of-sight-persistence-online_test.py scripts/test/online-hosted-raster-line-of-sight-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-line-of-sight-persistence)

.PHONY: test-raster-tangential-curvature-online-runner
test-raster-tangential-curvature-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证DEM 切向曲率独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-tangential-curvature-gate.sh
	@python3 -m unittest scripts/test/raster-tangential-curvature-persistence-online_test.py scripts/test/online-raster-tangential-curvature-fixture_test.py scripts/test/online-hosted-raster-tangential-curvature-gate_test.py
.PHONY: test-raster-plan-curvature-online-runner
test-raster-plan-curvature-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证DEM 平面曲率独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-plan-curvature-gate.sh
	@python3 -m unittest scripts/test/raster-plan-curvature-persistence-online_test.py scripts/test/online-raster-plan-curvature-fixture_test.py scripts/test/online-hosted-raster-plan-curvature-gate_test.py

.PHONY: test-raster-tpi-online-runner
test-raster-tpi-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit ## 验证DEM 地形位置指数独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-tpi-gate.sh
	@python3 -m unittest scripts/test/raster-tpi-persistence-online_test.py scripts/test/online-raster-tpi-fixture_test.py scripts/test/online-hosted-raster-tpi-gate_test.py

.PHONY: test-raster-tri-online-runner
test-raster-tri-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit ## 验证DEM 地形崎岖度独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-tri-gate.sh
	@python3 -m unittest scripts/test/raster-tri-persistence-online_test.py scripts/test/online-raster-tri-fixture_test.py scripts/test/online-hosted-raster-tri-gate_test.py

.PHONY: test-raster-roughness-online-runner
test-raster-roughness-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit ## 验证DEM 地形粗糙度独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-roughness-gate.sh
	@python3 -m unittest scripts/test/raster-roughness-persistence-online_test.py scripts/test/online-raster-roughness-fixture_test.py scripts/test/online-hosted-raster-roughness-gate_test.py

.PHONY: test-raster-twi-online-runner
test-raster-twi-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit ## 验证地形湿度指数 TWI独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-twi-gate.sh
	@python3 -m unittest scripts/test/raster-twi-persistence-online_test.py scripts/test/online-raster-twi-fixture_test.py scripts/test/online-hosted-raster-twi-gate_test.py

.PHONY: test-raster-spi-online-runner
test-raster-spi-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-spi-preparation ## 验证水流功率指数 SPI独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-spi-preparation
test-raster-spi-preparation:
	@bash -n scripts/test/online-hosted-raster-spi-gate.sh
	@python3 -m unittest scripts/test/raster-spi-persistence-online_test.py scripts/test/online-raster-spi-fixture_test.py scripts/test/online-hosted-raster-spi-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-spi-persistence)

.PHONY: test-raster-sieve-online-runner
test-raster-sieve-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-sieve-preparation ## 验证分类栅格小斑块筛除独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-sieve-preparation
test-raster-sieve-preparation:
	@bash -n scripts/test/online-hosted-raster-sieve-gate.sh
	@python3 -m unittest scripts/test/raster-sieve-persistence-online_test.py scripts/test/online-raster-sieve-fixture_test.py scripts/test/online-hosted-raster-sieve-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-sieve-persistence)

.PHONY: test-raster-focal-percentile-online-runner
test-raster-focal-percentile-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-focal-percentile-preparation ## 验证邻域线性百分位独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-focal-percentile-preparation
test-raster-focal-percentile-preparation:
	@bash -n scripts/test/online-hosted-raster-focal-percentile-gate.sh
	@python3 -m unittest scripts/test/raster-focal-percentile-persistence-online_test.py scripts/test/online-raster-focal-percentile-fixture_test.py scripts/test/online-hosted-raster-focal-percentile-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-focal-percentile-persistence)

.PHONY: test-raster-focal-variety-online-runner
test-raster-focal-variety-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-focal-variety-preparation ## 验证分类种类数16成功28失败584全检及600秒隔离生命周期

.PHONY: test-raster-focal-variety-preparation
test-raster-focal-variety-preparation:
	@bash -n scripts/test/online-hosted-raster-focal-variety-gate.sh
	@python3 -m unittest scripts/test/raster-focal-variety-persistence-online_test.py scripts/test/online-raster-focal-variety-fixture_test.py scripts/test/online-hosted-raster-focal-variety-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-focal-variety-persistence)

# Local fixtures only. Formal Hosted runs remain separate manual jobs.
.PHONY: test-raster-focal-neighborhood-preparation
.PHONY: test-raster-source-permissions-unit
test-raster-source-permissions-unit:
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run 'RasterHostedSourcePreparation' -count=1

test-raster-focal-neighborhood-preparation: test-raster-source-permissions-unit
	@python3 -m unittest scripts/test/raster-focal-circle-persistence-online_test.py scripts/test/raster-focal-circle-orthogonal-persistence-online_test.py scripts/test/raster-focal-square-seven-persistence-online_test.py
	@python3 -m unittest scripts/test/raster-focal-percentiles-persistence-online_test.py scripts/test/online-hosted-raster-focal-percentiles-gate_test.py

.PHONY: test-raster-focal-circle-online-runner
test-raster-focal-circle-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit ## 验证分类种类数18成功100失败1971全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-raster-focal-circle-gate.sh
	@python3 -m unittest scripts/test/raster-focal-circle-persistence-online_test.py scripts/test/online-raster-focal-circle-fixture_test.py scripts/test/online-hosted-raster-focal-circle-gate_test.py

.PHONY: test-raster-focal-circle-orthogonal-online-runner
test-raster-focal-circle-orthogonal-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit ## 验证旋转圆窗19成功106失败2204全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-raster-focal-circle-orthogonal-gate.sh
	@python3 -m unittest scripts/test/raster-focal-circle-orthogonal-persistence-online_test.py scripts/test/online-raster-focal-circle-orthogonal-fixture_test.py scripts/test/online-hosted-raster-focal-circle-orthogonal-gate_test.py

.PHONY: test-raster-focal-circle-weighted-online-runner
test-raster-focal-circle-weighted-online-runner: test-raster-source-permissions-unit test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit ## 验证加权圆窗27成功72失败2322全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-raster-focal-circle-weighted-gate.sh
	@python3 -m unittest scripts/test/raster-focal-circle-weighted-persistence-online_test.py scripts/test/online-raster-focal-circle-weighted-fixture_test.py scripts/test/online-hosted-raster-focal-circle-weighted-gate_test.py

.PHONY: test-raster-boundary-clean-two-rounds-online-runner
test-raster-boundary-clean-two-rounds-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-boundary-clean-two-rounds-preparation ## 验证边界清理两轮12成功32失败462全检及600秒隔离生命周期

.PHONY: test-raster-boundary-clean-two-rounds-preparation
test-raster-boundary-clean-two-rounds-preparation:
	@bash -n scripts/test/online-hosted-raster-boundary-clean-two-rounds-gate.sh
	@python3 -m unittest scripts/test/raster-boundary-clean-two-rounds-persistence-online_test.py scripts/test/online-raster-boundary-clean-two-rounds-fixture_test.py scripts/test/online-hosted-raster-boundary-clean-two-rounds-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-boundary-clean-two-rounds-persistence)

.PHONY: test-raster-region-group-online-runner
test-raster-region-group-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-region-group-preparation ## 验证连通斑块编号18成功36失败819全检及600秒隔离生命周期

.PHONY: test-raster-region-group-preparation
test-raster-region-group-preparation:
	@bash -n scripts/test/online-hosted-raster-region-group-gate.sh
	@python3 -m unittest scripts/test/raster-region-group-persistence-online_test.py scripts/test/online-raster-region-group-fixture_test.py scripts/test/online-hosted-raster-region-group-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-region-group-persistence)

.PHONY: test-raster-focal-weighted-mean-online-runner
test-raster-focal-weighted-mean-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-focal-weighted-mean-preparation ## 验证邻域加权均值16成功56失败1032全检及600秒隔离生命周期

.PHONY: test-raster-focal-weighted-mean-preparation
test-raster-focal-weighted-mean-preparation:
	@bash -n scripts/test/online-hosted-raster-focal-weighted-mean-gate.sh
	@python3 -m unittest scripts/test/raster-focal-weighted-mean-persistence-online_test.py scripts/test/online-raster-focal-weighted-mean-fixture_test.py scripts/test/online-hosted-raster-focal-weighted-mean-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-focal-weighted-mean-persistence)

.PHONY: test-raster-focal-weighted-stddev-online-runner
test-raster-focal-weighted-stddev-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-focal-weighted-stddev-preparation ## 验证邻域加权总体标准差16成功56失败1032全检及600秒隔离生命周期

.PHONY: test-raster-focal-weighted-stddev-preparation
test-raster-focal-weighted-stddev-preparation:
	@bash -n scripts/test/online-hosted-raster-focal-weighted-stddev-gate.sh
	@python3 -m unittest scripts/test/raster-focal-weighted-stddev-persistence-online_test.py scripts/test/online-raster-focal-weighted-stddev-fixture_test.py scripts/test/online-hosted-raster-focal-weighted-stddev-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-focal-weighted-stddev-persistence)

.PHONY: test-raster-focal-weighted-sum-online-runner
test-raster-focal-weighted-sum-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-focal-weighted-sum-preparation ## 验证邻域加权求和16成功56失败1032全检及600秒隔离生命周期

.PHONY: test-raster-focal-weighted-sum-preparation
test-raster-focal-weighted-sum-preparation:
	@bash -n scripts/test/online-hosted-raster-focal-weighted-sum-gate.sh
	@python3 -m unittest scripts/test/raster-focal-weighted-sum-persistence-online_test.py scripts/test/online-raster-focal-weighted-sum-fixture_test.py scripts/test/online-hosted-raster-focal-weighted-sum-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-focal-weighted-sum-persistence)

.PHONY: test-raster-proximity-rectangular-online-runner
test-raster-proximity-rectangular-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-proximity-rectangular-preparation ## 验证矩形像元邻近距离16成功52失败968全检及600秒隔离生命周期

.PHONY: test-raster-proximity-rectangular-preparation
test-raster-proximity-rectangular-preparation:
	@bash -n scripts/test/online-hosted-raster-proximity-rectangular-gate.sh
	@python3 -m unittest scripts/test/raster-proximity-rectangular-persistence-online_test.py scripts/test/online-raster-proximity-rectangular-fixture_test.py scripts/test/online-hosted-raster-proximity-rectangular-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-proximity-rectangular-persistence)

.PHONY: test-raster-proximity-orthogonal-online-runner
test-raster-proximity-orthogonal-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-proximity-orthogonal-preparation ## 验证正交旋转邻近距离18成功60失败1251全检及600秒隔离生命周期

.PHONY: test-raster-proximity-orthogonal-preparation
test-raster-proximity-orthogonal-preparation:
	@bash -n scripts/test/online-hosted-raster-proximity-orthogonal-gate.sh
	@python3 -m unittest scripts/test/raster-proximity-orthogonal-persistence-online_test.py scripts/test/online-raster-proximity-orthogonal-fixture_test.py scripts/test/online-hosted-raster-proximity-orthogonal-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-proximity-orthogonal-persistence)

.PHONY: test-raster-sieve-protected-online-runner
test-raster-sieve-protected-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-sieve-protected-preparation ## 验证分类保护16成功52失败968全检及600秒隔离生命周期

.PHONY: test-raster-sieve-protected-preparation
test-raster-sieve-protected-preparation:
	@bash -n scripts/test/online-hosted-raster-sieve-protected-gate.sh
	@python3 -m unittest scripts/test/raster-sieve-protected-persistence-online_test.py scripts/test/online-raster-sieve-protected-fixture_test.py scripts/test/online-hosted-raster-sieve-protected-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-sieve-protected-persistence)

.PHONY: test-raster-sieve-area-online-runner
test-raster-sieve-area-online-runner: test-raster-lineage-observer-unit test-online-registration-unit test-gate-selection-unit test-online-dispatcher-unit test-raster-sieve-area-preparation ## 验证分类保护16成功64失败1160全检及600秒隔离生命周期

.PHONY: test-raster-sieve-area-preparation
test-raster-sieve-area-preparation:
	@bash -n scripts/test/online-hosted-raster-sieve-area-gate.sh
	@python3 -m unittest scripts/test/raster-sieve-area-persistence-online_test.py scripts/test/online-raster-sieve-area-fixture_test.py scripts/test/online-hosted-raster-sieve-area-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-sieve-area-persistence)

.PHONY: test-raster-hand-d8-online-runner
test-raster-hand-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-hand-d8-preparation ## 验证D8 到河网相对高程（HAND）独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-hand-d8-preparation
test-raster-hand-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-hand-d8-gate.sh
	@python3 -m unittest scripts/test/raster-hand-d8-persistence-online_test.py scripts/test/online-raster-hand-d8-fixture_test.py scripts/test/online-hosted-raster-hand-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-hand-d8-persistence)

.PHONY: test-raster-flow-length-upstream-d8-online-runner
test-raster-flow-length-upstream-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证D8 上游最长流长独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-flow-length-upstream-d8-gate.sh
	@python3 -m unittest scripts/test/raster-flow-length-upstream-d8-persistence-online_test.py scripts/test/online-raster-flow-length-upstream-d8-fixture_test.py scripts/test/online-hosted-raster-flow-length-upstream-d8-gate_test.py

.PHONY: test-raster-stream-order-d8-online-runner
test-raster-stream-order-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证D8 Strahler 河流分级独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-stream-order-d8-gate.sh
	@python3 -m unittest scripts/test/raster-stream-order-d8-persistence-online_test.py scripts/test/online-raster-stream-order-d8-fixture_test.py scripts/test/online-hosted-raster-stream-order-d8-gate_test.py

.PHONY: test-raster-stream-shreve-d8-online-runner
test-raster-stream-shreve-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-stream-shreve-d8-preparation ## 验证D8 Shreve 河流量级独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-stream-shreve-d8-preparation
test-raster-stream-shreve-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-stream-shreve-d8-gate.sh
	@python3 -m unittest scripts/test/raster-stream-shreve-d8-persistence-online_test.py scripts/test/online-raster-stream-shreve-d8-fixture_test.py scripts/test/online-hosted-raster-stream-shreve-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-stream-shreve-d8-persistence)

.PHONY: test-raster-stream-to-vector-d8-online-runner
test-raster-stream-to-vector-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-stream-to-vector-d8-preparation ## 验证D8 河网转矢量线独立 T4、完整 GeoPackage 与隔离生命周期

.PHONY: test-raster-stream-to-vector-d8-preparation
test-raster-stream-to-vector-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh
	@python3 -m unittest scripts/test/raster-stream-to-vector-d8-persistence-online_test.py scripts/test/online-raster-stream-to-vector-d8-fixture_test.py scripts/test/online-hosted-raster-stream-to-vector-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-stream-to-vector-d8-persistence)

.PHONY: test-raster-stream-link-d8-online-runner
test-raster-stream-link-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-stream-link-d8-preparation ## 验证D8 河段编号独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-stream-link-d8-preparation
test-raster-stream-link-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-stream-link-d8-gate.sh
	@python3 -m unittest scripts/test/raster-stream-link-d8-persistence-online_test.py scripts/test/online-raster-stream-link-d8-fixture_test.py scripts/test/online-hosted-raster-stream-link-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-stream-link-d8-persistence)

.PHONY: test-raster-flow-accumulation-weighted-d8-online-runner
test-raster-flow-accumulation-weighted-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-flow-accumulation-weighted-d8-preparation ## 验证D8 加权汇流累积独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-flow-accumulation-weighted-d8-preparation
test-raster-flow-accumulation-weighted-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-flow-accumulation-weighted-d8-gate.sh
	@python3 -m unittest scripts/test/raster-flow-accumulation-weighted-d8-persistence-online_test.py scripts/test/online-raster-flow-accumulation-weighted-d8-fixture_test.py scripts/test/online-hosted-raster-flow-accumulation-weighted-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-flow-accumulation-weighted-d8-persistence)

.PHONY: test-raster-watershed-d8-online-runner
test-raster-watershed-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-watershed-d8-preparation ## 验证D8 指定汇水点汇水区独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-watershed-d8-preparation
test-raster-watershed-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-watershed-d8-gate.sh
	@python3 -m unittest scripts/test/raster-watershed-d8-persistence-online_test.py scripts/test/online-raster-watershed-d8-fixture_test.py scripts/test/online-hosted-raster-watershed-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-watershed-d8-persistence)

.PHONY: test-raster-subcatchments-d8-online-runner
test-raster-subcatchments-d8-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-subcatchments-d8-preparation ## 验证D8 增量子汇水区独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-subcatchments-d8-preparation
test-raster-subcatchments-d8-preparation:
	@bash -n scripts/test/online-hosted-raster-subcatchments-d8-gate.sh
	@python3 -m unittest scripts/test/raster-subcatchments-d8-persistence-online_test.py scripts/test/online-raster-subcatchments-d8-fixture_test.py scripts/test/online-hosted-raster-subcatchments-d8-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-subcatchments-d8-persistence)

.PHONY: test-raster-snap-pour-points-online-runner
test-raster-snap-pour-points-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-snap-pour-points-preparation ## 验证汇水点吸附独立 T4、完整 COG 与隔离生命周期

.PHONY: test-raster-snap-pour-points-preparation
test-raster-snap-pour-points-preparation:
	@bash -n scripts/test/online-hosted-raster-snap-pour-points-gate.sh
	@python3 -m unittest scripts/test/raster-snap-pour-points-persistence-online_test.py scripts/test/online-raster-snap-pour-points-fixture_test.py scripts/test/online-hosted-raster-snap-pour-points-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-snap-pour-points-persistence)

.PHONY: test-raster-band-recommendation-online-runner
test-raster-band-recommendation-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证OIF 三波段推荐只读工作流及隔离生命周期
	@bash -n scripts/test/online-hosted-raster-band-recommendation-gate.sh
	@python3 -m unittest scripts/test/raster-band-recommendation-workflow-online_test.py scripts/test/online-raster-band-recommendation-fixture_test.py scripts/test/online-hosted-raster-band-recommendation-gate_test.py

.PHONY: test-raster-statistics-percentile-online-runner
test-raster-statistics-percentile-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-statistics-percentile-preparation ## 验证整幅百分位只读16成功24失败及600秒隔离生命周期

.PHONY: test-raster-statistics-percentile-preparation
test-raster-statistics-percentile-preparation:
	@bash -n scripts/test/online-hosted-raster-statistics-percentile-gate.sh
	@python3 -m unittest scripts/test/raster-statistics-percentile-workflow-online_test.py scripts/test/online-raster-statistics-percentile-fixture_test.py scripts/test/online-hosted-raster-statistics-percentile-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-statistics-percentile-workflow)

.PHONY: test-raster-statistics-percentiles-online-runner
test-raster-statistics-percentiles-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-lineage-observer-unit test-raster-statistics-percentiles-preparation ## 验证整幅百分位只读16成功40失败57次物理760次结果复核及600秒隔离生命周期

.PHONY: test-raster-statistics-percentiles-preparation
test-raster-statistics-percentiles-preparation:
	@bash -n scripts/test/online-hosted-raster-statistics-percentiles-gate.sh
	@python3 -m unittest scripts/test/raster-statistics-percentiles-workflow-online_test.py scripts/test/online-raster-statistics-percentiles-fixture_test.py scripts/test/online-hosted-raster-statistics-percentiles-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-statistics-percentiles-workflow)

.PHONY: test-raster-zonal-percentile-online-runner
test-raster-zonal-percentile-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-zonal-percentile-preparation ## 验证分区百分位16成功56失败1032次CSV全检及600秒隔离生命周期

.PHONY: test-raster-zonal-percentile-preparation
test-raster-zonal-percentile-preparation:
	@bash -n scripts/test/online-hosted-raster-zonal-percentile-gate.sh
	@python3 -m unittest scripts/test/raster-zonal-percentile-persistence-online_test.py scripts/test/online-raster-zonal-percentile-fixture_test.py scripts/test/online-hosted-raster-zonal-percentile-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-zonal-percentile-persistence)

.PHONY: test-raster-zonal-percentiles-online-runner
test-raster-zonal-percentiles-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-zonal-percentiles-preparation ## 验证分区多百分位16成功80失败1416次CSV全检及600秒隔离生命周期

.PHONY: test-raster-zonal-percentiles-preparation
test-raster-zonal-percentiles-preparation:
	@bash -n scripts/test/online-hosted-raster-zonal-percentiles-gate.sh
	@python3 -m unittest scripts/test/raster-zonal-percentiles-persistence-online_test.py scripts/test/online-raster-zonal-percentiles-fixture_test.py scripts/test/online-hosted-raster-zonal-percentiles-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-zonal-percentiles-persistence)

.PHONY: test-raster-zonal-class-frequency-online-runner
test-raster-zonal-class-frequency-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-zonal-class-frequency-preparation ## 验证分区分类频数16成功64失败1160次CSV全检及600秒隔离生命周期

.PHONY: test-raster-zonal-class-frequency-preparation
test-raster-zonal-class-frequency-preparation:
	@bash -n scripts/test/online-hosted-raster-zonal-class-frequency-gate.sh
	@python3 -m unittest scripts/test/raster-zonal-class-frequency-persistence-online_test.py scripts/test/online-raster-zonal-class-frequency-fixture_test.py scripts/test/online-hosted-raster-zonal-class-frequency-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-zonal-class-frequency-persistence)

.PHONY: test-raster-zonal-weighted-online-runner
test-raster-zonal-weighted-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-zonal-weighted-preparation ## 验证分区加权16成功80失败1416次CSV全检及600秒隔离生命周期

.PHONY: test-raster-zonal-weighted-preparation
test-raster-zonal-weighted-preparation:
	@bash -n scripts/test/online-hosted-raster-zonal-weighted-gate.sh
	@python3 -m unittest scripts/test/raster-zonal-weighted-persistence-online_test.py scripts/test/online-raster-zonal-weighted-fixture_test.py scripts/test/online-hosted-raster-zonal-weighted-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-zonal-weighted-persistence)

.PHONY: test-raster-zonal-weighted-stddev-online-runner
test-raster-zonal-weighted-stddev-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-zonal-weighted-stddev-preparation ## 验证分区加权16成功98失败1704次CSV全检及600秒隔离生命周期

.PHONY: test-raster-zonal-weighted-stddev-preparation
test-raster-zonal-weighted-stddev-preparation:
	@bash -n scripts/test/online-hosted-raster-zonal-weighted-stddev-gate.sh
	@python3 -m unittest scripts/test/raster-zonal-weighted-stddev-persistence-online_test.py scripts/test/online-raster-zonal-weighted-stddev-fixture_test.py scripts/test/online-hosted-raster-zonal-weighted-stddev-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-zonal-weighted-stddev-persistence)

.PHONY: test-vector-zonal-percentile-online-runner
test-vector-zonal-percentile-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证矢量面分区百分位16成功48失败904次GeoPackage全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-vector-zonal-percentile-gate.sh
	@python3 -m unittest scripts/test/vector-zonal-percentile-persistence-online_test.py scripts/test/online-vector-zonal-percentile-fixture_test.py scripts/test/online-hosted-vector-zonal-percentile-gate_test.py

.PHONY: test-vector-zonal-percentiles-online-runner
test-vector-zonal-percentiles-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证矢量面分区百分位16成功80失败1416次GeoPackage全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-vector-zonal-percentiles-gate.sh
	@python3 -m unittest scripts/test/vector-zonal-percentiles-persistence-online_test.py scripts/test/online-vector-zonal-percentiles-fixture_test.py scripts/test/online-hosted-vector-zonal-percentiles-gate_test.py

.PHONY: test-raster-sample-points-online-runner
test-raster-sample-points-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-sample-points-preparation ## 验证点位栅格采样16成功36失败712次GeoPackage全检及600秒隔离生命周期

.PHONY: test-raster-sample-points-preparation
test-raster-sample-points-preparation:
	@bash -n scripts/test/online-hosted-raster-sample-points-gate.sh
	@bash -n scripts/test/online-hosted-raster-sample-lines-gate.sh
	@bash -n scripts/test/online-hosted-raster-sample-points-bilinear-gate.sh
	@python3 -m unittest scripts/test/raster-sample-points-persistence-online_test.py scripts/test/online-raster-sample-points-fixture_test.py scripts/test/online-raster-sample-lines-fixture_test.py scripts/test/online-hosted-raster-sample-points-gate_test.py
	@python3 -m unittest scripts/test/online-raster-sample-points-bilinear-fixture_test.py scripts/test/raster-sample-points-bilinear-persistence-online_test.py
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run 'RasterSamplePointsHostedApprover' -count=1

.PHONY: test-vector-zonal-class-frequency-online-runner
test-vector-zonal-class-frequency-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条GeoPackage成功链、双语拒绝、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-vector-zonal-class-frequency-gate.sh
	@python3 -m unittest scripts/test/vector-zonal-class-frequency-persistence-online_test.py scripts/test/online-vector-zonal-class-frequency-fixture_test.py scripts/test/online-hosted-vector-zonal-class-frequency-gate_test.py

.PHONY: test-raster-sample-lines-online-runner
test-raster-sample-lines-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条GeoPackage成功链、双语拒绝、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-sample-lines-gate.sh
	@python3 -m unittest scripts/test/raster-sample-lines-persistence-online_test.py scripts/test/online-raster-sample-lines-fixture_test.py scripts/test/online-hosted-raster-sample-lines-gate_test.py

.PHONY: test-raster-elevation-profile-online-runner
test-raster-elevation-profile-online-runner: test-raster-sample-lines-online-runner ## 验证16条DEM剖面GeoPackage保存、52次双语拒绝、968次全检和600秒清理
	@bash -n scripts/test/online-hosted-raster-elevation-profile-gate.sh

.PHONY: test-raster-interpolate-idw-online-runner
test-raster-interpolate-idw-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条COG成功链、双语拒绝、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-interpolate-idw-gate.sh
	@python3 -m unittest scripts/test/raster-interpolate-idw-persistence-online_test.py scripts/test/online-raster-interpolate-idw-fixture_test.py scripts/test/online-hosted-raster-interpolate-idw-gate_test.py

.PHONY: test-raster-interpolate-idw-min-points-online-runner
test-raster-interpolate-idw-min-points-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条COG成功链、54次双语拒绝及1000次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-interpolate-idw-min-points-gate.sh
	@python3 -m unittest scripts/test/raster-interpolate-idw-min-points-persistence-online_test.py scripts/test/online-raster-interpolate-idw-min-points-fixture_test.py scripts/test/online-hosted-raster-interpolate-idw-min-points-gate_test.py

.PHONY: test-raster-interpolate-idw-max-points-online-runner
test-raster-interpolate-idw-max-points-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条COG成功链、78次双语拒绝及1384次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-interpolate-idw-max-points-gate.sh
	@python3 -m unittest scripts/test/raster-interpolate-idw-max-points-persistence-online_test.py scripts/test/online-raster-interpolate-idw-max-points-fixture_test.py scripts/test/online-hosted-raster-interpolate-idw-max-points-gate_test.py

.PHONY: test-raster-interpolate-idw-power-online-runner
test-raster-interpolate-idw-power-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立24条COG成功链、80次双语拒绝及2220次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-interpolate-idw-power-gate.sh
	@python3 -m unittest scripts/test/raster-interpolate-idw-power-persistence-online_test.py scripts/test/online-raster-interpolate-idw-power-fixture_test.py scripts/test/online-hosted-raster-interpolate-idw-power-gate_test.py

.PHONY: test-raster-point-density-online-runner
test-raster-point-density-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条COG成功链、32次双语拒绝及648次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-point-density-gate.sh
	@python3 -m unittest scripts/test/raster-point-density-persistence-online_test.py scripts/test/online-raster-point-density-fixture_test.py scripts/test/online-hosted-raster-point-density-gate_test.py

.PHONY: test-raster-line-density-online-runner
test-raster-line-density-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条COG成功链、40次双语拒绝及776次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-line-density-gate.sh
	@python3 -m unittest scripts/test/raster-line-density-persistence-online_test.py scripts/test/online-raster-line-density-fixture_test.py scripts/test/online-hosted-raster-line-density-gate_test.py

.PHONY: test-raster-line-density-weighted-online-runner
test-raster-line-density-weighted-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条COG成功链、40次双语拒绝及776次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-line-density-weighted-gate.sh
	@python3 -m unittest scripts/test/raster-line-density-weighted-persistence-online_test.py scripts/test/online-raster-line-density-weighted-fixture_test.py scripts/test/online-hosted-raster-line-density-weighted-gate_test.py

.PHONY: test-raster-line-kernel-density-online-runner
test-raster-line-kernel-density-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立24条COG成功链、60次双语拒绝及1740次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-line-kernel-density-gate.sh
	@python3 -m unittest scripts/test/raster-line-kernel-density-persistence-online_test.py scripts/test/online-raster-line-kernel-density-fixture_test.py scripts/test/online-hosted-raster-line-kernel-density-gate_test.py

.PHONY: test-raster-point-kernel-density-online-runner
test-raster-point-kernel-density-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立18条COG成功链、52次双语拒绝及1107次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-point-kernel-density-gate.sh
	@python3 -m unittest scripts/test/raster-point-kernel-density-persistence-online_test.py scripts/test/online-raster-point-kernel-density-fixture_test.py scripts/test/online-hosted-raster-point-kernel-density-gate_test.py

.PHONY: test-raster-point-density-weighted-online-runner
test-raster-point-density-weighted-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立24条COG成功链、64次双语拒绝及1836次全检、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-point-density-weighted-gate.sh
	@python3 -m unittest scripts/test/raster-point-density-weighted-persistence-online_test.py scripts/test/online-raster-point-density-weighted-fixture_test.py scripts/test/online-hosted-raster-point-density-weighted-gate_test.py

.PHONY: test-raster-focal-percentiles-online-runner
test-raster-focal-percentiles-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证独立16条COG成功链、双语拒绝、原字节归档与600秒生命周期
	@bash -n scripts/test/online-hosted-raster-focal-percentiles-gate.sh
	@python3 -m unittest scripts/test/raster-focal-percentiles-persistence-online_test.py scripts/test/online-raster-focal-percentiles-fixture_test.py scripts/test/online-hosted-raster-focal-percentiles-gate_test.py

.PHONY: test-raster-focal-square-seven-online-runner
test-raster-focal-square-seven-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证7×7方窗18成功60双语失败1251次全检及600秒生命周期
	@bash -n scripts/test/online-hosted-raster-focal-square-seven-gate.sh
	@python3 -m unittest scripts/test/raster-focal-square-seven-persistence-online_test.py scripts/test/online-hosted-raster-focal-square-seven-gate_test.py

.PHONY: test-raster-sample-points-bilinear-online-runner
test-raster-sample-points-bilinear-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证双线性点位栅格采样16成功52失败968次GeoPackage全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-raster-sample-points-bilinear-gate.sh
	@python3 -m unittest scripts.test.raster-sample-lines-persistence-online_test.ElevationProfileHostedWorkflowTest
	@python3 -m unittest scripts/test/raster-sample-points-bilinear-persistence-online_test.py scripts/test/online-raster-sample-points-bilinear-fixture_test.py scripts/test/online-hosted-raster-sample-points-bilinear-gate_test.py

.PHONY: test-vector-zonal-weighted-online-runner
test-vector-zonal-weighted-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证矢量面分区加权16成功86失败1512次GeoPackage全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-vector-zonal-weighted-gate.sh
	@python3 -m unittest scripts/test/vector-zonal-weighted-persistence-online_test.py scripts/test/online-vector-zonal-weighted-fixture_test.py scripts/test/online-hosted-vector-zonal-weighted-gate_test.py

.PHONY: test-vector-zonal-weighted-stddev-online-runner
test-vector-zonal-weighted-stddev-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证矢量面分区加权16成功106失败1832次GeoPackage全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-vector-zonal-weighted-stddev-gate.sh
	@python3 -m unittest scripts/test/vector-zonal-weighted-stddev-persistence-online_test.py scripts/test/online-vector-zonal-weighted-stddev-fixture_test.py scripts/test/online-hosted-vector-zonal-weighted-stddev-gate_test.py

.PHONY: test-vector-zonal-area-weighted-online-runner
test-vector-zonal-area-weighted-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证矢量面分区加权16成功76失败1352次GeoPackage全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-vector-zonal-area-weighted-gate.sh
	@python3 -m unittest scripts/test/vector-zonal-area-weighted-persistence-online_test.py scripts/test/online-vector-zonal-area-weighted-fixture_test.py scripts/test/online-hosted-vector-zonal-area-weighted-gate_test.py

.PHONY: test-vector-zonal-area-weighted-stddev-online-runner
test-vector-zonal-area-weighted-stddev-online-runner: test-gate-selection-unit test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit ## 验证矢量面分区加权16成功100失败1736次GeoPackage全检及600秒隔离生命周期
	@bash -n scripts/test/online-hosted-vector-zonal-area-weighted-stddev-gate.sh
	@python3 -m unittest scripts/test/vector-zonal-area-weighted-stddev-persistence-online_test.py scripts/test/online-vector-zonal-area-weighted-stddev-fixture_test.py scripts/test/online-hosted-vector-zonal-area-weighted-stddev-gate_test.py

.PHONY: test-raster-disk-pressure-online-runner
test-raster-disk-pressure-online-runner: test-raster-lineage-observer-unit test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-raster-disk-pressure-preparation ## 验证真实低磁盘拒绝、恢复与隔离磁盘清理

.PHONY: test-raster-disk-pressure-preparation
test-raster-disk-pressure-preparation:
	@bash -n scripts/test/online-hosted-raster-disk-pressure-gate.sh
	@python3 -m unittest scripts/test/raster-disk-pressure-online_test.py scripts/test/online-raster-disk-pressure-fixture_test.py scripts/test/online-hosted-raster-disk-pressure-gate_test.py
	@$(call raster_source_subtest,RasterHostedSourcePreparation/raster-disk-pressure)

.PHONY: test-raster-nibble-capacity-online-runner
test-raster-nibble-capacity-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit test-online-go-fixture-unit ## 验证分类蚕食容量矩阵、资源采样、完整成果与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-nibble-capacity-gate.sh
	@python3 -m unittest scripts/test/raster-nibble-capacity-online_test.py scripts/test/online-raster-nibble-capacity-fixture_test.py scripts/test/online-hosted-raster-nibble-capacity-gate_test.py

.PHONY: test-raster-nibble-online-runner
test-raster-nibble-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证分类蚕食持久化及隔离生命周期
	@bash -n scripts/test/online-hosted-raster-nibble-gate.sh
	@python3 -m unittest scripts/test/raster-nibble-persistence-online_test.py scripts/test/online-raster-nibble-fixture_test.py scripts/test/online-hosted-raster-nibble-gate_test.py

.PHONY: test-raster-focal-statistics-online-runner
test-raster-focal-statistics-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证邻域统计独立 T4、完整 COG 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-focal-statistics-gate.sh
	@python3 -m unittest scripts/test/raster-focal-statistics-persistence-online_test.py scripts/test/online-raster-focal-statistics-fixture_test.py scripts/test/online-hosted-raster-focal-statistics-gate_test.py

.PHONY: test-raster-zonal-statistics-online-runner
test-raster-zonal-statistics-online-runner: test-gate-selection-unit test-online-dispatcher-unit test-online-registration-unit ## 验证分区统计独立 T4 夹具、完整 CSV 与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-zonal-statistics-gate.sh
	@python3 -m unittest scripts/test/raster-zonal-statistics-persistence-online_test.py scripts/test/online-raster-zonal-statistics-fixture_test.py scripts/test/online-hosted-raster-zonal-statistics-gate_test.py

.PHONY: test-vector-rasterize-online-runner
test-vector-rasterize-online-runner: test-gate-selection-unit test-online-registration-unit ## 验证矢量栅格化独立 T4 夹具、断言与生命周期
	@bash -n scripts/test/online-hosted-vector-rasterize-gate.sh
	@python3 -m unittest scripts/test/vector-rasterize-persistence-online_test.py scripts/test/online-vector-rasterize-fixture_test.py scripts/test/online-hosted-vector-rasterize-gate_test.py

.PHONY: test-raster-image-export-online-runner
test-raster-image-export-online-runner: test-online-registration-unit ## 验证普通 PNG/JPEG 导出、真实编辑器参数及其 CI 登记
	@python3 -m unittest scripts/test/raster-image-export-online_test.py
	@python3 -m unittest scripts/test/raster-workflow-online_test.py -k editor
	@node --check --input-type=module < console/frontend/e2e/online/raster-workflow.spec.js

.PHONY: test-raster-workflow-online-runner
test-raster-workflow-online-runner: ## 验证栅格工作流 Online runner 的成果、分支血缘与失败契约
	@python3 -m unittest scripts/test/raster-workflow-online_test.py $(RASTER_WORKFLOW_ONLINE_TEST_ARGS)
	@python3 -m unittest scripts/test/online-hosted-raster-gate_test.py
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run '^TestRasterBranchLineageFixtureIsExclusiveToMainWorkflow$$' -count=1

test-raster-online-runner: test-raster-slope-orthogonal-online-runner test-raster-aspect-orthogonal-online-runner test-raster-hillshade-orthogonal-online-runner test-raster-sight-orthogonal-online-runner test-raster-viewshed-online-runner test-raster-workflow-online-runner test-raster-image-export-online-runner test-raster-boundary-clean-online-runner test-raster-thin-online-runner test-raster-fill-depressions-online-runner test-raster-flow-direction-d8-online-runner test-raster-flow-accumulation-d8-online-runner test-raster-drainage-basins-d8-online-runner test-raster-flow-length-d8-online-runner test-raster-flow-accumulation-area-d8-online-runner test-raster-distance-to-stream-d8-online-runner test-raster-hand-d8-online-runner test-raster-curvature-online-runner test-raster-profile-curvature-online-runner test-raster-cut-fill-online-runner test-raster-surface-area-online-runner test-raster-line-of-sight-online-runner test-raster-tangential-curvature-online-runner test-raster-plan-curvature-online-runner test-raster-tpi-online-runner test-raster-tri-online-runner test-raster-roughness-online-runner test-raster-twi-online-runner test-raster-spi-online-runner test-raster-sieve-online-runner test-raster-focal-percentile-online-runner test-raster-focal-variety-online-runner test-raster-focal-circle-online-runner test-raster-focal-circle-orthogonal-online-runner test-raster-focal-circle-weighted-online-runner test-raster-boundary-clean-two-rounds-online-runner test-raster-region-group-online-runner test-raster-focal-weighted-mean-online-runner test-raster-focal-weighted-stddev-online-runner test-raster-focal-weighted-sum-online-runner test-raster-proximity-rectangular-online-runner test-raster-proximity-orthogonal-online-runner test-raster-sieve-protected-online-runner test-raster-sieve-area-online-runner test-raster-flow-length-upstream-d8-online-runner test-raster-stream-order-d8-online-runner test-raster-stream-shreve-d8-online-runner test-raster-stream-to-vector-d8-online-runner test-raster-stream-link-d8-online-runner test-raster-flow-accumulation-weighted-d8-online-runner test-raster-watershed-d8-online-runner test-raster-subcatchments-d8-online-runner test-raster-snap-pour-points-online-runner test-raster-disk-pressure-online-runner test-raster-proximity-online-runner test-vector-zonal-statistics-online-runner test-raster-focal-mode-online-runner test-raster-band-recommendation-online-runner test-raster-statistics-percentile-online-runner test-raster-statistics-percentiles-online-runner test-raster-zonal-percentile-online-runner test-raster-zonal-percentiles-online-runner test-raster-zonal-class-frequency-online-runner test-raster-zonal-weighted-online-runner test-raster-zonal-weighted-stddev-online-runner test-vector-zonal-percentile-online-runner test-vector-zonal-percentiles-online-runner test-raster-sample-points-online-runner test-raster-sample-points-bilinear-online-runner test-vector-zonal-class-frequency-online-runner test-raster-sample-lines-online-runner test-raster-interpolate-idw-online-runner test-raster-interpolate-idw-min-points-online-runner test-raster-interpolate-idw-max-points-online-runner test-raster-interpolate-idw-power-online-runner test-raster-point-density-online-runner test-raster-line-density-online-runner test-raster-line-density-weighted-online-runner test-raster-line-kernel-density-online-runner test-raster-point-kernel-density-online-runner test-raster-point-density-weighted-online-runner test-raster-focal-percentiles-online-runner test-raster-focal-square-seven-online-runner test-vector-zonal-weighted-online-runner test-vector-zonal-weighted-stddev-online-runner test-vector-zonal-area-weighted-online-runner test-vector-zonal-area-weighted-stddev-online-runner test-raster-nibble-online-runner test-raster-nibble-capacity-online-runner test-raster-focal-statistics-online-runner test-raster-zonal-statistics-online-runner test-vector-rasterize-online-runner test-online-dispatcher-unit test-online-registration-unit test-raster-contour-fixture-unit test-online-go-fixture-unit ## 验证栅格 T4 场景、物理夹具与隔离生命周期
	@bash -n scripts/test/online-hosted-raster-polygonize-gate.sh
	@python3 -m unittest scripts/test/raster-polygonize-persistence-online_test.py scripts/test/online-raster-polygonize-fixture_test.py scripts/test/online-hosted-raster-polygonize-gate_test.py scripts/test/raster-contour-persistence-online_test.py scripts/test/online-raster-minio-fixture_test.py scripts/test/raster-workflow-capacity-online_test.py scripts/test/online-raster-capacity-fixture_test.py scripts/test/online-hosted-raster-capacity-gate_test.py

HDFS_ONLINE_TEST_ARGS ?=
.PHONY: test-iceberg-online-runner
test-iceberg-online-runner: ## 校验 Iceberg 浏览器、独占部署与临时授权夹具
	@bash -n scripts/test/online-hosted-iceberg-gate.sh
	@node --check console/frontend/e2e/online/iceberg-table-read.spec.js
	@python3 scripts/test/iceberg-table-read-online_test.py
	@cd system/backend && go test ./cmd/online-test-fixture -run TestIcebergOnlineIdentity -count=1

.PHONY: test-hdfs-online-runner
test-hdfs-online-runner: test-online-registration-unit test-online-go-fixture-unit ## 验证 HDFS Spark 及 MySQL/Doris 页面 T4、物理夹具与隔离生命周期
	@python3 -m unittest -v scripts/test/hdfs-spark-consumer-flow-online_test.py scripts/test/spark-table-consumer-online_test.py scripts/test/online-hdfs-spark-fixture_test.py scripts/test/online-hosted-hdfs-gate_test.py $(HDFS_ONLINE_TEST_ARGS)
	@node --check --input-type=module < console/frontend/e2e/online/hdfs-spark-consumer-flow.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/spark-multicluster.spec.js

.PHONY: test-elasticsearch-online-runner
test-elasticsearch-online-runner: ## 验证 ES Spark T4 场景、物理夹具与隔离生命周期
	@python3 -m unittest scripts/test/elasticsearch-consumer-flow-online_test.py scripts/test/online-hosted-elasticsearch-gate_test.py scripts/test/online-elasticsearch-consumer-fixture_test.py

.PHONY: test-node-metrics-online-runner
.PHONY: test-node-metrics-online-syntax
test-node-metrics-online-syntax:
	@node --check --input-type=module < console/frontend/e2e/online/platform-node-resources.spec.js

test-node-metrics-online-runner: test-node-metrics-online-syntax test-online-registration-unit ## 验证节点指标 Online 身份边界、浏览器证据与 Hosted 清理
	@bash -n scripts/test/online-hosted-node-metrics-gate.sh
	@python3 -m unittest scripts/test/platform-node-metrics-online_test.py scripts/test/platform-node-metrics-fixture_test.py scripts/test/online-hosted-node-metrics-gate_test.py
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run Metrics -count=1

.PHONY: test-quality-online-runner
test-quality-online-runner: test-online-go-fixture-unit ## 验证 Quality Hosted 准备、身份、事件及退出清理契约
	@python3 scripts/ci/check-quality-bounded-recovery.py --repository "$(CURDIR)"
	@python3 -m unittest scripts/test/quality-dynamic-binding-online_test.py scripts/test/quality-bounded-recovery-online_test.py scripts/test/quality-bounded-recovery-faults_test.py scripts/test/quality-online-fixture_test.py scripts/test/online-quality-postgres-fixture_test.py scripts/test/online-hosted-quality-gate_test.py scripts/ci/check-quality-online-ci-registration_test.py

.PHONY: test-transfer-online-runner
.PHONY: test-transfer-online-syntax
test-transfer-online-syntax:
	@node --check --input-type=module < console/frontend/e2e/online/transfer-relational-sql-etl.spec.js

test-transfer-online-runner: test-transfer-online-syntax test-online-registration-unit test-online-go-fixture-unit ## 验证 Transfer Hosted 身份、只读预检、场景与清理契约
	@bash -n business/scripts/online-transfer-relational-sql-etl-fixture.sh
	@python3 -m unittest scripts/test/online-hosted-transfer-gate_test.py scripts/test/online-transfer-relational-sql-etl-fixture_test.py scripts/test/transfer-relational-sql-etl-online_test.py
	@cd transfer/backend && GOWORK=off go test ./internal/planner -run '^TestHostedWriteFailureTaskContract$$' -count=1

.PHONY: test-transfer-continuous-online-runner
.PHONY: test-transfer-cdc-source-guard
test-transfer-cdc-source-guard: ## 以真实 JVM 验证 CDC 签名、连接截止和重启防重放
	@set -eu; classes=$$(mktemp -d); trap 'rm -rf "$$classes"' EXIT; \
	javac --release 17 -d "$$classes" transfer/connect/src/io/addp/cdc/*.java transfer/connect/test/SourceLeaseProbe.java; \
	cd system/backend && ADDP_TEST_CDC_CONNECT_CLASSPATH="$$classes" go test -count=1 -run '^TestCDCSourceConnectReceiver$$' ./internal/api

.PHONY: test-transfer-connect-management
test-transfer-connect-management: ## 用独占 Connect 和 PostgreSQL 验证运维停采与连接权限
	@bash scripts/test/transfer-connect-management-gate.sh

test-transfer-continuous-online-runner: test-transfer-cdc-source-guard test-online-engine-registration-unit test-online-go-fixture-unit ## 验证连续任务 Hosted 生命周期、业务事实、事件与故障安全契约
	@node --check --input-type=module < console/frontend/e2e/online/continuous-execution-events.spec.js
	@bash -n business/scripts/online-continuous-fixture.sh scripts/test/online-hosted-continuous-gate.sh
	@python3 -m unittest scripts/test/transfer-continuous-events-online_test.py scripts/test/continuous-execution-faults_test.py scripts/test/online-continuous-fixture_test.py scripts/test/online-hosted-continuous-gate_test.py

.PHONY: test-infra-object-barrier-postgres
test-infra-object-barrier-postgres: ## 用独占 PG 验证新建目标的领取观察屏障并自动清理
	@python3 -m scripts.test.infra-object-storage-online_test --postgres-barrier

.PHONY: test-infra-object-online-runner
test-infra-object-online-runner: ## 验证固定版本对象存储 T4 编排与观察器拒绝条件
	@bash -n scripts/test/online-hosted-infra-object-gate.sh
	@bash -n scripts/test/infra-object-source-fixture.sh
	@python3 -m unittest scripts/test/infra-object-storage-online_test.py

.PHONY: test-redis-core-online-runner
test-redis-core-online-runner: ## 验证固定 Redis R1 HTTP 编排、观察器与身份目录，不派发 T4
	@python3 -m py_compile scripts/test/redis-core-http-online.py scripts/test/redis-core-http-preparation.py scripts/test/redis-core-transport.py scripts/test/redis-core-http-online_test.py
	@bash -n scripts/test/online-hosted-redis-core-gate.sh
	@python3 -m unittest scripts/test/redis-core-http-online_test.py

.PHONY: test-notebook-storage-online-runner
test-notebook-storage-online-runner: ## 验证 Notebook 存储 HTTP 编排与拒绝证据
	@bash -n scripts/test/online-hosted-notebook-storage-gate.sh
	@python3 -m unittest scripts/test/develop-notebook-storage-online_test.py
	@cd develop/backend && go test ./internal/api -run '^TestNotebookCatalogCapabilityProbeRequiresBoundedRequest$$' -count=1 -v

.PHONY: test-meta-scan-claim-online-runner
test-meta-scan-claim-online-runner: ## 验证单次 Meta 扫描 Hosted 租约与事件证据
	@bash -n scripts/test/online-hosted-meta-scan-gate.sh
	@python3 -m unittest scripts/test/meta-scan-claim-online_test.py scripts/test/standard-document-storage-online_test.py

.PHONY: test-pg-authorization-online-runner
test-pg-authorization-online-runner: test-online-registration-unit test-online-dispatcher-unit test-online-go-fixture-unit ## 验证 PG 源授权 Online 场景、隔离和清理
	@python3 -m unittest scripts/test/metadata-refresh-scope-online_test.py
	@node --check --input-type=module < console/frontend/e2e/online/pg-source-authorization.spec.js
	@bash -n scripts/test/online-hosted-pg-authorization-gate.sh business/scripts/online-metric-postgres-fixture.sh
	@python3 -m unittest scripts/test/pg-source-authorization-online_test.py scripts/test/online-hosted-pg-authorization-gate_test.py

.PHONY: test-dameng-source-grants-local test-dameng-source-grants-runner
test-dameng-source-grants-local: ## 在本机 ARM64 Docker 运行达梦隔离授权跨服务技术验收
	@python3 -m scripts.test.dameng-source-grants-local-gate --commit "$(or $(DAMENG_LOCAL_COMMIT),HEAD)"

test-dameng-source-grants-runner: ## 离线验证 DM8 源端 SQL 取证与逐表授权验收
	@python3 -m unittest -v scripts/test/dameng-source-grants-online_test.py

.PHONY: test-opengauss-online-runner
.PHONY: test-oceanbase-consumer-source test-oceanbase-online-runner
test-oceanbase-consumer-source: ## 在隔离 OceanBase 实例核对源端计数和消费夹具
	@bash scripts/test/oceanbase-consumer-source-gate.sh

test-oceanbase-online-runner: ## 验证 OceanBase Hosted 生命周期、节点预览与读取计数
	@bash -n scripts/test/online-hosted-oceanbase-gate.sh && bash -n business/scripts/online-oceanbase-consumer-fixture.sh
	@python3 -m unittest scripts/test/online-oceanbase-consumer-fixture_test.py scripts/test/relational-consumer-flow-online_test.py

.PHONY: test-tidb-online-runner
test-tidb-online-runner: ## 验证 TiDB 跨服务消费、节点授权、源端计数和清理
	@bash -n scripts/test/online-hosted-tidb-gate.sh && bash -n business/scripts/online-tidb-consumer-fixture.sh
	@python3 -m unittest scripts/test/online-tidb-consumer-fixture_test.py scripts/test/tidb-node-read-online_test.py scripts/test/relational-consumer-flow-online_test.py

test-opengauss-online-runner: test-online-registration-unit test-online-go-fixture-unit ## 验证 openGauss 精确授权准备、关系消费及 Hosted 隔离清理
	@bash -n scripts/test/online-hosted-opengauss-gate.sh business/scripts/online-opengauss-consumer-fixture.sh
	@python3 -m unittest -v scripts/test/relational-consumer-flow-online_test.py scripts/test/online-hosted-opengauss-gate_test.py scripts/test/online-opengauss-consumer-fixture_test.py $(OPENGAUSS_ONLINE_TEST_ARGS)


# Shared Online regressions have one owner; GNU Make executes each dependency once.
.PHONY: test-online-dispatcher-unit test-gate-selection-unit test-raster-lineage-observer-unit test-online-registration-unit
test-online-dispatcher-unit:
	@python3 -m unittest scripts/test/online-gate_test.py
test-gate-selection-unit:
	@python3 -m unittest scripts/test/changed-gate_test.py
test-raster-lineage-observer-unit:
	@python3 -m unittest scripts/test/online-raster-lineage_test.py
test-online-registration-unit: test-online-engine-registration-unit
	@python3 -m unittest scripts/ci/check-online-ci-registration_test.py
	@python3 scripts/ci/check-online-ci-registration.py --repository "$(CURDIR)"

.NOTPARALLEL: test-catalog-domain-online-runner test-execution-online-ci-runner test-graph-online-runner test-manager-online-runner test-online-runner test-online-core-runner test-raster-online-runner test-security-online-runner test-vector-pmtiles-online-runner test-vector-topology-online-runner test-node-metrics-online-runner test-transfer-online-runner test-highgo-online-runner test-platform-administrator-online-runner test-dev-lifecycle test-infra-runtime-log-lifecycle

.PHONY: test-online-core-runner test-online-go-fixture-unit test-online-engine-registration-unit
test-online-go-fixture-unit:
	@cd system/backend && GOWORK=off go test -v ./cmd/online-test-fixture
test-online-engine-registration-unit:
	@python3 -m unittest scripts/test/online-engine-registration_test.py

test-online-runner: test-online-core-runner test-raster-online-runner ## 运行 Online 分发器和预检器的确定性测试
test-online-core-runner: test-gate-selection-unit test-iceberg-online-runner test-dameng-source-grants-runner test-oceanbase-online-runner test-tidb-online-runner test-redis-core-online-runner test-notebook-storage-online-runner test-meta-scan-claim-online-runner test-ontology-online-runner test-opengauss-online-runner test-execution-retention-online-runner test-execution-events-pagination-runner test-catalog-domain-online-runner test-workflow-runtime-health-online-runner test-sql-pool-online-runner test-starrocks-online-runner test-ftp-online-runner test-common-gaussdb-unit test-security-online-runner test-highgo-online-runner test-pg-authorization-online-runner test-transfer-continuous-online-runner test-transfer-online-runner test-node-metrics-online-runner test-platform-administrator-online-runner test-hdfs-online-runner test-vector-pmtiles-online-runner test-vector-topology-online-runner test-elasticsearch-online-runner test-orchestrator-online-runner test-manager-online-runner test-quality-online-runner test-online-dispatcher-unit test-online-registration-unit test-online-go-fixture-unit test-online-shared-unit
	@python3 -m unittest scripts/test/redis-consumer-flow-online_test.py scripts/test/online-hosted-redis-gate_test.py scripts/test/online-redis-consumer-fixture_test.py

.PHONY: test-online-shared-unit
test-online-shared-unit:
	@python3 -m unittest scripts/test/online-host-gate_test.py scripts/test/online-security-owner-fixture_test.py scripts/test/online-owner-managed-kingbase-gate_test.py scripts/test/online-engine-fixture_test.py scripts/test/online-workbench-mysql-fixture_test.py scripts/test/online-kingbase-consumer-fixture_test.py scripts/test/online-transfer-insert-only-fixture_test.py scripts/test/online-security-transfer-fixture_test.py scripts/test/consumer-engine-recovery-online_test.py scripts/test/consumer-process-stability-online_test.py scripts/test/module-registry-recovery-online_test.py scripts/test/online-hosted-module-registry-gate_test.py scripts/test/transfer-insert-only-mysql-online_test.py scripts/test/metric-service-revision-lifecycle-online_test.py scripts/test/standard-model-reference-deletion-online_test.py scripts/test/enterprise-catalog-publishing-online_test.py scripts/test/workbench-service-consumption-online_test.py scripts/test/manager-hybrid-search-online_test.py


.PHONY: test-ontology-online-runner
test-ontology-online-runner: test-online-go-fixture-unit ## 核验本体发布与受保护单记录 Agent 场景的协议和隔离生命周期
	@bash -n scripts/test/online-hosted-ontology-gate.sh
	@python3 -m unittest scripts/test/ontology-revision-lifecycle-online_test.py scripts/test/ontology-agent-protection-online_test.py scripts/test/online-hosted-ontology-gate_test.py

.PHONY: test-sql-pool-local test-sql-pool-online-runner
test-sql-pool-local: check-node-runtime ## 在本机隔离验收 MySQL 页面超时与恢复
	@python3 scripts/test/sql-pool-local-gate.py --commit "$(or $(SQL_POOL_LOCAL_COMMIT),HEAD)"

test-sql-pool-online-runner: check-node-runtime ## 验证 PostgreSQL 与 MySQL 连接池页面验收的证据约束
	@go test scripts/test/testdata/sql-pool-meta/main.go scripts/test/testdata/sql-pool-meta/main_test.go
	@bash -n scripts/test/online-hosted-sql-pool-gate.sh
	@bash scripts/utils/node-runtime.sh --frontend -c 'cd console/frontend && npm exec --no -- playwright test e2e/online/sql-pool-consumer-flow.spec.js e2e/online/native-preview-authorization.spec.js --config=playwright.online.config.js --list'
	@python3 -m unittest scripts/test/sql-pool-consumer-flow-online_test.py
	@python3 -m unittest scripts/test/sql-pool-local-gate_test.py

.PHONY: test-workflow-runtime-health-online-runner
test-workflow-runtime-health-online-runner: test-online-dispatcher-unit test-online-registration-unit ## 验证三组原生 Runtime 健康故障的隔离、恢复与标准登记
	@bash -n scripts/dev/start.sh scripts/test/online-hosted-workflow-health-gate.sh scripts/utils/hosted-product-runtime.sh
	@python3 -m unittest scripts/test/workflow-runtime-health-recovery-online_test.py scripts/test/online-hosted-workflow-health-gate_test.py
	@python3 scripts/ci/check-engine-startup-isolation.py --repository "$(CURDIR)"
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run WorkflowRuntimeHealth -count=1

test-release: ## 运行指定 T5 发布套件；用法：make test-release RELEASE_SUITE=common-python-cli
	@python3 scripts/test/release-gate.py --repository "$(CURDIR)" --suite "$(RELEASE_SUITE)"

.PHONY: test-workflow-security
test-workflow-security: ## 使用固定版本 zizmor 审计发布工作流
	@python3 scripts/test/workflow-security-gate.py --repository "$(CURDIR)"

.PHONY: test-dependency-security
test-dependency-security: check-node-runtime ## 生成 Go 与前端依赖漏洞报告，不以既有漏洞阻断
	@output="$${ADDP_SECURITY_SCAN_OUTPUT:-$$(mktemp -d)}"; \
		mkdir -p "$$output"; \
		python3 scripts/test/dependency-security-scan.py \
			--repository "$(CURDIR)" \
			--output "$$output" \
			--govulncheck "$${GOVULNCHECK:-govulncheck}" \
			--npm-registry "$${NPM_REGISTRY:-https://registry.npmjs.org}"

test-release-runner: ## 运行 T5 分发器和 CI 登记检查的确定性测试
	@python3 -m unittest scripts/test/release-gate_test.py scripts/test/opengauss-official-media-release-gate_test.py scripts/test/gaussdb-official-media-release-gate_test.py scripts/test/kingbase-official-media-release-gate_test.py scripts/test/dameng-official-media-release-gate_test.py scripts/test/workflow-security-gate_test.py scripts/ci/check-release-ci-registration_test.py
	@python3 scripts/ci/check-release-ci-registration.py --repository "$(CURDIR)"

.PHONY: test-gaussdb-official-media-release
test-gaussdb-official-media-release:
	@python3 scripts/test/gaussdb-official-media-release-gate.py

.PHONY: test-gaussdb-certification-build
test-gaussdb-certification-build: ## 验证 GaussDB 四平台构建及宿主驱动共存，不代替原生验收
	@python3 scripts/test/gaussdb-official-media-release-gate.py --compile-only

.PHONY: test-infra-runtime-log-lifecycle
test-infra-runtime-log-lifecycle: test-metrics-sources test-monitor-http-local-runner test-monitor-traces-local-runner ## 验证 Infra 日志及指标的启动选择、隔离和失败边界
	@python3 -m unittest scripts/test/infra-runtime-log-lifecycle_test.py scripts/test/metrics-http-budget_test.py scripts/test/trace-deployment-config_test.py scripts/test/trace-capacity_test.py scripts/test/postgres-metrics-lifecycle_test.py

.PHONY: test-gdal-native-lifecycle
test-gdal-native-lifecycle: ## 验证 GDAL/Arrow 原生来源、准备事务和两个 Runtime 消费者
	@bash -n scripts/dev/gdal-env.sh
	@bash -n scripts/dev/geopython-workflow.sh
	@python3 -m unittest scripts/test/gdal-native-lifecycle_test.py scripts.test.changed-gate_test.ChangedGateTest.test_native_gdal_preparation_selects_both_real_consumers

.PHONY: test-engines-duckdb-postgres-scanner
test-engines-duckdb-postgres-scanner: ## 构建并验证与 DuckDB Runtime 绑定的 PostgreSQL 扫描器
	@bash scripts/test/engines-duckdb-postgres-scanner-gate.sh

.PHONY: test-dev-lifecycle
test-dev-lifecycle: test-gdal-native-lifecycle test-infra-runtime-log-lifecycle ## 验证 Swagger 增量、增量重启、批量端口检查、构建指纹、Runtime 并发与安装锁
	@bash -n scripts/dev/model3d-workflow.sh
	@bash -n scripts/dev/document-workflow.sh
	@bash -n scripts/dev/pointcloud-workflow.sh
	@bash -n scripts/dev/spark-workflow.sh
	@bash -n scripts/dev/geopython-workflow.sh
	@bash -n scripts/dev/gdal-env.sh
	@bash -n scripts/dev/raster-mosaic-runtime.sh
	@for script in scripts/dev/restart.sh scripts/dev/start.sh scripts/dev/stop.sh scripts/dev/ports.sh scripts/dev/worker-units.sh scripts/dev/lifecycle-lock.sh scripts/dev/build-identity.sh scripts/dev/jupyter-env.sh scripts/infra/ports.sh scripts/infra/up.sh scripts/infra/down.sh scripts/infra/status.sh scripts/prod/setup-env.sh scripts/prod/start.sh scripts/prod/stop.sh scripts/prod/wait-infra.sh scripts/utils/observability-env.sh scripts/test/infra-port-resolution.sh scripts/swagger/gen-swagger.sh scripts/test/dev-lifecycle-and-build.sh scripts/test/system-runtime-log-gate.sh scripts/test/monitor-metrics-gate.sh scripts/test/monitor-traces-gate.sh; do bash -n "$$script" || exit 1; done
	@python3 -m unittest scripts/test/pointcloud-native-lifecycle_test.py scripts/test/document-native-lifecycle_test.py scripts/test/metrics-deployment-config_test.py scripts/test/dev-process-metrics-plan_test.py scripts/test/dev-worker-units_test.py scripts/test/model3d-linux-images_test.py scripts/test/model3d-native-lifecycle_test.py scripts/test/keepalive-append_test.py scripts/test/python-dependency-sync_test.py scripts/test/runtime-start-failure-policy_test.py
	@bash scripts/test/infra-port-resolution.sh
	@bash scripts/test/dev-lifecycle-and-build.sh
	@cd common && go test ./schema ./repository ./dataprotection/projectionstore
	@for module in security meta quality transfer; do (cd $$module/backend && go test -tags sqlite_load_extension ./cmd/... -run '^$$') || exit 1; done

test-infra-backup: ## 验证备份清单、隔离路径及恢复容器所有权防线
	@python3 -m unittest scripts/test/infra_backup_test.py

.PHONY: test-go-dependency-policy
test-go-dependency-policy: ## 验证 Go 依赖规约检查器并核对当前版本
	@python3 scripts/test/check-deps-version_test.py
	@bash scripts/utils/check-deps-version.sh

.PHONY: test-build-registration
test-build-registration: ## 验证产品镜像构建登记与影响范围选择
	@bash -n scripts/build/build-images.sh
	@python3 scripts/build/deepforest/test_rebuild.py
	@python3 scripts/ci/check-build-registration_test.py
	@python3 scripts/ci/select-image-services_test.py
	@python3 scripts/ci/check-build-registration.py --repository "$(CURDIR)"

.PHONY: test-infra-minio-cache
test-infra-minio-cache: ## 验证 MinIO 构建缓存输入、隔离和失败传播契约
	@python3 -m unittest scripts/ci/minio-build-cache_test.py

.PHONY: test-main-publication
test-main-publication: ## 验证共享 main 续办、基线检查与发布锁
	@bash -n scripts/ci/publish-main.sh
	@python3 scripts/ci/publish-main_test.py

test-platform: check-node-runtime ## 运行无外部服务依赖的平台一致性门禁
	@$(MAKE) test-platform-preflight
	@$(MAKE) test-platform-checks

.PHONY: test-platform-preflight test-platform-checks
test-platform-preflight:
	@$(MAKE) test-python-ci-registration
	@$(MAKE) test-main-publication
	@$(MAKE) test-build-registration
	@python3 scripts/ci/select-module-gate_test.py
	@python3 scripts/test/changed-gate_test.py

# Run lifecycle and Online checks in one Make invocation so shared prerequisites run once.
test-platform-checks:
	@$(MAKE) test-execution-fixtures
	@$(MAKE) test-projection-store-ownership
	@$(MAKE) test-common-frontend
	@[ "$${PLATFORM_FORMAT_DOCS:-}" = unaffected ] || $(MAKE) test-format-documentation
	@$(MAKE) test-infra-minio-cache
	@$(MAKE) test-platform-review
	@$(MAKE) test-vector-topology-capacity-runner test-dev-lifecycle $${PLATFORM_ONLINE_TARGETS:-test-online-runner} -j1 $(if $(filter success,$(PLATFORM_PREFLIGHT)),-o test-gate-selection-unit)
	@$(MAKE) test-infra-backup
	@$(MAKE) test-platform-oceanbase-cluster-runner test-platform-oceanbase-local-vm-runner
	@$(MAKE) test-business-config
	@$(MAKE) test-book
	@$(MAKE) test-local-ci-runner
	@if [ "$${ADDP_PLATFORM_PREPARED:-}" = true ]; then \
		echo "Platform workflow already completed Node runtime and development-environment checks"; \
	else \
		$(MAKE) test-node-runtime; \
		$(MAKE) test-dev-environment; \
	fi
	@$(MAKE) test-node-dependencies
	@$(MAKE) test-infra-postgresql-init
	@$(MAKE) test-system-iam-runner
	@$(MAKE) test-ontology-postgres-policy
	@$(MAKE) test-ontology-infra-config
	@$(MAKE) test-go-dependency-policy
	@$(MAKE) test-compose-release
	@$(MAKE) test-k3s-pilot
	@$(MAKE) test-k3s-release
	@$(MAKE) test-frontend-ci-registration
	@$(MAKE) test-t2-ci-registration
	@python3 scripts/ci/check-release-eligibility_test.py
	@$(MAKE) test-release-runner
	@$(MAKE) test-workflow-security
	@python3 scripts/ci/update-cli-version_test.py
	@python3 scripts/test/module-gate_test.py
	@$(MAKE) test-engine-plugin-registration
	@$(MAKE) test-engine-startup-isolation
	@$(MAKE) test-authorization

.PHONY: test-platform-review
test-platform-review: ## 核验平台能力来源、覆盖与不可变发布快照，拒绝来源漂移
	@cd ontology/backend && GOWORK=off go test ./internal/platform -count=1

.PHONY: test-format-documentation
test-format-documentation: ## 核验 datatype / format / layout 文档与内置格式注册事实一致
	@cd common && GOWORK=off go test ./format/builtin -run '^TestFormatDocumentation$$' -count=1

.PHONY: test-python-ci-registration
test-python-ci-registration: ## 校验 Python 模块与已登记 owner Runtime 的 Make / CI 一致性
	@python3 scripts/ci/check-python-ci-registration.py --repository "$(CURDIR)"
	@python3 scripts/ci/check-python-ci-registration_test.py

test-frontend-ci-registration: ## 校验前端 CI 登记和浏览器夹具隔离
	@python3 scripts/ci/check-frontend-ci-registration_test.py
	@python3 scripts/ci/check-frontend-ci-registration.py --repository "$(CURDIR)"

test-book: ## 校验《数据治理100问》源稿目录、编号和延伸阅读链接
	@python3 docs/books/数据治理100问/tools/validate.py
	@python3 docs/books/数据治理100问/tools/book_sources_test.py
	@python3 docs/books/数据治理100问/tools/release_tools_test.py

test-engine-plugin-registration: ## 校验内置 Engine Plugin 聚合登记的唯一性和完整性
	@python3 scripts/ci/check-engine-plugin-registration_test.py
	@python3 scripts/ci/check-engine-plugin-registration.py --repository "$(CURDIR)"

test-engine-startup-isolation: ## 校验模块启动不依赖 Engine Instance 或可选 Engine Runtime
	@python3 scripts/ci/check-engine-startup-isolation_test.py
	@python3 scripts/ci/check-engine-startup-isolation.py --repository "$(CURDIR)"
	@python3 -m py_compile common-python/addp_common/client/runtime_registration.py engines/geopython-workflow/api_server.py engines/spark-workflow/api_server.py engines/model3d-workflow/api_server.py engines/pointcloud-workflow/api_server.py engines/document-workflow/api_server.py
	@cd common && go test ./client -run 'TestRegisterRuntimeEngine' -count=1
	@cd system/backend && go test ./internal/service ./internal/api -run 'Test(UpdateMetadataAndLifecycleDoesNotProbeOfflineEngine|HealthCheckerRetriesOfflineRuntimeUntilItIsReady|HealthCheckerIsolatesOfflineEngineFromOtherInstances|RegisterRuntimeEnginePreservesStableAdvertisedHost)' -count=1
	@cd engines/duckdb && go test ./cmd/server ./internal/config -count=1
	@cd inference/backend && go test ./cmd/server ./internal/config -count=1

# Scope the sanitized recipe shell to frontend gates, including npm lifecycle scripts.
test-%-frontend: SHELL := /bin/bash scripts/utils/node-runtime.sh --frontend

test-model-frontend: check-node-runtime ## 运行 Model 前端状态、交互与浏览器回归测试
	@cd model/frontend && npm test
	@cd model/frontend && npm run test:e2e
	@cd model/frontend && npm run build

test-quality-frontend: check-node-runtime ## 运行 Quality 前端路由、浏览器与构建门禁
	@cd quality/frontend && npm run test:route
	@cd quality/frontend && npm run test:e2e
	@cd quality/frontend && npm run build

test-security-frontend: check-node-runtime ## 运行 Security 前端确定性测试、浏览器回归与构建
	@cd security/frontend && npm test
	@cd security/frontend && npm run test:e2e
	@cd security/frontend && npm run build

test-agent-frontend: check-node-runtime ## 运行 Agent 前端确定性测试、浏览器回归与构建门禁
	@cd agent/frontend && npm test
	@cd agent/frontend && npm run test:e2e
	@cd agent/frontend && npm run build

test-asset-frontend: check-node-runtime ## 运行 Asset 前端确定性测试与构建
	@cd asset/frontend && npm test
	@cd asset/frontend && npm run build

test-catalog-frontend: check-node-runtime ## 运行 Catalog 前端路由状态测试与构建
	@cd catalog/frontend && npm test
	@cd catalog/frontend && npm run build

test-console-frontend: check-node-runtime ## 运行 Console 前端确定性测试、浏览器回归与构建
	@cd console/frontend && npm test
	@cd console/frontend && npm run test:e2e -- $(CONSOLE_FRONTEND_BROWSER_ARGS)
	@cd console/frontend && npm run build

test-common-frontend: check-node-runtime ## 运行共享前端组件、契约与唯一所有权门禁
	@npm --prefix common-frontend test

test-develop-frontend: check-node-runtime ## 运行 Develop 前端确定性测试与构建
	@cd develop/frontend && npm run test:workflow
	@cd develop/frontend && npm run test:e2e
	@cd develop/frontend && npm run build

test-graph-frontend: check-node-runtime ## 运行 Graph 前端确定性测试与构建
	@cd graph/frontend && npm test
	@cd graph/frontend && npm run build

test-inference-frontend: check-node-runtime ## 运行 Inference 前端确定性测试、浏览器回归与构建
	@cd inference/frontend && npm test
	@cd inference/frontend && npm run test:e2e
	@cd inference/frontend && npm run build

test-manager-frontend: check-node-runtime ## 运行 Manager 前端确定性测试与构建
	@cd manager/frontend && npm test
	@cd manager/frontend && npm run test:e2e
	@cd manager/frontend && npm run build

test-meta-frontend: check-node-runtime ## 运行 Meta 前端确定性测试与构建
	@cd meta/frontend && npm test
	@cd meta/frontend && npm run build

test-monitor-frontend: check-node-runtime ## 运行 Monitor 前端确定性测试、诊断浏览器回归与构建
	@cd monitor/frontend && npm test
	@cd monitor/frontend && npm run test:e2e -- $(MONITOR_FRONTEND_BROWSER_ARGS)
	@cd monitor/frontend && npm run build

test-orchestrator-frontend: check-node-runtime ## 运行 Orchestrator 前端确定性测试、编辑器与路由浏览器回归及构建
	@cd orchestrator/frontend && npm test
	@cd orchestrator/frontend && npm run test:e2e:routes
	@cd orchestrator/frontend && npm run build

test-portal-frontend: check-node-runtime ## 运行 Portal 前端确定性测试、浏览器回归与构建
	@cd portal/frontend && npm test
	@cd portal/frontend && npm run test:e2e
	@cd portal/frontend && npm run build

test-service-frontend: check-node-runtime ## 运行 Service 前端确定性测试与构建
	@cd service/frontend && npm test
	@cd service/frontend && npm run build

test-standard-frontend: check-node-runtime ## 运行 Standard 前端确定性测试与构建
	@cd standard/frontend && npm test
	@cd standard/frontend && npm run test:e2e
	@cd standard/frontend && npm run build

test-system-frontend: check-node-runtime ## 运行 System 前端确定性测试与构建
	@cd system/frontend && npm test
	@cd system/frontend && npm run test:e2e -- $(SYSTEM_FRONTEND_BROWSER_ARGS)
	@cd system/frontend && npm run build

test-transfer-frontend: check-node-runtime ## 运行 Transfer 前端确定性测试与构建
	@cd transfer/frontend && npm test
	@cd transfer/frontend && npm run test:e2e
	@cd transfer/frontend && npm run build

.PHONY: test-knowledge-frontend
test-knowledge-frontend: check-node-runtime ## 运行 Knowledge 前端、权限与浏览器回归
	@cd knowledge/frontend && npm test
	@cd knowledge/frontend && npm run test:e2e
	@cd knowledge/frontend && npm run build

.PHONY: test-onemap-frontend
test-onemap-frontend: check-node-runtime ## 运行 OneMap 前端壳层测试与构建
	@cd onemap/frontend && npm test
	@cd onemap/frontend && npm run build

.PHONY: test-ontology-frontend
test-ontology-frontend: check-node-runtime ## 运行 Ontology 前端状态契约、浏览器交互与构建
	@cd ontology/frontend && npm test
	@cd ontology/frontend && npm run test:e2e
	@cd ontology/frontend && npm run build

test-workbench-frontend: check-node-runtime ## 运行 Workbench 前端确定性测试与构建
	@cd workbench/frontend && npm test
	@cd workbench/frontend && npm run test:e2e
	@cd workbench/frontend && npm run build

test-go: ## 校验依赖文件并使用临时 workspace 运行全部已跟踪 Go 模块测试
	@set -e; \
	workspace_dir="$$(mktemp -d)"; \
	trap 'rm -rf "$$workspace_dir"' EXIT; \
	workspace_file="$$workspace_dir/go.work"; \
	modules="$$(git ls-files -- 'go.mod' '**/go.mod' | sed 's#/go.mod$$##; s#^go.mod$$#.#')"; \
	summary_file="$${ADDP_CI_SUMMARY_FILE:-}"; \
	write_summary() { \
		[ -n "$$summary_file" ] || return 0; \
		{ \
			echo "### Go workspace details"; \
			echo; \
			echo "- Result: $$1"; \
			echo "- Module: $$2"; \
			echo "- Phase: $$3"; \
		} > "$$summary_file"; \
	}; \
	if [ -z "$$modules" ]; then \
		echo "$(RED)仓库中没有已跟踪的 Go 模块$(NC)" >&2; \
		write_summary failure repository module-discovery; \
		exit 1; \
	fi; \
	GOWORK="$$workspace_file" go work init $$(printf '%s\n' "$$modules" | sed "s#^#$(CURDIR)/#"); \
	for module in $$modules; do \
		echo "$(GREEN)校验 $$module go.mod/go.sum...$(NC)"; \
		if ! (cd "$$module" && GOWORK=off go mod tidy -diff); then \
			write_summary failure "$$module" go-mod-tidy; \
			exit 1; \
		fi; \
		echo "$(GREEN)运行 $$module 测试...$(NC)"; \
		if ! (cd "$$module" && ADDP_OBSERVABILITY_TRACES_ENABLED=false ADDP_TRACE_DEPLOYMENTS= MONITOR_TEMPO_URL= MONITOR_TRACE_TLS_DIR= GOWORK="$$workspace_file" go test ./...); then \
			write_summary failure "$$module" go-test; \
			exit 1; \
		fi; \
		if [ "$$module" = common ]; then \
			if ! (cd "$$module" && CGO_ENABLED=0 GOWORK="$$workspace_file" go test ./processmetrics); then \
				write_summary failure "$$module" process-metrics-without-cgo; \
				exit 1; \
			fi; \
		fi; \
	done; \
	module_count="$$(printf '%s\n' "$$modules" | wc -l | tr -d ' ')"; \
	write_summary success "$$module_count modules" tidy-and-test

compare-agent-eval: ## 比较两份仓库外 Agent v2 评测报告
	@bash scripts/test/agent-evaluation-gate.sh compare

compare-agent-eval-release: ## 按正式发布基线策略比较两份 Agent v2 报告
	@bash scripts/test/agent-evaluation-gate.sh compare-release

authorization-generate: ## 从 Manifest 生成 owner-local 常量和 System Tool Catalog
	@cd common && go run ./authorization/cmd/manifest --generate-owner-constants --repository-root ..
	@cd common && go run ./authorization/cmd/manifest --generate-tool-catalog --repository-root ..

.PHONY: test-production-owner-registration
test-production-owner-registration: ## 校验生产者统一装配、最小机器权限与独立 CI 登记（不启动服务）
	@cd common && GOWORK=off go test ./production ./client ./authorization/... -count=1
	@cd common && GOWORK=off go run ./authorization/cmd/manifest --check-production-owners --repository-root .. > /tmp/addp-production-owners.json
	@cd system/backend && GOWORK=off go test ./internal/api
	@cd meta/backend && GOWORK=off go test ./cmd/server ./cmd/worker ./internal/service

test-authorization: ## 校验 IAM Manifest、生成常量和授权覆盖报告
	@$(MAKE) test-production-owner-registration
	@cd common && go run ./authorization/cmd/manifest --check --repository-root .. > /tmp/addp-authorization-catalog.json
	@cd common && go run ./authorization/cmd/manifest --check-owner-constants --repository-root .. > /tmp/addp-owner-constants.json
	@cd common && go run ./authorization/cmd/manifest --check-tool-catalog --repository-root .. > /tmp/addp-system-tool-catalog.json
	@cd common && go run ./authorization/cmd/manifest --check-sql-seed --repository-root .. > /tmp/addp-iam-catalog-seed.json
	@cd common && go run ./authorization/cmd/manifest --coverage-report --repository-root .. > /tmp/addp-authorization-coverage.json
	@$(MAKE) test-swagger

.PHONY: test-swagger
test-swagger: ## 校验 Swagger 检查脚本与全模块路由覆盖
	@python3 scripts/test/swagger-route-coverage_test.py
	@bash scripts/swagger/check-route-coverage.sh $${ADDP_SWAGGER_TARGETS:-all}

test: check-node-runtime test-platform test-go test-common-python test-agent-eval test-copilot test-knowledge \
	test-ai-workflow test-document-workflow test-jupyter test-math-workflow test-pointcloud-workflow test-geopython-workflow test-raster-mosaic-runtime test-model3d-workflow test-supermap-workflow test-spark-workflow \
	test-agent-frontend test-asset-frontend test-catalog-frontend test-console-frontend test-develop-frontend \
	test-graph-frontend test-inference-frontend test-manager-frontend test-meta-frontend \
	test-model-frontend test-monitor-frontend test-orchestrator-frontend test-portal-frontend \
	test-quality-frontend test-security-frontend test-service-frontend test-standard-frontend test-system-frontend \
	test-transfer-frontend test-workbench-frontend test-ontology-frontend test-knowledge-frontend test-onemap-frontend ## 运行全部无外部服务的确定性测试与构建门禁
	@echo "$(GREEN)全部确定性测试与构建门禁完成$(NC)"

init-minio: ## 初始化 MinIO buckets（包括 PMTiles 快显缓存等）
	@./scripts/infra/init-minio.sh

init-redis: ## 检查 Redis 缓存、事件和分布式锁
	@./scripts/infra/init-redis.sh

registry-start: ## 启动本地 Docker Registry（镜像构建必需）
	@echo "$(GREEN)启动本地 Docker Registry...$(NC)"
	@./scripts/registry/start.sh

registry-status: ## 检查本地 Docker Registry 状态
	@./scripts/registry/check.sh

# ==================== 生产环境脚本入口 ====================

prod-start: ## 启动完整生产环境
	@bash scripts/prod/start.sh

prod-restart: ## 重启完整生产环境
	@bash scripts/prod/stop.sh
	@bash scripts/prod/start.sh

prod-stop: ## 停止平台与 Runtime 容器，保留基础设施和数据卷
	@bash scripts/prod/stop.sh

prod-health: ## 检查生产环境服务健康状态
	@bash scripts/prod/health-check.sh

.PHONY: test-system-runtime-log
test-system-runtime-log: ## 隔离验证模块运行日志采集、授权、持久化和实例隔离
	@bash scripts/test/system-runtime-log-gate.sh

.PHONY: test-system-infra-configuration
test-system-infra-configuration: ## 独占验证基础设施配置、安全审计和 Redis 到 Valkey 的参数迁移
	@bash scripts/test/system-infra-configuration-gate.sh

.PHONY: test-common-hdfs-unit test-common-hdfs
.PHONY: test-common-parquet
test-common-parquet: ## Parquet/GeoParquet 格式读写、数据项组织与 Decimal 精确读写回归
	@cd common && GOWORK=off go test ./format/... ./dataitem/... -count=1
	@cd manager/backend && GOWORK=off go test ./internal/preview -count=1
	@cd meta/backend && GOWORK=off go test ./internal/metaenrich ./internal/scanprocessor -count=1
	@cd transfer/backend && GOWORK=off go test ./internal/executor ./internal/planner -count=1

test-common-hdfs-unit: ## HDFS 管理根边界、WebHDFS 协议和只读能力确定性验证
	@cd common && GOWORK=off go test ./resourcetree ./engine/plugins/hdfs ./engine/plugins ./engine/plugin -count=1
	@cd develop/backend && GOWORK=off go test ./internal/service -count=1

test-common-hdfs: ## 独占 HDFS/PostGIS/MinIO 及真实 Spark Worker 读取和成果保存门禁
	@bash scripts/test/common-hdfs-gate.sh

test-common-elasticsearch-unit: ## ES 插件、通用文档预览和单层目录扫描确定性测试
	@cd common && GOWORK=off go test ./engine/plugins/elasticsearch ./resourcetree ./query -count=1
	@cd manager/backend && GOWORK=off go test ./internal/preview -count=1
	@cd meta/backend && GOWORK=off go test ./internal/scanruntime -count=1
	@cd develop/backend && GOWORK=off go test ./internal/api ./internal/service -count=1

test-common-elasticsearch: ## 独占 ES 与 Spark Worker 验证插件、预览、扫描和索引分布式读取
	@bash scripts/test/common-elasticsearch-gate.sh $(COMMON_ELASTICSEARCH_TEST_ARGS)

.PHONY: test-business-redis
test-business-redis: ## 独占 Redis 验证 Business 认证、原生样例、幂等与重启持久化
	@bash scripts/test/business-redis-gate.sh

.PHONY: test-common-redis test-common-redis-unit
test-common-redis-unit: ## Redis 连接、键值数据集与内容读取预算与 System 加密登记确定性测试
	@cd common && GOWORK=off go test ./datatype ./engine/plugin ./resourcetree -count=1
	@cd common && GOWORK=off go test ./engine/plugins/redis -run '^Test(ConnectionValidation|AuthenticatedConnection|TLS|ConnectionRejects|Redis)' -count=1
	@cd system/backend && GOWORK=off go test ./internal/service -run '^TestRedisRegistration' -count=1
	@cd system/backend && GOWORK=off go test ./internal/api -run '^TestRedisCatalogRequests' -count=1
	@cd manager/backend && GOWORK=off go test ./internal/preview -count=1
	@cd manager/backend && GOWORK=off go test ./internal/api -run '^TestPreview(Protection|Catalog)' -count=1
	@cd meta/backend && GOWORK=off go test ./internal/scanruntime -count=1

.PHONY: test-redis-core-runner
test-redis-core-runner: ## 验证核心 Redis 门禁必须执行真实用例及拒绝跳过
	@bash -n scripts/test/common-redis-core-gate.sh scripts/test/common-redis-core-contract.sh scripts/test/redis-owned-fixture.sh
	@python3 scripts/test/redis-core-gate_test.py

.PHONY: test-redis-core-wiring
test-redis-core-wiring: ## 只预验固定产品身份与跨进程接线，完整门禁仍为 test-common-redis-core
	@: "$${ADDP_SYSTEM_POSTGRES_TEST_DSN:?disposable System IAM PostgreSQL gate DSN required}"
	@ADDP_REDIS_CORE_T2=1 bash scripts/test/redis-owned-fixture.sh $(MAKE) test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--test redis-core-wiring"

.PHONY: test-common-redis-core
test-common-redis-core: ## 独占验证 Redis、Valkey 核心语义及选定状态的停写迁移
	@bash scripts/test/common-redis-core-gate.sh $(REDIS_CORE_TEST_ARGS)

test-common-redis: ## 独占 Redis 验证 Common、System、Meta、Manager 键值数据集消费链路
	@bash scripts/test/common-redis-gate.sh

.PHONY: test-monitor-metrics
test-monitor-metrics: ## 隔离验证 Prometheus mTLS、真实采样、限额、故障恢复和持久化
	@python3 scripts/test/metrics-http-budget.py bash scripts/test/monitor-metrics-gate.sh $(MONITOR_METRICS_TEST_ARGS)

.PHONY: build-frontend-metrics-source
build-frontend-metrics-source: ## 构建部署节点的前端采集程序，指定 FRONTEND_METRICS_BINARY 绝对路径
	@test -n "$(FRONTEND_METRICS_BINARY)" && test "$(patsubst /%,/,$(FRONTEND_METRICS_BINARY))" = /
	@cd monitor/backend && GOWORK=off go build -o "$(FRONTEND_METRICS_BINARY)" ./cmd/frontend-metrics-source

.PHONY: test-monitor-cdc-source-unit
test-monitor-cdc-source-unit: ## CDC 固定指标、缺样语义和有界读取 T1
	@cd monitor/backend && GOWORK=off go test ./internal/cdcsource ./cmd/cdc-metrics-source ./cmd/meilisearch-metrics-source ./internal/sourceserver -count=1

.PHONY: test-monitor-cdc-admission-t2
test-monitor-cdc-admission-t2: ## 在既有隔离 CDC 门禁中验证真实来源的统一准入与失败隔离
	@test -n "$(ADDP_CDC_ADMISSION_FILE)" || { echo 'Requires the owned CDC metrics fixture'; exit 1; }
	@cd monitor/backend && GOWORK=off go test ./internal/metricsdiscovery -run '^TestIntegrationCDCDynamicAdmissionIsolation$$' -count=1 -v
	@cd monitor/backend && GOWORK=off go test ./internal/resourcequery -run '^TestIntegrationCDCMetricQueries$$' -count=1 -v

.PHONY: test-monitor-cdc-discovery-unit
test-monitor-cdc-discovery-unit: ## CDC 部署事实、私有身份、统一发现与预算 T1
	@cd common && GOWORK=off go test ./models -count=1
	@cd system/backend && GOWORK=off go test ./internal/service -run 'Test(CDC|InfrastructureComponent|EngineMetrics|DeploymentDiscovery)' -count=1
	@cd monitor/backend && GOWORK=off go test ./internal/metricsdiscovery -count=1
	@python3 -m unittest scripts/test/metrics-project_test.py scripts/test/business-deployments_test.py

.PHONY: test-monitor-metrics-config
test-monitor-metrics-config: test-metrics-sources ## 验证指标配置与服务部署意图 T1，不启动服务或实源
	@python3 -m unittest scripts/test/metrics-deployment-config_test.py

.PHONY: test-metrics-sources
test-metrics-sources: test-metrics-project test-metrics-source-recovery test-node-metrics-recovery ## 验证统一采集管理的范围、配置隔离、只读状态与失败汇总
	@python3 -m unittest scripts/test/metrics-sources_test.py
	@python3 -m unittest scripts.test.postgres-metrics-lifecycle_test.LifecycleTest.test_full_start_recovery_selection_and_optional_failure_are_executable scripts.test.postgres-metrics-lifecycle_test.LifecycleTest.test_recovery_uses_unified_entry_for_both_scopes_and_preserves_failure scripts.test.postgres-metrics-lifecycle_test.LifecycleTest.test_recovery_requires_explicit_up_after_project_rename

.PHONY: test-metrics-project
test-metrics-project: ## 验证统一项目的精确服务选择与旧来源显式退役边界
	@python3 -m unittest scripts/test/metrics-project_test.py

.PHONY: test-metrics-source-recovery
test-metrics-source-recovery: ## 验证 Redis/MinIO 既有来源恢复、私有卷只读校验及拒绝边界
	@python3 -m unittest scripts/test/metrics-source-recovery_test.py

.PHONY: test-node-metrics-recovery
test-node-metrics-recovery: ## 主机既有来源恢复、安装证明和失败清理 T1
	@python3 -m unittest scripts/test/node-metrics-recovery_test.py

.PHONY: test-monitor-minio-observation-unit test-monitor-minio-observation
test-monitor-minio-observation-unit: test-metrics-source-recovery ## MinIO 固定指标、来源边界、专用账号和失败关闭 T1
	@python3 -m unittest scripts/test/minio-observation-lifecycle_test.py
	@cd monitor/backend && GOWORK=off go test ./internal/miniosource ./internal/sourceserver ./cmd/minio-metrics-source ./internal/redissource ./cmd/redis-metrics-source -run '^Test(MinIO|Source|Snapshot|Observer)' -count=1

test-monitor-minio-observation: ## 独占双 MinIO 验证账号、真实 mTLS 来源、启停和越权拒绝
	@bash scripts/test/monitor-minio-observation-gate.sh

.PHONY: test-monitor-redis-source test-monitor-redis-source-unit
test-monitor-redis-source-unit: test-metrics-source-recovery ## Redis 专业采集固定协议与账号白名单 T1
	@cd monitor/backend && GOWORK=off go test ./internal/redissource ./cmd/redis-metrics-source -run '^Test(Snapshot|Observer|Source)' -count=1
	@python3 -m unittest scripts/test/redis-metrics-lifecycle_test.py

test-monitor-redis-source: ## 复用独占 Redis 夹具验证专业采集与越权拒绝
	@bash scripts/test/monitor-redis-source-gate.sh

.PHONY: test-manager-online-runner
.PHONY: test-manager-online-syntax
test-manager-online-syntax:
	@node --check --input-type=module < console/frontend/e2e/online/manager-internal-artifact-lineage.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-kml-export.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-filegdb.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-filegdb-response.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-filegdb-preview.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-img.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-minio-root-workspace.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-tiff-composition.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-orc.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-avro.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-feather.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-delimited.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-netcdf.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/manager-grib.spec.js

.PHONY: test-manager-tiff-metadata-grant-runner
test-manager-tiff-metadata-grant-runner:
	@python3 -m unittest scripts/test/manager-tiff-metadata-grant-online_test.py

test-manager-online-runner: test-manager-online-syntax test-online-registration-unit test-manager-sgm-local-runner test-manager-tiff-metadata-grant-runner ## 验证 Manager 私有成果 Online 场景、物理夹具与 Hosted 生命周期
	@python3 -m unittest scripts/test/manager-netcdf-online_test.py scripts/test/manager-grib-online_test.py scripts/test/manager-envi-online_test.py scripts/test/metadata-refresh-scope-online_test.py
	@python3 -m unittest scripts/test/manager-filegdb-online_test.py scripts/test/manager-filegdb-export-online_test.py scripts/test/manager-upload-initial-online_test.py
	@python3 -m unittest scripts/test/manager-orc-online_test.py scripts/test/manager-avro-online_test.py scripts/test/manager-feather-online_test.py scripts/test/manager-delimited-online_test.py
	@python3 -m unittest scripts/test/manager-kml-export-online_test.py
	@bash -n business/scripts/online-metric-postgres-fixture.sh
	@python3 -m unittest scripts/test/manager-img-online_test.py
	@bash -n scripts/test/online-hosted-manager-gate.sh business/scripts/online-manager-nfs-fixture.sh
	@python3 -m unittest scripts/test/manager-internal-artifact-lineage-online_test.py scripts/test/online-manager-minio-fixture_test.py scripts/test/online-manager-nfs-fixture_test.py scripts/test/meta-content-boundary-online_test.py scripts/test/online-hosted-manager-gate_test.py

.PHONY: test-highgo-online-runner
.PHONY: test-highgo-online-syntax
test-highgo-online-syntax:
	@node --check --input-type=module < console/frontend/e2e/online/native-preview-authorization.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/highgo-consumer-flow.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/highgo-sql-timeout.spec.js

test-highgo-online-runner: test-highgo-online-syntax test-online-dispatcher-unit test-online-registration-unit test-online-go-fixture-unit ## 验证瀚高 Online 场景、普通身份、物理夹具和 Hosted 隔离清理
	@python3 -m unittest scripts/test/highgo-consumer-flow-online_test.py scripts/test/online-highgo-consumer-fixture_test.py scripts/test/online-hosted-highgo-gate_test.py scripts/test/highgo-sql-timeout-online_test.py scripts/test/online-hosted-starrocks-gate_test.py scripts/test/online-hosted-ftp-gate_test.py scripts/test/online-hosted-gaussdb-gate_test.py

.PHONY: test-common-neo4j
test-common-neo4j: ## 独占 Neo4j 验证只读范围证明、图结果与拒绝边界
	@python3 -m unittest scripts.ci.check-t2-ci-registration_test.Neo4jStartupDiagnosticsTest
	@bash scripts/test/common-neo4j-gate.sh


.PHONY: test-common-falkordb-unit test-common-falkordb
test-common-falkordb-unit: ## 图引擎契约、共享 Cypher AST 与 FalkorDB 查询边界 T1
	@cd common && GOWORK=off go test ./query/cypherread ./resourcetree ./engine/propertygraph ./engine/plugins/neo4j ./engine/plugins/falkordb

test-common-falkordb: ## 独占 FalkorDB 验证图目录、参数化查询、保护边界和结果
	@bash scripts/test/common-falkordb-gate.sh

.PHONY: test-security-online-runner
test-security-online-runner: test-protection-deployment-runner test-graph-online-runner test-online-dispatcher-unit test-online-registration-unit ## 验证 Security Hosted 生命周期、保护消费者回执及已有出口验收断言
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run 'TestSecurity(Fixture|Masking)' -count=1
	@python3 -m unittest scripts/test/online-hosted-security-gate_test.py scripts/test/security-mysql-owner-protection-online_test.py scripts/test/security-plaintext-access-online_test.py scripts/test/security-transfer-protection-online_test.py scripts.test.online-host-gate_test.OnlineHostGateTest.test_runs_security_transfer_suite_with_composite_fixture

.PHONY: test-graph-online-runner
test-graph-online-runner: test-execution-online-ci-runner ## 验证图保护和人工审核原生夹具、普通身份、浏览器证据与 CI 登记
	@node --check --input-type=module < console/frontend/e2e/graph-visual.fixture.js
	@node --check --input-type=module < console/frontend/e2e/graph-relationship.fixture.js
	@node --check --input-type=module < console/frontend/e2e/online/graph-review.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/graph-protection.spec.js
	@node --check --input-type=module < console/frontend/e2e/online/develop-graph-query.spec.js
	@python3 -m unittest scripts/test/graph-review-online_test.py scripts/test/graph-protection-online_test.py scripts/test/online-graph-fixture_test.py
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run GraphProtection -count=1

.PHONY: test-execution-online-ci-runner
.PHONY: test-execution-online-ci-syntax
test-execution-online-ci-syntax:
	@node --check --input-type=module < console/frontend/e2e/online/cleanup-execution.spec.js

test-execution-online-ci-runner: test-execution-online-ci-syntax test-dameng-source-grants-runner test-raster-lineage-observer-unit test-oceanbase-online-runner test-tidb-online-runner test-infra-object-online-runner test-monitor-traces-local-runner test-cleanup-native-online-runner test-online-dispatcher-unit test-manager-tiff-metadata-grant-runner test-raster-focal-neighborhood-preparation test-raster-disk-pressure-preparation test-raster-line-of-sight-preparation test-raster-statistics-percentile-preparation test-raster-statistics-percentiles-preparation test-raster-viewshed-preparation test-raster-stream-shreve-d8-preparation test-raster-spi-preparation test-raster-surface-area-preparation test-raster-flow-accumulation-weighted-d8-preparation test-raster-flow-accumulation-area-d8-preparation test-raster-distance-to-stream-d8-preparation test-raster-hand-d8-preparation test-raster-sieve-protected-preparation test-raster-sieve-area-preparation test-raster-boundary-clean-two-rounds-preparation test-raster-region-group-preparation test-raster-proximity-rectangular-preparation test-raster-proximity-orthogonal-preparation test-raster-watershed-d8-preparation test-raster-subcatchments-d8-preparation test-raster-stream-link-d8-preparation test-raster-snap-pour-points-preparation test-raster-stream-to-vector-d8-preparation test-raster-zonal-percentile-preparation test-raster-zonal-percentiles-preparation test-raster-zonal-class-frequency-preparation test-raster-zonal-weighted-preparation test-raster-zonal-weighted-stddev-preparation test-raster-focal-variety-preparation test-raster-focal-weighted-mean-preparation test-raster-focal-weighted-stddev-preparation test-raster-focal-weighted-sum-preparation test-raster-focal-percentile-preparation test-raster-sample-points-preparation test-raster-sieve-preparation ## 验证 Graph/Cleanup 编排、前置、报告、恢复和登记，不启动 Hosted
	@bash -n scripts/test/online-hosted-security-gate.sh
	@python3 -m unittest scripts/test/online-hosted-security-gate_test.py scripts/test/online-preflight_test.py \
		scripts.test.online-hosted-opengauss-gate_test.OnlineHostedOpenGaussGateTest.test_native_targets_follow_the_product_registry_and_isolate_installer_credentials \
		scripts.test.online-hosted-opengauss-gate_test.OnlineHostedOpenGaussGateTest.test_split_checkout_uses_the_selected_products_database_contract

.PHONY: test-cleanup-native-online-runner
test-cleanup-native-online-runner: ## 验证原生 Cleanup 显式选择、隔离编排、代理及证据反例，不启动 Hosted
	@bash -n scripts/test/online-hosted-cleanup-native-gate.sh business/scripts/online-manager-minio-fixture.sh business/scripts/online-continuous-fixture.sh
	@python3 -m unittest scripts/test/cleanup-native-effects-online_test.py scripts/test/native-effect-proxy_test.py scripts/test/cleanup-native-infra_test.py scripts/test/online-hosted-cleanup-native-gate_test.py scripts/test/online-continuous-fixture_test.py scripts/test/online-manager-minio-fixture_test.py scripts/test/manager-internal-artifact-lineage-online_test.py

.PHONY: test-protection-deployment-runner
test-protection-deployment-runner: ## 验证保护消费者隔离部署、租户初始化和精确清理诊断
	@python3 -m unittest scripts/test/online-hosted-metric-gate_test.py scripts/test/online-hosted-opengauss-gate_test.py scripts/test/online-hosted-public-origin-gate_test.py scripts/test/compose-public-origin-online_test.py

.PHONY: test-platform-administrator-online-runner
.PHONY: test-platform-administrator-online-syntax
test-platform-administrator-online-syntax:
	@node --check --input-type=module < console/frontend/e2e/online/platform-administrator-governance.spec.js

test-platform-administrator-online-runner: test-platform-administrator-online-syntax test-online-registration-unit ## 验证三员 Hosted 准入、身份矩阵、浏览器代码与退出清理
	@bash -n scripts/test/online-hosted-administrator-governance-gate.sh
	@python3 -m unittest scripts/test/platform-administrator-governance-online_test.py scripts/test/online-hosted-administrator-governance-gate_test.py
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run 'AdministratorGovernanceFixture|MetricsBootstrap' -count=1

.PHONY: test-monitor-traces-local test-monitor-traces-local-runner
test-monitor-traces-local: ## 人工运行正式身份的本机隔离执行 Trace 与日志闭环（不运行 Hosted）
	@python3 scripts/test/monitor-traces-local-gate.py

test-monitor-traces-local-runner: ## 验证本地 Trace 准入、资源守卫、身份及清理，不启动服务
	@node --test scripts/test/execution-navigation-local_test.mjs
	@python3 -m unittest -v scripts/test/monitor-traces-local-gate_test.py scripts/test/monitor-traces-local-online_test.py scripts/ci/check-execution-trace-local-registration_test.py
	@node --check --input-type=module < console/frontend/e2e/online/execution-trace-local.spec.js
	@node --check console/frontend/e2e/online/execution-trace-local-support.mjs
	@node --check console/frontend/e2e/online/execution-navigation-local-support.mjs
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run 'ExecutionTrace|ProtectionReadiness' -count=1
	@cd develop/backend && GOWORK=off go test ./internal/service -run '^TestLocalNavigationFixturePreparedReadOnly$$' -count=1 -v

.PHONY: test-nginx-routes
test-nginx-routes: ## 隔离验证产品Nginx按需页面解析与路径参数转发
	@python3 -c "import importlib; importlib.import_module('scripts.test.monitor-traces-local-gate').nginx_route_contract()"

.PHONY: test-monitor-traces
test-monitor-traces: ## 隔离验证 HTTP Trace 传播、真实尾采样、Tempo 和日志关联
	@$(MAKE) test-nginx-routes
	@bash scripts/test/monitor-traces-gate.sh $(MONITOR_TRACES_TEST_ARGS)

.PHONY: build-audit-archive test-system-audit-archive
test-system-audit-archive: ## 仅 GitHub Hosted 独占 PostgreSQL 与对象存储的审计归档协议验收
	@bash scripts/test/system-audit-archive-gate.sh

.PHONY: test-catalog-domain-online-runner
test-catalog-domain-online-runner: test-catalog-browser-local-runner test-online-registration-unit ## 验证业务域总览 Online 契约、隔离清理与 CI 注册
	@python3 -m unittest scripts/test/catalog-domain-overview-online_test.py scripts/test/online-hosted-catalog-domain-gate_test.py
	@node --check console/frontend/e2e/catalog-domain-overview.spec.js

.PHONY: test-execution-retention-online-runner
test-execution-retention-online-runner: test-online-dispatcher-unit test-online-registration-unit test-online-go-fixture-unit ## 验证租户执行概览只读评估及30天事件清理的 Hosted 准入、断言与清理
	@bash -n scripts/test/online-hosted-execution-retention-gate.sh
	@python3 -m unittest scripts/test/execution-retention-readonly-online_test.py scripts/test/execution-events-retention-online_test.py scripts/test/execution-retention-hourly-online_test.py scripts/test/online-hosted-execution-retention-gate_test.py

.PHONY: test-execution-events-pagination-runner test-execution-event-pagination-fixture
test-execution-events-pagination-runner: test-online-dispatcher-unit test-online-registration-unit test-online-go-fixture-unit ## 验证租户大事件分页、截断及真实入口验收守卫
	@bash -n scripts/test/online-hosted-event-pagination-gate.sh
	@python3 -m unittest scripts/test/execution-events-pagination-online_test.py scripts/test/online-hosted-event-pagination-gate_test.py
	@cd common && GOWORK=off go test ../scripts/test/execution-event-pagination-fixture_test.go -count=1 -v
	@node --check console/frontend/e2e/online/execution-events-pagination.spec.js

test-execution-event-pagination-fixture: ## 仅显式隔离Hosted生成Common真实写入事件夹具
	@cd common && ADDP_EXECUTION_EVENT_FIXTURE=1 GOWORK=off go test ../scripts/test/execution-event-pagination-fixture_test.go -run '^TestHostedExecutionEventPaginationFixture$$' -count=1 -v

.PHONY: test-catalog-browser-local test-catalog-browser-local-runner clean-catalog-browser-local finish-catalog-browser-local
test-catalog-browser-local: ## 创建一次性隔离部署，等待Opera验收并自动清理（不运行API T4）
	@python3 scripts/test/catalog-browser-local-gate.py $(CATALOG_BROWSER_ARGS)
clean-catalog-browser-local: ## 按运行ID恢复清理本次Catalog浏览器验收资源
	@python3 scripts/test/catalog-browser-local-gate.py --cleanup "$(CATALOG_BROWSER_RUN_ID)"
finish-catalog-browser-local: ## 提交真实Opera证据，结束并清理本轮隔离部署
	@python3 scripts/test/catalog-browser-local-gate.py --finish "$(CATALOG_BROWSER_RUN_ID)" --evidence "$(CATALOG_BROWSER_EVIDENCE)"
test-catalog-browser-local-runner: ## Catalog本地隔离、身份、清理与CI登记确定性门禁
	@python3 -m unittest scripts/test/catalog-browser-local-gate_test.py scripts/test/catalog-browser-local-fixture_test.py
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run '^TestCatalogBrowser(Admission|ReaderPermissions|DatabaseIdentity)$$' -count=1

.PHONY: test-monitor-http-local test-monitor-http-local-runner
test-monitor-http-local: ## 人工运行正式 Agent/Copilot 到接口质量页面的本机隔离验收（不运行 Hosted）
	@python3 scripts/test/monitor-http-local-gate.py --case=$(or $(MONITOR_HTTP_LOCAL_CASE),full)

test-monitor-http-local-runner: ## 验证本地 Python HTTP 产品准入、预算及页面契约，不启动服务
	@command -v openssl >/dev/null
	@python3 -m unittest scripts/test/monitor-http-local-gate_test.py scripts/test/monitor-http-local-online_test.py scripts/ci/check-http-quality-local-registration_test.py
	@node --test scripts/test/http-quality-local-browser_test.mjs
	@node --check --input-type=module < console/frontend/e2e/online/http-quality-local.spec.js
	@node --check console/frontend/e2e/online/local-identity-support.mjs
	@python3 -c "import importlib.util; from pathlib import Path; p=Path('scripts/ci/check-online-ci-registration.py'); s=importlib.util.spec_from_file_location('registration',p); m=importlib.util.module_from_spec(s); s.loader.exec_module(m); m.validate_local_http_quality_profile(Path.cwd())"
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run 'HTTPQualityLocal|ExecutionTrace|ProtectionReadiness' -count=1

.PHONY: test-raster-slope-orthogonal-online-runner test-raster-slope-orthogonal-scenario-unit
test-raster-slope-orthogonal-online-runner: test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-slope-orthogonal-scenario-unit ## 验证16条坡度COG、36次双语拒绝、712次全检与600秒生命周期

test-raster-slope-orthogonal-scenario-unit: test-online-go-fixture-unit
	@bash -n scripts/test/online-hosted-raster-slope-orthogonal-gate.sh
	@python3 -m unittest scripts/test/raster-slope-orthogonal-persistence-online_test.py scripts/test/online-raster-slope-orthogonal-fixture_test.py scripts/test/online-hosted-raster-slope-orthogonal-gate_test.py scripts/test/raster-sight-orthogonal-persistence-online_test.py scripts/test/raster-viewshed-persistence-online_test.py

.PHONY: test-raster-aspect-orthogonal-online-runner test-raster-aspect-orthogonal-scenario-unit
test-raster-aspect-orthogonal-online-runner: test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-aspect-orthogonal-scenario-unit ## 验证坡向 Hosted 的固定矩阵、归档与隔离登记

test-raster-aspect-orthogonal-scenario-unit:
	@bash -n scripts/test/online-hosted-raster-aspect-orthogonal-gate.sh
	@python3 -m unittest scripts/test/raster-aspect-orthogonal-persistence-online_test.py scripts/test/online-hosted-raster-aspect-orthogonal-gate_test.py
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run 'AspectOrthogonal' -count=1

.PHONY: test-raster-hillshade-orthogonal-online-runner test-raster-hillshade-orthogonal-scenario-unit
test-raster-hillshade-orthogonal-online-runner: test-raster-lineage-observer-unit test-online-dispatcher-unit test-online-registration-unit test-raster-hillshade-orthogonal-scenario-unit ## 验证晕渲 Hosted 的固定矩阵、归档与隔离登记

test-raster-hillshade-orthogonal-scenario-unit:
	@bash -n scripts/test/online-hosted-raster-hillshade-orthogonal-gate.sh
	@python3 -m unittest scripts/test/raster-hillshade-orthogonal-persistence-online_test.py scripts/test/online-hosted-raster-hillshade-orthogonal-gate_test.py
	@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run 'HillshadeOrthogonal' -count=1

.PHONY: test-compose-release
test-compose-release: ## 验证 Compose 发布清单、固定镜像与生产无构建边界
	@bash -n scripts/prod/deploy.sh scripts/prod/start.sh scripts/infra/up.sh scripts/build/package.sh
	@python3 scripts/test/compose-release_test.py
	@python3 scripts/test/compose-web-forward_test.py

.PHONY: test-k3s-pilot
test-k3s-pilot: ## 验证 K3s 试点制品、调度、凭据和空库检查
	@python3 scripts/build/package-k3s-pilot.py --help >/dev/null
	@python3 scripts/test/k3s-pilot_test.py

.PHONY: test-k3s-release
test-k3s-release: ## 验证 K3s 双架构发布、镜像身份和节点调度约束
	@python3 scripts/prod/k3s-release.py --help >/dev/null
	@python3 scripts/test/k3s-release_test.py
	@python3 scripts/test/k3s-dr_test.py
	@python3 scripts/test/k3s-dr-tls_test.py
	@python3 scripts/test/k3s-lima-watch_test.py
