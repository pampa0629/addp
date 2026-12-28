# ADDP 引擎插件接口规范

本文定义 Engine Plugin、Provider 组合、连接身份和上层消费边界。能力声明见[引擎能力声明](addp引擎能力声明规范.md)，路径见[存储路径体系](addp存储引擎路径体系规范.md)。各 Provider 的字段和实现细节归对应专题。

## 一、定位与基础接口

System 登记 Engine Instance，插件提供连接、能力和原生接口；扫描、授权、任务、结果和凭据分别归 Meta、Security、Owner 与 Inference。所有插件实现 `EnginePlugin`：

- `Type()` 稳定、小写、唯一；`EngineOrigin()` 区分 `general/extension`，不授予能力。
- `ConnectionSpecProvider` 返回 `engine.connection/v1`，声明默认端口、必填字段、敏感字段和身份字段。编辑和临时测试先投影当前字段再合并校验，废弃密文不回显。
- 地址归一默认端口后按 `identity=true` 字段比较。搬迁须经 `system.engine.update` 显式确认，冲突拒绝并重置观测，不允许把新实例伪装成原身份。
- `TestConnection/ConnectionProbeProvider` 只能以当前凭据执行最小原生只读探测，同时读取非空 `ServerVersion`。不能只测 TCP、写入或改走未声明驱动。
- `Capabilities()` 提供 `engine.capabilities/v1` 和类型化限制，实例 Resolver 只能收窄声明。无驱动进程可登记和展示，但连接与数据面必须明确失败。

`InstanceOverviewProvider` 独立于连接探测，能力由 `capabilities.instance_overview` 声明。System overview 只返回 engine_id、version、queried_at 和 metrics，核 `Tenant + system.engine.read`，预算 5 秒，删除中、墓碑、不支持和整体故障分别映射拒绝、422、503。页面刷新失败清旧值，不自动轮询或重试。MinIO 只报告账号可见统计，缺样不能当作空桶，DataUsageInfo 需管理权，磁盘容量归 Monitor。

### 连接探测与共享池

S3 配置 bucket 时使用 `HeadBucket`，未配置时 `ListBuckets`；最小权限场景需匹配 bucket、region 和对应权限。STS 的 session_token 与密钥一起加密。System 只在成功且版本非空时更新 `server_version` 与检查时间，失败保留旧值。

PostgreSQL／MySQL 共享池按 Engine ID、类型、完整连接和 PoolConfig 摘要匹配，参数不入 DSN、地址键或指纹。创建、替换、关闭串行，失败不回退；借出前是连接超时，借出后是 SQL 超时。Manager 预热只针对同租户在线、启用且配置正数初始连接的引擎，不读业务表，预热失败只影响该引擎。`CloseAllPools` 回收在途池，新请求可重建。MySQL `max_execution_time` 只能收紧剩余预算，不能放大；不可证明的 SET_VAR 拒绝。

内置插件由 `general`、`extension`、`all` 聚合包注册。Workflow Runtime 使用 `addp.workflow/v1`，空间工作区按实例绑定独立 Runtime。需要 DSN 的插件实现 `DSNProvider`，生成值仅供驱动使用，不持久化、不用于能力判断。

## 二、Provider 分层

Provider 选择必须同时核对实例能力、目标类型化路径和当前授权。目录、Store、Query、ChangeStream、Analysis、Graph 和 Runtime 各有唯一入口，不因协议相似、能浏览或能生成样例而授予读写、保护或执行能力。

| 领域 | 权威 Provider 专题 |
| --- | --- |
| 目录模型、直属浏览、精确事实 | [引擎目录与结构事实](providers/引擎目录与结构事实.md) |
| 内容读写、CDC、幂等写入 | [存储读写与变更流](providers/存储读写与变更流.md) |
| SQL、联邦查询、读取集合 | [查询运行与联邦执行](providers/查询运行与联邦执行.md) |
| 分析计划、指标编译 | [分析计划与编译](providers/分析计划与编译.md) |
| 图查询与运行时 | [图查询与运行时](providers/图查询与运行时.md) |

