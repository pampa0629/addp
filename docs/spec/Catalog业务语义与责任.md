# Catalog 业务语义与责任

[返回企业资源目录实现规范](addp企业资源目录实现规范.md#三业务语义与责任模型)

本文只维护 Catalog 自有的语义关联、责任关系、候选审核和业务授权决定。专业定义、资源 Grant、成员关系和实际访问分别归 Standard、Model、System 与 Owner。

## 一、Standard 语义关联

Catalog 只保存软引用、关系角色、验证版本和审计。Domain、Glossary Term 和 StandardMapping 不复制 Standard 定义。`curated` 及以上需要有效主域，Standard 五类平台／租户公共对象无 Owner domain_id 时按正式例外处理。

StandardMapping 是独立可审核事实，至少含 `id、tenant_id、catalog_entry_id、component_id、element_id、element_revision_id、source、confidence、evidence、review_status、version`。候选必须绑定属于 element 的已发布 revision；人工或 Copilot 只能产生 `proposed`，只有 `approved` 计入覆盖率和数据字典。同一组件最多一个 approved，新批准在同一事务撤回旧映射并推进版本。certified 条目必须先撤销认证。名称、编码和修订号向 Standard 批量读取，不在 Catalog 落库替代事实。

专业责任保持单一 Owner：Model 维护 Entity／LogicalTable／MetricImplementation，Standard 维护标准定义、主域、分类、单位和依赖，Catalog 只展示并保存关系审计。

## 二、责任关系与治理队列

`catalog.responsibilities` 只引用 System 主体和组织身份：每条目最多一个 accountable_department、business_owner，`curated` 及以上必填；data_steward 可多个且至少一个，technical_owner 可选。Project Group 仅用于协作、草稿、评审和治理任务，不替代长期责任。

责任对账按 Tenant 批量读取 active／needs_transfer，写回时锁定条目、主体、角色和当前版本。失效主体置 `needs_transfer` 并创建一条 `responsibility_transfer`，重复对账复用同一 open 任务；主体恢复则结案并推进版本。纯名称变化只刷新快照和搜索任务，不改变责任状态。

治理队列要求 `catalog.entry.read + catalog.entry.update`。具有 `catalog.inventory.read` 的治理人员可发现责任失效条目，修复必须提交完整责任和 version，不能派生责任、源读取或共享批准权。审计保留角色、主体、前后状态、原因和时间。

## 三、责任与实际数据授权

Catalog 保存业务决定和不可变绑定，System 独占 Grant、管理范围和访问裁决。负责人确认用途，数据管理员界定范围，技术维护者核可执行性，三者都不自动获得源数据读取权。Meta 已扫描的原生 table 是当前来源范围，来源、引擎、路径、格式和 `expected_boundary_hash` 必须在签发前重核。

### 业务确认与候选

`POST /entries/:id/sharing_decisions` 需要当前 Tenant 负责人、`catalog.entry.read`、`catalog.sharing_decision.create`、条目版本、接收方、期限、用途和边界摘要。服务端按条目→来源→责任加锁，决定、审计、版本、原 Principal／Membership／授权版本和冻结目标原子写入。相同编号、同主体、同参恢复原记录，异参冲突。

候选接口分别处理接收方和办理范围：

- `GET /entries/:id/sharing_recipient_candidates` 只返回同 Tenant 有效 user／project_group 的安全名称和状态。
- `GET /entries/:id/sharing_decision_candidates` 需办理权限和引擎管理范围，返回当前来源、精确 target、fingerprint、boundary_hash，不返回用途或编辑能力。

候选锁外读取、响应前重核可见性、权限、来源、责任和绑定版本。已有 Grant 只有 `system.engine_access_grant.read` 才能观察，不能用候选或历史决定代替当前 Grant。

### 受理、办理与恢复

受理提交前的责任移交、弃用、重绑或来源变化必须重新确认；System 持久受理事务提交后才进入五分钟办理窗口。重试不刷新窗口，过窗或结果不明只查原请求和签发事实，不能把超时写成未签发、自动续期或重建。`accepted/closed/unknown` 等状态由 System 返回，Catalog 只保存原绑定和进度标记。

Catalog 受理先提交不可变绑定，再调用 System fulfillment accept。请求或回执未知保持 pending 并保护依据。恢复按原 request_id、原决定、原主体、原窗口同参核验，不接受手填目标或新责任。定向清理只关闭明确不存在或明确过期的请求，其他失败继续待办。

### 历史与页面

共享历史和本人办理历史均按当前 Tenant、条目可见性、办理权限和原引擎管理范围读取。名称解析失败降级安全显示，历史决定不因当前主体变化而伪造当前资格。页面切换、失权、来源变化或迟到响应清空旧候选和结果。

## 四、独有边界与验收

Catalog 不读取源库、不执行专业 SQL、不生成 Grant、不因目录可见或责任关系授予内容访问。标准映射、责任治理、业务决定、候选、受理、恢复、撤权和名称解析分别验证权限、版本、并发、失败语义、审计和清理。真实 System→Owner→源读取链路、跨租户、成员退出、责任恢复和 partial failure 需独立验收。

## 兼容旧链接
历史章节已归并到现行主题，以下锚点用于旧链接定位。
<a id="catalog-业务语义与责任"></a><a id="三业务语义与责任模型"></a><a id="31-standard-语义关联"></a><a id="standardmapping-候选与审核"></a><a id="standardmapping-展示与精确读取"></a><a id="旧映射迁移"></a><a id="专业关系归属"></a><a id="32-责任关系"></a><a id="责任治理队列"></a><a id="321-责任与实际数据授权"></a><a id="授权职责与直接授权"></a><a id="责任历史与来源身份"></a><a id="业务确认与不可变决定"></a><a id="接收方选择与办理候选"></a><a id="准备绑定与可信依据"></a><a id="本人办理历史"></a><a id="受理分界与办理窗口"></a><a id="受理核清与自动续办"></a><a id="共享历史与签发结果"></a><a id="业务授权工作区"></a><a id="接收方名称解析"></a><a id="33-个人目录视图收藏与关注"></a><a id="34-project-group-目录集合"></a><a id="35-推荐继任关系"></a>
