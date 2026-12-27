# ADDP 企业资源目录能力专题

当前职责见[能力边界](#二当前能力边界)，按[剩余工作](#三剩余工作)查各 Owner 尚需决策或复验的事项。

## 一、正式文档入口

| 范围 | 正式正文 |
| --- | --- |
| 概念、身份与所有权 | [术语表](../concepts/addp术语表.md) · [企业资源目录体系图](../concepts/addp企业资源目录体系图.md) |
| 建档、治理、生命周期与 API | [企业资源目录实现规范](../spec/addp企业资源目录实现规范.md) |
| 业务决定、直接授权与当前访问 | [授权上下文规范](../spec/addp授权上下文规范.md#55-目录责任业务授权决定与源数据授权) |
| 保护投影、技术索引、备份恢复 | [数据保护规范](../spec/addp数据安全与隐私保护实现规范.md)第九节 · [技术元数据搜索投影](../spec/扫描深度与授权事实.md#dataitem-技术元数据搜索投影) · [Meilisearch 迁移与回滚](../../scripts/infra/docs/备份恢复与搜索迁移.md#旧-meilisearch-卷迁移与回滚) |
| 剖析与 Outdoor 业务 | [数据剖析规范](../../manager/docs/数据剖析规范.md) · [Outdoor 业务数据治理推进方案](Outdoor业务数据治理推进方案.md) |
| 测试分层、隔离与 CI | [测试与验收规范](../spec/addp测试与验收规范.md) |

## 二、当前能力边界

- Meta 持久化 DataItem，Catalog 建立企业身份并维护业务关联与责任，Asset 组合发布，Portal 消费。来源变化沿 Owner 日志和独立 checkpoint 收敛，Manager 提供技术浏览、预览、剖析和检索。旧 discoverable、Meta AssetRecord、Asset 自动发现和通用 source_reference 已退役。
- 组织治理按当前权限执行，批量分配限当前页显式成员。专业资源按稳定身份联邦读取，专业定义和关系边留在 Owner。人工 StandardMapping、独立审核与冻结字典已有正式契约，Copilot 接入和真实闭环见下节。[责任关系](../spec/Catalog业务语义与责任.md#32-责任关系) · [Owner 读取](../spec/Catalog来源同步与影响分析.md#53-其他-owner-读取契约) · [StandardMapping](../spec/Catalog业务语义与责任.md#31-standard-语义关联) · [字典](../spec/Catalog来源同步与影响分析.md#514-数据字典联邦读模型)
- System 统一签发和裁决精确 DataItem 的 Grant／Deny。直接签发可独立于 Catalog 部署运行，无逐项许可前置。责任、功能 Permission、引擎管理资格和内容读取权分别核验。Manager 剖析使用独立 execution 源授权。[直接授权与交接](../spec/addp授权上下文规范.md#555-直接授权业务批准与明确交接) · [剖析授权切换](../../manager/docs/数据剖析规范.md#当前授权切换边界)
- 技术投影与正文分别幂等更新。既有 MongoDB 漏投递修复、命中字段展示仅覆盖原验收场景。已完成的 Meilisearch 独立导入及新卷切换保留旧卷、镜像和备份，Owner 权限与外部索引故障另验。

历史证据按场景认定。PG 旧许可模型的 T4 与开发库迁移、浏览器局部通过和整轮失败分别记录。业务域的 Hosted API、本机 Opera、布局与 Quality 摘要的 T3／固定提交 CI 各有独立范围。[PG 固定版本](../spec/testing/evidence/数据保护与执行血缘历史证据.md#直接授权许可模型替换--pg-hosted-t4-与开发库迁移) · [浏览器局部通过与整轮失败](../spec/testing/evidence/数据保护与执行血缘历史证据.md#直接许可浏览器提交与冲突恢复--pg-hosted-t4-局部通过) · [退役规则与证据](../spec/testing/evidence/数据保护与执行血缘历史证据.md#退役规则与历史证据) · [业务域历史证据](../spec/testing/evidence/数据保护与执行血缘历史证据.md#catalog-业务域总览--hosted-api-t4)

## 三、剩余工作

### 3.1 企业目录与标准映射

- [ ] **StandardMapping。** 在专用环境验人工候选、独立审核、已审核字典及认证时的映射版本证据。Copilot 接入先定 Service Principal、候选权限和证据，AI 只提交候选。
- [ ] **指标一跳图。** 正式规范与 Catalog 页面匹配 `standard.metric.base_metric`／`standard.metric.dependency`，Standard 按持久关系种类生成 `standard.metric.base`／`standard.metric.component`，未匹配时页面回退显示机器类型。命名确认后先统一规范，再同步生成、显示与回归，保持一套公开名称。域级引用继续走独立 `standard.metric.dependency`＋`position=base|component`。现有 SQLite 只直接断言 `base`，两类边显示和真实页面待验。[一跳关系契约](../spec/Catalog来源同步与影响分析.md#510-model--standard-专业关系查询契约) · [Standard 生成器](../../standard/backend/internal/service/professional_relation_service.go) · [Catalog 详情](../../catalog/frontend/src/views/EntryDetail.vue)
- [ ] **角色与业务域。** 用普通读者、治理者和有 Project Group membership 的真实用户核默认入口、盘点、我的目录、项目集合名称及菜单优先级。补验至少两个业务域、零资源域、切域迟到响应、Standard／Quality 拒绝与不可达的独立状态，以及 Model／Quality 导航。域级覆盖率和下钻只在获准的精确域盘点视图计算。[业务域总览与资源浏览](../spec/addp企业资源目录实现规范.md#44-业务域总览与资源浏览)
- [ ] **后续关联。** 域级反向关系和关联发布资产暂缓。推进前明确查询 Owner、权限、对象、子域及跨域计数口径。

### 3.2 源数据授权与正常使用闭环

PG 普通单表已有直接签发、接收方读取、Deny／收权和同参恢复证据。其他引擎、multi／whole、列／行授权及持久部署切换仍须各自验收。

- [ ] **Manager。** 用同一接收账号验剖析创建、Worker 执行与结果读取，补齐未授权、到期、撤销和 Deny 拒绝。Common Provider／Manager 另验 PostgreSQL 准备后的并发 DDL 与事务内依赖冻结。预览证据与后台剖析分别记录。[剖析授权及首版边界](../../manager/docs/数据剖析规范.md#当前授权切换边界)
- [ ] **Catalog／System。** 在 `enterprise-catalog-publishing` 核真实 OAuth 下的业务确认、首次受理、自动签发、实际读取及同参恢复。分开记录历史签发与当前 Allow。PG 单表 OAuth 证据保留其原 suite 范围。[发布与共享受理](../spec/testing/scenarios/授权与共享.md#发布生命周期与共享受理)
- [ ] **读取 Owner／System。** Develop 完整 QueryReadSet、扫描、Quality、Transfer、其他引擎与出口分别核授权范围、运行凭据和实际读取。有权主体按当前功能与引擎资格配置。

### 3.3 搜索覆盖与故障恢复

- [ ] **历史覆盖。** 逐引擎盘点历史 DataItem 的正式投递，并独立核索引事实。补录前确认范围、成本与正式入口。Neo4j 图标签、关系和属性仍未进入结构投影，接入前明确非表事实白名单和命中解释。[历史补录](../spec/扫描深度与授权事实.md#dataitem-技术元数据搜索投影) · [结构检索覆盖](../spec/扫描深度与授权事实.md#技术投影的检索消费与覆盖边界)
- [ ] **Meta NFS 失败。** 原手动扫描报 `meta.execution.lease_expired_recovery_required`，精确恢复待补证。重试前核对 execution、Worker 租约、部分元数据及投递，只处理确认的范围。[扫描 Worker 与租约](../../meta/CLAUDE.md#服务身份与-system-调用)
- [ ] **Manager／Security 真实故障。** 隔离验证「接收后响应丢失＋进程退出」，须找回同一任务，提交次数保持，历史不足或有冲突时继续隔离。HTTP 夹具和 PostgreSQL T2 各按原层级记证。多 Backend／HA 回执与恢复另验。[投影变化流与 Owner 确认](../spec/Security投影同步与出口执行.md#九投影变化流与-owner-确认)
- [ ] **搜索消费。** Manager／Catalog／Asset 分别验当前租户、可见性、上架与保护负例。Asset 单独推进投递可靠性和精确分页，保留索引估计总数与权威过滤后不足一页的边界。[Asset 搜索读取](../../asset/CLAUDE.md#api-与数据)

#### Catalog 存量索引只读遍历（已批准，实施中）

原核查路线遇到同组超过搜索窗口且筛选字段完全相同的文档时，会停止并保留错误。仅按数据库已有 ID 逐条查会漏掉多余文档。已批准让部署方按次提供 Catalog 专用的短期读取凭据，沿用 `audit-search <tenant-id>`，不增加用户入口。实现已将 Meilisearch 核查切换为 `documents/fetch` 直读，保留真实双引擎验收和密钥生命周期验证待完成。

**授权边界。** [Meilisearch API Key](https://www.meilisearch.com/docs/reference/api/keys/create-api-key) 只授予 `documents.get`，索引必须精确匹配本部署的 `CATALOG_SEARCH_INDEX`。这把 Key 能读取该索引内所有租户的目录投影，含来源标识和责任名称。单租户限制由受控命令执行，不能把 Key 交给租户用户。若要求引擎凭据本身只能读一个租户，暂缓此方案。目录核查不授予源数据读取权。

| 环节 | 采用的做法 |
| --- | --- |
| 准备 | 部署方按批准的环境、索引、租户和时段签发，逐次使用新 UID，动作仅为 `documents.get`，校验索引、动作和到期时间。管理凭据留在部署侧。[运行 Key 初始化脚本](../../scripts/infra/meilisearch-owner-keys.py)对 Catalog 和 Asset 的常驻运行 Key 保持原动作清单，本方案不扩大或复用它们。 |
| 交付 | 本机仅向一次性核查进程提供受限临时文件，容器仅向独立核查任务只读挂载。核查进程不接收搜索写入 Key 或主密钥。不得写入常驻服务环境、共享 `search.env`、命令行、日志或报告。数据库沿用现有运行账号及只读事务，账号本身仍有运行权限。 |
| 读取 | [命令入口](../../catalog/backend/cmd/server/main.go)单独构造只读客户端。用现有 Go SDK 的 `GetDocumentsWithContext` 调用 [documents/fetch](https://www.meilisearch.com/docs/reference/api/documents/list-documents-with-post)，每页强制同一租户过滤，仅取投影字段并按 ID 排序，按实际返回数推进 offset。校验页位置、总数、租户、严格递增且唯一的 ID，复用[差异计算](../../catalog/backend/internal/service/search_audit.go)。结束再核总数，保留并发写入时复核的要求。 |
| 切换与退出 | 已用文档遍历替换 Meilisearch 核查的搜索分组逻辑。缺凭据、过期、撤销或读取不完整均失败退出，不改用运行 Key，不出部分报告。部署方在结束或异常中止后撤销本次 UID，核对撤销结果并清理临时文件。撤销无法确认时记录未完成状态和到期时间。 |

Elasticsearch 已按 ID 使用 `search_after`，本次不改其读取方式与凭据。两种引擎的用户搜索、索引设置和后台写入均保持现状。

**验收条件。** 复用[双引擎隔离门禁](../../scripts/test/common-elasticsearch-gate.sh)。在 Meilisearch 以 1,001 条同筛选值文档和另一租户干扰数据验证跨窗口完整性，分别核对缺失、过期、多余和已有任务计数。验证核查 Key 不能写文档、改设置、管理密钥或读取其他索引，原运行 Key 权限不变。覆盖中途撤销、到期、重复 ID、页数或总量异常、清理失败。比较万条数据的请求数、耗时和内存，再决定是否切换。公开接口文档和 SDK 模拟响应不能替代实库验收。共享环境签发和真实租户核查另行授权。

### 3.4 相关消费链路

- [ ] **Agent／Ontology。** 搜索零召回已解除。“先建任务、不要运行”仍待真实创建。保留早期 `platform_condition_unsatisfied:platform_context` 与后续同参恢复重复复核的失败，所引记录无实际创建。由 Agent／Ontology 维护运行与验收。[原参数创建](../../agent/CLAUDE.md#历史实施记录原参数创建修订-21) · [Ontology 后续设计](ADDP%20Ontology最小设计契约.md)
- [ ] **Outdoor 与执行 Owner。** 语义查询、计划编译和指标执行按 Outdoor 主线完成。Catalog 只承担企业身份、语义关联、治理与发现。[Outdoor 剩余闭环](Outdoor业务数据治理推进方案.md#尚未闭合的工作)

## 四、验收与维护方式

PG 源授权、目录发布及业务域沿各自原 suite、身份和标准入口核验。停机追赶、来源 missing、显式重绑、System 恢复、Owner 或索引故障仅在获准的隔离环境和窗口操作。扫描、补索引、授权和编目写入先确认对象与影响范围。服务重启由用户操作。[Catalog 验证导航](../../catalog/CLAUDE.md#验证导航)

环境、测试库及分层入口按[测试与验收规范](../spec/addp测试与验收规范.md#三标准入口)。检索修复、Transfer 执行和 Outdoor 业务写入须分别取证。

已完成条款回写规范，旧版、本机、CI、业务 T4 各记录实际覆盖，失败、跳过与未运行分别报告。源码、实际 Job、失败、清理及未覆盖沿[历史证据专题](../spec/testing/evidence/数据保护与执行血缘历史证据.md)维护。