目标必须由当前 Engine、Catalog Model、完整类型化路径、冻结计划和当前权限共同确定。实时目录、Meta 快照和实际 I/O 来源不同，不能互相替代。缺证、不支持、路径非法、目标不存在和暂不可用分别按类型化错误返回，禁止空结果兜底、更换 Provider 或绕过授权。

## 三、接口组合与上层消费

| 消费者 | 责任 |
| --- | --- |
| System | 登记、连接探测、能力刷新和实例概况；只选 active、能力匹配且 online 的新绑定。 |
| Meta | 依据 catalog paths、模型和 Provider 组合扫描目录、结构事实及动态记录，公开查询只读已落库快照。 |
| Manager | 以 Meta 树组织探查，目录与预览独立判权。 |
| Develop | 通过 common-python Facade 消费目录、Facts、Graph Query 和 Runtime，执行期按当前授权与租约核验。 |
| Service | 普通查询消费 Query Runtime，图服务消费 GraphQueryProvider，发布版本和依赖由 Service 管理。 |
| Transfer | 维护配置、planner、policy、Worker、checkpoint、日志和写后扫描，按 Store、Query 或 ChangeStream 选择唯一入口。 |
| Agent／Copilot／Inference | 按调用方身份、场景和凭据边界消费 Runtime，不能从 Provider 读取未授权源。 |

Backend／Worker 无实例也可启动。新绑定仅使用 active、能力匹配且 online 的实例，已有绑定保留但每次执行复核。Redis 限 `server → keyspace` 与键值读取。Business Spark 不提供 Storage、Catalog 或 Table Session，查询经联邦 Runtime 派发。

## 四、错误、连接和禁止事项

`EngineCatalogError` 至少区分 `invalid_path`（400）、`not_found`（404）、`unsupported`（422）、`unavailable`（503）。外层只映射超时、取消和安全失败，不暴露 DSN、凭据、host、驱动正文或查询。浏览、详情、探测均为只读；Kafka partition 不建 ResourceLocator，对象存储不套 POSIX 目录；能力声明不承载任务参数；原生 Facade 留在 SDK。

实例概况、连接探测、Provider 读写和页面消费分别验收。平台门禁、本机、浏览器和 Hosted 结果不互相替代。

## 兼容旧链接
历史章节已归并到现行主题，以下锚点用于旧链接定位。
<a id="enginecatalogfactsprovider"></a><a id="enginecatalogmodelprovider"></a><a id="enginecatalogprovider"></a><a id="列表摘要与详情边界"></a><a id="原生目录与空间工作区核验"></a><a id="精确叶子解析"></a><a id="changestreamreaderprovider"></a><a id="storeprovider"></a><a id="动态记录与原生编码"></a><a id="受控表读取"></a><a id="文件与对象的内容访问"></a><a id="文档记录集合的统一读取与-elasticsearch-首版"></a><a id="有界水位与幂等写入"></a><a id="表写入编码与失败"></a><a id="queryruntimeprovider"></a><a id="sql-文本筛选"></a><a id="查询读取会话"></a><a id="联邦查询准备与保护读取计划"></a><a id="联邦查询运行时"></a><a id="读取集合与输出血缘"></a><a id="契约一逻辑计划"></a><a id="契约三发布计划包与执行"></a><a id="契约二编译接口与物理来源"></a><a id="所有权与依赖"></a><a id="指标能力扩展影响矩阵"></a><a id="数据库无关分析计算契约"></a><a id="版本扩展与验证边界"></a><a id="falkordb-业务图查询"></a><a id="graphqueryprovider"></a><a id="runtime-provider"></a><a id="图目标身份与只读恢复证据"></a><a id="知识图谱目标与原生操作"></a><a id="addp-引擎插件接口规范"></a><a id="一定位"></a><a id="二基础接口"></a><a id="连接探测与实例版本"></a><a id="内置插件加载入口"></a><a id="dsnprovider"></a><a id="共享-sql-连接池生命周期"></a><a id="三provider-分层"></a><a id="四接口组合"></a><a id="五上层消费规则"></a><a id="engine-catalog-错误契约"></a><a id="六禁止事项"></a>
