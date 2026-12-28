# ADDP T4 Online 验收规范

[返回测试与验收总入口](../addp测试与验收规范.md)

本文定义正式 Online 验收的环境、身份、清理和报告边界。场景的业务断言归各自专题，历史过程归证据索引。只有业务断言与清理同时通过才计为成功。

## 专用环境与准入

| profile | 必须条件 | 结论边界 |
| --- | --- | --- |
| self-hosted | 专用 Linux Runner、受保护 Environment、独立设备账号和稳定 Tenant/User/Engine | 允许专用 Infra 常驻，不得接入个人或生产网络。 |
| owner-managed | `ADDP_ONLINE_OWNER_MANAGED=1`、声明架构和 License/介质 SHA | 商业 SDK、数据库和驱动必须在匹配主机验证，不能回退 macOS 或 Hosted。 |
| Hosted | `ADDP_ONLINE_HOSTED=1`、干净 `ubuntu-24.04`、当轮创建和销毁身份/Engine/业务引擎 | 禁用长期 Secret、Environment 和个人工作区，不能以本机结果代替。 |

所有 profile 使用唯一 Run ID、回环入口和 `POSTGRES_DB=addp_online`，拒绝 `addp`、`addp_test`、`addp_iam_test`。启动前只读检查构建、端口、健康响应和 commit；源授权与恢复必须通过正式 AuthContext。临时凭据、日志和夹具只留本轮私有目录，退出销毁服务、卷、凭据和业务对象。失败、取消、超时或清理不完整均失败，不能改成 Skip。

Hosted 先准备平台与模块数据库，再按原生或 Compose 顺序启动。运行身份只拥有已准备 schema、表和序列权限。产品容器、PointCloud、Document、Model3D 等必须以真实回环端口和进程归属验收，不能用 host gateway 假设。

本机 Trace、Catalog 浏览器和 SGM 是技术验收，不计正式 Linux T4。它们必须标明本机、浏览器和 Hosted 的差异，不得借本地管理员或共享数据库扩权。

## 统一预检、时间和报告

创建资源前需证明 principal、context、Tenant、client、token 和 Permission。普通用户、服务身份、OAuth scope 分开核对，禁止 SQL 直写 IAM 或直签 Token。Run ID 绑定业务、HTTP、路由和 lease。异步收敛只允许契约规定的有界等待，409、权限和业务冲突不重试。

报告统一记录 suite、scenario、Run ID、commit、构建身份、Tenant、库类别、阶段耗时、稳定码、创建／清理／零残留结果。不得写入 Token、Client Secret、原始认证响应、完整敏感日志或可复用凭据。报告成功不代表未列出的页面、公开入口、物理效果或跨引擎能力已验。

## 触发与清理

仅允许手工 `workflow_dispatch` 和已毕业 suite 的固定 schedule，禁止 PR、push、Issue 或动态 workflow 触发正式 T4。新增 suite 先手工，经过固定 Runner、清理和零残留复核后才可调度。退出顺序为业务服务、Worker、Runtime、代理、夹具、Infra；恢复、销毁或清零失败均令 Job 失败。合法常驻 Infra 需在报告中单列。

## 核心场景

### Graph 与 Cleanup

`graph-protection` 分验 FalkorDB／Neo4j，主副 runtime 绑定不同回环实例，核 lease、heartbeat、崩溃不重放、unknown holding、迟写不改终态和身份不足拒绝 reopen。`cleanup-execution` 由正式 runtime 服务身份串联各 Owner，核唯一 execution/UUID、他人拒绝、GET 零写和浏览器刷新／翻页的撤权隔离。原生写图、写回包丢失、positive reopen 和未知原生效果另列 `not_run`。

### 平台三员治理

正式 Bootstrap 建三员、普通租户用户和 MFA。必须真实验证岗位申请／复核、自批和错岗拒绝、版本冲突、暂停恢复、旧会话失效、角色交接、单会话应急撤销和退出后跨进程核清。凭据只在进程内存和私有终端出现，报告只保留脱敏身份与布尔结果。浏览器迟到响应、Apply 中断、旧回执重放和原岗恢复分别取证，不能合并为一个成功结论。

### 原生 Cleanup

