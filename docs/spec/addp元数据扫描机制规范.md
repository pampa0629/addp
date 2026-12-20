# ADDP 元数据扫描机制规范

本文定义 Meta 扫描的深度、目标、覆盖、跳过判断和跨模块触发规则。术语以 [ADDP 术语表](../concepts/addp术语表.md)、[ADDP 元数据体系图](../concepts/addp元数据体系图.md) 和 [ADDP 任务体系规范](addp任务体系规范.md) 为准。

## 本文边界

| 本文负责 | 不在本文定义 |
|---|---|
| `scan_depth`、`scanned_depth`、`scan_status` 的语义 | data item 识别、claims、exclusive 规则 |
| `force=true/false` 的覆盖策略 | attributes 的完整 JSON schema |
| engine / node / item 扫描目标，ScanSelector / ScanScope / `ref_groups` 边界 | FormatPlugin、info provider、content reader 接口形态 |
| ScanTask 任务定义、调度边界与 execution 关系 | 全平台所有模块任务体系的通用规范 |
| 手动 / 定时触发的默认组合 | Manager 前端 DTO 和预览 UI |
| 不强制扫描时的低成本跳过判断 | 具体格式 parser 的字段细节 |
| 已登记资源的节点统计、身份投影与展开边界 | 资源查看／数据读取授权的签发与裁决 |

data item 识别规则见 [ADDP 数据项探测器规范](addp数据项探测器规范.md)，attributes 写入规则见 [ADDP 元数据 attributes 规范](addp元数据attributes规范.md)，格式与数据类型能力边界见 [ADDP 数据类型与格式能力规范](addp数据类型与格式能力规范.md)。全平台任务定义、执行记录、TaskProvider、Orchestrator 和 Monitor 的通用约束见 [ADDP 任务体系规范](addp任务体系规范.md)。

## 核心维度

Meta 扫描只保留四个核心维度：

| 维度 | 字段 | 取值 | 说明 |
|---|---|---|---|
| 触发方式 | `trigger_type` | `manual` / `scheduled` | 只区分手动和定时。System 立即扫描、Manager 刷新、Meta 前端手动扫描都属于 `manual`。 |
| 请求深度 | `scan_depth` | `basic` / `deep` | 本次扫描要达到的深度。 |
| 已扫深度 | `scanned_depth` | `none` / `basic` / `deep` | 当前 node / item 已经达到的扫描深度。 |
| 是否强制 | `force` | `true` / `false` | 是否不管已有元数据和时间戳都重新扫描。 |

