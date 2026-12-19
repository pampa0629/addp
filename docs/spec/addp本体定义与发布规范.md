# ADDP 本体定义与发布规范

本文维护 Ontology 的 Tenant 原生定义、修订发布、投影激活、语义读取、假设性试算和平台能力消费。专业来源与跨来源绑定见[后续设计](../plan/ADDP%20Ontology最小设计契约.md)。关系声明不等于业务实例事实，手工试算不等于生产指标。

## 一、语义层次与依赖

| 层次 | 权威与边界 |
|---|---|
| 平台能力语义 | PG active 定义、Skill/Tool Manifest、System 模块和用户权限；不把 Tenant 本体当平台能力，也不把静态定义当模块已部署。 |
| 租户领域语义 | Ontology 自有定义及明确引用的 Standard/Model/Meta/Quality/Catalog owner；来源只按专业契约消费，不自动转为本体定义。 |
| 运行时业务事实 | 数据 owner 在当前对象、时点、范围和完整性下的实际读取结果；事实不写入本体定义包或强制复制到 FalkorDB。 |

Agent 组合三层语义，但必须区分模块未提供、不可达、拒权、来源不存在、版本变化和观察不完整。不能统一解释为空、false 或无数据，也不能由模型补齐事实。Ontology 自身 PG/FalkorDB 是必需 Infra，其他业务模块不可达不影响本体编辑、发布或手工试算；被显式引用的 owner 不可用时只阻断当前操作。

## 二、原生定义与语义内核

Tenant 内 Ontology 是定义聚合。类、属性、继承、关系、分类条件和受限规则使用稳定身份，编译拒绝继承环、悬空引用、逆关系冲突和类型错误。传递性/逆关系声明不代表已推理实例。

修订使用规范化 JSON、SHA-256、Tenant、本体、修订、内核和编译器版本冻结。CEL 仅允许布尔/字符串、等值、逻辑和有限集合成员判断，禁止宏、算术、动态类型、时间、正则、任意函数、网络/文件/数据库和随机输入。指标、连接、去重、空间计算归各执行 owner。

输入事实与分类输出分开：`known`、`absent`、`unknown`、`invalid` 对应已知、完整确认缺失、未读取/无权限/不完整和不可用。分类输出为 `matched`、`not_matched`、`unknown` 或 `error`。不能把未知补零/false，完整读到空集合和只读第一页不是同一事实。

## 三、修订、投影与激活

PG 保存本体、修订、冻结包、审计、投影状态和 active 指针。FalkorDB 只保存确定修订的关系投影，不存业务凭据。每个 Tenant/本体/发布修订/构建批次有独立 graph key，调用方不能传 graph key 或任意 Cypher。

生命周期为 `draft → in_review → published → withdrawn`。只有 draft 可改，published 冻结且不等于 projection ready 或 active。`version`、业务 revision、generation、activation_version 不可混用。

- 创建/保存/提交/退回/发布/撤回都带精确 version，冲突不自动重试。
- 发布在同事务冻结内容并创建 bounded execution、generation 和 activation_version 基线。User 身份来自 AuthContext，internal task 授权绑定 task_type/resource/revision/digest/generation，并与 Engine Access Scope 隔离。
- 构建前恢复冻结快照并在新 graph key 中全量校验。激活前复核授权、lease、撤回和 activation_version，ready、active、审计和 execution success 原子提交。PG 行锁内不访问 System/FalkorDB。
- 失败、取消、失权、过期租约或部分图不激活，不自动回放，原 active 保持。撤回当前修订清空 active，不自动回退历史。
- 只允许对已 published 且旧 execution 已终结的 failed generation 做显式重建。重建请求必须携带 revision、失败 generation 和 activation_version，后继 generation 唯一；不改写旧定义、旧授权、旧图或首次构建记录。
- 重建以当前请求人签发新 execution，不借用原发布者身份。恢复同一冻结快照并复核摘要，只有完整新图和激活基线通过才切换。

FalkorDB 适配通过唯一 go-redis 路径，每请求独占连接、可取消、非零 timeout，容量满拒绝，断连不重放。图自动历史清理、ready 投影主动替换和未准入 pending 自动收敛尚未交付。

## 四、管理入口与建模页面

Backend 唯一前缀 `/api/v1/ontology`。管理路由只接受当前 Tenant User Access Token，主体、Tenant、成员和权限来自 AuthContext。`ontology.revision.read/update/publish` 和 `system.execution_authorization.create` 分别控制读取、编辑、发布/撤回和执行授权。管理路由拒绝 Delegated/Service Token，发布不借用 `platform.ontology_runtime`。

主要入口：

- `GET /ontologies` 和 `GET /ontologies/{id}` 只读当前 Tenant 的本体头，分页固定 `page/page_size`，默认 1/20，最多 100，越界返回空页。
- `GET /ontologies/{id}/revisions` 返回 revision/version/status/digest/首次 generation，不返回定义 payload。
- `POST /ontologies/{id}/revisions`、`GET/PUT .../revisions/{revision}` 创建/读写草稿，严格 version CAS。
- `POST .../submit|return|publish|withdraw` 做状态转换，`POST .../rebuild` 需要 failed_generation 和 activation_version。
- `GET .../projections/{generation}` 返回投影身份、状态、前驱和激活基线，不暴露凭据、lease token 或 graph key。
- `GET .../revisions/{revision}/projection` 返回该修订最新投影，不能按时间猜测或回退首次 generation。

发布/重建成功只返回 202（已准入），不表示 active。准入失败返回稳定 `projection_admission_failed` 和 revision/version/generation/execution_id，调用方必须重新查询，不能盲重试。未准入 pending 当前不自动补签/重放。

