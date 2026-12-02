# ADDP 测试与验收规范

本页统一测试分层和执行入口。具体目标、suite 与参数以根 `Makefile`、`scripts/README.md`、`scripts/test/` 和 Owner 文档为准。

| 阅读目的 | 文档入口 |
| --- | --- |
| 选择层级及命令 | [基本原则](#一基本原则) · [测试分层](#二测试分层) · [标准入口](#三标准入口) |
| 确认本地门禁 | [T0–T3 测试规范](testing/T0-T3测试规范.md) · [Owner 补充门禁](testing/Owner补充门禁.md) |
| 准备真实验收 | [T4 Online 验收规范](testing/T4-Online验收规范.md) · [场景索引](#online-场景索引) · [T5 发布认证规范](testing/T5-发布认证规范.md) |
| 核对交付及结果 | [CI 与交付规范](testing/CI与交付规范.md) · [验收证据索引](testing/验收证据索引.md) |

## 一、基本原则

1. 每项测试明确层级、Owner、依赖、数据边界及触发方式。平台统一协议、入口、编排、安全检查与报告，Owner 负责夹具、断言、清理与残留核验。
2. 根 `Makefile` 提供唯一公共入口，准备和安全检查归 `scripts/test/`。语言命令留在 Owner 开发和标准入口内部，禁止私有旁路、兼容别名或 workflow 复刻业务测试。
3. 按实际执行认定通过、失败或规范允许的跳过。依赖、凭据或执行证据缺失时不得计通过。
4. 开发与测试生命周期分离。`scripts/dev/restart.sh` 不隐式测试，日常测试不接管开发服务。专用 T4 Runner 须先通过宿主准入，再编排隔离部署，禁止复用个人环境。

## 二、测试分层

| 层级 | 核验范围 | 环境 | 触发 |
| --- | --- | --- | --- |
| T0 静态与契约 | 格式、依赖、登记、权限清单、Swagger 路由、夹具约束 | 无运行中服务 | 改动、PR |
| T1 单元与组件 | Go／Python、Repository 替身、Vue 组件和状态 | 无外部服务，可用进程内资源 | 改动、PR |
| T2 模块集成 | 迁移、事务、锁、真实数据库／缓存／对象存储 | 独占临时设施 | 相关改动、PR |
| T3 前端 Smoke／E2E | 路由、权限提示、状态恢复、表单及浏览器交互 | 独立端口、受控夹具 | 前端改动、PR |
| T4 跨模块 Online | 正式认证、Gateway、多个 Owner／Worker、补偿及最终一致性 | 隔离 ADDP 部署 | 手工，符合准入后才可定时 |
| T5 发布认证 | 安装包、OS 真实凭据、HA、切换及厂商证据 | 产品或 Runtime 专用环境 | 发布前、Tag 或手工 |

层级依实际环境、身份和断言判定。文件位置、共用 workflow 或低层门禁成功均不改变验收范围。

## 三、标准入口

| 命令 | 执行范围 |
| --- | --- |
| `make test` | 无外部业务服务的全仓门禁，包含确定性测试、受控前端回归及构建。 |
| `make test-changed` · `make test-changed BASE_REF=<ref>` | 分别按工作区或指定基线选 T0–T3。与 CI 共用影响计算，共享变更扩散至已登记消费者。 |
| `make test-module MODULE=<module>` | 自动发现该 Owner 的 Go、Python、CMake／C++、前端及集成门禁。 |
| `make test-module MODULE=<module> GO_ONLY=1` | 仅 Go T1。 |
| `make test-integration` | 串行执行已登记且本地可运行的独占 T2。 |
| `make test-integration-owner-managed` | 仅合法 License 的 Owner 在受控 Linux 人工执行，禁止 GitHub Actions。 |
| `make test-workflow-security` | 本地与 CI 共用的发布 workflow 审计，首次下载固定工具。 |
| `make test-online ONLINE_SUITE=<suite>` | 显式选择已实现 T4 suite，先满足 profile 准入与 `ADDP_ONLINE_TEST=1`。 |
| `make test-release RELEASE_SUITE=<suite>` | 显式选择已实现 T5 suite。 |

T4 和 T5 独立编排与报告，禁止占位 suite 或跨层 `test-all`。前端预算、例外与历史超时见 [CI 作业预算](testing/CI与交付规范.md#frontend-deterministic-job-budget)。

## Online 场景索引

各场景以声明的 suite／profile 为准。[T4 准入与清理](testing/T4-Online验收规范.md)

| 场景类别 | 场景入口 |
| --- | --- |
| 授权与共享 | [PostgreSQL 源数据授权](testing/scenarios/授权与共享.md#pg-source-authorization)、[企业目录发布](testing/scenarios/授权与共享.md#enterprise-catalog-publishing)、[Workbench 服务消费](testing/scenarios/授权与共享.md#workbench-service-consumption) |
| 数据保护 | [四出口数据保护](testing/scenarios/数据保护.md#security-mysql-owner-protection)、[限时原值访问](testing/scenarios/数据保护.md#security-plaintext-access)、[Transfer 保护出口](testing/scenarios/数据保护.md#security-transfer-protection) |
| 部署与执行恢复 | [模块注册与恢复](testing/scenarios/部署与执行恢复.md#module-registry-recovery)、[Runtime 必需工具健康恢复](testing/scenarios/部署与执行恢复.md#workflow-runtime-health-recovery)、[消费方与引擎动态恢复](testing/scenarios/部署与执行恢复.md#consumer-engine-recovery)、[Compose 生产单入口](testing/scenarios/部署与执行恢复.md#compose-public-origin)、[Orchestrator 执行](testing/scenarios/部署与执行恢复.md#orchestrator-execution)、[质量动态绑定](testing/scenarios/部署与执行恢复.md#quality-dynamic-binding) |
| Graph 与 Cleanup | [执行生命周期专项](testing/T4-Online验收规范.md#graph-与-cleanup-执行生命周期专项) · [原生 Cleanup](testing/T4-Online验收规范.md#原生-cleanup-的独立有限验收) |
| 平台三员治理 | [三员治理隔离验收](testing/T4-Online验收规范.md#平台三员治理隔离验收) |
| 平台对象存储 | [Manager／Develop CSV 导出对照](testing/T4-Online验收规范.md#infra-object-csv-export) · [Transfer Shapefile 导入对照](testing/T4-Online验收规范.md#infra-object-shapefile-import) · [MySQL 与 RustFS 普通重启](testing/T4-Online验收规范.md#mysql-rustfs-standard-restart) |
| 平台观测与语义生命周期 | [平台节点指标](testing/scenarios/平台观测与语义生命周期.md#platform-node-metrics)、[本体修订生命周期](testing/scenarios/平台观测与语义生命周期.md#ontology-revision-lifecycle)、[指标服务修订生命周期](testing/scenarios/平台观测与语义生命周期.md#metric-service-revision-lifecycle) |
| Manager 与空间成果 | [Manager 内部产物](testing/scenarios/Manager文件与预览.md#manager-internal-artifact-lineage)、[科学容器只读验收](testing/scenarios/科学容器只读验收.md) · [Manager 混合检索](testing/scenarios/Manager与空间成果.md#manager-hybrid-search) |
| 矢量成果 | [矢量拓扑持久化](testing/scenarios/矢量拓扑持久化.md#拓扑构面面叠面缝悬点与线叠持久化vector-topology-persistence)、[矢量 PMTiles](testing/scenarios/Manager与空间成果.md#vector-pmtiles-workflow) · [矢量栅格化持久化](testing/scenarios/Manager与空间成果.md#vector-rasterize-persistence) |
| 栅格与地形 | [栅格工作流](testing/scenarios/栅格工作流.md#raster-workflow)、[邻域统计与 IDW](testing/scenarios/邻域统计与IDW.md)、[分区统计](testing/scenarios/分区统计.md)、[点线密度](testing/scenarios/点线密度.md)、[DEM 曲率与地形指标](testing/scenarios/DEM曲率与地形指标.md)、[D8 水文分析](testing/scenarios/D8水文分析.md)、[分类栅格与形态处理](testing/scenarios/分类栅格与形态处理.md)、[栅格采样](testing/scenarios/栅格采样.md)、[整幅栅格百分位统计](testing/scenarios/整幅栅格百分位统计.md)、[邻近距离](testing/scenarios/邻近距离.md)、[DEM 通视与可视域](testing/scenarios/DEM通视与可视域.md)、[等值线持久化](testing/scenarios/Manager与空间成果.md#raster-contour-persistence)、[分类转面持久化](testing/scenarios/Manager与空间成果.md#raster-polygonize-persistence)、[栅格分区统计持久化](testing/scenarios/分区统计.md#raster-zonal-statistics-persistence) |
| 同步与引擎消费 | [关系型引擎消费](testing/scenarios/关系型引擎消费验收.md#关系型引擎消费链路)、[MySQL 仅新增同步](testing/scenarios/TransferSQL与血缘验收.md#transfer-仅新增-mysql-同步)、[关系型 SQL ETL 与字段血缘](testing/scenarios/TransferSQL与血缘验收.md#transfer-relational-sql-etl)、[Transfer continuous 过程事件](testing/scenarios/Continuous与CDC验收.md#transfer-continuous-events) |
| 引擎与文件来源 | [SQL 连接池](testing/scenarios/SQL连接池验收.md) · [Spark 与 HDFS](testing/scenarios/Spark与HDFS消费验收.md) · [文件来源与模型](testing/scenarios/文件来源与模型消费验收.md) |

更多子场景按主题查阅。[同步与引擎消费](testing/scenarios/同步与引擎消费.md)。