执行的 `source` 只记录触发模块（如 meta、manager、system、transfer、asset、orchestrator、develop、graph），供审计和排查；定时由 `trigger_type=scheduled` 表达。身份目标为 engine、node、item。路径和内容引用组是[选择器](#scanselector-与-scanscope)，统一解析为 ScanScope；locator 已表达目标，无需 `target_type`。

## ScanSelector 与 ScanScope

`ScanSelector` 是提交时的目标表达；resolver 在执行前统一转为 `ScanScope`，Scanner、detector、processor 和 repository 只消费解析后的范围。

允许的 selector 形态：

| selector | 字段 | 语义 |
|---|---|---|
| engine selector | `engine_id` | 从指定引擎的显性 catalog root 开始扫描。 |
| node selector | `node_id` | 从指定 `meta_node` 范围开始扫描。 |
| item selector | `item_id` | 刷新或补齐已入库 data item。 |
| locator selector | `targets` | 使用 ResourceLocator 表达 engine / node / item 目标。 |
| catalog path selector | `catalog_paths` | 使用引擎 catalog model 下的路径坐标表达扫描范围。 |
| content refs selector | `ref_groups` | 使用一组共同参与识别的 content refs 表达本次内容边界。 |

冻结范围后，Worker 按目标执行并在实际读取前复核，不重新解释请求 DTO。

`ScanScope` 至少应表达：

- `engine_id`：所属引擎。
- `mode`：engine / node / item / catalog path / refs group 等内部范围模式。
- `catalog_paths`：路径型 catalog selector 解析后的 catalog path 集合。
- `targets`：保留类型与完整路径的 ResourceLocator 集合；执行配置必须冻结该集合，Worker 不得将叶子转换为父目录。
- `ref_groups`：内容引用边界集合。
- `source`：扫描来源标记。
- `scan_depth`：本次目标扫描深度。
- `force`：是否强制覆盖。

约束：

1. 路径与内容组成见[扫描目标字段](#扫描目标字段)。同批内容只能采用一种边界。已知 `item_id` 在 scope 和 execution config 中保持 item 模式，按[已入库 item 的刷新输入](#已入库-item-的刷新输入)还原，不补父路径或兄弟 refs。
2. table、collection、graph、直接 catalog leaf、file、object 均只扫描自身。表格 Provider 用 `GetTable` 按命名空间与表名查询；`EngineCatalogProvider.ResolvePath` 不列兄弟表、不读字段，表详情由事实接口读取。路径无效、跨引擎或无法精确解析时拒绝。仅显式 root／branch 可枚举范围。
3. 局部扫描只更新覆盖项。为登记叶子建立父链不推进祖先完成时间、深度或状态；只有成功完整枚举才可对账缺失并标记范围完成。禁止按点号或首段截断路径。
4. System 裁决当前权限，Meta 在实际范围执行并由 Worker 重核。集中采集与 PG／NFS 交互刷新的准入分别见[集中采集](#集中采集权限与两种范围语义)与[Manager 授权范围刷新](#manager-授权范围刷新)。交互不提供整引擎根扫描按钮；识别新项无需预先已有内容 Grant。basic／deep 共用采集准入，结果展示与 Security 独立判权。实际验收按[授权上下文规范 5.5.7](addp授权上下文规范.md#557-dataitem-授权的统一目标契约)区分。
5. 预览与查询只消费已登记 attributes 和 `access_index`；缺项时降级读取或提示刷新，不在读取链路隐式扫描、写回或临时构建索引。

精确 file／object 叶直接交付已解析的 EngineCatalogEntry，沿 entry→存储资源→processor 传递大小、修改时间、MIME、ETag 等事实。ref_groups 仅表达已声明的多内容引用，不能替代叶子 entry 或承载调用方自报事实。

NFS 上传新项沿授权上下文规范的“上传新数据初始使用权”办理。仅按 Owner 的成功写入及精确组成扫描，不要求先持有尚未建立的 DataItem Grant。System 在识别后签发初始只读 Grant（含元数据查看），覆盖／追加不增权。上传、识别和授权分别反馈；其他引擎及任意手动目标不进入此入口。

### Manager 授权范围刷新

PG／NFS 的 node 刷新以可信 typed node 与当前用户有效元数据权限求交，冻结实际节点片段、递归边界及精确 DataItem。拒绝伪造父链、跨 Tenant／Engine 或未知依据；不靠全量枚举找候选。whole 仍按单项，实际范围归 ScanScope，Grant 归 System。

领取、枚举及处理逻辑项前重核提交上限与现行资格，撤权、到期、取消或依赖故障即停止后续读取，不假报完整成功。按[局部范围规则](#scanselector-与-scanscope)更新，非递归节点不进入普通子目录。回执、进度和错误均受当前身份与范围限制，不从监控泄露路径。集中采集、注册即扫与可信产物沿各自依据。

### NFS 断连后的显式重新执行（2026-11-14 已确认边界）

NFS 源连接中断时 Provider 清除失败连接，原 execution 保留失败终态和诊断。连接恢复不改变 Grant。当前有权人员可从原手动入口显式提交同范围的新 UUID；重新核验功能权限、管理或刷新范围及 Worker 实际源读取资格。不复用旧 Allow、attempt 或 lease，不自动探活、重启、重试或延长预算。新执行仍失败即停止。

FileGDB 隔离场景固定同一独立办理 User、凭据和精确 `.gdb` basic 目标。停源期间一次执行须取得原始连接失败证据且 attempt=1；权限拒绝、取消和超时不计。恢复后只提交一次新执行，核对新 UUID 成功、旧失败保留。Manager 断连／恢复、Grant、源文件、清理及后续根授权阶段一次成功仍须分别核验。此处为本地验收适配目标，尚无新增 Hosted 结果。

### 集中采集权限与两种范围语义

人员、Permission、引擎管理范围、租户定时身份和取消资格见[Meta 集中采集权限与范围](addp授权上下文规范.md#meta-集中采集权限与范围已确认)，机器核验见[System 核验入口](../../system/docs/IAM数据模型与迁移规范.md#meta-pg-basic-集中扫描)。本节规定 Meta 计划和源读取约束，实际接通范围见[实施范围与验证](addp授权上下文规范.md#九实施范围与验证)。

关闭定时不取消已入队／运行中的执行。停止在途扫描使用显式取消，并由下述 Worker 枚举边界约束后续源读取；租户任务不借用历史操作人或其个人 Grant／Deny 作为运行身份。

System Client 用结构化 SystemAPIError 保留语义，权限／范围拒绝为 `403/permission_denied`，上游故障为 503，均不透传原文。空 schedule 从 DTO 省略。清理核 `enabled=false`、范围未扩大、任务删除和无活跃执行。

- **精确目标。** 仅覆盖指定 DataItem 及其合法组成，详见[选择器边界](#scanselector-与-scanscope)。
- **完整范围。** 在获准的 Engine、schema 或目录内发现当前及新增项，普通 node 不转 whole，也不授人员读取。首期集中计划限 PG 整引擎，basic／deep 权限一致，实际 deep 准入及结果隔离按实施记录。
- **MinIO 显式路径手动扫描。** Meta 操作人提交 `catalog_paths` 或资源选择器的类型化 `targets` 时，沿用引擎管理范围与 `meta.scan_task.execute`。System 核对对象目录模型和当前资格，Meta 冻结原选择器并在枚举及读取前复核。类型化目标保留 bucket、prefix 或 object 的身份和原范围。Meta 按租户启用的格式声明筛选候选，只把当前候选前缀交给识别器。深扫匹配后可解析当前单文件，插件仅收到该文件的字节。此入口适用于尚无 DataItem 的对象，也可用于重扫。
- **MinIO 的 Manager 目录刷新。** 从数据探查刷新已登记的桶或前缀时，Meta 根据当前租户和引擎下的目录节点取得唯一目录坐标，冻结该范围并执行强制 basic 扫描。沿用 MinIO 手动扫描的引擎管理资格和读取复核。目录节点不能与其他选择器混用，也不能指向引擎根。格式插件只接收匹配声明的候选文件头。
- Worker 在实际读取及重试／接管前，沿上述 System Runtime 核验入口核对固定 Runtime、Tenant、真实任务、当前引擎、冻结计划、Common execution／attempt 与有效 lease，以及取消／删除状态；计划变化不得让旧执行扩大读取，不缓存 Allow。当前 PG 一次 `EngineCatalogProvider.ListChildren` 是读取单元，已放行枚举可结束，下一次枚举须重核；不承诺逐 SQL 中断。
- 已提交新成果的 basic、初始 Grant 和后续 deep 各自办理。[新项证明](#已提交成果的冻结与新项证明)。
- 先闭合结果出口再开放 PG deep 准入。受保护内容继续按 Security 判权，缺权不降级为 basic 成功。样本、正文和业务值不得进入目录、执行详情或通用日志。
- 结构按元数据查看权展示；样本、正文和统计另查数据读取权。[元数据查看与数据读取](addp授权上下文规范.md#5511-元数据查看与数据读取)。

旧逐任务批准不迁为新许可，保留配置、执行史和审计。任务 1 保留且停定时；既有终态不能证明运行体实际停止，旧调度不自动恢复。固定版本与失败不计入新规则验收。[授权迁移](addp授权上下文规范.md#meta-集中采集权限与范围已确认) · [System 迁移](../../system/docs/IAM数据模型与迁移规范.md#meta-逐任务采集批准退役) · [旧采集资格证据](testing/evidence/数据保护与执行血缘历史证据.md#meta-采集资格验收导读)。

PG basic 通过 `POST /api/v1/meta/executions/{execution_id}/cancel` 取消指定执行。原权限、管理范围及未领取／在途处理见[授权规范](addp授权上下文规范.md#meta-集中采集权限与范围已确认)。真实部署迁移与跨服务结果按已归档证据认定。

#### 集中采集实现与验证边界

- Meta 须将任务创建、更新、删除、手动触发，以及 Console 的 engine 绑定策略维护／删除全部接入上述 System 人员核验入口，不能只保护 Meta 页面；修改目标同时核对原任务和新目标。指定执行取消使用上述独立接口，不由机器凭据或浏览器自报主体代替当前 User。
- ScanTask 仅存 engine_id。迁移经统一 Client 核 Tenant 和真实引擎，Meta 关闭目标旧调度并停止旧执行；不凭任务名或旧批准判断 PG，也不读 System 私表。查证失败保持未迁移，旧任务不得走新免批准路径。
- PG 集中扫描只允许 Meta 人员手动触发和自身定时触发。`POST /task-provider/tasks/scan/{id}/execute` 使用 Orchestrator 服务身份及父执行来源，不继承租户定时资格，拒绝触发。编排主体的引擎管理范围另议。
- 按[计划事实验证](#计划事实验证与验收边界)核功能权限、范围拒绝、配置变化、定时、取消和失败清理。另核 Common／Meta／System、授权与 Swagger、Meta 和 System IAM PG、Online runner 及两端前端。迁移按 System 专项，旧资格通过不证明新规则。

### 冻结扫描计划事实契约

旧逐任务审批专用的 `ReadScanTaskFacts`、任务授权事实接口及其 DTO／客户端，以及 Runtime 响应中的 `qualification_id` 与旧资格记录查询均已退役，不保留兼容读取或另一条审批路线。Worker 继续消费 `ReadScanPlanFacts`；以下执行事实契约用于实际计划和运行条件核验，不能因审批退出删除，也不作为持久批准。

- 访问与响应：[身份与读取](#计划事实的访问身份与读取)、[响应与范围](#计划事实响应与范围)。
- 冻结与执行：[版本与摘要](#计划冻结版本与摘要)、[任务一致性](#计划执行与任务一致性)、[已提交成果识别](#已提交成果的冻结与新项证明)。
- 裁决与验证：[事实与授权](#计划事实与授权裁决)、[标准入口与验收范围](#计划事实验证与验收边界)。

#### 计划事实的访问身份与读取

System 通过唯一的 `MetaClient.ReadScanPlanFacts` 读取 `GET /api/v1/meta/runtime/scan-executions/{execution_id}/authorization-facts`，使用当前 Tenant 的独立 `addp-system` Service 凭据及既有 `meta.task_provider.read`。

- 接口不接受 query、请求体、Actor 或附加 selector；响应 `Cache-Control: no-store`。
- 客户端只发一次请求，不跟随重定向或隐式重试，不传播错误体、凭据及连接。

#### 计划事实响应与范围

共享 wire 为 `execution.MetaScanPlanFacts`，`schema_version=meta.scan_plan_facts/v1`，包含 execution UUID、可空 task ID／功能定义摘要、完整原始执行配置摘要、字符串 Engine ID／冻结版本、basic／deep、source scope、read options 和 basis state。

- `source_scope` 为 `exact`／`full` 和 1–200 个同 Engine 的完整 typed anchors，按 `json.Marshal(path)` 字节顺序排列，拒绝重复；名字保持原字节。
- complete 必须有可证明的 scope，incomplete／unsupported／needs_refresh 必须为 null。
- 纯值校验只证明结构，实际类型、父链和归属由 Meta 持久事实或可信生产回执证明。
- 原始路径、ref group 或不完整组成不能猜成完整范围，也不能为获得 typed path 而先访问源。
- 当前投影支持已完整识别的单项 native 边界和已冻结引擎类型的 whole 根；其他 selector 保持非完整，后续随对应可信计划接线补齐，不以此宣称全部采集范围已获授权。
- `read_options` 对象必需，encoding／has_header 可省，显式 null 拒绝，false 保留；整个响应预算为 512 KiB，未知字段、重复字段、缺失必需字段及无效 UTF-8 均拒绝。

#### 计划冻结版本与摘要

- 任务功能定义显式包含 Engine、扫描 selector 和读取参数，排除名称、创建人及最近执行摘要；它是内容标识，不冒充任务资源 Version。
- 执行摘要覆盖完整原始 JSON，保留数字精度，拒绝重复键，不能经宽松 JSONMap 重新序列化后求值。
- 新执行从所用 Engine 快照冻结真实版本和类型；有任务的执行还在创建事务中冻结真实功能定义摘要，读取时与当前定义比较，变化后返回 needs_refresh／null scope，不能把旧执行和新任务定义组合成 complete。
- 旧执行缺少真实冻结版本或任务功能摘要时返回 409 `meta_scan_plan_facts_unavailable`，要求重建计划，不取当前版本补齐。

#### 计划执行与任务一致性

有任务的执行不能仅凭摘要相同就视为符合任务定义。

- 事实投影还须逐项核对实际执行的 Engine、扫描深度、force、读取选项和 selector；保留摘要却改变执行配置、注入一次性 item／targets 或私有产出目标时返回同一 409，不返回可授权范围。
- 任务的读取参数只允许正确类型，不能使用宽松转换补救畸形值。
- 现有定时调度可以从任务显式路径集合中减去独立调度的成员，但结果必须非空且全部为原集合的精确成员；不得以路径前缀推断包含关系，或将空集合降为整个引擎。
- 此项只证明冻结执行与当前任务一致，原始路径／ref group 仍须经过可信类型化范围投影，不能因一致性校验通过而获得采集许可。

#### 已提交成果的冻结与新项证明

首次成果的成功回执、准入与初始 Grant 条件见[初始使用权契约](addp授权上下文规范.md#558-任务产出数据与初始使用权)，与 running 父执行触发普通产物扫描的区别见[生产来源专题](tasks/生产来源与产物扫描.md#首次-pg-成功产出补扫)。

| 环节 | Meta 的核验与产出 |
| --- | --- |
| 提交 | 已登记 owner 的 Tenant Service 调用 `POST /runtime/productions/{producer_owner}/{execution_id}/{result_id}/basic-scan`，无正文和 query。接受已实际提交的成果，父执行无需成功。同 Tenant、owner、原执行及成果只建一次扫描；普通自动扫描不得抢先登记。覆盖、追加沿原范围处理。 |
| 冻结 | Meta 使用自身凭据从注册读取器取得最小回执，核对目标引擎冻结版本；在 provenance 创建事务内保存 `execution_config.initial_production_receipt`、完整精确目标和 `initial_production_new_candidate`。直接父 UUID 指向原执行，仅在有可信人员时复制 Actor、triggered_by。不保存连接、Token、运行配置或 Grant。 |
| 识别 | 创建时查已有主项、whole 归属和显式成员；已有任一归属即排除新项资格。Worker 每次读取前核对 lease、计划摘要、引擎版本和原回执，仅对精确叶子或文件引用组做 basic。成功后须同时证明创建时为新候选、项创建时间不早于原扫描、完整组成逐项匹配。历史或不完整事实不补造新项。 |
| 读取 | 同路径 GET 仅允许固定 System Tenant Service 及 `meta.task_provider.read`。在同一只读快照复核 manual/basic/force、owner、直接父、可选 Actor、唯一精确目标及冻结回执；原回执与全部目标参与摘要。返回原 Reference、扫描 UUID、状态、冻结引擎版本、成功时的完整 Binding 和新项事实。缺失或矛盾返回 incomplete/null，不扩大至 whole、不回源补扫。 |

System 另核当前 Meta 边界、原生产回执及 Grant 条件；无人员成果不能取得个人 Grant。

#### 计划事实与授权裁决

200 只证明本次事实投影。响应不返回原始配置、Actor、Grant 或连接。System 独立核对统一执行事实、当前引擎与管理范围；签发和 Worker 消费均须核对当前版本，缓存快照不充当许可。

#### 计划事实验证与验收边界

确定性与 PostgreSQL 见[Meta 专项验证入口](../../meta/CLAUDE.md#专项验证入口)，实际身份、枚举、取消和清理见[PG basic 集中扫描场景](testing/scenarios/授权与共享.md#pg-basic-集中扫描)，产出见[生产来源规范](tasks/生产来源与产物扫描.md#首次-pg-成功产出补扫)。事实投影、签发、Worker I/O、部署迁移和 T4 分别取证。[现行实施范围](addp授权上下文规范.md#九实施范围与验证) · [旧采集资格证据](testing/evidence/数据保护与执行血缘历史证据.md#meta-采集资格验收导读)。

### 对象目录归属不变量

对象 item 的归属取 bucket 内规范路径和布局。single／multi 归主资源父 bucket／prefix，`full_name = 所属 node.full_name + "/" + item.name`。whole 归自身 prefix（文件系统为 dir），`item.name = node.name`、`item.full_name = node.full_name`，使用范围根真实名称，不用内部 manifest 或分片名。起点和深度不改变归属。

- `scanresource` 规划 item 身份与 bucket 内父路径；repository 从 bucket 构造完整 prefix 链，普通对象、组合对象与上传 `ref_groups` 共用这一条实现。
- 对象 detector 的 scope、content refs 与回调参数统一使用 bucket 内路径；构造持久化 item plan 时只添加一次 bucket。禁止通过首段是否等于 bucket 猜测路径类型，否则同名目录会被误删。进入 processor 的 refs 则使用外部完整 content path。
- 不得将扫描起点当作资源树根、从 item 路径剥离扫描前缀后另行拼接父链，或要求调用者预先建好扫描起点作为隐式前置条件。
- 建 prefix 父链不枚举或扩大 refs 范围。父扫描完成与目录统计仍按实际覆盖认定。
- 仅完整递归枚举并完成识别后对账 bucket／prefix 及已覆盖子节点，空清单也可。按 Tenant、Engine 与持久父链限定，排除同名对象和相邻前缀；全引擎逐已枚举 bucket 处理。basic／deep 同一规则，force 只控制已发现项更新。
- 软删除与精确索引删除登记同事务。Worker 以稳定操作 ID 投递 Manager，批次 204 才结清；元数据完成及当前目录状态以 Meta 提交事实为准。
- 同指纹重新出现时恢复原有 DataItem 身份。待删除批次结清后，以已登记的当前 DataItem 技术事实恢复搜索投影。删除尚待确认期间再次缺失的同一指纹沿用该笔删除。恢复的写入携带上一笔删除的操作 ID，Manager 拦截早于当前删除的技术与正文写入，旧正文随原文档整体删除。深度扫描按既有保护规则提交本次生成的正文。
- 枚举失败、取消或未完整识别清单的范围不得据此删除 Item。独立扫描成功的范围可正常对账。精确 object、`ref_groups` 及只覆盖子范围的选择器不会触发父范围缺失对账。明确的节点选择器保持 bucket／prefix 身份，即使源中同时存在同路径对象。
- 软删除保留原指纹、血缘并排除树与搜索授权事实；同路径重现恢复身份。[血缘生命周期](addp数据血缘能力规范.md#33-当前投影的写入语义) · [精确索引删除](#dataitem-技术元数据搜索投影)。
- 写入前按布局检查 item 身份与归属节点一致。whole 成功落库时，范围根及完整父链保留，内部组件项和子目录不再成为独立资源树项；收敛与落库在同一事务完成，basic／deep 使用相同规则。普通文件与同路径目录的冲突清理不得删除合法 whole 范围根。
- 一次性迁移将可由完整父链和独立名称证明的 whole 原位归到自身根。断链、越 Tenant／Engine 或不可裁决的错误记录删除，不保留双读。源权限仍核当前精确身份与范围。

## ScanTask 与 Execution 边界

Meta 工作区的 PG 整引擎 basic 任务显式保存 `scope.type=engine`，不冻结当前 schema 清单。新定义默认停定时且 Cron 为空，保存仅创建定义，随后使用该 ScanTask 的 trigger 入口或显式开启定时。人员操作按集中采集权限核验，流程无需逐任务提交 System 审批。Worker 拒绝不匹配的执行。[集中采集资格与取消](#集中采集权限与两种范围语义) · [PG deep 与验收](addp授权上下文规范.md#九实施范围与验证)。

关闭定时的 Meta 自主管理任务仍可手动触发。Console 注册页的 engine-bound 任务按下文 PG／其他引擎的关闭规则处理。

Meta 扫描必须区分任务定义和执行记录：

| 对象 | 归属 | 含义 | 目标存储 |
|---|---|---|---|
| `ScanTask` | Meta | “未来应该按什么计划扫描什么范围”的定义态。 | `meta.scan_tasks` |
| `TaskExecution` | Common | “某一次扫描实际执行了什么、进度如何、结果如何”的运行态。 | `common.task_executions` |

执行历史只写 `common.task_executions`，不另建 `scan_task_runs`。有任务定义时 `source_task_id` 指向 `ScanTask.id`。公共表迁移将历史 schedule、api、orchestrator、retry 等触发值归入 manual／scheduled，无法追溯的来源按 module 回填。

ScanTask 保存以下定义与最近执行摘要：

| 用途 | 字段 |
| --- | --- |
| 范围与策略 | `tenant_id`、`engine_id`、结构化 `scope`、`scan_depth`、`force` |
| 调度 | `enabled`、`schedule`（Cron，空表示未配置）、`next_run_at` |
| 最近执行 | `last_run_at`、`last_execution_id`、`last_execution_status` |
| 绑定归属 | `owner_module` 是领域对象所属模块，如 system、meta；`owner_ref` 是该模块内的稳定引用，如 `engine:{engine_id}`。本次执行的触发模块另记 `source`。 |

**注册与定时策略。** System 保存引擎身份、连接、能力、租户和生命周期。引擎登记权限不包含扫描权限。仅能维护引擎时，页面提示另由具备对应权限和管理范围的人员采集，不读取、修改计划或触发扫描。编辑时读取计划失败也只保存引擎。

具备计划维护权限时，System iframe 经 `postMessage` 把策略交给 Console，由 Console 凭 engine_id 调用 Meta。编辑需要读取计划，维护需要更新权限，非 PG 关闭计划还需要删除权限。只有具备执行权限时才提供立即扫描，默认执行一次 basic，`trigger_type=manual`、`source=console`。Console 的整引擎扫描仍逐次核验当前人员资格和引擎管理范围。定时与立即扫描独立，新注册默认不开定时，PG 新定时计划使用 basic。

绑定任务以 `owner_module=system`、`owner_ref=engine:{engine_id}` 标识引擎。Meta 自身定时触发时，execution 的 module/source 均为 meta，task_type=scan，trigger_type=scheduled，source_task_id 指向 ScanTask.id。关闭 PG 定时保留配置和历史，设 `enabled=false` 并清空下次时间；无任务时不新建。恢复时重新核验当前权限与引擎管理范围，停止在途执行须显式取消。其他引擎沿原规则删除绑定任务。

新注册 PG 引擎向真实注册人的原租户成员关系建立持续有效、可撤销的初始管理范围；扫描功能不授予数据读取权。见[接入阶段与 Catalog 独立性](addp授权上下文规范.md#552-接入阶段与-catalog-独立性)。System 生命周期事件不携带扫描策略；Meta 可据此清缓存、维护 root、清理被删引擎的元数据与绑定任务，不向 System 回查 `scan_config`。

### 扫描执行的失败聚合

任一已请求 path、namespace、branch 或 item 的枚举、读取、解析或持久化失败，整次 execution 记 `failed`。其他独立目标可继续，已落库的 node、item 和 field 保留。公共状态沿用 pending／running／success／failed／timeout／cancelled。可选 deep facts 明确不受支持、重复扫描未取得去重锁，均按跳过处理。

失败时 `metadata` 仍记录 `catalog_nodes_scanned`、`items_scanned`、`fields_scanned` 和可用 extraction 计数。`error_details.failed_targets_count` 记录总数；`failed_target_samples` 最多 20 个，每项仅含安全的 target、message。

“一键补扫未扫描引擎”按引擎分别提交。提交失败写入 `submission_failures`（引擎 ID、名称、原因），继续其余引擎；`runs` 只含已提交项。页面逐项等待终态，查询或扫描失败均不能中止其他项，最终分别汇总成功、失败及各引擎的提交错误或失败样本。

## ScanTask 层级调度关系

调度属于 ScanTask。engine 级计划覆盖尚未启用独立调度的范围；node 或 `catalog_paths` 计划独立存在，同类采集职责下，更具体的启用计划从父计划中排除。删除或停用子计划后，该范围重新继承父计划。`enabled=false` 或空 schedule 均不表示排除父级调度；“既不单独调度也不继承”尚无显式语义。

同 Tenant、Engine、稳定范围只允许一个启用的独立 basic 定时计划，创建人、账号、部门或项目组不参与唯一性判定。不同深度按采集职责判断，deep 增强不能替代 basic 发现；父计划须能发现新增节点。首期集中计划只开放 PG 整引擎，节点独立采集及跨深度协调仍受此边界约束。

## 定时调度保证

Meta 定时调度目标上应使用 DB-driven due task claim，不应只依赖进程内 Cron 注册。

目标流程：

```mermaid
sequenceDiagram
    participant Tick as Meta Scheduler Tick
    participant Task as meta.scan_tasks
    participant Exec as common.task_executions
    participant Queue as Execution Queue
    participant Worker as Meta Worker

    Tick->>Task: select enabled tasks where next_run_at <= now
    Task-->>Tick: due tasks
    Tick->>Task: transaction claim planned run
    Tick->>Exec: create scheduled execution
    Tick->>Task: advance next_run_at
    Tick->>Queue: enqueue execution_id
    Worker->>Exec: update running / progress / result
    Worker->>Task: backfill last execution summary
```

调度保证：

1. Meta 重启后，必须能通过 `next_run_at <= now()` 找回应该触发的任务。
2. 多实例部署时，必须通过数据库行锁、唯一 fire key 或分布式锁避免同一个 planned run 重复创建 execution。
3. scheduled execution 应记录 `planned_run_at`，表示本次执行对应的计划触发时间。
4. 同一个 `task_id + planned_run_at` 只能创建一条有效 execution。
5. 默认只补最近一次 due run，避免 Meta 长时间停机后集中创建大量历史执行；如需补跑多个错过时间点，应另行定义补跑策略。

## 扫描去重锁

短时去重锁按精确范围生成，优先 item_id、catalog_paths 或 ref_groups，最后才用 engine，不让不同范围共用一把锁。

- 原子取锁，以 execution_id 为 owner，释放核 owner。创建失败或事务回滚立即释放，不等 TTL。
- namespace／branch／bucket 短锁可复用 primitive，独立于 execution 锁。
- 手动扫描或刷新冲突返回本地化 `409 scan_scope_active`，不创建 execution、释放原锁或改其状态。前端提示该范围正在扫描，保留进度。

## 扫描编排依据

Meta 的扫描编排必须分开回答三类问题：

| 问题 | 事实源 |
|---|---|
| 目录层级如何组织、各层叫什么、哪一层是 leaf | `EngineCatalogModelSpec` |
| 能否列目录、描述 Engine Catalog facts、采样字段、读取内容 | 已实现的 provider 组合 |
| Meta 需要怎样执行和落库 | Meta 自己的 scan strategy |

`engine_family` 只保留粗分类意义，不能单独决定扫描流程。Meta 可以因为执行语义不同而保留多种 strategy，例如：

- direct leaf 型：root 下只有一层业务 leaf，直接把 leaf 投影为 item，例如 Kafka 的 `service -> topic`。
- branch/leaf 型：动态 schema、图等先扫描 root 下业务 branch，再扫描 leaf。
- object catalog 型：对象存储按 bucket / prefix / object 模型扫描，可做复合对象聚合。
- file catalog 型：文件系统按 root / directory / file 模型扫描，可做复合文件聚合。

按 Engine Catalog model 与 Provider 真实差异选策略，新增引擎优先复用现有策略；engine_family 只作分类。

`direct_leaves` 的选择条件固定为：`EngineCatalogModelSpec.Levels` 只有一个业务层，且该层 `role=leaf`。Meta 通过 `EngineCatalogProvider.ListChildren(root)` 枚举 leaf，直接挂到结构 root 下；不得按 `engine_type` 写特例，也不得为 leaf 创建额外 branch node。Kafka 第一版按该策略扫描 topic，只落 item identity 和规范要求的基础 item attributes，不读取消息、不推断 schema、不创建 partition node/item。

对象存储 Engine Catalog 与文件系统 Engine Catalog 可以共用 Meta 内容目录扫描主链路，但不得抹平两者的 Engine Catalog model 术语：

- object catalog：`service -> bucket -> prefix? -> object`
- file catalog：`root -> directory? -> file`

object／file adapter 只处理路径、父节点计划、存储事实和 leaf 术语差异。清单、refs、detector、deep 增强、hash、抽取、索引和落库共享主链，single／multi／whole 只按识别结果及归属计划分派。

## 扫描目标字段

| 输入 | 使用时机 | 范围边界 |
| --- | --- | --- |
| `catalog_paths` | 从一个或多个引擎目录坐标开始枚举，如 `["bucket/path"]`。API、任务参数、前端与跨模块 client 共用此字段。 | 按该 Engine 的 `EngineCatalogModelSpec` 解释：S3／MinIO 为 bucket → prefix → object，NFS 为 root → directory → file。目录坐标不能用于声明同一数据项的组成。 |
| `ref_groups` | 已知本次产物完整组成。每组 `primary` 指定主 content，`refs[]` 列出所有可见成员及其 `path`、`role`、`required`。 | Meta 转成引擎 content ref 或 `plugin.EngineCatalogPath` 后交 detector。角色与必需性只描述组内约束，调用方不判数据项类型，也不额外提交父目录。 |

例如，Transfer 实际写出 Shapefile 三个文件时，主路径取 `bucket/path/roads.shp`，refs 显式列出 .shp（main）、.shx 和 .dbf（sidecar），三项均标记 required。单个已解析 file/object 叶子须保留其存储事实，见[ScanSelector 与 ScanScope](#scanselector-与-scanscope)。

### Transfer 产物扫描

下表三类入口均使用 Meta 手动扫描接口，固定 `source=transfer`、`trigger_type=manual`、`scan_depth=deep`、`force=true`。Transfer 自身定时触发不改变子扫描的触发方式。另有成功产出回执的首次新项先走[精确 basic 识别](#已提交成果的冻结与新项证明)。

| 入口 | 可信来源与唯一目标 |
| --- | --- |
| bounded 写后（含自有定时） | 同租户 running sync、直接父 execution 和已持久化实际输出；原生表用完整 `type=table` locator，文件用本次输出的内容引用。 |
| Kafka／数据库 CDC 首次扫描 | Transfer 在有效 runtime lease 内完成并保存目标结构准备事实，提交该次执行的目标表 locator。Meta 不跨读 Transfer 私表。 |
| 结构审批补扫 | 只接受本次审批实际应用的唯一 table leaf。按[结构审批补扫来源](tasks/生产来源与产物扫描.md#transfer-结构审批补扫来源)核验审批主体、`schema_change_source`、Common 快照、claim 及与父 execution 的互斥。专业读取需 Meta Permission 和本次审批人的一次性执行归属。 |

目标父坐标为 schema／database 时须结合真实表名构造叶子，保留表名及命名空间中的点号。拒绝缺失引用、附加范围、不完整目标或无法核验的来源；Transfer 保存明确的失败反馈。验收须回读目标、兄弟项及祖先：只更新目标，建结构父链不算完成父扫描。claim 接管、提交成功和扫描完成各自取证。父执行与定时授权见[任务体系规范](addp任务体系规范.md)。

## 资源查询与树投影

本节定义已登记元数据的聚合与身份投影，不以扫描深度决定结果可见性。返回用户前仍须按[元数据查看与数据读取](addp授权上下文规范.md#5511-元数据查看与数据读取)裁剪可见范围和统计字段，不能将底层聚合直接作为用户响应；机器事实入口沿各自契约。当前实现、未完成消费端和验收范围见[Meta 用户资源树可见性](../../meta/CLAUDE.md#用户资源树可见性)。

### 节点统计的唯一事实来源

- 节点 API 的 `item_count`、`total_size_bytes` 是 Meta 查询层的派生结果，不是 `meta_node` 存储字段，也不是上次扫描快照。所有树、详情、子节点和祖先链入口共用 repository 的批量子树聚合。
- 子树按当前 `parent_node_id` 关系确定，包含节点自身，限定相同 tenant、engine，并排除已删除节点及其不可达后代。只统计这些节点下未删除的 `meta_item`；每个逻辑 DataItem 计一次，multi/whole 的 content refs 和容器内部 children 不单独计数。
- `total_size_bytes` 汇总已登记 item 的 `size_bytes`，忽略未知值；没有已知大小时返回 0。这是已知大小合计，不声称大小信息完整，也不访问源引擎补全。
- 上传、覆盖、删除、归属修正只改变节点和 item 事实；查询自然反映最新已提交记录。不得逐入口加减计数、写回祖先统计或维护另一份统计缓存。API 保持现有字段和路由，不增加兼容字段。
目录聚合取当前已提交事实，范围扫描状态另按[Scanned Depth](#scanned-depth)。Manager 等 Meta 同步成功再回读；文件上传成功仍须等待登记。

### 资源树投影的身份与展开边界

- `TreeNode` 仅为统一展示结构。Common 分别将真实 MetaNode、MetaItem 直接投影为树分支和数据项，按真实父节点关系关联；禁止为 MetaItem 创建虚拟 MetaNode、偏移 ID 或通过 attributes 注入身份后再转换。
- Node 使用真实 `node_id`，DataItem 使用真实 `item_id`；locator 与响应身份必须一致，DataItem 不携带冒充自身身份的 `node_id`。whole DataItem 与同路径目录折叠展示时，保留 DataItem 身份，不暴露内部原生碎片。
- `item_count` 仅属于 Node 聚合。DataItem 的树、祖先链、搜索及扫描目录前端适配均不得返回或补造该字段，包括 0 或 1。用户可见性投影中，DataItem 对祖先计数贡献 1 仅是聚合算法内部值，不能写回叶子响应。
- 展开能力只来自已加载的直接 `children` 或查询层显式 `has_children` / 树字段 `hasChildren`；DataItem 是资源树叶子。不得从 `item_count`、记录数、存储对象数或容器内部结构数量推断展开能力，也不得保留数量兜底。
- 表记录数使用 `row_count`；容器内部结构数量使用 `type_info.container.child_count` / `resource_count`。容器内容不转换为独立 MetaItem 或资源树分支。

## Basic / Deep 边界

### EngineCatalogEntry / EngineCatalogFacts 消费规则

已解析 ScanScope 按范围选择 entry 来源：root／branch 用 ListChildren，精确 leaf 用 ResolvePath，显式 ref_groups 直接进同一 detector。取得 entry 后再按角色、深度及 Provider 读取 Facts。[叶子与父链约束](#scanselector-与-scanscope)。

meta_node 由 entry 的身份、层级、展示名、full_name、低成本 Storage.Path 建树，扫描状态来自实际范围过程。当前无 node deep 专属 facts，bucket region、owner、目录权限与生命周期策略须另行约定。

meta_item 的 basic 用 entry 的 Table／Storage／UpdatedAt 等低成本摘要。详情通过 entry.Path 显式调用 Facts、动态采样、content reader 或 format info provider。[列表摘要规范](addp引擎插件接口规范.md#列表摘要与详情边界)。

禁止将 entry 整体写入 attributes，或用 Table 列表摘要补造字段、主键及索引。

#### Facts 读取选项与扫描深度

可选详情的请求开关、按能力读取及禁止 DDL、统计刷新／全表扫描的约束统一见[EngineCatalogFactsProvider](addp引擎插件接口规范.md#enginecatalogfactsprovider)。Meta 的身份与低成本事实范围见[Basic 扫描](#basic-扫描)，增强事实及内容 reader 分工见[Deep 扫描](#deep-扫描)；扫描深度不等同于请求了全部 Facts，失败与可选跳过分别按[失败聚合](#扫描执行的失败聚合)认定。

graph basic 只使用 catalog graph 叶身份与低成本摘要，保留已有 deep 事实；不因缺少 GraphInfo 而拒绝建立身份，也不伪造空 schema 或零计数。当前 FalkorDB／Neo4j 的 Describe 包含图统计和属性观察，统一归 deep；不得用 IncludeSamples=false 把它作为 basic 的低成本例外。

### Basic 扫描

basic 建目录及可供授权和读取引用的 DataItem 身份与组成。默认不读业务内容；为确定身份与组成可有界读取必要 manifest、入口或 header。

写后自动扫描启用时，basic 后自动衔接同目标 deep，沿同一身份与精确边界。物理写入、识别、授权与增强分别反馈；初始授权条件齐备即可办理，deep 失败不撤销 basic 身份，deep 成功仍需实际消费授权及 Security。[自动增强与反馈](tasks/生产来源与产物扫描.md#首次-pg-成功产出补扫)。

完整目录、桶或前缀分支的 basic／deep 共用递归范围；授权范围刷新以冻结的子范围及递归边界为准。精确项与 refs 不扩展到兄弟或上级。

basic／deep 共用基础识别。完整清单足以确认的 multi／whole 直接登记；需 manifest 时按格式上限读取。不能借结构识别补齐未提交 refs 或提前做内容增强。组成需重识别时显式扫描必要目录或提供完整 refs。[组件收敛](addp数据项探测器规范.md)。

普通 Parquet 识别前先执行[事务表根隔离](builtin-formats/列式文件与数据容器.md#parquet--orc--avro--iceberg)。完整清单直接识别，子目录、精确叶子、引用组及刷新缺失的祖先事实只经 [DirectoryMarkerProvider](providers/引擎目录与结构事实.md#enginecatalogprovider) 核实，不得扩展普通枚举范围。核验失败时该目标不能登记、更新或缺失对账。隔离范围不参与目录表合并。已有 DataItem 的隔离范围报告扫描冲突，保留原项与授权，由管理员在 System 核实并处理 Grant 后处置旧项。Meta 不枚举授权，也不把发现存量项等同于已有 Grant。

镶嵌 basic／deep 共用入口，仅对本次清单观察到的 `mosaic.addp.json` 原生 Range 读取，限 1 MiB。缺 Range 或超限明确失败，不顺序读取，也不开 index／overview／leaf COG。识别为 whole 后，内部对象和 prefix 归根范围，不另登记。

各格式须明确入口、字节／数量预算、引用范围和失败语义并逐项验收。超限、缺失、不支持或边界未知均报告识别未完成，不退回独立叶子并声称整体可授权。已扫 basic 及清单识别成功只证明各自事实。

允许写入：

- `meta_node` 树。
- `meta_item` 身份字段：`item_type`、`name`、`full_name`、`fingerprint`、`node_id`。
- `attributes.schema_version`。
- `attributes.storage` 中由 catalog 直接返回的事实，例如 bucket、path、name、size、etag、last_modified_at、content_type。
- `attributes.item` 的 layout、data_type、format、refs、scope_exclusive 等可靠身份事实。file_count 只取已知低成本值，不为授权枚举 whole 成员。
- entry 或只读 catalog/system table 的低成本摘要，包括估算 row_count、size_bytes、ETag 和 mtime，可供列表、跳过判断与属性写入。
- 格式判断取扩展名、MIME、catalog 声明或上述必要结构。禁止为低成本事实启动全表扫描、业务样本读取或统计刷新。

不应写入：

- 表字段、主键、索引。
- 需要执行 `COUNT(*)`、全量扫描、统计刷新或读取内容才能得到的真实行数和数据分布分析。
- Shapefile / CSV / Parquet 等文件内部 schema。
- 容器 children，例如 Excel sheet、SQLite table、GeoPackage layer、ZIP entry。
- `access_index`。
- 文档正文、媒体宽高、图片 EXIF、全文摘要、向量索引引用。
- 为了获取 extent、真实 geometry 类型分布而扫描全量数据。

### 授权消费与基础事实刷新

System 凭可靠 DataItem 身份与组成办理，deep 与 Catalog 编目独立。注册即扫仍走原编排；注册回执不证明 basic 成功。基础事实缺失、组成不全或有变更证据时，显式精确补扫后再取事实；查询、树展开与内容读取均无隐式扫描。

新鲜度针对身份与合法组成，行数、大小、统计和合法内容更新不直接改变许可。whole 合规新增成员不触发逐成员重批，实际打开仍核边界。根、布局、成员规则或外部引用存疑时先刷新，不凭同指纹扩权。[边界比对](#元数据身份与授权事实接口) · [授权上下文规范 5.5.7](addp授权上下文规范.md#557-dataitem-授权的统一目标契约)。

### 授权资源描述契约

GeoPackage 的授权身份来自 basic 已提交的 `item.format=geopackage`、`item.data_type=container`、`item.layout=single`、唯一必需主 container ref、规范物理路径和完整父链。内部图层、表和事务文件不另设 ACL。basic 不读整文件；deep 失败、内部检查未通过或发现事务文件不改变已提交的单文件逻辑边界。授权事实只读该边界。

NFS KML／KMZ 的基础扫描身份按 `container + single`、规范物理路径和完整父链投影为唯一必需主 `container`。扫描未保存 refs 时，由已确认的单文件身份派生主成员；有 refs 时只接受同一主文件。GeoPython 在实际读取时校验 XML 或 KMZ 内容，格式校验失败禁止展示数据。授权事实投影不解析图层、不打开源文件。

#### GeoPackage 单文件完整性观察

- **观察含义。** deep 按需记录 `format_info.geopackage.integrity_verified`，true 表示本次原生核验与源一致，false 表示未获证明。它不改变 basic 的主 ref，不新增 composition_complete 授权条件。
- **原生校验。** Common 对同次完整暂存文件做只读校验，核应用标识、GPKG 1.2–1.4、非 WAL 读写版本、长度与页数、SQLite quick_check／foreign_key_check、普通核心表、features 与几何列／SRS。仅承诺标准矢量和声明匹配的 gpkg_rtree_index／gpkg_crs_wkt，不执行视图或自定义虚表，也不逐几何验证。
- **源一致性。** NFS 读取前后精确观察主文件和 -wal／-shm／-journal，不枚举父目录或打开附属文件。主身份、尺寸及可得版本／mtime 须稳定，读至 EOF 实际字节数与尺寸相等，三个附属目标须明确不存在。写入中、存在旁文件、无法核实或格式不支持时不标完整，不合并、checkpoint 或修复。
- **读写边界。** 发布先提交事务并关闭写入器，再交付完整文件。读取以当次源状态为准，旧观察不锁定源；失败不改正式授权。Meta／System 不管理业务事务文件。

整项授权、System 持久校验与 Develop 执行消费见[GeoPackage 精确读写授权](addp授权上下文规范.md#524-develop-geopackage-工作流的精确读写)。

#### 元数据身份与授权事实接口

元数据查看可复用已成立的 native／file composition／whole 内容边界。其余项使用互斥的 `boundary.metadata_target`，含 `target`、`layout`、`data_type`、`format`、`composition_digest`，内外 layout 须一致。whole 元数据目标绑定 DataItem 持久归属的 directory／bucket／prefix 根，仅支持该项的 `metadata_read`。同一快照的 item 和完整父链须证明身份，拒绝缺根、断链、身份不符、路径歧义；不拆显示 full_name。组成摘要只取持久身份和组成声明。这里的 complete 表示元数据身份完整，共享内容绑定拒绝 metadata_target。

Meta 只投影数据项及组成事实。System 独立裁决操作者、接收方、批准、Grant、撤销与期限。Meta 完整详情、Catalog 变化摘要及 `common/dataitem.ItemDescriptor` 各有其用途，均不替代本契约。

- **请求与结果。** `POST /api/v1/meta/runtime/data-items/authorization-facts/query` 接收 1–64 个互异的精确 `fingerprints`，请求体最多 8 KiB。按请求次序返回 `data[{item_fingerprint,facts}]`。租户内无此项、已删除或仅在其他租户存在时为 `facts:null`；数据库、协议或取消错误中止整批。每项预算 128 KiB，整批最多 `64 × (128 KiB + 256) + 256` 字节。单项提交一个指纹。
- **调用身份。** 当前 Tenant 由 AuthContext 派生。`addp-system`、`addp-catalog`、`addp-manager` 用各自服务凭据及 `common/client.MetaClient.ReadAuthorizationFacts`；相应内置 Runtime Role 持有 `meta.authorization_facts.read`，不开放委托或租户定制。Catalog 核验业务批准目标，Manager 核对消费计划，人员权限仍由 System 裁决。授权事实 revision 仍仅限 addp-system。[授权事实调用与权限](addp授权上下文规范.md#文件组成的消费与交付)。
- **观察边界。** 一次只读 Repeatable Read 快照逐项核对已提交 item、组成及最多 64 层的完整父链，拒绝循环、缺失和跨引擎。查询不读源、不扫描、不写回、不持调用方事务锁，响应为 `Cache-Control: no-store`。调用方不得直查 Meta 表、从详情重建边界或跨请求缓存许可。

| 响应部分 | 最小内容与事实来源 |
| --- | --- |
| 协议 | `schema_version=meta.data_item_authorization_facts/v1`；共享 wire 类型与严格校验归轻量纯值包 `common/dataitem/authorizationfacts`，不得使 HTTP Client 传递依赖格式解析器或引擎实现；HTTP Client 归 `common/client` |
| 身份 | `item_fingerprint`、`engine_id`、`item_type`、`full_name`，取自当前未删除的 `meta_item`；指纹按现有 `engine_id + full_name` 算法复核，不输出 Meta 行号作为授权身份 |
| 边界 | `boundary`，包含 `layout`、规范读取入口与下述布局对应的组成约束；定位所需的 `data_type`／`format` 复用标准 item 事实，不要求 deep 字段结构或样本 |
| 识别依据 | `basis_state`，由已有持久事实、探测规则的明确支持范围及已知失效依据派生；不把查询状态写入 attributes，不以 `scanned_depth=basic/deep` 单独判定完整 |
| 比对 | `boundary_hash`，仅完整边界可生成；System 保存它及被批准的最小边界绑定，用于复核而非同步 Meta 目录 |
| 观察时间 | `observed_at`，表示本次 Meta 快照观察时刻；不承诺源端在此刻已全量复查，也不是许可期限 |

按 EngineCatalogPath／content ref 原生语义保留名称；所有身份与 refs 须同 Engine。接收端拒绝未知 Schema、缺项、重复和矛盾。响应排除连接、挂载、正文、字段值、全量 attributes、whole 成员清单及 Catalog 责任信息。

| 布局 | `boundary` 的组成表达 | 当次读取约束 |
| --- | --- | --- |
| `single` | 一个规范原生目标或 content ref；单体模型可使用下述精确文件组成，不附加目录递归范围 | 只打开确认的精确目标；内容更新本身不扩大目标 |
| `multi` | 唯一 primary 和明确 refs，保留路径、role、required／primary 语义；完整性由对应格式规则检查 | 使用被确认的完整组合，不自行枚举 sibling 补全；缺少必需 ref 时拒绝完整内容读取 |
| `whole` | 根 scope、manifest／关键入口，以及格式明确声明的成员约束与引用范围 | 逐次打开均限制在该边界内；合法动态成员按同一规则进入，不列举或逐个签发 Grant |

whole 成员须能由内容 I/O／Provider 约束路径、角色和引用。格式名、`scope_exclusive` 或 `claim_policy=whole_scope` 单独不足；不能执行则报告不支持。System 复用组成契约，禁止复制 detector 或引入 glob／SQL 等规则。

NFS、FTP 与 MinIO 的单文件扫描和目录扫描共用模型组成识别规则。单文件只核对本次选中的主项，不枚举同级文件。模型声明外部依赖且本次无法核实时，不能沿用上次的完整证明。Deep 几何摘要不回填或提升组成完整性。快显消费已提交组成，执行发现变化时拒绝并要求重扫。

已登记多个成员的 `multi` 项不能用单个物理文件覆盖。例如 TIFF 已登记外置掩膜，重扫主图无法确认掩膜已删除。此时拒绝单文件替换，保留原记录。刷新已有项按登记组成执行，重新识别成员需扫描所在目录或提交完整 refs。

- **DAE。** 静态 Collada 1.4.0／1.4.1，原生 Range 仅读主 XML，最多 64 MiB。只匹配声明的父范围内 PNG／JPEG。URI 合法解码一次，保留原声明并核对大小写；拒绝 DTD、实体、外部模型、越界、缺失及超限。禁止枚举材质库或读取依赖字节。转换只核对冻结清单并使用同一主文件字节；MinIO 保留原生 object typed path，桶根、前缀与完整 refs 同规则。

- **STL。** `Model3DCompositionProvider` 有界证明无外部依赖，仅保存必需主 `model` ref 及独立 `format_info.stl.composition_complete`。读取、语法或预算失败原子保存不完整；deep `scan_complete` 与它独立。

- **自包含 GLB。** 同一严格 Provider 路线保存唯一主 `model` ref 和 `format_info.glb.composition_complete`。失败记不完整，缺原生 Range 不以摘要兜底；原始读取资格不授予转换任务准入。

- **静态 glTF。** 主 manifest 用原生 Range，最大 16 MiB；basic／deep 共用入口。仅精确比对本次观察的 buffer／image 路径及大小，不打开依赖。缺 Range、读取／解析失败或缺成员时仅保留主 manifest 候选及 `composition_complete=false`，不顺序读或用摘要补齐。

- **FBX 与 SKP。** FBX 限 Binary 7400 静态无贴图。有界 Provider 须证明无外部／内嵌媒体、动画、骨架、形变等未支持结构，后缀、文件头或转换成功均不能代替证明。成功仅保存必需主 `model`，失败记不完整；转换重核并暂存同一精确主文件，旧无冻结组成产物须重建。SKP 需通过容器、版本和完整性准入后才开放组成授权，Meta 不调用 Model3D Runtime 识别。

**单体模型的精确文件组成。** `single` 保留主文件 DataItem 身份，可含刚性匹配的本地贴图 refs，父目录及未引用文件不纳入。IFC 仅主文件；FTP IFC 固定快显 profile 覆盖几何与基础颜色。OBJ 沿已确认的精确组成读取。3DS 有界读取结构，`texture_refs` 须与持久 refs 的相对路径、大小写、角色和必需性精确一致；缺失、矛盾或越界时不完整。System 独立检查 Grant、Deny 及执行许可，组成变化须重新批准。同路径更新内容不改变组成摘要。

`boundary.file_composition={format,refs}` 与 `native_target` 互斥，每个 ref 有类型化 `target`、`role`、`required`、`primary`。唯一 primary 必需，所有 refs 同 Engine、同目录模型，且位于主文件父范围。FTP／NFS 绑定 file，MinIO 绑定 object；格式以各自已声明规则为准。只用已提交事实，不通过源端补齐或用 descriptor 去重结果证明完整性。

FTP／NFS／MinIO 的 IFC／3DS／DAE／OBJ 已接入精确组成执行授权，后续格式须逐项确认。事实投影、执行授权、原件读取及转换按消费者接入分别认定。FTP 使用完整授权和精确组成；凭据或配置缺失、损坏时拒绝旧路径。DAE 通过精确暂存和 Assimp→GLB，缺少冻结组成的历史产物不沿用。各格式与来源的真实覆盖见[模型与三维历史证据](testing/evidence/模型与三维历史证据.md)及[验收证据索引](testing/验收证据索引.md)。

`basis_state` 固定为 `complete | incomplete | needs_refresh | unsupported`。`complete` 只表示已有依据足以描述边界；其余状态的 `boundary` 与 `boundary_hash` 为 null，分别表示基础组成缺失、已有边界失效证据、或当前格式／引擎无法提供契约。现有持久事实无法证明完整时返回 incomplete，不补造成功扫描、版本或历史依据。`data_type=unknown` 本身不使一个已确定的原生 single 目标失效；是否完整取决于该布局实际需要的事实。

批量查询成功为 200；输入错误／请求体超限为 400／413，认证和权限为 401／403，依赖故障用实际 5xx 与稳定错误码，不回写缺失事实。System 按边界状态阻断相应办理或读取。需要识别时显式扫描，待持久化成功后再查询。

**FileGDB whole 事实。** NFS 的 `file + container + whole + filegdb` 须有 `scope_exclusive=true`、`claim_policy=whole_scope`，精确 .gdb 根、父链、`storage.physical_path` 与身份一致，且无范围外 refs。只投影 `boundary={layout:"whole",scope:{format:"filegdb",rule_version:1,root:EngineCatalogPath}}`，与 native_target／file_composition 互斥。合法内部成员按同一规则纳入；数量、内容、deep 索引与统计不改变摘要，根或规则变化不能继承旧 Grant。无 deep 索引时不得宣称空容器。现有接入限 NFS 上 System 直接授权与 Manager 子表读取；Catalog whole 业务签发与真实源 T4 分别认定。

**边界比对。** 共享实现对规范身份与布局、入口、refs、whole 规则进行一致性检查、排序与 SHA-256。按引擎比较路径，禁止统一小写、修剪或只看字符串前缀。排除规模、数量、内容 hash、mtime／ETag、扫描时间、行号和游标。manifest 以解析后的语义判断。

| 变化 | 授权处理 |
| --- | --- |
| 同目标内容更新、whole 原 scope 和规则内新增合法 OSGB／TIFF | 边界摘要保持不变；继续核验当前 Grant／Deny、真实成员和 Security |
| layout、根范围、规范入口、明确 refs 或成员约束变化 | 标出边界差异并阻止旧 Grant 绑定自动覆盖新范围；先完成识别核验，扩大许可须显式重新批准；同一 DataItem 上有效的 Deny 不因摘要改变而失效 |
| 缺少必需组成、已知边界失效或能力不支持 | 保留原规则与历史，阻断对应新办理／内容读取；刷新或支持补齐不自动恢复已撤销 Grant |

镶嵌 manifest 允许的 scope 外 DataItem 仍须独立判权，缺权拒绝完整预览。manifest、链接解析与实际打开共用同一受约束计划。

System 在权威写事务外向 Meta 取事实，事务内核验当前管理资格、规则和批准边界。显式批准绑定展示的预期摘要；可信重取发现变化返回 409，重展示差异并重新确认。Owner 用共享边界核对实际计划与当次授权，变化时重核或拒绝。SQL／文件 URL 的归属须经 Meta 身份和组成证明，不能凭名称或前缀推断。

**实施与验收。** 原生 single 覆盖 schema 下普通 table、MySQL database 下 table、MongoDB database 下 collection。使用独立项名及类型化父节点，关系表的 `storage.schema_name` 须与父节点一致；集合不要求 deep 采样。摘要区分 namespace 和叶类型，相同坐标文本不能跨类型继承批准。Manager 预览、手工剖析与历史结果读取复核同一原生绑定。文件与 whole 按格式规则认定。FTP IFC／3DS 固定 profile 有独立授权、实际读取、组成变化、撤权及清理证据；其他来源、格式、真实 I/O 与 Security 分别核验。[证据索引](testing/验收证据索引.md)。

System User 入口 `GET /api/v1/system/engines/{id}/data-items/{fingerprint}/authorization-facts` 要求当前 `system.engine_access_grant.read` 与引擎管理资格。用独立 Tenant Service 取事实后重新核对 User 和 Engine，缺目标或 Engine 不符返回 `404/authorization_target_not_found`；缺配置或依赖故障返回 503，不影响 Ready。页面只读结果不可作凭据，不回退至实时目录或浏览器自报。

T1 核 DTO、摘要、凭据和错误；Meta PostgreSQL 核持久身份、删除、租户隔离及 basic／deep 一致；System IAM PostgreSQL 核旧 Grant 拒绝、版本聚合、撤销和前向迁移（IAM、委托、审计）。按 Owner 分别运行 `make test-module MODULE=meta|system|common`。重启后真实 PostgreSQL 调用、跨模块 T4 及未明确支持的 multi／whole 仍须独立取证。

### Deep 扫描

Deep 在既有身份下补充可供其他模块消费的元数据，完成状态按 [Scanned Depth](#scanned-depth) 登记。

允许写入：

- `type_info.table.fields`、`row_count`、`primary_key`。
- `capabilities.indexing.indexes`。索引是访问/查询能力事实，不写入 `type_info.table`。
- `type_info.container.children`，仅记录容器直接 children，例如 ZIP entry、Excel sheet、SQLite table、GeoPackage layer。
- `type_info.document`、`type_info.media`、`type_info.graph`。
- `format_info.<format>`。
- `capabilities.spatial`、`statistics`、`extraction`、`semantic`、`partitioning`、`indexing`。
- `access_index`，例如 CSV 稀疏行索引。

Deep 可按 [Facts 读取选项](#facts-读取选项与扫描深度) 调用有界 Provider／reader。

- Info Provider 写元数据事实；样本、内容窗口、原文和缩略图不写入 `type_info`。
- 数据库 table 用 `EngineCatalogFactsProvider.DescribeEngineCatalogFacts()` 读字段、主键、索引；collection 可用 `DynamicSchemaSamplingProvider` 读采样字段和索引。
- 容器只登记直接 children。ZIP 中组件的临时组合预览由 Manager 负责，不写回 Meta。

单文件 deep 按已确认的格式和类型分派。SQLite／GeoPackage／UDBX／Excel 等 container 枚举直接子项，只在显式 child 上下文读表；`TableInfoProvider` 存在不改变父类型。文档按实际表解析可精化为 table。单项刷新须清除旧误判的字段、索引等内容派生分区并重建；容器解析失败须返回错误。

Deep 默认请求 `access_index`。由 Provider 判定格式支持和成本阈值，超过阈值可跳过索引。

`attributes` 只存源事实，禁止以 `metadata_extracted`、`deep_metadata_ready` 等阶段标记推断 deep 完成。

### DataItem 技术元数据搜索投影

Manager 独占全文搜索索引。Meta 在 basic／deep 或单项刷新提交后，从所有已登记 DataItem（含未变化项）用同一构造器生成技术快照。根、schema、database、bucket、目录等 node 不提交。

白名单含 fingerprint、引擎、项类型、名称、定位、命名空间或路径、已登记字段名称／类型／注释和规模。禁止发送完整 attributes、样本、原始记录、字段值和统计分布，也不为投影附加源读取。Manager 验证载荷、保护出口及持久投递终态；写入失败仅记录告警，扫描完成与索引成功分别验收。

统一写入口为 `POST /api/v1/manager/runtime/content-documents/batch_update`，`{"documents":[...]}` 每批 1–100 项，拒绝重复 fingerprint 和非法成员，单项仍批量提交。按 `payload_kind` 幂等覆盖各自完整快照，显式空值清理已失效字段，两类可任意顺序到达。身份固定为 fingerprint、Tenant、engine_id。技术快照写目录、结构、规模及 `projection_time`；正文经 Security 写正文、预览、hash、标题、作者、关键词、标签、正文统计和派生 metadata，以及 `content_projection_time`，不更新技术字段。Deep 各自提交；basic 和未变化项只投影技术事实。重复投递不产生新文档或累积旧字段。

关系库按命名空间在同次扫描缓冲，凑满 100 项或返回前提交。Manager 在保护 checkpoint 同一事务校验全批并登记，事务外只发一次 Meilisearch 任务，共用回执和终态，成功后才返回 204。`document_ids` 只存排序指纹，同租户在途成员重叠时拒绝。删除和保护清理等既有写入结束；超时、未知回执或失败沿持久恢复机制处理，不拆批重发。

源项消失按精确 fingerprint 删投影。整范围删除仅用于明确的范围操作。

Upsert 明确主键 `id`，允许首次创建（禁用 `skipCreation=true`）。意外缺索引时只建立本次快照，历史补录及完整恢复仍须确认范围。保护版本、任务登记和终态核查均适用。

历史集合补索引用 `POST /api/v1/meta/scan/run/manual`，`targets` 为精确 collection locator，选择 `basic + force=true`。事先说明并确认影响。创建执行，仅精确解析当前叶子低成本摘要，不读 Describe、动态样本或统计，不把附带字段升级为 deep。只更新目标轻量事实及扫描时间，保留旧深度，不扩大到 database、兄弟或祖先。完成后核 Manager 投递终态与同租户同引擎搜索结果。[已入库 item 的刷新输入](#已入库-item-的刷新输入)。

### 技术投影的检索消费与覆盖边界

当前结构搜索只读 `type_info.table.fields`。graph、keyspace、topic 等已有名称与路径投影；Neo4j 的 graph 标签、关系和属性未投影。代码支持、历史投递及字段可检索分别验证。

Manager `GET /search` 的 `results[].field_matches` 仅返回实际高亮命中的字段。元数据许可仅查字段名并返回 `name`／`highlights.name`；有当前内容读权时还可返回 `data_type`、`comment` 及其高亮。禁止返回未命中结构、附加采样或前端猜测；纯向量命中不声明字段命中。页面按需展开，转义源文本，只放行无属性 `mark`。

可选 `engine_id` 在全文与向量查询内同时过滤。沿用 Meta／Manager PostgreSQL、Manager 前端、Go 和 Swagger 标准门禁。

## Scanned Depth

`scanned_depth` 记录 Meta 已完成深度，是上层唯一判断字段。

| 字段 | 位置 | 说明 |
|---|---|---|
| `scanned_depth` | `meta_item` | 当前 item 已达到的扫描深度。 |
| `scanned_depth` | `meta_node` | 当前 node 范围已达到的扫描深度。 |

`scan_status` 单独表达过程，如 pending、running、completed、failed。

`scanned_at` 只在成功完成后更新，尚无成功时为空。失败、取消和执行起止写执行记录；无需按深度拆时间字段。

node 的状态属于最近一次覆盖该范围的执行。失败阻止本节点及同次覆盖的祖先成功或提升深度，兄弟范围独立。归属按完整路径，禁止用截断报告。空目录须收尾；单项／ref_groups 不更新父状态。

一次性迁移清空旧 running／failed node 混用开始时间的 `scanned_at`，保留状态、已完成深度和内容事实，后续成功重建时间。

`scanned_depth` 更新规则：

| 本次 scan_depth | 成功后 item.scanned_depth |
|---|---|
| `basic` | `basic`，但如果原来已是 `deep`，保持 `deep` |
| `deep` | `deep` |

同格式、同布局的 Basic 保留已确认的 deep 类型、深度与增强事实，只合并目录事实。身份重识别改变布局时按本次实际深度登记；single→multi 保留 primary 身份，whole 始终按根定身份。

## 覆盖策略

`force=false` 为默认值，按[是否需要扫描](#是否需要扫描)判断深度与新鲜度；`force=true` 重建本次深度对应的元数据。解析器升级或规范调整后的重建沿此入口，不增设 `refresh_policy`、`if_stale` 或 provider version 策略。

## 是否需要扫描

按顺序判断：目标不存在、显式 force、尚未达到所需深度（basic 时 none／空，deep 时非 deep）、源数据时间晚于最近成功的 `scanned_at`、或源大小变化，均须扫描；其余跳过。

| 来源 | 低成本变更依据 |
| --- | --- |
| 对象／文件 | 优先比较 catalog 的 `last_modified_at`／`data_updated_at`，缺时间可比较 size；ETag 可增强判断，无强依赖。 |
| 数据库 | 优先比较表 `last_modified`，否则用可得 row_count／size 辅助。没有低成本事实时，已有且已达深度的目标默认跳过，需重建可显式 force。 |

## 扫描目标

engine 从显性结构 root 开始；node 从选中的 `meta_node` 开始。root node 与 engine 范围相同，其 ResourceLocator 的 path 为空，保留 `type`、`node_id`，不能把展示名作路径。item 只刷新该数据项及其组成。

可直接提交 `engine_id`、`node_id`、`item_id`，也可通过 `targets` 提交完整 locator，如 `addp://engine/1/path/addp/shp/farmland.shp?type=object&item_id=100`。`type` 表示 catalog 术语，`node_id` 与 `item_id` 互斥，无需额外 `target_type`。路径与组成见[扫描目标字段](#扫描目标字段)，解析与拒绝规则见[ScanSelector 与 ScanScope](#scanselector-与-scanscope)。

### 已入库 item 的刷新输入

CSV／TSV 单项仅在 `single + table + deep` 接受 `encoding`（utf-8、gbk、gb18030、utf-16le、utf-16be）与可选布尔 `has_header`。可分别提交；false 表示首条是数据。省略时单项和目录重扫复用已提交设置，无事实时表头默认 true。请求随 manual execution 冻结，Worker 用共享 reader，BOM 优先。解析并成功持久化后原子替换实际编码、`type_info.table.native.has_header`、结构和索引；失败保留旧摘要。Manager 刷新后回读同一事实，预览共用该事实。

选项／范围非法返回 `400/scan_delimited_options_invalid`；JSON 解码失败沿用 Meta `scan_request_invalid`／Manager `invalid_params`，不回显输入或原错误。

已入库 item 按下表还原输入，禁止枚举兄弟以改边界。统一扫描入口按本次深度执行，直接单项刷新申请 deep；已知文件 basic 复用已登记组成和唯一 processor，不重新探测、提取正文或计算 hash。边界重识别须扫描必要目录或提交完整 refs。

刷新输入规则：

| item layout | refresh 输入 |
|---|---|
| `single` | primary content。优先使用 `attributes.storage.physical_path`，没有时使用 `meta_item.full_name`。 |
| `multi` | 完整 related refs。必须使用 `attributes.item.refs` 中的所有 content path 作为 provider 读取输入；`meta_item.full_name` 只是 primary content，不能替代 refs 集合。 |
| `whole` | whole scope 根范围。优先使用 `attributes.storage.physical_path` 或 `meta_item.full_name`。 |

Meta deep 刷新、Manager item 刷新、Transfer 等模块的内容读取计划共用上表。item refresh 更新 attributes、字段、format info、access index 及横切能力；layout、refs 或 full_name 有误时，须显式从 node 重扫，由 detector 重识别身份。

目录 force 成功识别并提交后，按本节点已识别全名软删缺失直接项。同路径重新出现按原指纹恢复。[血缘失效与历史保留](addp数据血缘能力规范.md#33-当前投影的写入语义)。

递归 force 另按同租户、同引擎持久父子关系，事务内软删已消失、已变为文件或已忽略的子树节点及数据项。非递归仅对账直接项；目录重新出现时恢复原身份。

multi 的 `storage.physical_path` 即使指向目录，也不能替代完整 refs 或作为普通文件读取。

## 默认组合

以下为实际创建扫描执行的入口。浏览已登记资源的行为见[Manager 边界](#manager-边界)。

| 场景 | trigger_type | scan_depth | force |
|---|---|---|---|
| System 新建引擎后立即扫描 | `manual` | `basic` | `false` |
| System 定时扫描 | `scheduled` | `deep` | `false` |
| Meta 前端手动扫描 | `manual` | 用户选择，默认 `basic` | 用户选择；已扫描范围重新扫描默认 `true`，首次扫描默认 `false` |
| Meta 前端定时扫描 | `scheduled` | 用户选择，默认 `deep` | 默认 `false` |
| Manager node 行内刷新 | `manual` | `basic` | `true` |
| Manager node 详情深度扫描 | `manual` | `deep` | `true` |
| Manager item 刷新 | `manual` | `deep` | `true` |
| Transfer 写后、持续同步首次扫描、结构审批补扫 | `manual` | `deep` | `true` |
| 已提交成果的首次新项识别 | `manual` | `basic` | `true` |

扫描／重新扫描先显示引擎、精确目标、深度及 force。单项用共享选择器原样提交完整 `targets` locator，顶层／批量用 `catalog_paths`；不得扩大为父级。提交走同一 manual execution，不创建调度任务。

手动选择从实时 Engine Catalog 读取，包括尚未入库的目录或叶子。提交目标自身的类型化 locator，不伪造 Meta ID。浏览不触发读取内容、扫描或授权；解析和选取失败不回退到父级。

手动默认 basic。组成授权所需的完成条件见[元数据身份与授权事实接口](#元数据身份与授权事实接口)。

两类产物入口的来源、权限与完成判据分别见[Transfer 产物扫描](#transfer-产物扫描)与[已提交成果的冻结与新项证明](#已提交成果的冻结与新项证明)。

## Manager 边界

Manager 按已登记 `scanned_depth` 和格式对应的读取契约展示预览。只有 basic 元数据或缺少索引时，按格式展示可读材料或提示用户显式刷新；已索引源发生变化时须待刷新后重读。打开预览不发起 deep execution。Manager 不用 `attributes.capabilities.extraction.metadata_extracted`、`format_info`、`type_info` 或 `access_index` 的个别字段推断 deep 成功。可选事实是否支持或因成本跳过由 Meta 与 Provider 决定。

节点详情通过 `POST /api/v1/meta/scan/run/manual` 提交当前 node 的完整 locator，如 `addp://engine/1/path/public?type=schema&node_id=100`，来源为 `manager`。深度与强制选项见[默认组合](#默认组合)。只有 root 的结构范围等同整引擎，实际可读范围仍按[Manager 授权范围刷新](#manager-授权范围刷新)核验。
行内与详情刷新共用等待流程：提交冲突与执行失败分开反馈，成功后回读本次目标节点及祖先。当前选择变化不改执行范围，回读不得覆盖新选择。[Manager 交互规范](../../manager/docs/数据预览与资源树实现规范.md)。

文件范围观测只公开固定 `ScanExecutionResponse.scan_progress`。阶段为 discovering、identifying、processing、finalizing，操作为 listing、identifying、enriching、hashing、extracting、saving、indexing，以及下述 cleaning_index。路径仅为引擎内相对路径，不含挂载、连接或 locator query。

范围内按 fingerprint 去重。非 whole 项归主文件实际父目录，祖先发现转交该目录；已认领组件不登记为 single。Force 回收只作用于当前范围。

旧组件在原持久化事务内按精确 ID 分批删。提交后用 `DELETE /api/v1/manager/runtime/content-documents`，固定 `engine_id`，重复 `document_id` 传 1–100 个指纹，不混用 schema、bucket、path_prefix 或 data_item_type。Manager 检查重复、空白、长度及控制字符，按原有投递确认外部终态。204 才算完成，503 保留未决，Meta 不自动重试。

`cleaning_index` 用 `index_cleanup_total`、`index_cleanup_completed`、`index_cleanup_failed` 统计指纹，应逐批检查取消并更新。完成须有成功回执；未确认批次不证明任务取消，也不改变数据项扫描结果。

- `files_discovered`、`directories_discovered` 为去噪后的物理条目数，目录含起点。枚举、组合与计数共用一次清单，`files_total_known` 在清单完整后置真。
- `items_planned` 为实际计划处理的逻辑项。仅识别完整且无清单／识别错误时 `items_total_known=true`。`items_completed = items_succeeded + items_failed`，未变化项算已处理；尚未处理不算成功。`metadata.items_scanned` 同样按逻辑项，例如 TIFF 单文件加 TIFF＋MSK 共三个文件、两个项。
- `current_bytes_read`／`current_bytes_total` 只描述当前文件指纹读取，切操作清零；读取中持续更新并检查取消。
- `current_range_bytes_read`／`current_ranges_read` 只计当前项属性提取的实际 Range 返回字节与有数据的流，每流计一次、重读按实际 I/O，空流、EOF、心跳不递增。切换操作或数据项归零，各次范围打开及读取前检查取消。
- `last_progress_at` 只随阶段、操作、清单、计数或字节推进，不随租约心跳。前端区分耗时与无新进展，后者不判失败。
- 总量未知用不定进度；已知时比例只按逻辑项，成功前不显示 100%。终态保留快照，回读独立显示收尾状态。
- 当前执行、历史范围状态和索引投递各用自己的事实。[Scanned Depth](#scanned-depth) · [技术投影交付](#dataitem-技术元数据搜索投影)。

| 用户操作 | 扫描与回读 |
| --- | --- |
| node 行内刷新 | 异步 basic 重新枚举授权范围，发现 node／item；不开文件或对象做内容增强。 |
| node 详情深度扫描 | 一次 deep 扫描覆盖获准的本节点及下级，补齐各 item；不逐项派发。 |
| item 刷新 | 仅为当前已知项创建一条 deep execution。前台等待成功后回读元数据及预览，无后端同步扫描入口。 |

目标按选中对象解释：engine root 对应引擎范围，schema／database／bucket／prefix／root／dir 对应 node，table／collection／graph／object／file 对应 item。不得默认扩大为全引擎。Meta 按[已入库 item 的刷新输入](#已入库-item-的刷新输入)还原 single、multi 或 whole；只读 Shapefile 主文件会丢失组件字段或空间信息。

正文提取、content hash 和 access index 由 Meta deep scan 与 Provider 生成。basic 或未变化跳过时也可从已登记事实提交无值技术投影。Manager 不旁读源内容补写局部 attributes；搜索索引仅经 Manager 正式内容接口写入。

## API 约束

一次性手动扫描使用 `POST /scan/run/manual` 创建 execution，再通过任务监控查询进度与结果。请求至少提供[一种目标选择器](#scanselector-与-scanscope)，各目标的形状与组合约束见[扫描目标字段](#扫描目标字段)。例如按已知数据项显式重建：

```json
{"item_id": 100, "scan_depth": "deep", "force": true, "trigger_type": "manual", "source": "meta"}
```

`scan_depth` 只接受 basic／deep，`force` 默认 false；`trigger_type` 在新执行与公共表均限 manual／scheduled。来源模块由可信入口确定；普通入口省略时按入口填充，受保护的服务提交须提供可核验的生产来源。不保留 full／shallow 或同步执行路径。

### Develop 产物自动扫描来源
扫描提交仅登记 execution。产物先确认 Owner 已持久化并形成成功收据，再按精确范围等待扫描终态、回读目标及需要的父执行关联。失败或缺回读证明分别按生产方规则处理。[生产来源与产物扫描](tasks/生产来源与产物扫描.md)。

Develop 使用原手动入口提交持久成果与 `parent_execution_id`。Meta 核验专用 Develop 服务身份、同租户 running workflow 和精确产物，在创建事务中继承发起主体。仅扫描完整叶子与明确内容引用，不创建 ScanTask、不继承数据授权或放宽一次性执行读取。见[Develop 产物自动扫描的执行归属](tasks/生产来源与产物扫描.md#develop-产物自动扫描的执行归属)。

其他生产来源沿各自契约：

- [Manager 栅格 mosaic](tasks/生产来源与产物扫描.md#manager-栅格-mosaic-产物自动扫描的执行归属)只接受 addp-manager，在创建事务核对直接父 UUID、lease、完整主体和本 attempt 持久化的唯一 dataset 目录，执行 deep + force。收尾时在当前扫描 lease 事务核对本次精确目录形成的 `raster_mosaic + whole`、deep 及扫描时间不早于本次开始，再用 Meta 树转换器生成身份 locator；缺失则不记成功。仅 Manager 能按有效父执行与持久关联回读专用回执。用户专业读取另需 Meta Permission 和本人归属。
- Manager 矢量瓦片集沿[生产执行与后台扫描的来源](tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)，按 `source=manager`、直接父 UUID、当前 lease／attempt 与实际 PMTiles 路径核对精确内容引用，无 mosaic whole 回执。
- Transfer 写后、首次扫描和审批补扫的来源、claim、拒绝及回读要求集中在[Transfer 产物扫描](#transfer-产物扫描)。
