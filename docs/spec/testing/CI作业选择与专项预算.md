# CI 作业选择与专项预算

[返回 CI 与交付规范](CI与交付规范.md) · [返回 T0-T3](T0-T3测试规范.md) · [返回测试总入口](../addp测试与验收规范.md)

本文规定作业选路、实库隔离、预算、复用和 OceanBase 专项边界。Workflow、Make、Owner 断言和证据索引必须一起更新。

## 1. 选路原则

按实际文件、依赖、模块、夹具、工作流和门禁输入选择最小充分矩阵。首次无基线、手工全量、发布标签和跨模块变更保留完整覆盖。自动发现项不另建清单，永久排队/跳过/连接开发环境的占位作业禁止登记。

T2 服务、Owner 项目/卷/库、Host-only/Owner-managed 权限、镜像 Dockerfile/.dockerignore、发布清单和 T5 evidence source 必须在根 Make 与 workflow 贯通。真实来源、固定 tag/digest、清理归属和未覆盖项写入 Job 摘要。

## 2. 实库与专项

Common/MySQL/RustFS、Spark/DuckDB、OceanBase/Doris/openGauss/GaussDB、NFS、Monitor/Redis/MinIO、Neo4j/FalkorDB、Manager MongoDB、HTTP/Trace 和平台 IAM 按实际消费者分项，不用数据库类型或文档改动盲目扩散测试。独占 Compose、临时库、卷和凭据必须由本作业创建并清理，PG 仅使用 `addp_test`/`addp_iam_test`。

Redis/Valkey、核心缓存、Inference PostgreSQL、Monitor 来源只拉缺失固定镜像，准备失败停止，限流只能保留首因；不把构建或镜像成功写成业务验证。重复提交/取消/超时和清理未知保持原状态。

## 3. macOS 定时巡检

`make local-ci` 只证明 T0-T3 和登记集成，不能抵扣 GitHub 必需检查或 T4/T5。干净 `main` 检出、只 fetch/快进，不 reset/clean/删卷/操作其他项目。以上次成功 SHA 运行 `make test-changed`，失败不推进基线。MySQL/OceanBase 临时服务无卷、固定端口、独占、成败均删除。

## 4. OceanBase 三节点

候选门禁固定 CE 4.4.2 LTS、三节点独占 Docker 内网和 MySQL 兼容租户。部署/运行账号分离，安装、迁移、版本/CAS、Claim/Skip Locked、分页、回滚、锁等待、撤权、切主、Meta 扫描和 HTTP 只按专项入口运行。缺子项或仅 SKIP 不通过。

该门禁不证明分布式事务、生产计划、真实签发、Gateway 全链路、业务消费或 Hosted。所有日志、凭据、卷和临时库随本轮 ID 清理，首败和未覆盖项保留。

## 5. 预算与证据

预算由场景声明，不能通过降低完整度、补样、改阈值或重写结果制造通过。资源、时间、浏览器、Job、来源、清理和外部依赖分开记录。主线复用只在基线、源码、输入、环境和命令一致时抵扣，证据不明则重跑对应门禁。

交付时至少列出选中/排除/跳过/取消/失败、实际 Runner/Job、固定版本、首败、清理和未覆盖。平台聚合失败、无关基线失败和文档门禁失败不能互相掩盖。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="monitor-与缓存夹具"></a>
<a id="oceanbase-平台库候选三节点实库门禁"></a>
<a id="workflow-的职责与变更闭包"></a>
<a id="全量停启"></a>
<a id="安装与事务"></a>
<a id="实库作业与输入"></a>
<a id="扫描与表组"></a>
<a id="按作业输入选路"></a>
<a id="授权与切主"></a>
<a id="搜索与全库"></a>
<a id="辅助-macos-定时巡检"></a>
