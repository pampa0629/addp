# Standard 模块 CLAUDE.md

## 阅读导航

Standard 拥有业务域、数据元、码值、单位、指标定义和标准文档的业务语义与修订。Model 只保存经过 API 验证并冻结的引用，Catalog/Service/Develop 只读消费。

## 边界与读取契约

### 事实归属与质量规则

Standard 管可复用语义和值域，Quality 管检查方案、阈值、执行和问题治理，Model 管结构。Standard 不复制质量执行状态。

### 数据元修订与机器读取

稳定身份与不可变修订分离。机器读取使用确定 revision，不能用当前名称替代历史修订。

### 辅助引用与权限隔离

引用必须核 Tenant、Permission、状态和版本。显示名称不作主键。

#### 单位选项

单位由标准单位目录和精确修订决定，前端选项不作为第二事实源。

#### 平台与租户单位维护

平台单位与租户单位分开维护，修改使用版本 CAS。

#### 关联文档读取

文档关联只保存稳定 ID 和 revision，读取失败不得伪装为空。

### 指标关系读取

指标定义、分类、单位和修订由 Standard 提供，Model 负责实现和执行计划。

## 模块概述

草稿可编辑，发布后不可原地修改。所有 API、导入、迁移、前端和机器读取遵循同一稳定错误码和版本规则。

## 标准规则与迁移约束

### 稳定身份与修订规则

创建从 version 1 开始，更新/发布/退回/删除带 body version。旧版本返回 `409 resource_version_conflict`，无部分副作用。

### 迁移与跨模块边界

迁移使用版本化 migration，不 AutoMigrate。删除前核 Model/服务/目录引用和冻结屏障。

### 文档文件生命周期

文档稳定身份、修订、提炼、候选、证据和正式化分开。候选不等于标准事实，正式化必须显式裁决。

## 目录结构

```text
standard/
├── backend/       API、服务、Repository、migration
├── frontend/      域、数据元、码值、指标、文档页面
├── authorization/permissions.yaml
└── tests/         Go、实库、前端和隔离门禁
```

## 当前数据库表结构

### `standard.domains` — 业务域（树形）

稳定身份、父级、编码和版本，父子闭环且同租户。

### `standard.glossaries` — 业务术语稳定身份

保存术语身份和生命周期，修订在 glossary_revisions。

### `standard.glossary_revisions` — 业务术语修订

不可变文本、版本和发布状态。

### `standard.glossary_element_mappings` — 术语与数据元映射

保存显式关联和版本，不能按名称猜测。

### `standard.elements` — 数据元稳定身份

保存编码、领域、生命周期和稳定 identity。

### `standard.element_revisions` — 数据元修订

保存名称、类型、长度、单位和值域等冻结修订。

### `standard.code_sets` — 码值集稳定身份

码值集稳定 identity 和租户归属。

### `standard.code_set_revisions` — 码值集修订

不可变的发布修订和值域。

### `standard.code_set_revision_items` — 码值修订项

修订内稳定顺序、编码、名称和值。

### `standard.measurement_categories` — 度量类别

单位体系的分类事实。

### `standard.units` — 计量单位

单位编码、换算和生命周期，使用版本 CAS。

### `standard.metric_categories` — 指标分类（树形）

指标分类树和租户归属。

### `standard.metric_definitions` / `standard.metric_definition_revisions` — 指标定义

指标稳定身份与不可变业务语义修订，执行细节归 Model MetricImplementation。

### `standard.documents` — 标准文档稳定身份

文档身份、来源和生命周期。

### `standard.document_revisions` — 标准文档修订

不可变原文/版本摘要，文件和来源校验独立。

### `standard.document_extractions`、`standard.document_extraction_candidates`、`standard.document_extraction_evidences`、`standard.document_candidate_family_decisions` 与 `standard.document_candidate_formalizations`

文档提炼、候选、证据、族裁决和正式化分阶段持久化，候选不直接写入标准事实。

#### 提炼批次与来源证据

每批绑定来源、源码版本、文件摘要和权限。

#### 候选编码与输入契约

候选有稳定 code 和类型，输入不完整或冲突时拒绝。

#### 候选聚合与族分页

按候选族和分页稳定排序，不能把分页视为全量。

#### 实时比对与筛选口径

