# ADDP 本体定义与发布规范

本文定义 Ontology 的租户本体、修订、冻结包、投影、激活、语义读取和平台能力消费。专业来源与跨模块绑定见[Ontology 最小设计契约](../plan/ADDP%20Ontology最小设计契约.md)。关系声明不等于业务实例事实，试算不等于生产指标。

## 1. 三层语义

| 层次 | 权威事实 | 禁止混淆 |
| --- | --- | --- |
| 平台能力 | PG active 定义、Manifest、System 权限 | 不把 Tenant 本体当平台能力 |
| 租户领域 | Tenant 原生定义及明确 owner 引用 | 不把来源读取结果复制成本体 |
| 运行时事实 | 数据 owner 在当前对象、时间、范围和完整性下的读取结果 | 不把 unknown 补成 false/zero |

缺席、拒权、不可达、来源不存在、版本变化和观察不完整必须分开表示。Ontology 自身 PG/FalkorDB 必需，其他 owner 缺席只阻断依赖当前操作。

## 2. 原生定义与编译

本体由类、属性、继承、关系、分类条件和受限规则组成。编译拒绝继承环、悬空引用、逆关系冲突、类型错误和重复身份。CEL 只允许布尔/字符串、等值、逻辑和有限集合成员判断，禁止宏、算术、动态类型、时间、正则、任意函数、网络、文件和数据库访问。

规则输入事实与分类输出都使用四态：`known`、`absent`、`unknown`、`invalid`；分类输出为 `matched`、`not_matched`、`unknown`、`error`。完整读到空集合与只读第一页不同，不能用模型补齐。

定义使用规范化 JSON、SHA-256、Tenant、本体、revision、generation、activation_version、内核和编译器版本冻结。来源、覆盖说明、契约和编译器变化都属于新快照。

## 3. 修订、投影和激活

PG 保存定义、修订、冻结包、审计、投影和 active 指针，FalkorDB 只保存确定修订的关系投影，不存凭据。生命周期为 `draft → in_review → published → withdrawn`。只有 draft 可改，published 冻结且不等于 projection ready 或 active。

- 创建、保存、提交、退回、发布、撤回都带精确 version CAS，冲突不自动重试。
- 发布在事务内冻结内容，创建 bounded execution、generation 和 activation_version。构建前从冻结快照恢复，激活前复核授权、lease、撤回和版本。
- ready、active、审计和 execution success 只在完整投影和基线通过时原子提交。失败、取消、失权、过期或部分图不激活，旧 active 保持。
- 只允许对已 published、旧 execution 已终结的 failed generation 显式重建。请求必须带 revision、失败 generation 和 activation_version，使用当前请求人新 execution，不改写旧定义、授权、图和首次记录。
- FalkorDB 只走唯一 go-redis 路径，每请求独占可取消连接并设置非零 timeout。断连不重放，容量满拒绝。自动历史清理、ready 主动替换和 pending 自动收敛未交付。

## 4. 管理 API 与页面

唯一前缀 `/api/v1/ontology`，管理路由只接受当前 Tenant User Access Token。`ontology.revision.read/update/publish` 与 `system.execution_authorization.create` 分别控制读取、编辑、发布/撤回和执行授权。Delegated/Service Token 不能调用管理路由，发布不借用平台 runtime 身份。

| 方法 | 路径 | 语义 |
| --- | --- | --- |
| GET | `/ontologies`、`/ontologies/{id}` | 当前 Tenant 本体头与分页 |
| GET | `/ontologies/{id}/revisions` | revision/version/status/digest/首次 generation |
| POST/GET/PUT | `/ontologies/{id}/revisions`、`.../{revision}` | 创建、读取、CAS 更新草稿 |
| POST | `.../submit`、`return`、`publish`、`withdraw` | 显式状态转换 |
| POST | `.../rebuild` | 带失败 generation 和 activation_version 的显式重建 |
| GET | `.../projections/{generation}` | 投影状态、前驱和激活基线，不含 graph key/lease |

发布或重建成功只表示 202 已准入，不表示 active；调用方必须回读。Console 路由为 `/ontologies`、`/ontologies/new`、`/ontologies/:id` 和 revision 详情。保存、状态转换和发布冲突返回 409，不覆盖本地编辑。

## 5. 语义读取与试算

`ontology.classes.list`、`ontology.class.context` 与 `/semantic/classes`、`/semantic/classes/{class_id}` 只接受 Tenant User 或精确 `ontology.semantic.read` Delegated Token。先在 PG 只读快照核对 published、ready、revision、generation、activation_version、digest，再返回类、祖先、属性、显式关系和直接规则；不查业务实例、不执行规则、不接收任意 Cypher。目录最多 64 项，响应 128 KiB，超限失败；未激活／版本变化 409，跨 Tenant/不存在 404。

