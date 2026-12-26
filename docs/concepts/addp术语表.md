# ADDP 术语表

本表是统一检索入口，只给出稳定概念定义和所属权威文档。实现步骤、参数、权限矩阵和验收证据回到对应规范，不在术语表重复。

## 引擎与资源

- **Engine**：登记的外部或平台计算/存储引擎实例。
- **Engine Instance**：可寻址、可认证、可核版本的引擎运行实例。
- **Resource**：平台管理的可授权数据或产物事实。
- **ResourceLocator**：定位资源的稳定结构化引用，不是文件路径或公开 URL。
- **DataItem**：资源树中的可授权叶项，拥有稳定身份和组成事实。
- **MetaNode**：资源树聚合节点，不等同于 DataItem。
- **Artifact**：任务或服务生成的派生产物，拥有独立生命周期和来源。

## 格式与内容

- **Format**：内容编码/容器格式事实。
- **Layout**：single、multi、whole 等内容布局。
- **RelatedRef**：组成同一内容或数据集的关联成员。
- **Descriptor**：格式或服务的静态能力声明。
- **Provider**：在已登记能力边界内读取、写入或转换内容的实现。
- **Content Reader**：读取原始内容、结构或样本的格式层接口。
- **Native table**：由引擎数据库表直接提供的表资源。
- **Raw copy**：保留源字段和值的直接传输模式。

## 元数据与检索

- **Meta scan**：按精确范围从来源读取结构事实并写入 Meta。
- **Basic scan**：建立身份、组成和最小结构事实的扫描。
- **Deep scan**：在已授权范围内读取更深层字段、样本或专业事实。
- **Scan receipt**：扫描请求、范围、版本、状态和失败的持久回执。
- **Source snapshot**：执行或发布时冻结的来源身份、版本和摘要。
- **Lineage**：来源、执行、结果和消费之间的可追溯事实链。
- **Catalog**：面向目录和治理的只读摘要与发现模块。

## 目录与质量

- **CatalogEntry**：Catalog 中的稳定资源摘要，不是资源 Owner。
- **治理覆盖率**：在指定统计口径下已纳入治理的资源比例。
- **Data quality**：Quality 模块负责的规则、阈值、执行和问题治理。
- **Structural constraint**：从同一结构快照派生的只读主键、nullable、foreign key 等事实。

## 标准与模型

- **Standard**：业务域、数据元、码值、指标定义及其修订的 Owner。
- **Model**：实体、关系、逻辑表、维度、物理目标和指标实现的 Owner。
- **Revision**：不可变的业务或数据定义修订。
- **Version**：可变主资源的服务端并发版本。
- **Frozen revision**：审批/发布时冻结并供历史读取的精确修订。
- **Metric Plan**：数据库无关的参数、来源、输出和执行计划包。

## 查询与消费

- **Service**：注册外部服务、健康、元数据、认证和协议代理模块。
- **Consumer Descriptor**：描述消费服务、参数、输出和 renderer 的稳定契约。
- **Consumer Catalog**：统一发现和管理 Consumer Descriptor 的目录。
- **Workbench**：创建、发布和运行数据应用的消费端。
- **Cursor/keyset**：不透明、绑定查询修订和授权的分页令牌。
- **OutputLineage**：查询结果到来源和计划的输出血缘。
- **Public origin**：公开 HTTPS 的统一访问入口，不等同于原始端点。

## 剖析与预览

- **Profile**：按资源和配置生成的剖析结果快照。
- **Preview**：按当前授权生成的页面或协议结果，不改变来源事实。
- **Renderer**：按格式、数据类型和结果契约选择的前端呈现器。
- **FlatGeobuf/MVT/PMTiles**：分别表示矢量快显、动态瓦片和静态瓦片产物/协议。
- **COG/COPC/GLB/KSplat**：栅格、点云、三维和高斯泼溅的产物容器。

## 身份与凭据

- **User identity**：当前登录用户及其 Tenant 上下文。
- **Service identity**：模块或后台服务的受控身份。
- **AuthContext**：统一认证、Tenant、角色和 Permission 上下文。
- **Credential assembly**：按来源和协议装配凭据，不能等同于凭据加密存储。
- **Access plan**：某次执行对具体来源/目标的精确读写授权计划。

## 数据授权与保护

- **Permission**：对资源或动作的精确授权能力。
- **Data protection**：查询/导出前对来源、租户、角色和保护选择的联合裁决。
- **Protection Projection**：跨 Owner 同步的保护状态、版本和回执投影。
- **Owner**：对某类事实、资源或出口负有唯一职责的模块。
- **Revocation**：显式撤销用户/角色/来源资格，旧游标和旧结果必须失效。
- **Eligibility**：某次调用在当前身份、资源、版本和状态下是否具备资格。

## 任务与执行

- **Task definition**：可调度/可编排任务的持久配置。
- **Execution**：一次实际执行事实，包含状态、时间、租约和结果。
- **TaskProvider**：创建、领取、执行、取消、恢复任务的标准接口。
- **Lease**：执行领取的时效租约。
- **Fencing**：防止旧 Owner 迟到写入的新旧执行隔离标记。
- **Attempt**：一次 claim 到完成/失败的执行尝试。
- **Bounded execution**：有明确源快照和上界的执行。
- **Continuous execution**：按分区/租约持续运行的执行。
- **Checkpoint**：来源位置与目标提交绑定的恢复断点。

