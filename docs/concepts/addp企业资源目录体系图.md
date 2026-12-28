# ADDP 企业资源目录体系图

本文定义 Catalog 的稳定身份、事实所有权、治理边界和用户视图。实现约束见[企业资源目录实现规范](../spec/addp企业资源目录实现规范.md)。

## 一、为什么需要独立 Catalog

Meta 维护技术事实，Standard 维护企业语义，Asset 维护发布资产。Catalog 在三者之间维护稳定企业资源身份、来源历史、责任、治理状态和业务关联。Catalog 不接管专业模块 CRUD，不把技术资源树改成业务目录树，也不承担数据访问授权。

## 二、核心对象

- **CatalogEntry**：企业资源稳定身份，独立于物理路径、工作区和资产发布。
- **SourceBinding**：Entry 与专业资源的当前绑定和历史，只由 Catalog 拥有。
- **CatalogComponent**：字段或内部组件级对象，默认不提升为顶级条目。
- **StandardMapping**：组件到确定 Standard 修订的可审核关系，记录来源、证据、置信度和版本；AI 只能生成候选。
- **责任/治理/继任**：责任关系、治理状态和推荐继任以 Entry 为锚点。唯一跨条目关系是弃用条目指向推荐继任，不表达血缘、同义词或身份合并。

Meta DataItem fingerprint 是技术身份，CatalogEntry.id 是企业身份，二者都不是授权。外部同名重建仍需按当前逻辑资源规则重新核验。

## 三、模块事实所有权

| Owner | 权威事实 |
|---|---|
| System | Tenant、组织、主体、成员和 AuthContext |
| Meta | DataItem、路径、结构、格式、扫描和技术元数据 |
| Standard | Domain、Glossary、Element、指标、码值和标准修订 |
| Security | Finding、Assessment、分类分级、策略和 Owner 投影 |
| Workbench | Data Application 草稿、Component、布局、Revision、发布 |
| Catalog | Entry、SourceBinding、StandardMapping、责任、治理和目录搜索 |
| Manager | 预览、剖析、内容读取、快显和检索 |
| Asset/Portal | 资产组合、发布、申请、授权和消费 |

Catalog 的摘要是可重建投影，不是专业事实源。除 System 和必要 Infra 外，其他业务模块不是 Catalog 的启动/Ready 硬依赖。Security 与 Catalog 是并行消费者，Security 绑定 owner 稳定资源引用，不要求迁移到 CatalogEntry。

## 四、自动建档与生命周期

Meta 持久化 DataItem 后幂等建立最小 CatalogEntry；这不代表业务编目、认证、内容授权或资产发布。Workbench 只在首次发布不可变 Revision 后建档，草稿不进入企业目录，后续发布沿用同一应用身份。

来源、治理、目录记录和资产发布状态独立：`source_status=active/missing`，`governance_status=discovered/curated/certified/deprecated`，`entry_status=active/merged`，Asset 状态由 Asset 自己维护。路径变化产生新 fingerprint，不能按名称相似度自动重绑；治理人员显式重绑时保留旧条目墓碑和历史。重绑不转移源授权，改名不改源表名。

认证冻结 Entry 聚合版本和已审核 StandardMapping。修改前先撤销认证，变更后重新认证。已弃用条目仍可在精确权限下移交责任，撤销弃用只回到 `curated`，不恢复认证、读取或资产发布。推荐继任是两个独立企业身份，不自动跳转。

## 五、组织、协作和 Workspace

Department 表达长期责任，Project Group 表达阶段协作，User 表达具体参与者。它们影响责任和视图，不决定 Entry 是否存在。CatalogEntry 不归 Workspace；`curated` 及以上必须有可移交责任部门。成员失效形成待移交治理队列，不删除历史。个人目录和项目组集合只改变目录视图，不授功能、源数据或内容读取权。

当前不新增统一 Workspace 实体。只有多个 owner 确实需要共享稳定身份、生命周期、工具和跨模块产物，且 System Project Group 与模块聚合无法表达时，才重新评估。引擎插件的 `SpatialWorkspace` 是技术事实，不能当企业协作 Workspace。

## 六、目录视图与搜索

Catalog 使用“业务域 + 分面 + 关系导航”，不重建 Engine—Node—DataItem 技术树。Meta 负责技术资源树，Catalog 负责企业元数据，Manager 负责内容/全文/向量/空间检索，Asset/Portal 负责已发布资产。

| 视图 | 入口和边界 |
|---|---|
| 已编目资源 | `catalog.entry.read` 下的 curated/certified/deprecated，不能自动混入 discovered。 |
| 资源盘点 | 需 `catalog.entry.read` 与 `catalog.inventory.read`，可查看 discovered 及以上的可见条目。 |
| 资产门户 | 只浏览 Asset/Portal 的已发布资产，不直接浏览 Catalog 全量盘点。 |

索引是可重建投影，使用稳定 ID；名称由 Standard/System 动态解析，owner 短时不可达不能阻塞列表或 Ready。候选使用 `addp-catalog` 向事实 owner 分页查询，不落库成全量副本，失败时明确不可用而不是回退裸 ID。

治理覆盖率动态聚合 Entry、责任、语义关联和已审核 StandardMapping，不替代 Quality 评分。影响分析联邦组合 Meta 血缘、Model/Standard 专业关系、Catalog 来源绑定和推荐继任，各自保留 owner、方向、类型和证据。

### 业务域总览与标准资源

标准 Domain、Glossary、Element、指标和码值沿 Standard 稳定身份进入目录；修订不另建 Entry。业务域总览复用目录计数与下钻，Quality 只显示权威摘要和专业入口，不把规则、方案、问题或评分复制为 Catalog 事实。

## 七、端到端主线

`Meta DataItem → CatalogEntry → 编目/语义/责任 → Asset 组合 → Asset 发布 → Portal 消费` 是唯一主路径。不得将业务元数据写回 Meta，不得让 Asset 绕过 Catalog 自动发现专业资源，也不得以 Manager 技术资源树替代企业目录。

## 八、相关文档

本图不代表当前版本均已验收。最小范围见[企业资源目录实现规范](../spec/addp企业资源目录实现规范.md#十二最小验收)，验证和分版本证据见 `catalog/CLAUDE.md#验证导航`。

- [ADDP 术语表](addp术语表.md)
- [核心概念关系图](addp核心概念关系图.md)
- [模块架构图](addp模块架构图.md)
- [Catalog 能力专题](../plan/ADDP企业资源目录能力专题.md)

## 兼容旧链接

<a id="一为什么需要独立-catalog"></a><a id="二核心对象"></a><a id="三模块事实所有权"></a><a id="四自动建档与生命周期"></a><a id="五组织协作和-workspace"></a><a id="六目录视图与搜索"></a><a id="业务域总览与标准资源"></a><a id="七端到端主线"></a><a id="八相关文档"></a>
