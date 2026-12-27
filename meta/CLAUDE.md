# Meta 模块说明

阅读导航：[模块定位](#模块定位) · [资源树可见性](#用户资源树可见性) · [扫描分层](#meta-扫描分层约定) · [核心 API](#核心-api) · [服务身份](#服务身份与-system-调用) · [验证](#开发与验证) · [数据库启动](#数据库启动所有权)

## 模块定位

Meta 扫描 Engine Catalog，持久化 DataItem 技术事实，提供元数据查询、对象提取、扫描调度和运行记录。Catalog 负责业务语义、责任和治理状态，Meta 不保存 `catalog_entry_id`，不同步调用 Catalog，也不替 Asset 自动发现。

显式纳管项只允许 `addp-security` 使用 `meta.security_facts.read` 精确读取。`security-facts` 只返回字段事实，`security-sample` 只在有权限时临时读取有界正文，均不提供列表或订阅。

## 用户资源树可见性

树、节点、祖先、搜索和 PG 结构查询均按当前 User 或正式 Tool 委托向 System 核 `metadata_read`／`read`。先取得完整候选，再做深度、数量和祖先投影。隐藏子树不计数，不返回原 attributes、样本、内容统计或机器身份。字段血缘另需 `meta.lineage.read`，起点不可见时返回 404，服务起点返回 403，不穿过隐藏节点。

元数据可见性批次最多 64 个精确指纹，在同一只读 Repeatable Read 快照内读取 item 与父链。不得退回逐项 HTTP、缓存许可或扩大范围。依赖故障、System 核验失败或授权回执不完整时整次失败，不返回部分放行结果。

血缘图先核起点，再按方向和层次批量核邻居。`permission_filtered` 只说明本方向存在被权限隐藏的关系，不返回隐藏身份、数量或证据。已有 Go T1 和 `TestUserLineageVisibilityAgainstPostgres` 覆盖，真实跨服务 T4 另行取证。结构 hash 缺失或 stale 不自动补采集、补权限或恢复旧执行。

## 技术栈与端口

后端 Go/Gin/GORM，开发首选端口 `META_BACKEND_PORT`，前端首选 `META_FE_PORT`，数据库为 PostgreSQL `meta` schema。依赖 System、Redis、MinIO，Manager 内容投影是软依赖，Security 只消费精确事实端点，不构成 Meta Ready 前置依赖。实际端口以标准启动状态为准。

## 重要目录

```text
meta/
├── backend/{cmd,internal/api,models,service,scanadapter,scanruntime,scanprocessor,worker}
├── docs/{数据库架构.md,tables/}
└── frontend/src/{views,api}
```

`scanadapter` 负责 Catalog 事实适配，`scanruntime` 负责范围扫描，`scanprocessor` 负责 item 持久化和增强，`metaattr` 负责 attributes 写入，`metapath` 负责路径语义。新增 `data_type`、`type_info` 或 `capabilities` 前先更新平台规范。

## 前端执行监控边界

Meta 前端只维护扫描定义、调度配置和当前反馈。跨任务列表、筛选、统计和专业执行读取统一由 Monitor 与[执行监控契约](../docs/spec/tasks/执行监控.md)负责，MetadataScan 使用 `MonitorExecutionsButton(module=meta, task_type=scan)`。页面不序列化内部执行记录。

## Meta 扫描分层约定

扫描入口先归一为 `ScanScope`，再进入 scanner／detector／processor。`trigger_type` 仅为 `manual`／`scheduled`，`source` 只表达触发模块。ScanTask 保存 scope、schedule、enabled、owner 和最近摘要，历史进入 `common.task_executions`。Manager preview 和查询 API 只读已落库 attributes，不暗中触发扫描或写 attributes。

### 当前主线状态

System 不保存 Meta 扫描策略，Console 负责 System engine 保存后的 ScanTask 或 manual execution 编排。排队或运行中的定义删除必须结束原 execution，不重建摘要。深度、清理、快捷入口是独立专题，不混入扫描主线。

### 与 common/dataitem 的边界

`common/dataitem` 只处理纯事实输入、DataType、format/layout 和 single／multi／whole 识别，不打开引擎或内容。需要读取 schema、容器内部或文件前缀的增强放在 Meta enrich 层，再把结果作为 `DetectedItem`／attributes 事实写回。

### Meta 内部目录职责

- `metaitem`：resolver、排序、claims 去重并生成 `DetectedItem`。
- `scanresource`：Catalog entry 到 StorageResource、父节点和 fingerprint 的规划。
- `metaenrich`：内容、schema、容器和格式增强。
- `metaattr`：将事实写入 `item`、`storage`、`type_info`、`format_info`、`access_index`、`capabilities`。
- `metapath`：bucket、object、prefix 和 filesystem path 规范化。

### metaattr 输入边界

`metaattr` 只接收 attributes map、`common/datatype` 事实或轻量输入结构，不接受 `DetectedItem`、插件事实、Manager DTO 或上层复杂对象。动态 schema、统计和索引写入各自标准分区，禁止把字段画像塞入 document 或创建自由 `type_info.collection`。

### 主要扫描链路

Basic 只读取低成本目录和组成事实，不 Describe、采样、读正文或 hash。Deep 才读取完整结构、字段、内容 hash 和内部成员。GeoPackage 的 basic 身份可用于初始授权，deep 完整性和内部结构独立验收。对象存储的父目录由规范路径和布局决定，不由扫描起点推导。单文件、composite、whole 和 `ref_groups` 共用完整 prefix 链。

所有扫描通过统一 processor 持久化技术快照；未变化跳过也不发送样本或完整 attributes。告警与扫描完成分别核验，失败不清理既有可靠 item。固定 Hosted 证据见[Meta 专业扫描读取](../docs/spec/testing/evidence/资源读取与预览历史证据.md#meta-专业扫描读取--t4)，本地组合门禁不外推全链路。

### 直连图叶子扫描

Graph 叶子只保留目录身份和必要摘要，basic 不伪造 GraphInfo 或零计数，Describe 限 deep。图结构、属性预算、授权和清理沿 graph 专题，Meta 不从不可见节点补造关系。

## 核心 API

资源树、item、attributes、scan task、runtime execution 和专业读取均以当前 Tenant、User／Service 身份与精确 Permission 核验。结构查询只投影身份、字段结构、主键和声明 CRS，不返回原始 attributes、统计、备注或生成表达式。不可见与不存在目标使用相同 404。

### 已落库结构快照读取

`GET /api/v1/meta/runtime/data-items/{fingerprint}/security-facts` 仅给安全事实；`security-sample` 是有界临时正文读取，不写 attributes。结构 hash 缺失或当前结构不符时返回 stale／拒绝，不从历史执行补齐。

## 服务身份与 System 调用

服务端点按最小 Service Client Guard 调用。System 读取计划事实使用唯一 `addp-system` 与 `meta.task_provider.read`，Meta 仅读已提交冻结快照，不调用源 Provider 或当前 Engine API。事实投影不签发许可、执行授权或 Worker claim。

### 查询 API 边界

普通 User、其他 Service 和平台 Context 不能调用私有识别或安全事实入口。查询失败、过期 claim、错 Tenant、来源缺失和范围扩大都返回稳定拒绝，不以可连接 Infra、HTTP 200 或 `complete` 推导 Allow。

### 人工来源与冻结计划

手动扫描、item 刷新和资源树刷新都从当前 AuthContext 固化完整人类来源。冻结计划读取、版本摘要、范围投影、执行一致性和验收入口统一见[集中扫描规范](../docs/spec/扫描选择与冻结计划.md)。旧快照版本不由当前版本补齐，未证明范围保持非完整。

### 私有识别入口

`POST /inspect` 只接受持有 `meta.inspect.execute` 的 `addp-transfer` Tenant Service。Transfer bounded lease 与私有上传归属由正式生产来源契约核验，不能用可连接 Infra 替代。

### 后台产物扫描与回执

#### 普通后台产物

Develop、Transfer 和 Manager mosaic 的来源、父执行、目标和完成回执分别沿[生产来源与产物扫描](../docs/spec/tasks/生产来源与产物扫描.md)。Meta 拒绝没有可验证来源的 Service 扫描，来源继承不授数据访问或本人读取权限。

#### Transfer 首次产出与结构审批

首次 PG 产出 basic／deep、审批补扫 claim、父 execution 互斥和初始授权沿[授权上下文规范](../docs/spec/addp授权上下文规范.md)及[结构审批补扫来源](../docs/spec/tasks/生产来源与产物扫描.md#transfer-结构审批补扫来源)。入口只保存一次精确成果回执，失败不复活，事实投影不等于授权。

#### Manager mosaic 来源与完成回执

Mosaic 产物必须绑定 Manager 父 execution、精确 dataset 范围、有效 lease 和正式 raster_mosaic／whole DataItem。回执只返回安全投影，不带配置、原始错误、授权或物理路径。父子关系和清理沿产物归属规范，进度不代替完成回读。

## 前端公开路由

扫描页为 `/scan`，引擎使用 `engine_id`，TaskProvider 使用 `task_id`。任务记录中的 `engine_id` 是事实源，切换引擎用 `replace`，不接受重复 `/meta` 前缀。路由恢复不改变授权范围。

## 开发规则

扫描必须执行租户隔离和 System engine 归属校验。数据库、对象存储、文件系统和 NoSQL 分别落在 `scanadapter`／`scanruntime`／`scanprocessor` 分层，Handler 与 service 只做门面和装配。空间元数据动态检测几何列、SRID、范围和几何类型，不默认字段名。扫描去重、owner、锁和释放沿正式规范。修改 API 后运行 Swagger 生成和路由覆盖检查。

## 开发与验证

历史证据只代表记录的源码、环境和实际运行范围。固定 SHA 的 Hosted 结果保留失败、清理和未覆盖项，未注明固定 SHA 的本地记录不得与 T4 合并判定。专业扫描入口、权限矩阵和 T1/T2/T4 分工见[Owner 补充门禁](../docs/spec/testing/Owner补充门禁.md#meta-扫描与结果归属门禁)。

```bash
make test-module MODULE=meta
make test-meta-frontend
make test-meta-postgres
```

测试分层与 PostgreSQL 前提以[测试与验收规范](../docs/spec/addp测试与验收规范.md)和 Infra 指南为准。服务 Ready 不替代真实认证、Worker、业务来源或浏览器验收。

### 集中扫描验证范围

集中扫描规范负责权限、租户调度、枚举取消、旧调度迁移和冻结计划事实。旧版本失败和七档负载只保留为历史缺口，不改记为当前通过。真实 PG basic、产物补扫、Graph 叶子、mosaic 和 Hosted 入口分别按其 Owner 认定。

### 专项验证入口

Meta Go、SQLite T1 和 PostgreSQL T2 覆盖确定性范围、身份、错 Tenant、过期 claim、范围扩大和来源缺失。`make test-meta-postgres META_POSTGRES_TEST_ARGS="--test authorization-facts"` 是授权事实定向入口，不能代替完整 PostgreSQL 门禁或真实 T4。mosaic 和生产来源复用既有 HTTP／PostgreSQL 场景，不新增测试库或平行路由。

## 数据库启动所有权

Meta schema 只由发布身份准备，Backend 与 Worker 使用运行身份。启动前核验 Common／Meta 版本和 `SchemaVersion`，Backend 就绪后再启动 Worker。迁移版本、凭据和触发器所有者沿[部署环境与密钥](../docs/spec/configuration/部署环境与密钥.md)和[生命周期规范](../docs/spec/addp开发服务生命周期与构建身份规范.md)。历史 revision 5、6、8 的专门升级由 `make test-meta-postgres` 及 `make test-meta-postgres-fact-authority` 验证，不能外推跨环境。

## 相关文档

- [数据库架构](docs/数据库架构.md) · [meta_node](docs/tables/meta_node表.md) · [meta_item](docs/tables/meta_item表.md) · [scan_tasks](docs/tables/scan_tasks表.md)
- [元数据扫描机制](../docs/spec/addp元数据扫描机制规范.md) · [扫描选择与冻结计划](../docs/spec/扫描选择与冻结计划.md) · [数据项探测器](../docs/spec/addp数据项探测器规范.md)
- [attributes](../docs/spec/addp元数据attributes规范.md) · [路径体系](../docs/spec/addp存储引擎路径体系规范.md) · [插件接口](../docs/spec/addp引擎插件接口规范.md) · [Cleanup](../docs/spec/addp-cleanup体系规范.md)
- [Manager 模块说明](../manager/CLAUDE.md) · [术语表](../docs/concepts/addp术语表.md)

## 兼容验证入口

<a id="单独定位前端测试与构建"></a>
<a id="单独运行真实-postgresql-门禁"></a>
<a id="完整-meta-模块门禁"></a>

对应命令见[开发与验证](#开发与验证)。

## 兼容旧链接

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="集中采集权限与范围"></a>
