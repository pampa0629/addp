# Catalog 来源同步与影响分析

本文定义 Catalog 消费 Meta DataItem 事实、Owner 动态关系和治理聚合的边界。Catalog 不拥有专业资源事实，不复制 Owner 成员关系，不以旧快照替代当前权限。

## 一、Meta DataItem 唯一路线

Catalog 通过单一 Tenant Service／Meta Client 读取 DataItem 及组成事实，以不可变 source identity、fingerprint、boundary_hash、格式、路径和当前可见性作为输入。消费必须幂等，按 source identity 和版本保存 checkpoint，重复事件不重复写，乱序和缺口保持待同步。失败、不可达、权限变化或摘要漂移不能用目录显示名补齐。

同步结果只投影 Catalog 所需的最小身份、名称、分类和关系入口。实际读取、授权、内容保护和 Owner 业务状态仍由对应 Owner 裁决。删除、撤回、重绑或来源替换必须以新事实重算影响，不能软删除后继续显示旧关系。

## 二、Owner 动态读取契约

| Owner | Catalog 消费 | 约束 |
| --- | --- | --- |
| Model | Entity、LogicalTable、MetricImplementation 及专业关系 | 由 Model 保留修订、字段、来源和关系，Catalog 只展示当前可见摘要。 |
| Standard | 五类专业资源、主域、分类、单位、术语和依赖 | 语义定义归 Standard，Catalog 不把名称或旧修订写成事实。 |
| Service | QueryService、图层、服务状态和发布快照 | 只读发布契约、版本和依赖摘要，不代替 Service 健康或代理授权。 |
| Develop | 可复用开发成果、任务和输出 | 读取受当前用户与执行 Owner 保护，Catalog 不创建 DevTask 或改写执行事实。 |
| Quality | PostgreSQL table 的实时摘要 | `configured/not_configured/unavailable` 三态，不能以旧评分填充失联。 |
| Workbench | Data Application 资源和已发布状态 | 组件联动与用户消费仍按 Workbench／Service 契约。 |

所有 Owner 读取都按当前 User、Tenant、Permission 和来源可见性核验。专业关系 API 保留 owner_module、resource_type、resource_id、关系方向、类型和可证名称，不合并不同 Owner 的边。血缘由 Meta 持有，Catalog 只显示当前可见联邦入口。

## 三、影响分析与动态引用

影响分析按 source identity、当前 revision 和关系方向分区展示。只要来源、版本、摘要或权限不确定就标 `unknown` 或返回依赖不可用，不把“无结果”解释为“无影响”。动态引用必须在详情或操作前重新解析当前名称和权限，旧名称、旧路径和历史快照只作解释，不能授予访问。

治理覆盖率、数据字典和搜索索引均来自当前 approved 关系或 Owner 事实。计数必须明确分母、适用范围、显式成员和版本；部分 Owner 失败不合并为零。Catalog 不执行专业 SQL、不读源库、不生成授权、不自动补齐缺失扫描。

## 四、字典、血缘和专业关系

Meta 血缘入口只展示 active 条目和当前可见来源，使用已证 item_id，深度和 limit 在同一请求内受限。Model／Standard 专业关系保持一跳图和 Owner 权限，当前版本与历史修订分开。数据元、术语和码值集的名称解析失败只影响对应节点，不能污染原 relation identity。

## 五、同步失败与验收

同步必须保留 source version、checkpoint、失败原因、重试次数和清理结果。重试使用原绑定和当前事实，不能跨租户、跨 Owner 或改写已提交关系。验收至少覆盖新增、修改、删除、重绑、乱序、重复、Owner 失联、撤权、名称变化和部分失败；本地或 CI 通过不代替真实 Catalog→Owner→Meta 链路。

## 兼容旧链接
历史章节已归并到现行主题，以下锚点用于旧链接定位。
<a id="catalog-来源同步与影响分析"></a><a id="五meta-dataitem-可恢复变化契约"></a><a id="51-唯一传输路线"></a><a id="52-幂等消费与检查点"></a><a id="53-其他-owner-读取契约"></a><a id="54-model-专业资源变化与动态引用"></a><a id="55-standard-五类专业资源变化与动态引用"></a><a id="56-service-queryservice-专业资源变化与动态引用"></a><a id="57-develop-可复用开发成果变化与动态引用"></a><a id="58-quality-当前摘要动态关联"></a><a id="59-meta-数据血缘的用户上下文联邦视图"></a><a id="510-model-standard-专业关系查询契约"></a><a id="511-联邦影响分析与来源身份解析"></a><a id="512-治理覆盖率动态聚合"></a><a id="513-workbench-data-application-专业资源变化与动态引用"></a><a id="514-数据字典联邦读模型"></a><a id="查询与修订解释"></a><a id="同步导出与不可变快照"></a><a id="依赖失败与适用范围"></a><a id="数据字典验证导航"></a>