实时比对只读当前已发布事实，筛选口径需写入批次证据。

#### 单项处置与代表版本

处置单项时显式选择代表版本，保留其他候选和理由。

#### 候选族快照与胜出裁决

快照冻结并发版本，裁决使用 CAS。

#### 正式化、权限与历史保护

正式化需要精确 Permission，历史修订不可被当前词条覆盖。

### `standard.document_*_mappings` — 文档关联

文档与域、元素、指标等关联保存稳定 ID/revision。

## API 端点（`/api/v1/standard`）

域、术语、数据元、码值、单位、指标、文档和 revision 的 CRUD、发布、退回、提炼和候选 API 由 Swagger/路由登记为准。所有写操作带版本，删除和正式化核引用屏障。

## 前端路由

路由以当前前端登记为准，页面按修订和权限定位，不在 CLAUDE 中维护第二套路径表。

## 模块依赖关系

Model 读取已发布 Standard 引用，Catalog 读取稳定摘要，Service/Develop 读取确定指标/数据元 revision。Standard 不调用下游模块执行查询或写回目录。

## IAM Permission 所有权

Standard 唯一拥有 Manifest 中的 `standard.*` 权限，构建/发布期聚合。Service identity 只读必要引用，用户动作按 Tenant 和精确 Permission。

## 特殊设计

### 指标三种类型关系

指标定义是语义，MetricDefinitionRevision 是发布修订，Model MetricImplementation 是可执行实现，三者不能混为一张表。

### 业务术语、数据元、码值集、指标定义与标准文档的修订状态流转

统一 `draft → published → withdrawn` 等生命周期，显式转换、版本 CAS、历史修订保留。

### 值域与质量规则的单一事实源

值域由 code set/element revision，质量规则由 Quality，页面不保存第二份值域。

### 数据字典边界

数据字典只展示 Standard 事实，不能把当前 DB schema 或 Meta 样本当作标准定义。

### 文档关联的多维设计

文档可关联域、术语、元素、指标和版本，均为显式稳定引用。

### 无跨 Schema 外键

跨模块通过 API、版本和删除屏障协调，不持锁调用远程服务。

### 数据库约束与启动收敛

启动准备已登记 migration 和唯一/检查约束，未完成结构时阻断服务。

## 开发注意事项

遵循 API 设计、Swagger、迁移、版本、权限和国际化规范。新概念先更新术语表和正式规范，删除旧路线时同步消费者和链接。

## 前端公开路由

### 标准修订展示

展示确定 revision，不能用当前名称覆盖历史。

### 路由与修订定位

页面路由带稳定 ID/revision，公开 URL 不承诺可写。

### 未保存保护与分区保存

表单按保存基线判断脏状态，分区保存共用父版本。

### 术语删除提示

删除前显示引用、权限、版本和不可逆边界。

### 术语关联保存与候选

候选选择稳定 ID，保存时重核当前状态和版本。

## 兼容导航

旧路径只保留导航，不继续维护兼容 API。

### 通用修订路径

引用现行 revision API 和错误码。

### 指标

引用指标正式规范和 Model 实现规范。

### 标准引用与修订机器读取

引用机器读取契约，不按名称猜测。

### 企业目录机器读取

引用 Catalog 只读同步规范。

### 标准文档

引用文档提炼/正式化专题。

### 执行读取与回收结果

执行和回收由 Owner 模块负责，Standard 只提供引用事实。

### 标准测试入口与范围

使用模块标准 Go、PostgreSQL、前端和隔离门禁，未执行 Hosted 不计通过。

### 度量目录验证范围

只验证单位、分类、修订和权限，不外推业务计算。

### 文档候选治理验证范围

保留固定版本、候选、裁决、失败和未覆盖项。

### 文档文件验证范围

核文件来源、完整性、权限和清理，未下载或未回读不算完成。

## 业务域总览与五类标准接入

五类标准资源按稳定身份进入 Catalog；定义与修订由 Standard 拥有，Model 只保存冻结引用，跨模块读取按当前权限去重。

## 兼容导航锚点

旧锚点继续指向上述现行章节，新增内容必须落在正式规范而非兼容区。


<!-- 兼容旧导航锚点，现行正文已收敛到本文件或正式专题。 -->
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
