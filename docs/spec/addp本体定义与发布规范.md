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

### 单记录业务求值

规则可随修订冻结 `service_binding`。绑定包含私有 QueryService 名称、服务 ID、消费版本、对象 ID 参数与输出字段，以及从服务字段到全部规则输入的显式映射。首版支持字符串和按观察日判断的日期。日期映射要求绑定 IANA 时区；观察日由服务端在本次请求内取得，调用者只提交对象 ID 和当前激活身份。绑定随规则进入同一个 PG 快照及摘要，变更须发布新修订。

`POST /ontologies/{ontology_id}/semantic/rules/{rule_id}/evaluate` 沿用 Tenant User 及 `ontology.semantic.read`。Ontology 同步转发本次已验证的 User Bearer 到 Service，Service 再核对本人的执行权限和数据保护。只有 Service 确认字段未经保护变换、版本一致、恰有一条匹配 ID 且无后续行时才运行正式规则。无法确认时返回 `unknown`，不附原始业务值。求值前后核对同一激活绑定，变更返回 409。Service 缺席仅使依赖它的业务求值不可确定。

同一求值入口允许精确的 `ontology.rule.evaluate` 委托。System 在现有委托签发事务中额外核验当前 User 的租户级 `service.data_read.execute`，并记录本体、激活绑定、规则、对象的摘要。Service 只接受 Ontology Runtime 的内部单记录事实调用，使用自身机器身份向 System 核对并一次性消费原调用的委托记录。原用户令牌和委托令牌均不转交给 Service。Service 复核当前执行权限、私有服务版本及数据保护。Agent 只收到规则判定及版本化证据。授权失效、重放及参数替换均不得触发数据读取。

类上下文以 `business_evaluable=true` 标记具有已发布事实绑定的规则。物理服务映射仍属于冻结定义，不进入语义读取结果。

