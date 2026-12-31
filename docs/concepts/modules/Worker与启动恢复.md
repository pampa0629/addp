# ADDP Worker与启动恢复

[返回模块架构图](../addp模块架构图.md)

本文规定 Worker、Backend 内嵌监督器、引擎解耦和启动恢复边界。任务类型与 execution 协议以[任务体系规范](../../spec/addp任务体系规范.md)为准。

## 单进程组合验证

组合入口复用各模块启动函数，模块仍拥有自己的 HTTP、客户端、业务初始化、schema、路由、Swagger 和租约。启动通常先满足 Infra，再启动 System 与业务模块。退出按依赖逆序，System 最后关闭共享连接池。组合运行仅用于隔离验证，不能与同现场微服务实例共享连接、凭据或网络。运行包不接管 Infra，不负责数据库安装或声明发布，见[单体运行包](../../../scripts/build/README.md#单体运行包)。

## Worker 运行时

| 运行角色 | 任务 |
| --- | --- |
| 独立 Worker | Quality `quality_plan`、Meta `scan`、Security `sensitive_data_discovery`、Transfer bounded |
| Backend 内嵌监督器 | Develop query/workflow/script、Manager bounded、Orchestrator orchestration、Model materialization |
| 长驻 Worker | Transfer continuous |

有界 Worker 收到 SIGTERM/SIGINT 后停止领取新任务，已持租约的任务在收尾窗口内继续续租和提交。窗口到期后由所属模块按原策略恢复或失败，不能据此重放外部写入。Compose 至少预留 30 秒停止时间，Transfer continuous 另按自身停止协议处理。

执行所有权只由 Owner Worker 或对应 Backend 维护。`common.task_executions` 是 Quality、Meta、Transfer bounded 的唯一 claim/lease 队列，禁止 Redis、Asynq 或请求外 goroutine 形成第二路线。Transfer continuous 直接维护 runtime lease 和分区 fencing。Manager 的瓦片缓存与矢量物化视图结果分别写入自身结果表，不能用 execution 状态代替结果事实。Monitor 只消费通知 outbox，cleanup、collector、heartbeat 属于 maintenance loop。

`pptx_pdf_generation` 使用 Document Workflow 的 `document_to_pdf`，不在 Manager 内嵌 LibreOffice。CDC capture 由 Transfer control plane 管理 Kafka Connect，来源、generation、topic、group、ACL 和生命周期见[CDC 正式契约](../../spec/tasks/Transfer数据库CDC.md#transfer-数据库-cdc-v1-契约postgresqlmysqloracle)。

### 模块启动与引擎可用性边界

- 零个 Engine Instance 是合法状态。Backend、Worker 和 readiness 不得要求某个 Engine 已登记、active 或在线。
- 必需 Infra（PostgreSQL、Redis、MinIO、Meilisearch、Kafka 等）可以决定模块是否 ready，但 Infra 不是 Engine Instance。
- Engine Plugin 静态注册属于代码完整性。Runtime 自身依赖不得反向成为 System 或业务模块启动条件。
- API 需要引擎时才解析实例。实例缺失或离线只失败当前请求，Worker 只失败引用该实例的 execution，进程继续运行。
- 引擎巡检、能力刷新和 Runtime 自注册均在 HTTP 就绪后异步执行，按实例隔离失败。

## 模块启动与恢复

基础设施先就绪，System 提供认证、注册和路由快照，业务 Backend/Worker 按自身条件并行进入 HTTP Ready，Runtime 异步注册，Gateway 取得 System 快照后提供路由，前端通过 Console/iframe 并行加载。Agent、Copilot 与 Go 模块使用同一注册与 Ready 契约。

| 关系 | 约束 |
| --- | --- |
| Infra → 模块 | 必需基础设施不可用时可 not ready；不把 Engine Instance 当作启动依赖。 |
| 模块 ↔ System | Alive 不依赖 System 实时可达。注册/心跳失败后台退避重试，恢复后沿同一 `instance_id` 建立租约。 |
| Gateway ↔ 模块 | 仅依赖 System 快照。租约失效后返回 503，不回退硬编码地址。 |
| Runtime ↔ Engine | Runtime 就绪后异步注册，零引擎时模块仍可启动。 |
| Catalog、Security、Ontology 等协作 | 读取 Owner 事实属于软依赖。失败只影响当前同步或请求，不能回退旧发现、明文或同名来源。 |
| 前端 | 无严格启动顺序，用户访问时再加载模块前端。 |

局部启动必须显式选择模块并复核进程归属。`keepalive.sh` 退出时释放生命周期锁并保留当前托管服务，停止操作必须通过显式 `stop.sh` 请求执行，服从生命周期锁和托管环境边界。全量停止、重启失败和恢复操作沿[开发服务生命周期规范](../../spec/addp开发服务生命周期与构建身份规范.md)执行。