`/semantic/rules/{rule_id}/trial` 是无持久化的 hypothetical 四态试算。输入绑定 revision/generation/activation_version，最多 16 项／96 KiB。认证、Tenant、成员、权限变化或重取失败清空输入和结果。

单记录正式求值必须通过冻结 `service_binding`，绑定私有 QueryService、消费版本、对象 ID 和输出字段。Service 以机器身份读取，核当前 User 权限、保护状态、版本、唯一匹配行和未保护字段；无法确认返回 unknown，不泄露原值。委托调用只允许一次消费，原用户或 Delegated Token 不转交 Service。

## 6. 平台定义、来源与发布

平台定义由 Git 固定提交编译到 PG，禁止上传在线改稿、Tenant=0 伪平台或从 Swagger/数据库生成。`transfer.review.json` 绑定概念、关系、条件、效果、排除效果、事实入口和未建模范围。公共 T0 与 Ontology T1 分别核工作区、指定提交 SHA、摘要和锚点；来源不一致阻断发布，禁止联网补取或跳过。

`make test-platform-review BASE_REF=<ref>` 使用实际合树核来源。修订可跳号但只能前进或保持，同一修订的规范化快照必须一致。仅排版或 JSON 键顺序变化不改变快照，来源或契约变化必须人工复核并发布新修订。

平台只读入口 `/platform/definitions` 和 `/{capability}` 需要不可委托的 `ontology.platform_definition.read`，默认仅平台管理员。语义消费仍按 Tenant User 或精确 Tool Scope 判权。历史旧 schema 保留审计但在新修订激活前拒读，不提供 JSON 回退。

每项依据保存 owner、类别、稳定身份、位置、用途、版本和摘要。运行时依次核对 capability head、active revision、digest、ready generation 和 activation_version，再读取同一 FalkorDB generation。图故障不得只返回 PG 语义，也不得混入中途新版本。

## 7. 发布存储与 fencing

`platform_capabilities`、`platform_revisions`、`platform_revision_events` 和 `platform_projections` 独立管理平台聚合。revision、规范化内容、SHA 和审计同事务保存，修订与审计不可更新删除。每次尝试新建 generation，building/ready/failed/superseded 明确区分。激活时比较最新修订、generation、摘要和基线，迟到结果不能激活，旧 active 保持。

System 只接受能力身份、正数 revision 和摘要，不接受 Tenant、graph 地址或自报主体。Backend 启动时只编译随部署交付的定义，在自身 PG/FalkorDB 正常且 System 注册成功后尝试一次；失败不后台重放，不改变通用 Ready，后续部署才产生新尝试。

## 8. 验证边界

最低验证覆盖草稿并发、发布／撤回、失败重建、权限隔离、冻结快照、版本 fencing、图投影、语义试算、Service 单记录求值、来源 SHA 和历史拒读。代码、构建、Platform consistency 或图 ready 不能替代真实用户页面与产品消费验收；未执行的 owner、浏览器、Hosted 和物理效果保持未覆盖。

<a id="一、语义层次与依赖"></a><a id="二、原生定义与语义内核"></a><a id="三、修订、投影与激活"></a><a id="四、管理入口与建模页面"></a><a id="五、原生定义消费与假设性试算"></a><a id="单记录业务求值"></a><a id="六、平台定义来源与编译"></a><a id="七、平台记录、机器发布与激活"></a><a id="八、平台能力与图依赖消费"></a><a id="条件取证路径"></a><a id="九、transfer-创建条件与复核"></a><a id="9.1-独立的-transfer-运行与结果语义"></a><a id="十、outdoor-定义夹具与验证边界"></a><a id="验证要求"></a>


<!-- 兼容旧链接：主题已归并到现行规范，保留旧锚点。 -->
<a id="91-独立的-transfer-运行与结果语义"></a>
<a id="一语义层次与依赖"></a>
<a id="七平台记录机器发布与激活"></a>
<a id="三修订投影与激活"></a>
<a id="九transfer-创建条件与复核"></a>
<a id="二原生定义与语义内核"></a>
<a id="五原生定义消费与假设性试算"></a>
<a id="八平台能力与图依赖消费"></a>
<a id="六平台定义来源与编译"></a>
<a id="十outdoor-定义夹具与验证边界"></a>
<a id="四管理入口与建模页面"></a>
