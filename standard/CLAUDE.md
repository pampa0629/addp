# Standard 模块 CLAUDE.md

## 阅读导航

| 阅读目的 | 现行正文 |
| --- | --- |
| 模块职责与事实归属 | [模块概述](#模块概述)、[边界与读取契约](#边界与读取契约) |
| API 与机器读取入口 | [API 端点](#api-端点apiv1standard)、[企业目录机器读取](#企业目录机器读取)、[数据字典边界](#数据字典边界) |
| 权限与跨模块调用 | [IAM Permission 所有权](#iam-permission-所有权)、[辅助引用与权限隔离](#辅助引用与权限隔离)、[模块依赖关系](#模块依赖关系) |
| 数据结构与修订规则 | [当前数据库表结构](#当前数据库表结构)、[稳定身份与修订规则](#稳定身份与修订规则)、[指标三种类型关系](#指标三种类型关系) |
| 前端路径与页面状态 | [公开路径清单](#前端路由)、[导航与页面交互](#前端公开路由) |
| 迁移与文件生命周期 | [迁移与跨模块边界](#迁移与跨模块边界)、[数据库约束与启动收敛](#数据库约束与启动收敛)、[文档文件生命周期](#文档文件生命周期) |
| 测试入口与证明范围 | [标准测试入口](#标准测试入口与范围)、[文档候选治理验证](#文档候选治理验证范围)、[文件生命周期验证](#文档文件验证范围) |
| 企业目录接入 | [业务域总览与五类标准接入](#业务域总览与五类标准接入) |

## 边界与读取契约

篇内导航：[事实归属与质量规则](#事实归属与质量规则)、[数据元修订与机器读取](#数据元修订与机器读取)、[辅助引用与权限隔离](#辅助引用与权限隔离)、[指标关系读取](#指标关系读取)。

### 事实归属与质量规则

Standard 只定义域、术语、数据元、指标、码集、单位及标准文档。字段／组件到修订的[应用映射](../docs/spec/Catalog业务语义与责任.md#standardmapping-展示与精确读取)归 Catalog，方案、规则快照、结果和问题归 Quality，分类、等级、敏感类型及保护基线归 Security。Standard 不依赖 Meta 或 Catalog，不存 `catalog_entry_id`、反向资源列表或上述事实副本。

安全定义的现行对象与版本约束见[Security 业务对象](../docs/spec/addp数据安全与隐私保护实现规范.md#四security-业务对象)，变更及引用删除限制见[保护定义变化的影响传播](../docs/spec/addp数据安全与隐私保护实现规范.md#73-保护定义变化的影响传播)；旧 Standard 结构与 ID 的处理统一见[迁移与旧路径删除](../docs/spec/addp数据安全与隐私保护实现规范.md#十五迁移与旧路径删除)。

数据元修订 `compiled_quality_rules` 的结构和校验必须遵守 [ADDP 数据质量规范](../docs/spec/addp数据质量规范.md)。规则仅由值约束编译，`rule_key` 由 Standard 按数据元稳定 ID 与约束类型生成并跨修订保持；Standard 不拥有物理字段应用、规则执行、评分或质量问题。

### 数据元修订与机器读取

数据元精确修订 GET 返回 ElementRevisionDetail：在原修订内容上提供稳定 element_code 和按 code_set_revision_id 解析的码值集完整只读快照。历史已撤回码值集仍按确定 ID 展示，不改用当前生效修订；权限仍为 standard.element.read，跨租户及不匹配的数据元/修订拒绝。精确读取失败显示错误且不替换为默认修订。Quality 的来源读取与冻结职责见[Quality 消费入口](#模块依赖关系)。URL 定位、导航与未保存保护见[前端公开路由](#前端公开路由)。

数据元详情无论默认打开还是通过 `revision_id` 定位，均读取选中修订的精确详情。关联码值集的名称、编码、版次和状态来自该修订快照，不以可选候选反推历史引用；绑定快照缺失或身份不匹配时明确报错。只读状态不请求码值集候选，查看历史不额外要求 `standard.code_set.read`；可编辑草稿仍按类型与生效时间提供已发布候选，已绑定但不再可选的修订仅保留显示，不允许重新选入。选择其他候选后不显示旧快照的状态。

Catalog 映射的修订冻结与历史读取以[StandardMapping 正式契约](../docs/spec/Catalog业务语义与责任.md#standardmapping-展示与精确读取)为准；Standard 的两类机器批量入口、调用权限与验证边界统一见[数据字典边界](#数据字典边界)。

### 辅助引用与权限隔离

#### 单位选项

数据元详情的单位选项仅在当前用户具有 `standard.unit.read` 时读取，不把单位读取权限加入数据元页面准入条件。缺少权限时不请求单位列表、不展示缓存的单位名称或裸 ID，不提供单位选择或清除操作；已有绑定显示权限提示，未绑定显示空值。查看修订和保存其他字段仍保留原 `unit_id`。辅助选项加载跟随当前授权上下文，权限变化立即清空旧选项，迟到响应和离页后的响应不得恢复旧数据；服务器实际返回的权限错误继续沿用统一错误处理，不以静默吞掉 403 代替请求前判权。

数据元和指标的单位选择复用 Standard `UnitSelect`，以 Element Plus 树形选择器按计量单位自带的度量类别组织。默认收拢分类，已选单位所在分类自动展开；分类只负责展开和收拢，只有单位叶节点可以选中。搜索支持分类名、单位名称和符号，并自动展开匹配结果；清空选择保存为 `null`。交互测试纳入已有 `make test-standard-frontend` 与平台 CI 的 Standard 前端门禁。

#### 平台与租户单位维护

平台目录由具备 `standard.unit.*（Platform Scope）` 权限的 Platform User 在计量单位页面维护，所有 Tenant 直接只读引用，不复制默认项。

API 使用现有 `/measurement-categories`、`/units` 资源路径，Platform 与 Tenant Context 分别按对应 Permission 访问；Tenant 写入只允许自己的自定义资源，不能修改平台项。平台写入只允许平台资源。平台译名管理要求默认中文名称与英文名称，语言切换无需刷新或重启。

#### 关联文档读取

数据元、术语和指标详情共用 `DocumentPanel`。关联文档读取按后端 all-of 契约同时检查当前对象读取权限与 `standard.document.read`，不将文档权限加入专业详情页面准入条件。缺少读取权限时不发关联列表或文档候选请求，显示无权查看；加载失败显示错误并提供只读重试，不伪装成暂无关联文档。对象或授权上下文变化时立即清空旧列表与候选，关闭旧关联弹窗；过期响应及离页后的响应不得恢复内容。只有读取成功且列表为空才显示空态。文档创建、关联、上传和解除仍遵循各自既有写权限契约。

### 指标关系读取

Metric 的指标依赖与基准指标关系通过当前 User Token 读取 `GET /metrics/:id/relations` 一跳图；它要求 `standard.metric.read`，只读 Standard 本地事实，不调用 Catalog 或 Model，也不使用 `standard.catalog.read` 机器权限替代用户权限。数据元、Domain、指标分类和单位继续留在 Metric 专业详情中，本阶段不伪造为企业目录节点。实际路由与修订入口见[指标 API 清单](#指标)。边类型的规范与显示差异沿[企业目录与标准映射剩余工作](../docs/plan/ADDP企业资源目录能力专题.md#31-企业目录与标准映射)维护，命名统一须先确认。

## 模块概述

Standard 维护业务域树、术语与别名、数据元规格和质量规则、码值集及码值项、度量类别与单位、指标业务口径和责任、标准文档及其证据。维度层级、公共／一致性维度与指标实现归 Model。`standard.dimension_hierarchies` 及其入口已移除，身份与修订见[当前数据库表结构](#当前数据库表结构)，旧实现清理见[启动迁移](#数据库约束与启动收敛)。

Schema 和文档文件逻辑区均为 `standard`。开发首选后端 `8110`（`STANDARD_BACKEND_PORT`）、前端 `5181`，访问按[实际端口](../docs/spec/addp端口分配.md)。登录默认返回根路径，AuthContext 加载后按[前端路由](#前端路由)所列菜单顺序选择首个获准页面，无可用页进 `/forbidden`。显式路径独立核权，不转其他业务页。

## 标准规则与迁移约束

篇内导航：[稳定身份与修订规则](#稳定身份与修订规则)、[迁移与跨模块边界](#迁移与跨模块边界)、[文档文件生命周期](#文档文件生命周期)。

### 稳定身份与修订规则

- 业务域只表达业务语义与治理责任，不表达可见范围、审核容器或目录分类。标准对象独立维护修订和发布流程，不再建立标准成员清单的独立治理容器。
- 业务域、业务术语、数据元、码值集、指标定义、标准文档和标准分类的稳定编码统一使用小写 `snake_case`，在对应 Tenant 和类型内唯一且创建后不可变；创建入口不自动转换非法编码。归属域和适用范围可以独立调整，所以业务域编码不是正式标准编码的强制前缀；该前缀只约束 Copilot 新候选。
- 上述稳定身份和分类的创建 API 必须在 Repository 写入前校验编码；不合规时统一返回 HTTP 400、`error_code=invalid_standard_code`。候选正式化同样先校验历史候选编码，禁止绕过公开创建约束。
- 手工新建业务术语、数据元、码值集、指标定义和标准文档（含新建并关联文档）不提交 `change_summary`，后端按请求语言生成并保存“初始创建 / Initial creation”作为 R1 的说明；新建表单不展示该字段，后续修订仍必填变更说明。候选正式化继续保留其来源与处置说明。
- 发布型标准采用“稳定身份 + 不可变修订”；统一状态为 `draft → in_review → published → withdrawn`，按半开生效区间动态解析当前修订。
- 标准对象显式保存 `scope_type=platform|tenant_common|domain`；仅 `domain` 必须指定 `owner_domain_id`。码值集不得再以“租户自定义”为由强制归属业务域。
- Copilot 只生成标准候选，必须保留文档修订、页码/章节/行号/文本片段等来源证据。Standard 保存提炼批次、候选、人工处置和候选正式化事实；`retained` 只表示保留为后续建标输入。正式化由人工另行发起，只能创建 R1 草稿、为既有身份创建新草稿，或关联内容一致的既有修订，绝不能提交审核或发布。

### 迁移与跨模块边界

- 范围模型只保留 `scope_type + owner_domain_id`；启动迁移遇到历史 `domain_id` 时必须一次性回填归属和范围并删除旧列，即使新旧列曾同时存在，也不得保留双轨字段。
- Element、CodeSet、MetricDefinition、Glossary、Document 的 Scope、归属域和修订生命周期统一；DimensionHierarchy 已整体迁入 Model。

映射审核以[StandardMapping 契约](../docs/spec/Catalog业务语义与责任.md#standardmapping-候选与审核)为准；规则、方案和执行归属沿[Quality 目标与边界](../docs/spec/addp数据质量规范.md#1-目标与边界)，目录中的质量结果展示沿[Quality 当前摘要动态关联](../docs/spec/Catalog来源同步与影响分析.md#58-quality-当前摘要动态关联)。未验收的人工候选、审核、字典与认证版本证据仍沿[企业目录与标准映射剩余工作](../docs/plan/ADDP企业资源目录能力专题.md#31-企业目录与标准映射)维护，实际覆盖范围沿[Catalog 验证导航](../catalog/CLAUDE.md#验证导航)分别认定。

### 文档文件生命周期

文档文件采用“新对象上传、数据库切换引用、旧对象补偿清理”的顺序。失效对象记录在 `standard.document_file_cleanups`，该表仅用于物理清理重试，不作为文档当前文件引用。

文件写入启动时绑定的 `standard` 逻辑区域，默认与 MinIO 桶同名。改绑时由部署统一设置 `ADDP_INFRA_OBJECTSTORE_BINDINGS=standard=<物理桶名>`。文档服务和租户清理使用同一绑定。`file_key` 格式为 `tenant_{tenant_id}/documents/{id}/revisions/{revision_id}/{uuid}{extension}`，下载时按确定修订的 `file_key` 从 MinIO 读取流。

上传要求 `standard.document.update`，以 multipart 提交 `file` 和当前文档并发 `version`，只允许替换草稿修订文件；修订 ID 与文档版本分别表达目标和写入并发条件。下载要求 `standard.document.read`，按同租户的文档与确定修订读取文件；浏览器原生资源票据沿[统一认证规范](../docs/spec/addp登录认证的统一要求.md#23-browser-resource-access-ticket)执行，不替代上传或普通业务 API 的认证。

文档上传大小和 MinIO 操作超时由部署配置 `STANDARD_DOCUMENT_MAX_FILE_SIZE`、`STANDARD_DOCUMENT_STORAGE_TIMEOUT` 控制。路径见[标准文档 API 清单](#标准文档)，用例与未覆盖范围见[文档文件验证范围](#文档文件验证范围)。

## 目录结构

以下仅列关键职责入口；表与接口契约分别见[当前数据库表结构](#当前数据库表结构)、[API 端点](#api-端点apiv1standard)，权限所有权见[IAM Permission 所有权](#iam-permission-所有权)。测试文件的存在不代表已执行通过，标准入口、分层覆盖与未覆盖范围见[标准测试入口与范围](#标准测试入口与范围)。

| 入口 | 职责 |
|---|---|
| [Manifest](authorization/permissions.yaml) → `backend/internal/authorization/permissions_generated.go` | 权限生成，不手改 |
| [服务启动](backend/cmd/server/main.go) → [路由](backend/internal/api/router.go) | 配置、迁移、依赖与守卫。各资源按 `api → service → repository` 追踪，模型在 `models/`，共享数组和 JSONB 分见 glossary.go、element.go |
| [迁移](backend/internal/repository/schema.go) · [时态读取](backend/internal/repository/temporal_revision.go) | 结构约束、生效区间与管理历史 |
| [文档](backend/internal/service/document_service.go) · [语义指纹](backend/internal/candidate/semantic.go) · [候选族](backend/internal/service/document_candidate_group_service.go) · [正式化事务](backend/internal/repository/document_candidate_formalization_repository.go) | 修订、提炼、处置、族分页、快照与裁决历史 |
| [目录来源](backend/internal/api/catalog_resource_handler.go) · [域引用](backend/internal/api/domain_standard_reference_handler.go) · [修订解析](backend/internal/service/element_revision_resolution_service.go) · [专业关系](backend/internal/service/professional_relation_service.go) | 机器投影及一跳读取 |
| [前端路由](frontend/src/router/index.js) · [动作权限](frontend/src/composables/useStandardPermissions.js) · [离开确认](frontend/src/composables/useUnsavedChanges.js) | 列表和详情见 `frontend/src/views`。文档治理在 DocumentDetail.vue，关联、DDL、类型及单位选择在 `components/` |
| [修订展示](frontend/src/utils/standardRevision.js) · [Console 导航](frontend/src/utils/moduleNavigation.js) | 数据请求与认证见[开发注意事项](#开发注意事项)，确定性用例见 `frontend/tests`，受控页面见[浏览器用例](frontend/e2e/standard-smoke.spec.js) |

## 当前数据库表结构

本节记录当前实现。目标模型以平台术语表和核心对象 ER 图为准；改造时直接替换旧字段与旧资源，不增加兼容字段或并行 API。

术语、数据元、码值集、指标定义和标准文档的管理聚合统一返回 `latest_revision`：最高修订号的完整内容投影，不受修订状态或生效区间限制；码值集包含码值项，指标包含修订依赖。`current_revision` 仍只表示指定时点实际生效的已发布修订，运行时解析及可选发布引用继续使用生效契约。页面选择与展示见[标准修订展示](#标准修订展示)。

### `standard.domains` — 业务域（树形）

业务域树与引用候选复用同一层级构建，按 `sort_order, id` 排列同级节点；引用解析和分页候选的 `domain_path` 是根到当前域的名称数组。候选在父域优先顺序上搜索和分页，完整路径不受分页边界影响。路径不持久化，损坏的父子关系不得静默提升为根节点。

| 字段 | 类型 | 说明 |
|------|------|------|
| parent_id | int64? | 父节点（支持多层级） |
| name / code | string | 显示名 / 英文标识符 |
| icon | string | 图标标识 |
| sort_order | int | 同层排序 |

### `standard.glossaries` — 业务术语稳定身份

术语、数据元、码值集、指标和文档共用[稳定身份规则](#稳定身份与修订规则)。`code` 租户内同类唯一且不可改。`scope_type` 决定 `owner_domain_id`，租户写限 `tenant_common / domain`。`draft_revision_id` 为 nullable int64 工作修订指针，`version` 为 int64 并发版本。术语标签 `tags` 用 StringArray。

读取聚合额外返回派生事实 `has_publication_history`。只有该值为 `false` 的从未发布术语才允许删除；Service/Repository 仍在同一事务内复核并删除身份及其草稿修订，存在 `published` 或 `withdrawn` 历史时返回 409。

删除按钮与提示见[术语删除提示](#术语删除提示)。

### `standard.glossary_revisions` — 业务术语修订

| 字段 | 类型 | 说明 |
|------|------|------|
| glossary_id / revision_no | int64 | 术语身份 / 业务修订号，组合唯一 |
| status | string | `draft` / `in_review` / `published` / `withdrawn` |
| name / alias | string / StringArray | 规范名称与别名列表 |
| definition / example / note | text | 定义、示例、备注 |
| related_ids | Int64Array | 关联术语稳定身份 ID 列表 |
| change_summary | text | 本次修订说明 |
| effective_from / effective_to | timestamp? | 半开生效区间 `[from,to)` |

### `standard.glossary_element_mappings` — 术语与数据元映射

`GET /glossaries/:id/elements` 在同租户全量返回 `GlossaryElementReference[]`，关联稳定身份，不分页或按状态、区间、生命周期隐藏。显示当前生效修订，否则最高版次，无修订则显示稳定编码、修订字段为空。`is_effective` 与发布状态、身份生命周期分开。PUT 按术语聚合版本整体替换，只收同租户 active 身份，失效项须显式解除。禁回退 `PublishedElementReference`，跨模块发布投影的限制不变。

| 字段 | 类型 | 说明 |
|------|------|------|
| glossary_id / element_id | int64 PK | 复合主键，多对多关联 |

### `standard.elements` — 数据元稳定身份

沿用[稳定身份公共字段](#standardglossaries--业务术语稳定身份)及 `tags`。`lifecycle_state` 取 `active / deleting`。

### `standard.element_revisions` — 数据元修订

| 字段 | 类型 | 说明 |
|------|------|------|
| element_id / revision_no | int64 | 数据元身份 / 业务修订号 |
| status | string | `draft` / `in_review` / `published` / `withdrawn` |
| name / definition | string/text | 本修订的标准名称与定义 |
| data_type | string | `string` / `int` / `bigint` / `float` / `decimal` / `date` / `datetime` / `bool` / `json` |
| length / precision_num / scale | int? | 与数据类型相容的表示约束 |
| nullable / default_value / format | bool/string | 可空、默认值和格式约束 |
| value_domain_kind | string | `unrestricted` / `range` / `enumeration` |
| range_constraint | JSONB | 连续值域结构；仅 `range` 使用 |
| code_set_revision_id | int64? | 枚举值域固定引用；仅 `enumeration` 使用 |
| unit_id | int64? | 计量单位引用 |
| compiled_quality_rules | JSONB | 发布时仅从数据元值约束编译的不可变规则快照 |
| change_summary | text | 本次业务变更说明 |
| effective_from / effective_to | time? | 半开生效区间 `[effective_from, effective_to)`；发布时 `effective_from` 不能为空 |
| submitted_by/at / published_by/at | mixed | 审核发布审计字段 |

### `standard.code_sets` — 码值集稳定身份

沿用[稳定身份公共字段](#standardglossaries--业务术语稳定身份)。`origin=platform|tenant` 仅服务端设置，租户来源限租户共用或业务域。

### `standard.code_set_revisions` — 码值集修订

| 字段 | 类型 | 说明 |
|------|------|------|
| code_set_id / revision_no | int64 | 码值集身份 / 业务修订号 |
| status | string | 统一标准修订状态 |
| name / description | string/text | 本修订名称和定义 |
| value_type | string | 码值的表示类型，首期为 `string` / `int` / `bigint` |
| change_summary | text | 本次业务变更说明 |
| effective_from / effective_to | time? | 半开生效区间 `[effective_from, effective_to)`；发布时 `effective_from` 不能为空 |

### `standard.code_set_revision_items` — 码值修订项

| 字段 | 类型 | 说明 |
|------|------|------|
| code_set_revision_id | int64 | 所属码值集修订 |
| code / label | string | 机器编码 / 显示名称 |
| definition | text | 业务含义 |
| sort_order | int | 排序 |
| status | string | `active` / `deprecated` |
| replacement_item_id | int64? | 当前修订内推荐替代码值 |

### `standard.measurement_categories` — 度量类别

| 字段 | 类型 | 说明 |
|------|------|------|
| name / code | string | 类别名 / 标识 |
| tenant_id | int64? | 空为平台所有，非空为所属 Tenant |
| translations | JSON | 平台目录的多语种名称与描述（单位含符号） |

度量类别和单位采用平台目录与 Tenant 自定义数据的一条资源模型：`tenant_id IS NULL` 表示平台所有，正整数表示 Tenant 所有；不使用 Tenant=0。平台类别与单位以稳定 code 标识，译名保存在数据库 `translations`，按请求语言投影名称、描述和符号。Tenant 自定义名称保留原始输入。维护权限与页面行为见[平台与租户单位维护](#平台与租户单位维护)。

部署迁移在同一 schema lock 与事务内导入外部 JSON 初始目录，并使用已有 `standard.data_migrations` 登记一次性数据迁移；后续启动不覆盖平台用户修改，也不重新创建已删除的目录项。列表读取始终只读。历史 `is_system` 项收敛为平台共享身份，仍与初始目录完全一致的重复项合并并迁移数据元/指标修订的单位引用；已编辑的原内置项保留为 Tenant 自定义数据，自定义项与其他 Tenant 数据保持隔离。删除被引用的单位或类别由外键拒绝，不改变既有引用含义。

分层验证范围见[度量目录验证范围](#度量目录验证范围)。

### `standard.units` — 计量单位

| 字段 | 类型 | 说明 |
|------|------|------|
| category_id | int64 | 所属度量类别 |
| name / symbol | string | 单位名 / 符号（如 kg、℃） |
| tenant_id | int64? | 空为平台所有，非空为所属 Tenant |
| translations | JSON | 平台目录的多语种名称与描述（单位含符号） |

### `standard.metric_categories` — 指标分类（树形）

| 字段 | 类型 | 说明 |
|------|------|------|
| parent_id | int64? | 父节点 |
| name / code | string | 类别名 / 标识 |

### `standard.metric_definitions` / `standard.metric_definition_revisions` — 指标定义

指标身份保存分类与标签，修订只描述语义公式与统计口径。

`standard.metric_definition_revision_dependencies` 保存修订级语义依赖。草稿依赖 `dependency_definition_id`，发布时必须解析并冻结 `dependency_revision_id`；依赖类型与基数见[指标三种类型关系](#指标三种类型关系)。该表不保存模型表、字段、连接、过滤或可执行表达式。

公开资源 `/metrics` 沿[通用修订路由](#通用修订路径)，不接收旧扁平字段、approve 或 deprecate。

| 字段 | 类型 | 说明 |
|------|------|------|
| `metric_definitions.category_id` | int64? | 所属指标分类 |
| `metric_definitions.scope_type / owner_domain_id` | string / int64? | 适用范围与归属业务域 |
| `metric_definitions.code` | string | 稳定英文标识 |
| `metric_definitions.tags` | StringArray | 标签 |
| `metric_definitions.draft_revision_id / version` | int64? / int64 | 工作修订指针与聚合并发版本 |
| `metric_definition_revisions.metric_definition_id / revision_no` | int64 / int | 所属指标稳定身份与业务修订号；不是聚合并发 `version` |
| `metric_definition_revisions.metric_type` | string | `atomic` / `derived` / `composite` |
| `metric_definition_revisions.name / definition / statistical_caliber` | string / text | 名称、业务定义与统计口径 |
| `metric_definition_revisions.semantic_formula` | text | 非引擎可执行的语义公式 |
| `metric_definition_revisions.unit_id` | int64? | 引用 `standard.units` |
| `metric_definition_revisions.status` | string | `draft` / `in_review` / `published` / `withdrawn` |
| `metric_definition_revisions.effective_from / effective_to` | timestamp? | 发布生效区间，数据库保证同一定义的已发布区间不重叠 |
| `metric_definition_revision_dependencies.metric_definition_revision_id` | int64 | 来源指标修订，依赖边的起点 |
| `metric_definition_revision_dependencies.dependency_definition_id` | int64 | 被依赖指标的稳定身份 |
| `metric_definition_revision_dependencies.dependency_revision_id` | int64? | 发布时冻结的依赖修订 |
| `metric_definition_revision_dependencies.relation_kind` | string | `base` / `component` |
| `metric_definition_revision_dependencies.coefficient` | float? | 权重系数（可选） |
| `metric_definition_revision_dependencies.note` | text | 语义依赖备注 |

### `standard.documents` — 标准文档稳定身份

沿用[稳定身份公共字段](#standardglossaries--业务术语稳定身份)。另存 `doc_type=national|industry|internal|reference`、来源机构 `source_org` 和 `lifecycle_state=active|deleting`。

### `standard.document_revisions` — 标准文档修订

| 字段 | 类型 | 说明 |
|------|------|------|
| document_id / revision_no | int64 | 文档稳定身份 / 业务修订号，组合唯一 |
| status | string | `draft` / `in_review` / `published` / `withdrawn` |
| name / version_label | string | 本修订文档名 / 来源文档标注版次 |
| publish_date / description | date? / text | 来源发布日期与说明 |
| file_key / file_name / file_size | mixed | 本修订文件快照，草稿可替换，发布后保留历史内容；对象存储 bucket 为 `standard` |
| media_type / content_sha256 | string | 文件媒体类型与内容摘要 |
| change_summary | text | 本次修订说明 |
| effective_from / effective_to | timestamp? | 半开生效区间 `[from,to)` |

### `standard.document_extractions`、`standard.document_extraction_candidates`、`standard.document_extraction_evidences`、`standard.document_candidate_family_decisions` 与 `standard.document_candidate_formalizations`

生成与读取：[提炼批次与来源证据](#提炼批次与来源证据)、[候选编码与输入契约](#候选编码与输入契约)、[候选聚合与族分页](#候选聚合与族分页)、[实时比对与筛选口径](#实时比对与筛选口径)。

处置与正式化：[单项处置与代表版本](#单项处置与代表版本)、[候选族快照与胜出裁决](#候选族快照与胜出裁决)、[正式化、权限与历史保护](#正式化权限与历史保护)。

各主题用例与证明范围见[文档候选治理验证范围](#文档候选治理验证范围)；本节契约不代表当前版本、真实 Copilot 或完整浏览器链路已验收。

#### 提炼批次与来源证据

- 提炼批次固定引用一个带 Markdown 文件的 `document_revision_id`；重复提炼新建批次，不覆盖历史。
- Copilot 仅返回 `glossary`、`element`、`code_set`、`metric` 候选及证据坐标；Standard 验证证据属于输入修订后持久化。
- 每条证据保存章节、起止行、原文摘录与 SHA-256，始终引用确定的文档修订。

#### 候选编码与输入契约

- **命名空间**　`domain` 文档按当前租户 `owner_domain_id` 取小写 snake_case 域编码传 `code_namespace`。候选 `code` 和枚举 `code_set_code` 必须以 `<code_namespace>_` 开头，禁猜测或自动转换。`tenant_common`、`platform` 无前缀，正式标准稳定编码不受该生成规则约束。Copilot 返回前和 Standard 落库前各验一次，越界整批拒绝。
- **复用编码**　同一文档稳定身份的历史提炼取同命名空间最多 200 个 `known_candidates`。按类型和编码去重，优先正式化、保留、待裁决、驳回，同级取最近。只取 `candidate_type + code + name + definition`，不载证据和完整载荷。同概念优先复用编码，不另存或按相似度合并。
- **统一类型**　数据元 `data_type` 限 `string|int|bigint|float|decimal|date|datetime|bool|json`，码集限 `string|int|bigint`，术语和指标为 null。`identifier` 属业务语义，拒绝 `numeric`、`date_or_datetime`。仅数据元 `value_domain_kind` 取 `unrestricted|range|enumeration`，其余为 null。

- 枚举数据元候选必须通过 `code_set_code` 引用同一提炼批次中唯一的码值集候选；非枚举数据元以及其他候选不得携带该字段。
- 候选引用只使用稳定编码，正式数据元修订仍由 Standard 按生效时点选择并冻结具体 `code_set_revision_id`。
- Copilot 输出 Schema 先约束，Standard 在持久化前再次校验字段适用性和批次内引用闭包；历史提炼批次保持不可变，契约修正后通过新提炼批次表达新结果。

#### 候选聚合与族分页

- 文档候选治理页面只消费跨提炼批次的候选聚合视图，不再逐批平铺原始候选。聚合项以 `candidate_type + code + normalized(name, definition, payload)` 的 SHA-256 指纹确定；字符串折叠空白，维度去重排序，码值项按编码、名称、定义排序。同类型、同编码但规范化内容不同的候选必须分组展示，禁止用模型相似度自动合并。
- 聚合视图不持久化，也不是新的聚合根。每个聚合项返回一个代表候选和按时间倒序排列的全部出现记录；出现记录保留候选 ID、提炼批次、文档修订、状态、版本、证据和正式化事实。存在正式化事实时聚合状态为 `formalized`；否则由最近一次已人工裁决的同义候选决定 `retained|rejected`；从未裁决时为 `pending`。人工动作只作用于代表候选，不批量回写其他原始候选。
- 候选治理公开读取在聚合项之上按 `candidate_type + code` 形成候选族。候选族只是可折叠的只读组织投影，不合并语义变体、不持久化，也不改变单个候选的身份；族内每个聚合项继续以自己的语义指纹和代表候选为裁决成员。分页必须在候选族形成后执行，禁止前端对单页聚合项做不完整分组。

#### 实时比对与筛选口径

- `GET /documents/:id/extraction-candidate-families` 是唯一候选治理读取入口，支持按聚合状态、候选类型、关键词和实时比对结果分页筛选；旧的 `/extraction-candidate-groups` 不再公开。
- `keyword` 对每个语义变体代表候选的编码或名称执行大小写不敏感、空白规范化后的子串匹配，`comparison_result` 固定为 `new|exact|content_conflict|scope_conflict`，全部筛选都在候选族形成和分页前作用于语义变体，族内只返回命中变体。
- `total` 表示筛选后的候选族总数，`variant_total` 表示筛选后的语义变体总数；
- `variant_status_counts` 始终统计文档全部语义变体、不受任何筛选影响；`family_comparison_counts` 按聚合状态、候选类型和关键词过滤后的候选族统计 `all` 及四类实时比对结果，但不应用当前 `comparison_result`。
- 同一候选族可因不同变体同时计入多个比对分类，各分类不要求相加等于 `all`。
- 标准比对必须按当前标准修订动态计算。响应中的族内变体继续返回代表候选、全部出现记录和动态标准比对。
- 旧的逐批平铺 `GET /documents/:id/extractions` 不再公开。
- 同类型、同编码是标准比对的唯一匹配键；同名不同编码不自动判重。每项差异同时返回字段、候选值和当前标准值，供治理人员直接核对。
- 比对修订按“稳定身份当前草稿/审核中修订 → 当前生效已发布修订 → 最新历史修订”选择；只比较候选明确给出的字段，缺失字段不构造差异。范围先比较 `scope_type + owner_domain_id`，范围不一致统一为 `scope_conflict`。
- 枚举数据元候选以 `code_set_code` 与现有数据元修订冻结的码值集修订所属稳定身份编码比较；候选比对不暴露或猜测数据库修订 ID。
- 指标候选中的聚合方式、维度等执行建模提示由 Model/Develop 消费，不属于 Standard 指标定义字段，因此不参与内容冲突判定。
- 候选比对只用于评审提示和打开现有标准，不自动建立文档关联、不创建标准稳定身份或修订，也不改变 `pending / retained / rejected` 人工处置主线。

#### 单项处置与代表版本

- 候选状态固定为 `pending`、`retained`、`rejected`；处置使用候选自己的并发 `version`，`retained` 不会自动创建或发布正式标准。单项处置只适用于当前文档、候选类型与稳定编码下恰好一个语义变体的候选族，并且请求候选必须是该语义变体按统一确定性规则选出的当前代表；历史非代表出现记录返回 409 `candidate_representative_stale`。一旦存在两个及以上语义变体，单项接口必须返回 409 `candidate_family_decision_required`，只能通过候选族胜出裁决完成处置，禁止绕过理由审计或留下同族互相矛盾的状态。

#### 候选族快照与胜出裁决

- 候选族胜出裁决是多语义变体候选族的唯一处置路线，使用服务端候选族快照令牌执行原子命令，不把候选族升级为聚合根。
- 候选族读取必须对未受筛选影响的当前全部代表候选按稳定顺序冻结 `candidate_id + version + semantic_fingerprint`，连同候选类型和编码计算 SHA-256 `snapshot_token`；请求只提交该令牌、唯一胜出代表候选 ID，以及去除首尾空白后 1–1000 字符的人工理由，不再由客户端重复提交无上限的成员数组。
- Standard 先锁定来源文档，再按候选 ID 稳定加锁，在同一事务中重算全部当前代表候选与快照令牌；令牌变化返回 409 `candidate_family_snapshot_stale`，胜出 ID 不是当前代表、候选族不足两个语义变体、候选已正式化或理由无效时整批拒绝。
- 校验通过后把胜出候选置为 `retained`、其余当前代表置为 `rejected`、递增各自版本并追加一条 `document_candidate_family_decisions` 不可变治理事件。
- 事件冻结候选类型、编码、胜出候选、理由、操作者、时间和全部成员的候选 ID、语义指纹、名称、裁决后版本及结果；成员数量只要求至少两个，不设置会造成候选族治理死锁的固定上限。
- 后续重新裁决只追加新事件，不覆盖既有事件；原始内容、提炼批次与证据不改写，后续新提炼仍可产生新的待裁决变体。
- 候选族读取同时返回未受筛选影响的 `total_variant_count` 和该族 `decision_count`，前端只有在当前返回完整候选族时才提供胜出裁决入口，并且不得同时提供单项处置入口。
- 裁决历史通过独立分页读取接口按事件 ID 倒序返回，禁止把无界事件历史嵌入候选族列表。

#### 正式化、权限与历史保护

- `standard.document_candidate_formalizations` 为候选的一对一不可变正式化事实，保存服务器判定的 `created_identity|created_revision|linked_existing`、目标稳定身份/修订及操作者。正式化要求候选为 `retained` 且仍是其语义变体的当前代表，使用候选 `version` 并在同一事务中重新计算代表、创建目标草稿或确认既有修订、写入正式化事实、递增候选版本；历史非代表候选返回 409 `candidate_representative_stale`，重复正式化返回 409。正式化后候选继续保持 `retained` 且不再允许重新裁决，避免来源事实与目标修订失配。
- 正式化不接受客户端指定目标或动作。无同编码身份时创建 R1 草稿；同编码同范围且无工作修订时以最新修订为基线叠加候选明确字段创建新草稿；与现有 `draft|in_review|published` 修订内容一致时只关联该修订。`scope_conflict`、已有不同内容工作修订、无法唯一解析的计量单位或枚举码值集当前生效已发布修订均返回明确冲突。新指标候选必须由人工在请求中选择 `metric_type`；其他候选不得携带该字段。
- 正式化入口固定需要 `standard.document.update`，并由服务器根据最终动作条件校验对应类型的 `*.create` 或 `*.update` Permission；无法分类时默认拒绝。创建的草稿仍需人工补齐生效时间、范围约束、指标依赖等治理字段，并沿正式修订审核发布路径处理。
- 只要文档已有候选正式化事实，即使文档和目标标准都尚未发布，也不得删除来源文档；目标标准后续删除不会删除该事实，正式化记录保留目标编码、稳定身份 ID、修订 ID 和当时状态作为历史快照。

### `standard.document_*_mappings` — 文档关联

文档与数据元、术语、指标的多对多关联，每条关联记录 `reference_location`（引用位置）。

## API 端点（`/api/v1/standard`）

完整 OpenAPI 以当前 Swagger 和 [Standard 正式规范](../docs/concepts/glossary/标准与模型.md)为准。以下按资源族保留入口和边界，所有写入都在当前 Tenant、对象归属、修订状态和并发版本下执行。

- 业务域、术语、数据元、码值集、计量单位和指标使用各自的 collection、revision、publish、withdraw 路径。身份 PUT 只更新允许的适用范围、归属域、类型和来源机构，不改稳定身份或已发布修订。
- `document_*_mappings` 只提交稳定身份集合和 `reference_location`，关联写入与表单保存互斥。候选失败不清空已选项，迟到响应不得覆盖新页面。
- 企业目录和 Runtime 解析只接受对应 Service Principal 与精确 Permission，不把域级候选、当前修订或机器摘要当作用户详情权限。
- 文档上传、提炼、下载、回收和结果读取分别按文档权限、租户、版本与对象生命周期核验。标准测试入口只证明选定层级，不能外推完整浏览器或真实产品验收。

## 前端路由

下列为 Console 业务公开路径，逐项对应模块 [Router](frontend/src/router/index.js) 登记；模块内路径、修订定位与页面状态保护见[前端公开路由](#前端公开路由)。模块内 `/` 按权限选择默认业务页，`/login` 为认证入口，`/forbidden` 由[共享认证守卫](../common-frontend/basic/src/composables/useAuth.js)动态登记。

```
/standard/domains                    # 业务域（树形管理）
/standard/glossaries                 # 业务术语列表
/standard/glossaries/:id             # 术语详情（属性、关联数据元、文档）
/standard/elements                   # 数据元列表
/standard/elements/:id               # 数据元详情（规格、质量规则、文档）
/standard/code-sets                  # 码值集列表
/standard/code-sets/:id              # 码值集详情（码值项管理）
/standard/units                      # 计量单位（含度量类别）
/standard/metrics                    # 指标列表
/standard/metrics/:id                # 指标详情（依赖关系、关联数据元）
/standard/documents                  # 标准文档库
/standard/documents/:id              # 文档详情（修订、文件、提炼与候选治理）
```

页面 Context 与完整读取 Permission 组合统一见[共享准入表](../common-frontend/basic/src/authorization/consoleRouteAccess.js)，详情继承其所属资源入口的准入条件。文档列表与详情均要求 Tenant Context 下的 `standard.document.read` 和 `standard.domain.read`；单位入口同时登记 Platform、Tenant 两类 Context。准入不授予编辑、发布、提炼或正式化权限，各动作及后端资源校验仍沿[API 清单](#api-端点apiv1standard)。本清单是实现索引，实际覆盖按[标准测试入口与范围](#标准测试入口与范围)分层认定。

## 模块依赖关系

**依赖**:
- **System 模块**: 统一身份认证、模块注册与心跳（`SYSTEM_URL`）
- **Model 模块**: 删除业务域、数据元和指标定义前冻结 Model 标准引用删除屏障并执行权威影响扫描（`MODEL_URL`）；维度层级是 Model 本地聚合
- **Quality 模块**: 删除业务域时还须冻结 Quality 的规则/方案归属引用屏障（`QUALITY_URL`，本地默认 `http://localhost:8182`）；任一消费者不可用时保留协调记录等待补偿，不跳过引用检查。Quality 使用自身服务身份校验归属域，worker 不调用域服务。
- **Copilot 模块**: Standard 使用当前 Tenant 的 `addp-standard` Service Access Token 调用候选提炼端点（`COPILOT_URL`）；Copilot 不回写 Standard 数据库
- **MinIO**: 标准文档文件存储（逻辑区域 `standard`）

**被依赖**（其他模块调用 Standard 的 API）:
- **Quality 模块**: 管理端按当前 User 读取数据元精确修订，规则导入与来源约束变化由 Quality 后端复核；执行只消费已冻结规则与目标，Worker 不回读 Standard。权限与只读投影沿[质量 API 与页面](../docs/spec/addp数据质量规范.md#6-api-与页面)，来源冻结沿[方案和规则](../docs/spec/addp数据质量规范.md#2-方案和规则)，执行快照与授权沿[执行与授权](../docs/spec/addp数据质量规范.md#4-执行与授权)。
- **Catalog**　通过[五类标准变化与最小摘要](#企业目录机器读取)和[引用与修订机器接口](#标准引用与修订机器读取)支持目录关联、StandardMapping 与[数据字典](#数据字典边界)。机器凭证不授予用户专业详情、文件或关系读取权，见[五类标准接入规范](../docs/spec/Catalog来源同步与影响分析.md#55-standard-五类专业资源变化与动态引用)。
- **Model 模块**: 验证 domain_id、element_id / element_revision_id、metric_definition_revision_id；Mermaid 交换文档通过稳定 `domain_code / element_code` 精确解析当前 Tenant 运行时 ID；维度层级只校验 Model 本地事实

模块 Bearer 请求经统一中间件解析 canonical AuthContext，各入口再核验 Context、Permission 与资源归属。`/measurement-categories`、`/units` 由 `unitContext` 明确接受 Platform User 或有效 Tenant Context，按 `standard.unit.*` 和资源归属限制读写；具体范围统一见[平台与租户单位维护](#平台与租户单位维护)，不将单位入口的上下文范围推广到其他 API。

标准文档的确定修订文件 GET 另可使用 Standard owner 的 Browser Resource Access Ticket，仍要求 `standard.document.read` 及同租户资源校验；普通业务 API 与写入不接受该票据。票据边界沿[统一认证规范](../docs/spec/addp登录认证的统一要求.md#23-browser-resource-access-ticket)，文件权限与生命周期沿[文档文件生命周期](#文档文件生命周期)。

Catalog、Model 对 Domain、Glossary、Element 稳定身份的精确解析，以当前 Tenant 内代理 `id` 或不可变 `code` 为输入；互斥条件、对象类型与调用方差异统一见[标准引用与修订机器读取](#标准引用与修订机器读取)。候选与机器修订入口沿同节，时点解析和固定修订读取的语义沿[数据字典边界](#数据字典边界)。

五类标准的目录变化和最小摘要使用[企业目录机器读取](#企业目录机器读取)，与身份解析契约分别消费，不提供面向 Asset 的自动发现接口。执行读取范围与本人回收结果另沿[专用读取边界](#执行读取与回收结果)。

以上为当前入口与契约索引，受控 AuthContext 测试、真实 OAuth 和完整消费链路的覆盖分别按[标准测试入口与范围](#标准测试入口与范围)认定。

## IAM Permission 所有权

Standard 是以下第一批 Permission 的唯一 owner：

- `standard.domain.*`
- `standard.element.*`
- `standard.metric.*`
- `standard.catalog.read`（仅 `addp-catalog` 的 `tenant.catalog_runtime`）
- `standard.code_set.*`
- `standard.document.*`
- `standard.document_extraction.create`
- `standard.cleanup_result.read`（与 `system.cleanup.read` 共同校验，见[回收结果入口](#执行读取与回收结果)）
- `standard.glossary.*`
- `standard.unit.*`

机器可读事实源是 [authorization/permissions.yaml](authorization/permissions.yaml)。该 Manifest 由 `common/authorization` 在构建/发布期统一发现、校验和聚合，Standard 服务启动时不向 System 动态注册 Permission。

Measurement Category 是 Unit 聚合内子资源。DimensionHierarchy 与层级成员由 Model 独占拥有。Document 与 Element、Glossary、Metric 的关联操作按涉及资源 Permission 做 all-of 校验，不借用宽泛 Key 或前缀匹配授权。

## 特殊设计

### 指标三种类型关系

原子 `atomic` 无语义依赖，物理来源归 Model MetricImplementation。派生 `derived` 恰有一个 base，复合 `composite` 至少一个 component，发布时冻结各依赖的已发布修订。见[指标定义表说明](#standardmetric_definitions--standardmetric_definition_revisions--指标定义)。

### 业务术语、数据元、码值集、指标定义与标准文档的修订状态流转

`draft → in_review → published → withdrawn`。每身份至多一个草稿，仅此状态可改，退回仍是原草稿。发布后复制最新修订为新草稿。撤回保留历史，不增版。

以请求 `as_of`（缺省服务端当前时间）和 `[effective_from, effective_to)` 动态选版，不存当前指针。同身份可有多个不重叠发布区间。仅在发布事务内允许按新起点收口前一开放区间，其余定义不可改。

指标改草稿与发布按租户串行，从读取依赖持锁到提交或回滚。PG 用事务 advisory lock，MySQL 结构 v2 由部署准备 `metric_dependency_locks`，按租户主键取 InnoDB 行锁。

### 值域与质量规则的单一事实源

数据元修订必须在 `unrestricted`、`range`、`enumeration` 中三选一。`range` 只使用结构化 `range_constraint`；`enumeration` 必须绑定具体 `code_set_revision_id`。两者互斥，且绑定的码值集修订必须已经发布、值类型必须与数据元类型相容，码值集修订生效区间必须覆盖数据元修订生效区间。

发布数据元修订时，Standard 只从 `nullable`、长度、格式、连续值域和固定码值集修订确定性编译质量规则。`nullable=false` 表示该数据元在所有适用场景中的非空要求；某张表的局部必填要求由 Model 字段表达。唯一性依赖表粒度，不能配置在数据元上；`extra_quality_rules` 列、请求字段和编辑入口删除。下游消费确定修订的 `compiled_quality_rules`，不维护第二份 `allowed_values`。

数据元详情只读展示已发布修订的编译规则。草稿通过语义字段编辑，发布时生成快照；规则身份由数据元 ID 与约束类型确定，参数变化不改变身份。迁移不改写已发布修订的编译快照或 Quality 的历史执行；含旧唯一性规则的已发布修订须通过正常新修订发布替换，新修订不会继承附加规则。

`nullable` 必须原样持久化，ORM 不得用 `default:true` 覆盖显式 `false`。删除附加规则时，受影响的工作修订推进聚合版本，审核中的修订退回草稿并清空提交审计，要求重新确认；已发布快照保持不变。历史错误保存的可空性无法从当前值反推，不自动回填。

### 数据字典边界

数据字典的组合、查询时态、同步导出和验收边界统一见[Catalog 联邦读模型](../docs/spec/Catalog来源同步与影响分析.md#514-数据字典联邦读模型)。Standard 提供数据元及其固定码值集修订快照，不保存数据字典主资源或 Catalog 映射；Catalog 按已审核映射读取固定修订，不能按查询时点另选版本，也不能把 Meta 当前字段表述为历史物理结构。

机器批量入口分别遵循下表，两者均要求当前 Tenant Service 身份及 `standard.element.read`，不以 `standard.catalog.read` 或用户页面读取资格代替。

| 路由（前缀 `/api/v1/standard`） | 输入与选版语义 | 当前允许调用方 |
| --- | --- | --- |
| `POST /runtime/element-revisions/resolve` | `element_ids + as_of`：按统一时点解析生效修订，供 Model 审批冻结；不从列表猜测版本 | `addp-model`、`addp-catalog` |
| `POST /runtime/element-revisions/resolve-exact` | `revision_ids`：读取已固定的 `published` 或 `withdrawn` 历史发布修订与固定码值集快照，不按 `as_of` 重选 | 仅 `addp-catalog` |

精确读取的批量范围、`found=false` 语义及候选必须选择已发布修订的规则，统一见[StandardMapping 展示与精确读取](../docs/spec/Catalog业务语义与责任.md#standardmapping-展示与精确读取)；历史快照可读不代表可重新选择或发布，也不授予目录或源数据访问权。

现有[路由资格与参数测试](backend/internal/api/element_revision_resolution_handler_test.go)使用 SQLite 和受控 System AuthContext，覆盖两类调用方守卫、缺少权限／身份的拒绝、跨 Tenant／不存在结果及精确 ID 参数校验；不证明真实 OAuth、PostgreSQL 并发或 Catalog 联邦链路。执行入口与层级范围统一见[标准测试入口与范围](#标准测试入口与范围)。

### 文档关联的多维设计

文档与术语引用同租户 active 数据元稳定身份，可含未发布草稿，运行解析及正式引用另核发布条件。文档可多选数据元、术语及指标（`document_element_mappings`、`document_glossary_mappings`、`document_metric_mappings`），各记 `reference_location`。权限、空态与失败见[关联文档读取](#关联文档读取)。

### 无跨 Schema 外键

Standard 的 `elements`、`units`、`code_sets` 等被其他 Schema（model、metadata 等）引用时，**没有数据库级外键约束**，通过应用层 HTTP 调用 Standard API 进行 ID 存在性验证。

Domain、Element、Metric 独立维护 `lifecycle_state=active|deleting`。硬删除先写协调记录、置 `deleting`，再串行锁住 Standard 资源行，冻结 Model `(tenant_id, resource_type, resource_id)` 屏障并扫描引用。

- 有引用先恢复 Model `open`，再恢复 Standard `active`，返回 `409 standard_resource_referenced`。
- 无引用在锁内删除，Model 确认 `deleted` 前保留协调记录。用户重试和定时补偿共用该记录，覆盖删除中和已删未收敛。
- 禁止先查后删、自动清空引用、跨 Schema 查询或绕过屏障强删。

### 数据库约束与启动收敛

OceanBase 的 Standard 结构版本 4 使用模块内的 `catalog_revision_index`。OceanBase 行触发器回读正在修改的表会报 1442。主资源变更从 NEW 取值，修订变更在同一事务内维护区间与快照所需的索引字段。发布先锁定所属资源行，再检查区间重叠。删除、回滚与 Catalog 变更一起生效。升级时在停写窗口内从原修订表回填索引，与结构版本一同提交。业务读取、授权和修订归属沿用原表，运行账号无需新增权限。

根部署入口在发布 Standard 前使用平台部署账号执行 `standard-backend prepare-database`。PG 沿用模块现有迁移顺序。MySQL 先准备表、外键、修订区间和 Catalog 变更触发器，再在同一事务中导入单位目录并发布版本。实例要求 DBA 代建触发器时，按[部署规范](../docs/spec/configuration/部署环境与密钥.md)核验。服务启动只用运行账号读取 Common、Standard 版本，缺版本时退出。

租户资源的编码唯一性以 `(tenant_id, code)` 为准；聚合子资源和映射表使用完整业务键去重。Standard Schema 内部引用可以使用数据库约束，跨 Schema 引用仍只允许通过事实 owner 的 API 校验。

## 开发注意事项

1. **新增资源**: `models` → `repository` → `service` → `handler` → `router.go` → `main.go`

2. **文档上传与下载**: 文件身份、存储路径、权限及替换补偿统一见[文档文件生命周期](#文档文件生命周期)，验证沿[标准测试入口与范围](#标准测试入口与范围)。

3. **重启服务**:
   ```bash
   bash scripts/dev/restart.sh -standard
   ```

4. **树形结构查询**: Domain 和 MetricCategory 均为树形结构，查询时通过递归或应用层组装。

5. **`DocumentPanel` 组件**: 前端复用组件，用于在各详情页嵌入文档关联管理，避免重复实现。

6. **前端 API 分工**: Standard 业务接口集中在 [standard.js](frontend/src/api/standard.js)，经 [client.js](frontend/src/api/client.js) 复用共享 `createAPIClient`，并在业务客户端层归一下载响应中的 Blob JSON 错误。

   System 认证接口由 [auth.js](frontend/src/api/auth.js) 复用共享 `createAuthAPI`，通过 [store/auth.js](frontend/src/store/auth.js) 接入共享认证 Store。业务动作权限沿[API 清单](#api-端点apiv1standard)，验证入口与实际覆盖范围见[标准测试入口与范围](#标准测试入口与范围)。

## 前端公开路由

Console 统一以 `/standard` 为公开前缀，模块内部路由保留 `/domains`、`/glossaries`、`/elements`、`/code-sets`、`/metrics` 和文档详情入口。详情页必须携带稳定身份与修订定位，默认页按当前权限选择，不能把固定首页或旧路径当作权限判断。

### 标准修订展示

展示按 `as_of` 和发布区间取修订，草稿、发布、撤回状态分开。读取失败显示错误并保留用户选择，不能回退到其他租户或最高版本。

### 路由与修订定位

新建和详情使用 `push`，同一对象的筛选、修订和分页使用 `replace`。离开页面时取消旧请求，迟到结果不能修改新对象。路由守卫复用当前 User Permission 与对象归属。

### 未保存保护与分区保存

草稿变更、关联、候选和文档上传各自维护保存基线。冲突返回 409 并保留草稿，禁止自动重试覆盖新修订。关联写入成功但回读失败时明确提示已保存并提供只读刷新。

### 术语删除提示

删除前核当前关联、发布状态和权限。确认只提交稳定身份，服务端再次复核，失败不清除页面状态。

### 术语关联保存与候选

候选列表只合并当前已选项与本次搜索结果，按稳定身份去重。取消后重新打开从已保存映射恢复，不依赖候选是否仍在当前分页。

## 兼容导航

以下标题保留为旧文档入口，正文统一引用当前规范与测试专题。

### 通用修订路径

稳定身份、草稿、发布、撤回和版本并发见本文件的修订规则及 [标准数据模型与治理规范](../docs/concepts/glossary/标准与模型.md)。

### 指标

指标定义、指标实现、结果读取和版本约束由 Model 与 Service 正式规范分别承载，Standard 只维护标准目录与关联权限。

### 标准引用与修订机器读取

机器入口按 Service Principal、精确 Permission 和当前发布修订核验，详见 [标准引用契约](../docs/concepts/glossary/标准与模型.md)。

### 企业目录机器读取

企业目录候选和精确解析使用当前租户服务身份，不能把机器摘要当作用户详情或内容权限。

### 标准文档

文档身份、上传、提炼、下载和历史版本分别按文档规范与对象生命周期验收。

### 执行读取与回收结果

执行结果和回收结果使用安全投影，权限、租户、版本和敏感字段保护分别按执行监控与 Cleanup 规范核验。

### 标准测试入口与范围

标准入口为 `make test-module MODULE=standard`，前端和 PostgreSQL 专项按本文件验证表选择。跳过、失败和未运行不计为通过。

### 度量目录验证范围

单位、维度和指标目录按 Standard 与 Model 的职责分别验证，目录事实不证明业务计算已通过。

### 文档候选治理验证范围

候选聚合、比对、裁决、正式化与浏览器页面分层验证，任何单层通过都不能外推完整权限链路。

### 文档文件验证范围

文档上传、对象复制、下载、撤回和清理必须按实际对象、租户和版本逐项核验。

## 业务域总览与五类标准接入

按[五类专业资源变化与动态引用](../docs/spec/Catalog来源同步与影响分析.md#55-standard-五类专业资源变化与动态引用)以稳定身份接入。定义和修订归 Standard，Catalog 不存可编辑名称或定义副本。

[Catalog 业务域总览](../docs/spec/addp企业资源目录实现规范.md#44-业务域总览与资源浏览)独立于资源浏览；Catalog、Model、Standard 的域级标准引用只读接口使用各自本地事实，精确域、一跳、按目标去重并保留证据；当前 User 权限判定，不复制专业关系或改写冻结修订。

场景方法、固定版本证据、失败与未覆盖项沿[Catalog 验证导航](../catalog/CLAUDE.md#验证导航)分别认定，不以本节能力说明代替当前版本验收。

## 兼容导航锚点

<a id="documents-共用上述身份与修订路径身份-put-只改适用范围归属域类型和来源机构"></a>
<a id="业务域"></a>
<a id="业务术语"></a>
<a id="对象侧文档关联"></a>
<a id="开发迁移与验证"></a>
<a id="数据元"></a>
<a id="文本类型与责任字段迁移"></a>
<a id="浏览器与文档测试隔离"></a>
<a id="码值集"></a>
<a id="计量单位"></a>

正文请从[API、迁移和验证导航](#兼容导航)进入对应现行专题。