## 同步与变更捕获

- **Transfer**：数据复制、导出、CDC 和 DLQ 模块。
- **Capture**：CDC 来源资源及其 generation、lease 和健康事实。
- **Schema Change Request**：schema drift 的审批、扫描和恢复请求。
- **DLQ**：失败事件的隔离队列和安全控制索引。
- **Bounded replay**：在明确来源快照和上界内独立重放。
- **Raw payload**：原始事件内容，受限存储，不能直接进入公开 DTO。

## 工作流与空间计算

- **Workflow**：由 DAG、节点、端口、资源和 execution 组成的可编排计算。
- **Operator**：工作流中的一个有元数据、输入输出和执行模式的算子。
- **DAG**：有向无环的节点和依赖图。
- **Access plan**：工作流节点在运行时获得的精确输入/输出访问授权。
- **Raster/Vector contract**：定义空间算子数学、CRS、NoData、精度和失败边界的正式规范。

## 栅格与水文

- **COG**：可按范围读取的 Cloud Optimized GeoTIFF。
- **COPC**：可空间索引的压缩点云容器。
- **NoData**：明确标记的无效像元或值，不等于零。
- **Mask**：有效性覆盖事实，不能被静态清单冒充。
- **D8**：基于八邻域和中心步长的水文流向/汇流模型。
- **CRS/BBox/TileMatrixSet**：空间参考、范围和瓦片矩阵声明，声明值不等于实际数据覆盖。

## 智能体与语义

- **Agent**：按交互协议调用工具、工作流或领域服务的主体。
- **Tool**：有稳定输入输出、身份和权限边界的可调用能力。
- **Provider Session**：Provider 持有的连接/会话，不等同于交互 Session。
- **Delegation**：普通用户向 Agent 委托的受限身份和权限范围。
- **评测基线**：固定版本、场景、报告格式和离线门禁的可复核基线。

## 配置与运行

- **Lifecycle**：启动、就绪、停止、重启、锁和进程归属规则。
- **Preferred port**：规范建议端口。
- **Actual runtime port**：当前进程真实监听端口。
- **Public entry**：经过 Gateway/Nginx/HTTPS 的公开入口。
- **Compose project**：一组有明确归属、网络、卷和服务的容器项目。
- **Hosted T4**：正式身份和公开入口下的在线验收层级。

## 观测与告警

- **Event**：执行、系统或来源观测事件。
- **Overview**：按周期聚合的只读概览。
- **Alert**：根据规则判定的告警状态。
- **Trace**：请求/执行链路关联记录。
- **Retention**：事件、概览、日志和物理数据各自的保留规则。
- **Read-only assessment**：只读评估，不等同于物理删除或恢复完成。

## 命名约定

API 路径、Permission、错误码、稳定 ID、版本和资源 locator 使用正式规范中的精确名称。显示名称、翻译、历史别名和旧链接只能用于兼容导航，不能成为新的事实源。


<!-- 兼容旧导航锚点，历史过程已归档到验收证据专题。 -->
<a id="ai-推理"></a>
<a id="cleanup-与生命周期"></a>
<a id="d8-水文分析"></a>
<a id="elasticsearch-索引与记录集合"></a>
<a id="oauth会话与令牌"></a>
<a id="主机-tcp-当前连接数"></a>
<a id="任务执行授权"></a>
<a id="企业目录与资产"></a>
<a id="元数据与扫描"></a>
<a id="关系型引擎实例"></a>
<a id="分类处理栅格成果与地形指标"></a>
<a id="声明式嵌套字段"></a>
<a id="存储格式资源身份与引擎目录"></a>
<a id="工作流与算子"></a>
<a id="平台审计归档"></a>
<a id="平台运行观测"></a>
<a id="平台运行观测2026-10-04-已确认目标待实施"></a>
<a id="扫描深度采集范围与授权"></a>
<a id="授权来源办理与核清"></a>
<a id="数据安全与隐私保护"></a>
<a id="数据探查与剖析"></a>
<a id="数据标准"></a>
<a id="数据类型与格式"></a>
<a id="数据质量"></a>
<a id="数据项模型目标与查询"></a>
<a id="智能体能力与交互"></a>
<a id="服务消费与数据应用"></a>
<a id="未登记实例的运行日志"></a>
<a id="栅格运行资源治理"></a>
<a id="标准文档候选与正式化"></a>
<a id="检索与向量化"></a>
<a id="模块服务运行日志"></a>
<a id="模块注册与运行"></a>
<a id="知识图谱"></a>
<a id="离线管理员恢复"></a>
<a id="租户任务执行诊断"></a>
<a id="结构化字段保护算法"></a>
<a id="能力与读取"></a>
<a id="计算会话与运行时"></a>
<a id="资源与数据项"></a>
<a id="身份与授权"></a>
<a id="配置管理"></a>
<a id="面分组融合"></a>
<a id="面图层联合分区"></a>
<a id="预览下载导出与保存结果"></a>
<a id="领域本体"></a>