`cleanup-native-effects` 单独人工授权并单选 `manager-success`、`manager-object-unknown`、`manager-index-unknown`、`transfer-engine`、`transfer-dlq-unknown`、`transfer-capture-unknown` 或 `manager-late-writer`。`cleanup-execution` 回执和浏览器断言不能证明原生效果。

Manager 侧须以当前权限读取精确 DataItem、准备唯一模型成果并核对象／索引事实。Transfer Engine 删除保留并禁用定义，显式删任务才清 DLQ。Capture 必须核租户、任务、禁用状态、运行体已停、unknown 隔离和新 producer 拒绝。producer 围栏失败必须是 409／`transfer_cleanup_unresolved`，外部清理失败必须保持 503。不得借机器身份、无消费链源 Grant 或 Manager 同步检查扩权。

构建和业务阶段沿原 120 分钟部署、900 秒业务、Manager/CDC 180 秒准备、单请求不超过余额的限制。晚写专项只证明同一 pending PUT 在旧 lease 失败后完成，不外推 Graph 或 positive reopen。真实 Hosted 仍须独立核验。

### 业务对照场景

- `infra-object-csv-export` 分别核 Manager／Develop CSV、Worker lease、Gateway 字节、同租户与跨租户拒绝、会话清理和撤回读权。
- `infra-object-shapefile-import` 核上传 UUID、任务与 execution、ZIP 组件、目标属性／几何／SRID、写后 Meta 扫描和删除后的物理保留。
- `standard-rustfs-restart` 核 MySQL/RustFS 卷、原文档回读、同用户字节和正式删除，不把普通重启当作迁移证明。
- `full-alternative-infra` 核外置 MySQL、Elasticsearch、Valkey、RustFS、Kafka 的固定镜像、卷身份、健康和清理。集中日志只归档脱敏收据。
- `manager-search-cutover` 核双后端投影、旧游标 409、撤权过滤和新后端凭据，不把空目标重建当成业务数据迁移。
- `infra-redis-core` 核固定身份、35 秒断连和配额断言；Query/OAuth 完整基线仍需独立授权。

## 证据与待验

场景入口见[Online 场景索引](../addp测试与验收规范.md#online-场景索引)、[Owner 补充门禁](Owner补充门禁.md)和各场景专题。每个版本只保留固定源码／镜像、实际 Run/Job、首个失败及清理结果。公开 HTTPS、真实浏览器、物理写入效果、跨引擎矩阵和未列出的撤权路径必须单独写明未覆盖。

<a id="正式身份的本地-trace-技术验收"></a>
<a id="catalog-本地隔离浏览器验收"></a>
<a id="开关、身份与拓扑预检"></a>
<a id="数据、超时与清理"></a>
<a id="报告"></a>
<a id="触发策略"></a>
<a id="graph-与-cleanup-执行生命周期专项"></a>
<a id="平台三员治理隔离验收"></a>
<a id="原生-cleanup-的独立有限验收"></a>
<a id="身份、来源准备与实际效果"></a>
<a id="期限、阶段与读取约束"></a>
<a id="失败诊断的唯一投影"></a>
<a id="故障代理与退出清理"></a>
<a id="额外显式专项：manager-晚写"></a>
<a id="managerdevelop-csv-导出对照"></a>
<a id="transfer-shapefile-导入对照"></a>
<a id="mysql-与-rustfs-普通重启"></a>
<a id="full-部署同时选择五项备选-infra"></a>
<a id="五项备选部署的集中日志"></a>
<a id="standard-文档在空目标恢复"></a>
<a id="manager-两张表检索投影跨后端重建"></a>
<a id="redis-r1-固定产品隔离验收"></a>


<!-- 兼容旧链接：主题已归并到现行规则，保留旧锚点。 -->
<a id="infra-object-csv-export"></a>
<a id="infra-object-shapefile-import"></a>
<a id="mysql-rustfs-standard-restart"></a>
<a id="专用场景"></a>
<a id="专用环境"></a>
<a id="开关身份与拓扑预检"></a>
<a id="数据超时与清理"></a>
<a id="期限阶段与读取约束"></a>
<a id="正式离线包的全量恢复"></a>
<a id="身份来源准备与实际效果"></a>
<a id="额外显式专项manager-晚写"></a>