Console 只消费管理 API，页面路由为 `/ontologies`、`/ontologies/new`、`/ontologies/:id`、`/ontologies/:id/revisions/:revision`，页签 `classes/properties/relations/rules` 复用 common-frontend。保存和状态转换冲突返回 409，不自动覆盖本地编辑。投影 ready 只有在 generation 与 active 指针一致时才显示当前生效。

## 五、原生定义消费与假设性试算

正式 Tool 为 `ontology.classes.list` 和 `ontology.class.context`，API 为 `/semantic/classes` 与 `/semantic/classes/{class_id}`。只接受 Tenant User 或精确 `ontology.semantic.read` Delegated Token，不接受管理/Service Token。调用先在 PG 只读快照核对 published、ready、revision、generation、activation_version、digest，再从冻结原生定义构造有限结果；不能把 PG 读取伪装成图实例查询。

类上下文只返回类、完整祖先、属性、显式端点关系和直接绑定规则。关系声明不代表实例边，规则不执行 CEL。目录最多 64 项、响应 128 KiB，超限失败不截断。未激活/版本变化返回 409，跨 Tenant/不存在 404。

`/semantic/rules/{rule_id}/trial` 是无持久化、无业务效果的四态试算。输入必须绑定 revision/generation/activation_version 和 typed `inputs`，最多 16 项/96 KiB，未知变量/规则、类型错误和失活状态分别拒绝。结果包含激活绑定、`mode=hypothetical`、规则依据和四态结果，不回显敏感原值，不写浏览器持久存储。认证刷新、租户/成员变化、退出、权限撤销或重取失败清空输入和结果。

单记录业务求值只有在修订显式绑定 `service_binding`、来源/字段/版本和只读读取权限时才允许。不存在来源证明、事实不完整、跨租户或版本漂移不得返回业务事实。连接、统计、空间和查询归 owner，Ontology 不复制数据。

## 六、平台定义来源与编译

PG 是平台定义和 active 的唯一权威，FalkorDB 是同版依赖查询路径。发布器把 capability、owner、skill、tool、condition、requirement、effect 和显式 `reads_via/configured_by/confirmed_by` 关系投影到新 generation，不能猜测未声明映射。

读取链固定为 PG 选择 active → Restore 同版冻结 payload → FalkorDB 查询有限依赖 → 核对完整投影 → 用同版定义补全结果。总预算五秒，图命令 1–2000ms；最多 32 项/128 KiB，任一依赖失败整次失败，不回退源 JSON/PG 关系遍历，不接受任意 Cypher/深度/graph key。

平台能力 `GET /platform/capabilities` 和 `platform.capabilities.list` 只列 active 且完整核验的定义，空目录成功空数组，未激活/损坏不丢弃。读取不证明 Tool 可用、模块已部署或用户有业务权限。Transfer 创建切片是当前已纳入的消费范围，其他持续同步、启动、暂停和重试不由本规范声明。

### 条件取证路径

`reads_via` 只连接已声明条件到正式事实入口组，`configured_by` 表示配置依赖，`confirmed_by` 表示用户确认。入口组不是必须调用的全部 Tool，也不等于候选搜索或事实已满足。Agent 仍必须读取真实 owner 事实、澄清和确认，不能由模型生成查询或执行计划。

## 七、Transfer 创建条件与复核

当前只覆盖 bounded/snapshot/native table、无计划、未启用任务定义，创建不等于运行。Runtime 进入 Transfer 创建路径时主动读取当前 capability，不依赖模型记忆或旧 checkpoint。平台修订/摘要、源结构事实、目标父节点、行粒度、字段映射、写入策略和执行身份必须在同一复核指纹中冻结。

`transfer.task.config.check` 是只读预检。`supported/unsupported/unknown` 三态由 owner 返回，unsupported 拒绝创建，unknown 只在绑定知情确认后保存未运行定义，服务/授权/无效响应直接终止。创建确认绑定完整参数和报告摘要，执行前再次预检，任一变化使确认失效。用户要求“只检查不创建”时只运行预检，不进入创建复核。

确认消费和 owner 调用必须有进程内提交回执；回执前取消不调用 owner，回执后不承诺撤销已发请求。结果不确定时锁定写操作并重新读取，不能重用旧确认。结构快照替换旧观察，不合并缺失字段或旧搜索 metadata。

### 9.1 独立的 Transfer 运行与结果语义

`transfer.task.create` 只保存停止态定义，`transfer.task.start`、`transfer.execution.get` 是独立平台能力。运行审批绑定当前 AgentRun、任务、指纹、启动修订和执行授权，不借用创建者身份。执行结果是受限观察，不授予内容读权限、不证明业务正确。新能力独立发布，任何一项失败不能伪造另一项 active。

## 八、验证要求

至少验证：定义编译/并发、投影 generation fencing、发布/撤回/失败重建、管理 API 鉴权、语义 Tool、假设性试算、平台能力依赖、Transfer 预检、权限变化、凭据不泄漏、清理和响应版本。T0/T1、Ontology PG/FalkorDB T2、Agent eval、Swagger、Browser/Hosted T4 分层记录，未执行/跳过/取消不算通过。当前未取得完整 ontology-revision-lifecycle 正式通过证据。

## 九、Outdoor 定义夹具与验证边界

`outdoor_business.json` 仅用于类、关系、继承和四态输入测试。它不实现真实成员事实、日期取数、去重、统计或指标链路，不能代表 Outdoor 业务验收。标准入口为 ontology module、PG/FalkorDB、Agent eval 及相关授权/Swagger 门禁；本地/T1/T2/T3 不替代正式隔离 T4。
