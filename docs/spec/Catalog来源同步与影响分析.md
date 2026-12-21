# Catalog 来源同步与影响分析

[返回企业资源目录实现规范](addp企业资源目录实现规范.md#五meta-dataitem-可恢复变化契约)

## 五、Meta DataItem 可恢复变化契约

### 5.1 唯一传输路线

Meta 在 DataItem 新增、摘要更新或失效事务内追加 `meta.data_item_changes`。以下 feed 使用本 Tenant 的 addp-catalog Service Token。

```http
GET /api/v1/meta/data-items/changes?after_cursor={opaque}&limit=200
```

空 `after_cursor` 表示从该 Tenant 的变化历史起点读取。`limit` 默认 200、最大 500。响应：

```json
{
  "schema_version": "meta.data_item_changes/v1",
  "changes": [
    {
      "change_id": "opaque-id",
      "operation": "upsert",
      "source_identity": "sha256-fingerprint",
      "source_version": "00000000000000000042",
      "observed_at": "2026-08-26T10:00:00Z",
      "snapshot": {
        "name": "orders",
        "item_type": "table",
        "engine_id": 12,
        "item_id": 34,
        "scanned_depth": "deep"
      }
    }
  ],
  "next_cursor": "opaque-cursor",
  "has_more": false
}
```

变化仅 `upsert|missing`，身份取 DataItem fingerprint，行 ID、路径和扫描 execution ID 仅作技术事实。

change_id 与 cursor 原样保存回传，source_version 为 20 位零填充十进制字符串，只比较等值与顺序。

物理 ID 只标识变化。六个来源各自在业务事务中按租户和变化流更新计数行，持锁至事务结束，用同一行产生的 feed_seq 作为分页进度和 source_version。共享检查点的资源类型共用一个序号空间。历史记录沿用原 ID 的数值，升级时暂停写入及拉取，按租户初始化已提交的最大序号，不重排历史。精确引用的摘要与变化版本须从同一读快照获取。计数更新和日志写入随业务一起回滚，不跨模块持锁。

日志暂无时间保留窗口，首次迁移原子回填 upsert，新库通过同一 feed 重建。

PostgreSQL／MySQL 的 `meta_item` 行级 trigger 是唯一捕获点。Repository、批量 SQL、软删、恢复和硬删均同事务自动追加最小当前行快照；不远查 System 或增加应用层 append、回调或双写。

### 5.2 幂等消费与检查点

`catalog.source_checkpoints` 按 {tenant_id, source_module, feed_name} 唯一。各已接入 feed 的单批事务依序：

1. 按 `source_version` 忽略重复或倒序变化；
2. 幂等创建或更新 CatalogEntry、SourceBinding 和组件；
3. 写入 Catalog 自身投影任务；
4. 推进 checkpoint。

失败不推进，从原 cursor 续拉。依赖失败单独记同步滞后，不影响 Ready。

锁序为 checkpoint→按 UUID 升序锁本批条目→按 UUID 升序锁当前 SourceBinding。绑定移至未锁条目则整批回滚重试。编目、治理、责任及重绑沿聚合顺序，不反取 checkpoint。锁内不跨 Owner 调用，不覆盖弃用及责任历史。

管理员可重置 checkpoint 到历史起点，沿同一 feed 和幂等处理器对账。

后台同步以 `addp-catalog` Platform Service Access Token 调 `GET /api/v1/system/runtime/tenants` 发现已初始化的 active Tenant。须同时具备 Platform Service Context 和 `platform.tenant.read`；面向平台用户的 `/api/v1/system/platform/tenants` 不接受服务令牌。System 不可达时延后重试，不阻止 Catalog 启动。

### 5.3 其他 owner 读取契约

跨 Owner 读取按用途选择身份。**机器摘要**只供精确显示、写入校验及对账。**专业详情与关系**由当前 User 调 Owner 的权限入口，按无权、缺失和依赖故障分别展示，不改用机器身份代查或复制到索引。字典、域树及 Quality 最小投影等专用机器调用按各节明确边界。

以下精确引用每批最多 200 个。

- Meta：按 fingerprint 批量解析当前 DataItem 摘要；
- Standard：按 `{object_type, id}` 批量解析 Domain、Glossary、Element 的存在性、状态、版本和显示摘要；
- System：按 `{subject_type, id}` 批量解析 Department、User、Project Group 的存在性、状态和显示摘要。`user.id` 使用全局稳定 User ID，不保存 Tenant Membership ID；只有该 User 的 Principal 和当前 Tenant Membership 均有效时才允许建立新责任关系。Project Group 只用于目录集合协作范围的当前名称解析，不进入责任候选。

请求仅含精确 ID，Tenant 由 Bearer 派生，核 addp-catalog Client 与 Owner Permission。按序返回 found、referenceable、状态、版本及最小摘要。跨 Tenant／不存在为 found=false，存在但不可新关联为 referenceable=false，仍可展示或移交。专业来源的实时摘要解析沿同一身份、精确匹配及隔离规则，专用响应见各小节。变化只走 feed。

### 5.4 Model 专业资源变化与动态引用

已持久化的 Entity／LogicalTable 分别建 `business_entity`／`logical_model` 条目，初始状态为 `discovered＋inventory`，专业审批独立。Model 在聚合根创建、版本推进或删除的同一事务由 PostgreSQL trigger 追加 `model.catalog_resource_changes`。属性写入推进 Entity 版本，逻辑字段、关系、层级和指标实现推进 LogicalTable 版本。

以下接口均使用 addp-catalog Tenant Service Access Token 与 `model.catalog.read`，每批最多 200 项。变化接口返回 `model.catalog_resource_changes/v1`、十进制 `source_identity`、20 位 `source_version`、`observed_at`、快照和 `upsert|missing`。解析接口按精确 `source_type＋source_identity` 返回 `found`、状态、版本、摘要及详情路径，不收 Tenant ID、User Token、Internal API Key 或 Tenant Header。两者沿[幂等消费与检查点](#52-幂等消费与检查点)执行，完整 Model 详情和关系仍由当前 User 实时读取。

```http
GET  /api/v1/model/catalog-resources/changes?after_cursor={opaque}&limit=200
POST /api/v1/model/runtime/catalog-references/resolve
```

最后快照只用于列表和失效解释。Model 失联只使动态部分不可用并延后同步，不影响目录编辑和 Ready。

### 5.5 Standard 五类专业资源变化与动态引用

Glossary、Element、CodeSet、Document、MetricDefinition 分别建 `glossary`、`element`、`code_set`、`standard_document`、`metric` 条目，均可有草稿。修订、码项、文件与提炼候选不另建档，Meta 文件身份保持独立。

`GET /api/v1/standard/catalog-resources/changes` 拉取 `standard.catalog_resource_changes/v1`。身份及影响摘要的修订／子项由 Owner 同事务捕获，补发存量并沿[幂等消费与检查点](#52-幂等消费与检查点)处理。`POST /api/v1/standard/runtime/catalog-references/resolve` 使用 addp-catalog 与 `standard.catalog.read`，按[其他 owner 读取契约][doc1]解析 1–200 个类型与身份，返回最小摘要和路径。语义关联仍走 `/references/resolve`，完整定义、修订、下载和关系由当前 User 读取。

发布与生效独立。摘要取当前生效修订，无则取最高并标未生效，冻结引用仍取原修订。实时读取按请求时点解释，索引保留观察时点；`definition_complete` 按类型规则判断，撤回不自动弃用，删除只产生来源 `missing`。

### 5.6 Service QueryService 专业资源变化与动态引用

QueryService 创建即凭正式快照、稳定 ID 和 Consumer Descriptor 建 `data_service`。`active|inactive|error` 沿同一身份，只有物理删除产生 `missing`。GraphQueryService、TileService、RegisteredService 在消费契约稳定前不建档，也不从管理 DTO 推断。

PG trigger 捕获 `service.query_services`，首次回填 `service.catalog_resource_changes`，以变化序号作版本并使用独立 checkpoint。以下接口限 addp-catalog 与不可委派、不可定制的 `service.catalog.read`：

```http
GET  /api/v1/service/catalog-resources/changes?after_cursor={opaque}&limit=200
POST /api/v1/service/runtime/catalog-references/resolve
```

解析接口按[其他 owner 读取契约][doc1]返回状态、版本、摘要和 `/service/published-services/{id}`。Service 独占发布与消费契约，不建 CatalogComponent；QueryService 无 Owner Domain，主辅域、Glossary 与目录治理归 Catalog。

### 5.7 Develop 可复用开发成果变化与动态引用

仅持久化且可复用的 `dev_tasks.dev_type=query|workflow` 建 `development_artifact`。`active|inactive|archived` 属专业状态，软删或物理删除产生 `missing`。script、Notebook、即时查询、`common.task_executions`、历史、结果、Notebook Session 和 ToolApproval 均不建档。

PG trigger 捕获 query／workflow 的新增、修改及软／硬删除，首次回填 `develop.catalog_resource_changes`，变化序号作版本并使用独立 checkpoint。下列接口限 addp-catalog 与不可委派、不可定制的 `develop.catalog.read`：

```http
GET  /api/v1/develop/catalog-resources/changes?after_cursor={opaque}&limit=200
POST /api/v1/develop/runtime/catalog-references/resolve
```

解析只接受有效 `dev_task`，返回状态、版本、摘要及 `/develop/sql?action=edit&id={id}` 或 `/develop/workflow?action=edit&id={id}`。删除或 script 返回 `found=false`，租户隔离沿[其他 owner 读取契约][doc1]。内容、参数、物化输入、Engine 绑定及执行归 Develop，不建 CatalogComponent；DevTask 无 Owner Domain，主辅域、Glossary 与目录治理归 Catalog。失联只影响动态详情和同步。

### 5.8 Quality 当前摘要动态关联

Quality 只为 meta/data_item 的 PostgreSQL table 提供实时摘要，不另建条目、保存或回写结果。

精确 engine_id、schema_name、table_name 从 Meta 变化取得，不拆 full_name、locator 或搜索文本。调用用 addp-catalog Tenant Service 和 quality.catalog.read。

```http
POST /api/v1/quality/runtime/catalog-summaries/resolve
```

返回 configured、最近执行、关联方案通过率、open Issue 数及详情路径。未配置为 not_configured，失联为 unavailable，不回填旧评分。仅详情，不能过滤或排序。

### 5.9 Meta 数据血缘的用户上下文联邦视图

Meta 拥有血缘节点、边、时态与投影，前端按[当前 User 专业读取][doc1]直调。

只开放 active 条目、当前 active 的 meta/data_item 来源且观察摘要有规范正整数 item_id。路径为：

```http
GET /api/v1/meta/lineage/graph?subject_kind=data_item&item_id={item_id}&direction=both&depth=2&limit=100
```

默认两层，改变层数以同一入口重新查询。

Meta 核 meta.lineage.read、Tenant 和资源可见性。前端复用 common-frontend/graph 的 LineageViewer、DTO 和双语词条，使用已证 item_id，不拆 locator 或 full_name。

血缘独立请求，未授权、缺失或不可达仅影响其卡片。G6 按需载入。

Meta 血缘与 Model／Standard 专业关系分别保留 Owner 权限与证据。Catalog 人工跨条目关系限[推荐继任][doc2]。[专业关系查询][doc3]。

### 5.10 Model / Standard 专业关系查询契约

进入企业目录的专业来源由 owner 提供一跳专业关系图，第一批只覆盖 Model Entity、Model LogicalTable 和 Standard Metric：

```http
GET /api/v1/model/entities/{id}/relations?limit=100
GET /api/v1/model/logical-tables/{id}/relations?limit=100
GET /api/v1/standard/metrics/{id}/relations?limit=100
```

limit 默认 100、最大 200。 `addp.professional_relations/v1` 返回 subject、nodes、edges、truncated。节点由 {owner_module,resource_type,resource_id} 标识，边保留 namespaced relation_kind、原方向及可证名称、字段端点、权重、说明或备注。同端点的不同 Owner 边不得合并。

- Model Entity：`model.entity.one_to_one|one_to_many|many_to_many`；
- Model LogicalTable：`model.logical_table.entity`、`model.logical_table.fk|join`、`model.logical_table.supports_metric`；
- Standard Metric：`standard.metric.base_metric`、`standard.metric.dependency`。

数据元、术语、码值集和标准文档已进入目录，专业关系节点可按精确来源身份解析到当前可见条目；Domain、分类和单位继续作为专业上下文。域级采用读取不改变一跳图的证据所有权。

由[当前 User][doc1]直调，按 Model Entity／EntityRelation／LogicalModel 或 Standard Metric 的权限裁决。

### 5.11 联邦影响分析与来源身份解析

详情按 Owner 分区展示影响关系，保留各自的关系语义与证据。

- [Meta 血缘](#59-meta-数据血缘的用户上下文联邦视图)保留方向、深度及时间证据。
- [Model／Standard 专业关系][doc3]保留 namespaced relation_kind。
- [推荐继任][doc2]取 CatalogEntry 聚合。
- Quality 摘要、Domain、责任等没有明确影响边语义的事实不得为凑图而伪造关系。

前端把 {owner_module,resource_type,resource_id} 映为 {source_module,source_type,source_identity}，`POST /entries/resolve-sources` 每批 ≤200。仅查当前绑定及可见条目，需 catalog.entry.read，盘点另需 catalog.inventory.read。不存在、跨 Tenant 或不可见为 found=false，不按名匹配。

按[专业读取][doc1]独立显示各分区结果，关系与响应不写库或索引。

### 5.12 治理覆盖率动态聚合

`GET /governance/coverage` 要求 `catalog.entry.read` 和 `catalog.inventory.read`。直接读取本 Tenant 盘点视图中 `entry_status=active` 的权威事实，返回治理状态分布及七个维度；不另建表、缓存或同步任务。

每维返回 `covered`、`applicable`、`not_covered`、`not_applicable` 和 `coverage_rate`。百分比为 `covered / applicable * 100`，分母为零时返回 0。

| 维度 | 适用分母 | 覆盖判定 |
| --- | --- | --- |
| `business_definition` | 全部 active 条目 | Standard 五类使用 owner 最后观察的 definition_complete，其余业务名称和业务说明均非空 |
| `primary_domain` | 除 `scope_type=platform\|tenant_common` 且无 owner `domain_id` 的 Standard 五类标准稳定身份外的 active 条目 | Catalog 自有 primary Domain 存在，或 Model / Standard 最近一次最小观察摘要具有 owner `domain_id`；公共标准记为不适用，不进入“待归类”缺口 |
| `accountable_department` | 全部 active 条目 | 至少存在一个 active 责任部门 |
| `business_owner` | 全部 active 条目 | 至少存在一个 active 业务责任人 |
| `data_steward` | 全部 active 条目 | 至少存在一个 active 数据管理员 |
| `glossary` | 除 Standard 五类来源外的 active 条目 | 至少关联一个 Catalog 自有 Glossary Term |
| `component_standard_mapping` | 至少有一个 active CatalogComponent 的条目 | 该条目的全部 active CatalogComponent 都有一个已审核 StandardMapping |

三项责任分别计数；进入 `curated` 必须三项齐备，无需 Glossary。覆盖率只衡量目录治理完整度，不证明底层质量、内容授权、专业模型完整度或资产发布资格。

- 点击治理状态数量，进入 `view=inventory&governance_status=<该状态>`；`discovered` 条目走单项编目。
- 缺口用 `GET /entries` 的 `view=inventory&coverage_dimension=<维度>&coverage_state=missing`。维度、状态须成对，其他视图或状态为 400。列表复用同一适用分母与判定，total 叠加可见性及其他结构化筛选。禁止同时用 Meilisearch 名称搜索。[筛选进出规则](addp企业资源目录实现规范.md#治理缺口入口)。
- 主业务域、责任部门可进入[批量分配](Catalog管理与查询接口.md#批量分配路由)；业务定义、人员责任和术语按条目状态编目，组件映射走数据项审核。下钻不生成治理任务或搜索投影字段。

### 5.13 Workbench Data Application 专业资源变化与动态引用

仅首次发布不可变 Application Revision 时建立稳定 `data_application` 条目。私有未发布草稿不进入盘点，重新发布推进同一观察版本，下线只改专业状态为 `offline`，来源和 Catalog 治理状态保留。PG trigger 在首发、重发、下线事务写 `workbench.catalog_resource_changes`，草稿不改 `current_revision_number/publication_status` 时不产生变化；仅回填已发布过的应用并使用独立 checkpoint。

```http
GET  /api/v1/workbench/catalog-resources/changes?after_cursor={opaque}&limit=200
POST /api/v1/workbench/runtime/catalog-references/resolve
```

变化 schema 为 `workbench.catalog_resource_changes/v1`，`source_type=data_application`，身份为规范小写 UUID。已产生 Revision 的应用当前只允许 `upsert`，彻底删除须先定义 Catalog、Asset、Grant 和审计回收方案。解析接口收 1–200 个精确身份，返回 `found`、`published|offline`、摘要版本、当前 Revision Number、摘要及 `/data-apps/{application_id}`；未首发为 `found=false`。两接口限 addp-catalog 与不可委派、不可定制的 `workbench.catalog.read`，租户隔离沿[其他 owner 读取契约][doc1]。

草稿、组件、布局、参数及 Revision 快照与哈希归 Workbench，执行另核 `workbench.data_application.execute` 与 Owner Grant／Policy，组件取数由 Service 裁决。Asset 只收一个 primary，并按唯一当前来源解析，不按名称、运行路径或自报 URL 定目标。

### 5.14 数据字典联邦读模型

数据字典组合当前物理字段与指定时点的标准解释，仅限当前 active 的 meta/data_item 来源且具有规范正整数 item_id。无独立持久化实体。

篇内导航：[查询与修订解释](#查询与修订解释)、[同步导出与不可变快照](#同步导出与不可变快照)、[依赖失败与适用范围](#依赖失败与适用范围)、[数据字典验证导航](#数据字典验证导航)。

#### 查询与修订解释

Catalog 提供唯一查询路径：

```http
GET /api/v1/catalog/entries/{id}/data-dictionary?as_of={RFC3339}
```

- as_of 可选，省略固定本次 UTC 时点，显式值须为带时区 RFC3339。
- 核目录可见后，Catalog 以 addp-catalog 调 `GET /api/v1/meta/items/{item_id}/fields?include_details=true` 取当前物理字段，目标从精确身份解析，不从路径或快照推断。
- 仅组合已审核映射的 element_revision_id 及固定码值集，通过[精确修订批量读取](Catalog业务语义与责任.md#standardmapping-展示与精确读取)解析。
- as_of 只解释固定修订生效性，Model 按时点选择修订另循自身契约。
- 响应按 Meta 字段顺序返回物理名称、原生类型、通用类型、可空、主键、默认表达式、注释等物理事实，并可选组合数据元编码、名称、定义、数据类型、格式、值域、安全等级、生效区间及码项。未关联 Element 的物理字段仍必须返回，其标准解释为 `null`。
- 物理结构始终取当前 Meta，无历史物理快照。

#### 同步导出与不可变快照

数据字典导出使用唯一同步路径：

```http
GET /api/v1/catalog/entries/{id}/data-dictionary/export?as_of={RFC3339}
```

导出沿[查询资格及 as_of](#查询与修订解释)实时重组，无客户端自报快照。
UTF-8 JSON 附件为 `catalog.data_dictionary/v1`，generated_at 是物理捕获时点，as_of 是标准解释时点。
以 `Content-Disposition: attachment` 及字节 SHA-256 强 ETag 交付不可变快照，Catalog 不存文件、任务或可重放副本。
同步导出限单个 DataItem 的有界字段集；批量、托管、审批和外部分发须另定 Asset 发布及保留策略。

#### 依赖失败与适用范围

- Meta 或 Standard 不可达时返回 `503 catalog_data_dictionary_dependency_unavailable`，仅影响本次字典查询，不影响 Catalog 详情、Alive 或 Ready。条目来源不适用时返回 `409 catalog_data_dictionary_not_applicable`，不返回空数据伪装成功。

#### 数据字典验证导航

Go T1 用 `make test-module MODULE=catalog GO_ONLY=1`，前端用 `make test-catalog-frontend`。验证范围见下列断言，运行结论以实际记录为准。[标准入口](addp测试与验收规范.md#三标准入口)。

- [服务层组合测试](../../catalog/backend/internal/service/data_dictionary_test.go)：受控 Meta／Standard 解析器验证当前字段顺序、仅组合已审核的固定修订、未映射字段保留、`as_of` 不换修订及生效区间解释，并含不适用来源和 Meta 依赖失败用例；这些夹具不证明真实 owner 调用或 PostgreSQL 行为。
- [错误映射与导出编码测试](../../catalog/backend/internal/api/handler_test.go)：验证上述 409／503 稳定码、JSON 附件字节及 SHA-256 ETag、生成时点文件名、同一快照编码稳定和缺失快照身份的拒绝；编码单测不证明完整 HTTP 响应头、代理传输或客户端下载完整性。
- 前端的 [API 路径测试](../../catalog/frontend/tests/catalogApiPath.test.js)核对查询参数、导出路径与 Blob 响应模式；[导出辅助测试](../../catalog/frontend/tests/dataDictionaryExport.test.js)核对生成时点文件名及 Blob 错误还原，不证明真实浏览器下载。

真实链路单独核目录可见性、Meta 当前字段、Standard 冻结修订、依赖失败、附件响应头、完整字节和 ETag。只有专属固定证据才认定查询、下载或 T4，发布／共享场景及空字段夹具各循原范围。

[doc1]: #53-其他-owner-读取契约
[doc2]: Catalog业务语义与责任.md#35-推荐继任关系
[doc3]: #510-model--standard-专业关系查询契约