Outdoor 的统计有效活动规则 `statistically_valid_activity` 使用治理后的状态和 SQL `DATE`。当服务发布的状态字段使用业务中文值时，表达式为 `date_eligible && status != '拟定中' && status != '已取消'`。`status` 使用 `string` 映射并保留缺失为未知。`date_eligible` 使用 `date_on_or_before_observation` 映射并显式配置 `on_absent=false`，使 SQL NULL 排除活动。若发布字段使用码值，表达式须使用该来源明确发布的草稿、取消码值。字段未观察到或受保护时，整次求值未知。具体服务身份、实际字段和指标观察日时区须在发布前核实。[Outdoor 统计有效活动口径](../concepts/Outdoor业务语义.md#统计有效活动)

## 六、平台定义来源与编译

平台定义由开发者在 Git 手编，部署时编译发布到 PG。禁止上传、在线改稿、用 Tenant=0 表示平台或复制任务与业务实例。以 Transfer 为例，`transfer.json` 不从数据库或 Swagger 生成，`transfer.review.json` 按概念、关系、条件、效果、排除效果和事实入口绑定来源，列出已建模及选定的未建模范围。

**来源核验。** 先提交来源再冻结。公共 T0 与 Ontology T1 分别核对工作区和指定提交的 SHA-256 与锚点。缺提交、旧提交配新摘要或其他不一致均拒绝，禁止联网补取或跳过。只有开发和 CI 核验读 Git。核验只证明引用、版本和已测行为。

`make test-platform-review BASE_REF=<ref>` 按能力身份将候选发布快照与 Git 基线逐项比较。PR 合并树使用实际第一父提交，主线推送使用推送前的提交，手工复验可指定已发布提交。本地未指定基线时以 HEAD 检查工作区。基线无法读取或来源配对不全时检查失败。修订只能前进或保持，允许跳号。同一修订必须保持规范化快照一致，包括定义、来源、覆盖说明、契约和编译器版本。仅调整 JSON 排版或对象键顺序不改变快照。仓库检查不读取部署数据库，实际激活仍由发布器核对库内不可变记录。

Transfer 启动能力 r19 曾在同一修订下更换任务仓库的来源提交。变更只给同时间的任务列表补充稳定排序，未改变启动条件、审批消费或执行登记。以 r20 前向发布复核后的来源，保留原 r19 记录。两种 r19 来源均应能升级，创建和执行查询修订保持不变。

**只读核实。** Console `/ontology/platform/definitions` 及 `/:capability` 仅展示当前 active。平台 User 须持 Platform Scope 下独立、不可委托的 `ontology.platform_definition.read`，默认授予平台系统管理员，不授予 Tenant 角色或机器 Runtime。语义消费 API 只接受 Tenant User 或精确 Delegated Tool Scope，按[图依赖消费](#八平台能力与图依赖消费)判权。

- `GET /platform/definitions` 复用有界目录。`GET /platform/definitions/{capability}` 从一次 PG active 读取恢复同版 `context` 与 `review`。
- 共享本体图只画已发布概念和关系，不查业务实例或任意 Cypher。展示全部条件、效果、事实入口与成员依据，覆盖范围不代表模块完整度。重取认证时隐藏并取消请求，身份变化、撤权或失败清空，丢弃迟到响应。

Ontology schema 6 只约束新记录。历史字节与审计保留，旧快照在新修订激活前拒读，无 v1 Restore 或 JSON 回退。来源与覆盖依据随 v2 定义存入同一不可变 PG 快照，不另建表，不进 Agent v1 上下文全文。

- 每项依据记录 owner、类别、稳定身份、位置、用途、版本和摘要。Git 固定提交、路径及章节锚点，公开契约固定身份、版本和摘要。行号与可变路径只作辅助。
- 仅取只读语义依据和公开结构，排除实例、凭据及私有运行数据。与 Tenant 本体的数据绑定分开建模、授权和使用。
- 文档说明意图与正式含义，公开契约限定交互，实现与测试证明实际行为。冲突时阻断相关发布，由 owner 核清并同步规范与实现，模型不得自行取舍或拼接。
- Transfer 公开操作、配置语义、条件、效果、范围或保证变化须同步规范、定义与依据、Skill／Tool 和验收。全文摘要变化须人工复核，语义不变只更新来源版本，快照有变仍发新修订。未触及冻结依据或公开语义的内部变化免发。表或代码差异不能自动裁决或发布。
- 平台定义绑定公开契约。运行时分别核实已知语义、owner 当前支持和本次执行资格。失配或无法核实即拒绝，不回退旧定义。其他业务模块缺席不影响 Ontology 自身 Ready。

**编译与恢复。** 平台与 Tenant 可共用摘要、投影、审计和激活机制。Tenant 仍自行编辑发布，Transfer 不另存本体。平台独立编译、恢复，不用 Tenant CEL。编译只验静态定义，不读外部模块、业务数据或 IAM，不授予发布权限，也不证明 owner 当前支持。

- 来源 JSON 必须是单个对象，拒绝未知字段、重复键、非法 UTF-8、尾随值、超限嵌套和超限内容。概念身份唯一、名称包含中英文；关系必须引用已声明概念且不能重复；操作 Tool 必须与能力身份一致；输入、效果、排除效果和要求身份不得重复，效果与排除效果不得重叠。引用真实 Tool/owner/Skill 的跨 owner 核验继续由既有 Manifest 契约测试负责，不能由纯编译器猜测。
- `addp.platform-definition/v2` 快照固定平台编译器版本、规范化定义及来源/覆盖依据，来源定义中的 `digest` 必须为空，由编译器计算整个快照的 SHA-256。调用方不能提交 Tenant、Actor、凭据、运行可用性或自报摘要。成员数组保留声明顺序，JSON 对象键规范化；改变定义、依据或编译契约需发布新修订，不能重解释历史修订。
- 来源最多 64 KiB、64 条依据记录、JSON 嵌套最多 32 层；依据记录数量与运行时概念／Tool 数量分开限制，增加实现及测试依据不增加 Agent 上下文预算。能力上下文最多 32 KiB、32 个概念、64 条关系、16 项要求，每项操作输入/效果/排除效果及每项要求的 Tool 最多 32 个。普通身份和 Skill 最多 64 字节，点分能力/Tool/效果身份最多 128 字节；每个概念名称最多 16 种语言，每个名称和语言键最多 512 字节且非空；修订必须为正数且不超过 PG BIGINT 正数上界。限制由平台编译契约固定，不通过用户参数放宽。
- 部署必须编译，禁止直接反序列化。运行只 Restore PG active，逐项核对当前快照契约、编译器版本、规范化内容和摘要，异常即拒绝，不自动升级或从文件重算。输出与序列化内容不得共享可变引用。快照本身不证明已发布或图已就绪。

## 七、平台记录、机器发布与激活

- 独立 `platform_capabilities`、`platform_revisions`、`platform_revision_events` 管理平台聚合，不含 Tenant/Membership。存入接受已编译快照、可信平台主体及精确 last_revision 基线；新修订严格递增而不要求连续。头、规范化 TEXT 原字节、SHA-256 和审计同事务保存，修订/审计不可 UPDATE/DELETE；读取必须 Restore 检查身份、契约、规范化字节和摘要。
- 固定 `addp-ontology` Platform Service 使用不可委托的 `ontology.platform_definition.publish`。System 的 `POST /api/v1/system/runtime/platform-definition-publication-checks` 核验 IAM、Service 凭据、Platform Context、Permission 和固定 Client；只接受能力、正数 BIGINT 修订字符串和摘要，不接受定义、Tenant、图地址或自报主体。
- 发布是有界同步操作；存入、构图、激活前分别重新核验机器权限，结果不缓存为票据。已存在的相同修订只有字节与摘要完全一致才可复用；同身份不同内容拒绝。
- 每次尝试分配新 generation，`platform_projections` 保存修订、摘要、激活基线和 building/ready/failed/superseded。能力头保存当前发布 generation、active 修订/generation 和递增 activation_version；新的 building 尝试取代旧尝试，迟到结果不能激活。
- `ontology:p:` 命名空间构建独立投影，复用唯一 Build/Verify 并全量核验。激活按能力头、不可变修订、投影加锁，比较最后修订、当前 generation、building、摘要与基线；仅最新记录修订可激活，ready、active、机器审计同事务提交。网络调用不持有 PG 行锁。
- 任一构图、核验、撤权、取消、并发或审计失败均保留旧 active。中断不自动重放或删除图，暂留 building 由下一次部署尝试取代；历史图清理另行实施。

Backend 启动绑定 HTTP、发起 System 注册后，在独立且退出时等待的 goroutine 中编译随部署交付的定义；仅当自身 PG/FalkorDB 正常且 System 注册成功时进行一次平台发布。当前部署包只有 Transfer 创建能力。等待阶段可取消；发布仍走上述机器准入与 generation fencing，失败不在后台自动重放，后续部署/重启才产生新的尝试。日志只给稳定结果分类，不泄露原始错误、定义、凭据或图 key。平台发布失败不改变 Backend 的通用 Ready 或 Tenant Supervisor；已有平台 active 继续可读，首次失败则没有可消费定义。

`GET /platform/capabilities/{capability}` 只接受规范能力身份，沿用响应及 32 KiB 上限。与[能力目录](#八平台能力与图依赖消费)共用身份、版本和图核验。无记录 404，无 active 409，损坏或读图失败 500。200 只证明选择时点的 revision／digest。真实 System／Gateway／Agent T4 另验。

## 八、平台能力与图依赖消费

目录与详情只接受 Tenant User 或精确 Delegated Tool Scope，并检查 `ontology.semantic.read`。拒绝 query，不缓存，不伪造 Platform Actor 或 Tenant=0，不访问其他 owner schema。无管理员写接口。

1. 在一次 PG 只读可重复读事务核对 capability head、active revision、digest、ready generation 和 activation_version，恢复同一不可变 payload。PG 是定义与激活权威。
2. 释放事务和行锁，按该 generation 在 FalkorDB 查能力的一跳依赖和入口组到 Tool 的两跳依赖。校验完整投影与依赖，用冻结定义补全名称说明并保持响应顺序。图故障不得只返回 PG 语义，也不混入中途新激活版本。
3. 投影保留概念、名称和显式关系，从已有字段生成 capability、owner、skill、tool、condition、requirement、effect 节点与有向边。condition 对应 `inputs_required`，requirement 经 `uses_tool` 连接可选入口，不要求逐个调用。不得猜测条件对应的事实或强制辅助草稿步骤。效果与排除效果分别连接，均非实例事实。

此投影沿用发布快照 v2 和 Agent context v1，不新增接口、权限或迁移。读取不证明后续可写。

整个语义读取使用最多 5 秒预算，图命令沿既有 1–2000 ms 预算和取消规则。目录仍最多 32 项、128 KiB，任一依赖读取失败整次失败，不返回部分目录、不自动重试、不回退源 JSON 或 PG 关系遍历。图的摘要、成员、关系或依赖结果与 PG 确定修订不一致均拒绝；不接受用户 Cypher、任意深度、任意 graph key。平台管理员核实详情仍直接读取 PG 权威快照；核实目录复用正式能力目录，经过同版图查询。详情核实成功不宣称图运行消费成功。

投影结构变化不重写 PG 定义或旧 generation；部署发布器以同一冻结修订构建新的 generation 并核验后激活。旧结构不增加兼容读取分支，部署新服务后须完成一次成功发布。当前每能力独立图；尚无跨能力统一检索、自动规划、条件事实求值或性能优越性结论。验证沿既有 Go T1、Ontology PG/FalkorDB T2、Agent eval、Swagger 和平台一致性入口自动发现，无新依赖或 CI Job。

### 条件取证路径

平台定义复用已有概念、关系与入口组，不增加另一套事实表或 API 字段。`reads_via` 表示前置条件到正式事实读取入口组的显式关联，其目标概念身份必须对应 `requirements[].id`；`configured_by` 表示条件依赖任务配置，`confirmed_by` 表示条件依赖用户确认。三类关系的起点均须为本能力已声明的必需条件。未声明映射不能推断条件不需要事实或已经满足。

Transfer 定义将源身份与结构、目标父节点、行粒度及字段条件关联到既有源/目标读取入口；行粒度还依赖业务配置，执行边界、装载模式与写入策略属于配置，最终复核属于用户确认。入口组列出的是发现、定位和取证方法，不表示组内每个 Tool 都要调用，更不表示搜索候选等同于 `resource.facts.get` 的结构事实。Copilot 草稿辅助不充当事实入口。

FalkorDB 按显式关系投影并查询“能力 → 条件 → 读取入口组 → Tool”的固定三跳路径，核对完整结果后补全同版上下文中的 `reads_via` 关系；配置与确认关系仍来自同一冻结定义。保持现有上下文 v1 和快照 v2，定义及逐项来源绑定随不可变修订发布。查询没有调用这些 Tool，也没有判定条件满足；Agent 继续按 Skill 获取事实、澄清和复核，Runtime 保留正式观察、参数与确认指纹的裁决。不得由模型生成任意查询或自动执行读写计划。

用户只表达业务目标，例如“把 MongoDB 的 outdoor 传到 PostgreSQL，先建任务不要运行”；读取本体、发现真实资源、禁止猜测和确认写入策略由 Runtime、Skill 与 owner 契约承担，不要求用户写出内部流程或 API 字段。

**目录与选路。** `GET /platform/capabilities` 和 `platform.capabilities.list` 按 capability 升序返回已激活且完整核验的概念、关系、条件、效果与 Skill／Tool 引用。空目录成功返回空数组，成员损坏或超过 32 项、紧凑 JSON 128 KiB 则整次失败，不分页、不截断。

- `platform_routed=true` 的领域只由初始分类决定是否进入。Runtime 经正式 ToolExecutor 读目录，LLM 从中选择一个 capability。Runtime 核对身份、Skill 装配、Tool 白名单与 Manifest owner，不维护第二套映射。空目录、无匹配或多义时解释或澄清，不取首项。读取失败终止，不回退 Skill 描述。闲聊及未接入的 Skill 不读 Ontology，不改变 Ready。
- 领域 Skill 仍须读当前上下文、取 owner 事实并确认配置。Interaction 恢复沿用 Skill 和已观察事实，不重新选能力。目录读取记 Tool step，选择结果沿用 run state，不另建审计和版本绑定。
- 创建切片仅说明创建，不能推导持续同步、暂停、重试或启动权限。运行和结果见[独立语义](#91-独立的-transfer-运行与结果语义)。MongoDB → PostgreSQL 快照草稿由 LLM 交付已确认业务选择，Transfer 读取当前事实，以 `confirmed_row_grain_and_fields → draft_construction` 关联的 `transfer.task.draft.build` 编译完整参数。按 Transfer 契约预检、复核。

沿用授权、Swagger、Go/Python T1、Ontology PostgreSQL T2 与 Agent 评测，不增权限、设施或 CI Job。脚本化短输入只验消费链路，真实 LLM 另验。

## 九、Transfer 创建条件与复核

本节的创建能力只覆盖 bounded/snapshot/native table、无计划、未启用且不自动扫描的任务定义，写入策略为 replace/append；创建不等于运行。输入 Schema、目标类型词汇由 Manifest 唯一声明，Ontology 不复制 Provider 物理规则。

**每次进入 Harness。** 包括 Interaction 恢复，Runtime 先清空旧观察，经白名单 Tool 读取 `platform.capability.context` 并记录本 AgentRun 审计与检查点。读取失败不得复用旧定义或同次早先的成功结果。按返回身份选择条件适配器，未知条件拒绝。核实源正式结构、owner 返回的目标父节点、边界、装载、写入策略和直接映射依据。查询整形限 MQL 显式直接投影与可选单次数组展开，拒绝复杂表达式和其他语言。不执行查询、读样本或保证结构覆盖业务值，Provider 分析和 Transfer 校验仍必需。

**事实与预检。** 正式 ResourceFacts 整体替换该资源观察。缺结构须补取，不补旧字段、查询名或搜索元数据。搜索、目录、预览不能覆盖或补写正式快照。

- 最终复核前和创建前，Runtime 均清旧报告，经同一白名单 Adapter 主动调用 `transfer.task.config.check` 并审计，不依赖模型或直连 SDK／数据库。报告限本 AgentRun，绑定完整参数摘要，原样保留 owner 的 `config_hash`／`binding_hash`，Python 不重算 Go JSON 哈希。
- 复核指纹纳入身份、配置摘要、结构事实（含快照时刻）、诊断与未检查项。报告只排除 `observed_at` 及含该时间的 `binding_hash`。服务、权限、依赖或响应校验失败终止，不自动重试或转为 unknown。

| 预检结论 | Runtime 动作 |
| --- | --- |
| `unsupported` | 定义拒绝，不出确认选项、不调用创建 owner。同一 ToolMessage 返回已校验的 `status/checked/not_checked/runtime_checks_required/diagnostics` 及字段位置和原因，不带主体、事实摘要或绑定哈希。完整报告留在正式步骤及检查点。模型只按 owner 诊断修稿，业务含义变化先澄清，再以完整参数重验。 |
| `unknown` | 固定本地化提示未检查项与运行要求，取得绑定报告的知情确认后仅可保存未运行定义。 |
| `supported` | 允许进入配置复核，不保证执行成功。 |

**确认与提交。** 未正式确认时交模型继续。`request_clarification` 的 `transfer_create_review` 必须含 `operation_review={tool,arguments}` 和 confirm/cancel。Runtime 核条件与 Manifest，生成固定含义的本地化按钮及服务端选项身份，展示完整规范化 JSON、预检范围和缺口。复核只保存与参数、能力修订和摘要绑定的指纹。只有正式 Interaction 回答能写 confirmed，不新增审批或权限。

恢复确认时 Runtime 重读原参数、刷新源与目标事实，重新预检并核全部条件和指纹。参数、修订、结构或报告稳定内容变化须重审，条件不符或结果不明即停。匹配后沿原 Tool 创建，不再让模型决策或收尾。

提交前消费确认并持久化 checkpoint。AG-UI 适配层在事务完成且复查客户端未断开、运行未取消后发进程内回执，Harness 收到才调用写 Tool。持久化失败或回执前取消不调用，回执后已发调用不保证撤销。失败或丢响应不自动复用确认。回执不进入 HTTP、数据库 payload 或事件回放。

**草稿与报告。** Skill 将行粒度与字段范围分开确认。一文档一行、不展开数组仍须按要求保留顶层数组和对象候选。目标表示或转换不明先澄清或预检，禁止删字段规避拒绝。适配器不保证自然语言意图解析，用户仍须核对完整配置。

- 只要草稿不声称已检查。明确要求检查但不创建时，参数齐备即调同一预检 Tool，解释三态、字段诊断和剩余条件，不重复询问、不调复核或创建 Tool。
- Runtime 只读 Presentation 直接投影 owner 状态、时间、范围及完整诊断。Agent 与 Transfer 向导共用报告组件，物理类型由 Transfer／Provider 裁决。历史卡片只证当次，不替代重验。失败不出 unknown 卡片。不新增实体、ResultRef、权限或协议，不写静态图。
- Transfer Skill 统一指导短答，默认只说草稿、结论和关键原因，按需详解。LLM 不造卡片，Runtime 不追加复述，前端不过滤，Tool 和裁决保留完整诊断。受控回归只证指导注入与证据完整，简洁性须自由模型联调。

### 9.1 独立的 Transfer 运行与结果语义

三个能力各有不可变修订、审查来源和机器发布事务，发布失败不得改变另一项 active。Runtime 只读取正式目录核验并写入检查点的所选 capability，按操作及 requirements 收窄 Skill 白名单，不要求同 Skill 其他操作已发布。恢复沿原操作，身份缺失拒绝，只有正式运行审批观察能推进到启动能力。

| 能力 | 条件与效果 |
| --- | --- |
| `transfer.task.create` | 只存停止态定义。可选后续启动和结果入口须另读各自本体、核验条件。 |
| `transfer.task.start` | Owner 核对已保存且支持的任务、配置与身份、一次性运行审批及当前执行授权。模型自报不作数，未知条件拒绝。 |
| `transfer.execution.get` | 凭确定执行身份和 Owner 当前读取资格返回受限观察，不装入创建或运行 Tool，不推导内容读权、目标全量一致或业务正确。 |

启动引用仅绑定当前 AgentRun 观察的 Owner 引用、任务身份、指纹及启动本体修订和摘要，不带批准 payload 或凭据。用户在 Agent 页面确认，浏览器直接向 Transfer 保存决定。Runtime 重读 Owner 状态和当前本体后确定性恢复，不交模型重复启动。已消费且有执行身份只读原执行，语义或配置变化重审，失败或未知不自动重试。审批、执行状态和数据不进静态图。

## 十、Outdoor 定义夹具与验证边界

正式业务定义 `ontology/backend/internal/semantic/testdata/outdoor_business.json` 使用三个独立类 activity/person/activity_membership，成员关系通过明确关系连接活动与人员。valid_activity 检查日期存在且不是草稿/取消，registered/participated 按[Outdoor 业务语义](../concepts/Outdoor业务语义.md)的成员状态集合分类；成员规则不隐式遍历活动，不等于人数统计或实际签到证据。

此定义的日期存在性分类范围与[已实现的 Outdoor 指标链路](Outdoor数据治理与指标实现规范.md)分开：它未实现日期不晚于观察日、事实绑定、取数、去重或指标计算，不能宣称与整条指标链路等价。合成北京演示夹具用于继承/未知输入测试，不作为真实成员关系模型或地域依据，也不自动供应到 Tenant。

标准入口为 `make test-module MODULE=ontology`、`make test-ontology-postgres`、`make test-ontology-falkor`、`make test-agent-eval` 及实际影响的授权、Swagger、平台来源门禁。具体目标以根 Makefile 和[测试与验收规范](addp测试与验收规范.md)为准；本地原生定义联调与 T1/T2/T3 不替代正式隔离 T4，当前未取得 ontology-revision-lifecycle 正式通过证据。新能力同次登记标准门禁与 CI，不把准入/编译成功视为真实业务求值成功。

## 验证要求

至少验证：定义编译/并发、投影 generation fencing、发布/撤回/失败重建、管理 API 鉴权、语义 Tool、假设性试算、平台能力依赖、Transfer 预检、权限变化、凭据不泄漏、清理和响应版本。T0/T1、Ontology PG/FalkorDB T2、Agent eval、Swagger、Browser/Hosted T4 分层记录，未执行/跳过/取消不算通过。当前未取得完整 ontology-revision-lifecycle 正式通过证据。
