# ADDP Cleanup（资源回收）体系规范

[返回测试总入口](addp测试与验收规范.md) · [返回执行监控](tasks/执行监控.md) · [返回授权上下文](addp授权上下文规范.md)

本文定义资源删除、停止、撤权、未知结果和物理清理的统一边界。Cleanup 只证明本次请求的资源事实，不能把业务读取、写入或产品验收隐藏在回收流程中。

## 1. 术语与职责

- **请求**：用户或系统发起的清理意图，绑定 Tenant、资源、execution/attempt 和权限。
- **计划**：Owner 根据当前事实生成的有界删除／停止步骤，包含版本、影响范围和顺序。
- **执行**：Worker 领取计划后的实际操作，必须有 lease、claim 和幂等步骤。
- **未知**：请求已发出但响应、进程或外部事实不足以证明成功，不能当失败、成功或可重试。

System 负责身份、权限、请求与审计。Common 负责执行记录、lease、幂等和安全 DTO。Meta 负责扫描事实、树和索引。Manager 负责模型/瓦片/成果清理。Transfer 负责任务、Engine、Capture、DLQ 和目标产物。Service、Quality、Develop、Graph、Asset、Model、Standard、Security 分别负责自己的专业资源和安全投影。任何 Owner 不得越权删除别的 Owner 的持久事实。

## 2. 请求与影响比对

请求必须提交精确资源身份、当前版本、目标 action、确认语义和权限。Owner 在实际操作前重读当前资源、来源、租约、attempt 和版本，生成只读影响摘要。版本冲突、撤权、状态不允许、来源变化和缺少 Owner 读权必须拒绝，不自动覆盖或扩大到父级／同名资源。

`scan` 只更新元数据与索引事实，`execute` 才能改变专业资源。扫描或页面成功不能代替执行成功。Owner 原 scan 必须保留原来源、完整组成、指纹、授权和当次读证明，影响比对只在同一资源范围内进行。

## 3. 清理模式与结果

| 模式 | 允许动作 | 成功判据 |
| --- | --- | --- |
| stop | 停止运行体、撤销 lease、阻止新 claim | 进程/任务已停且无新领取 |
| logical delete | 禁用定义、隐藏资源或写墓碑 | 公开读取按契约拒绝，历史审计保留 |
| physical cleanup | 删除对象、卷、索引、临时目录 | 独立回读确认零残留，失败保留未决 |
| revoke | 让当前凭据、会话或 Grant 失效 | 新请求拒绝，旧请求按迟到规则隔离 |

任务、执行、物理成果、索引、缓存和授权分别取证。`DELETE` 接受不等于数据已清空，`cleanup=pending` 不等于零残留。跨 Owner 清理必须由各 Owner 返回明确回执，不能以总协调器的空 checks 代替。

## 4. Owner 特殊边界

- Manager 成果清理先核 DataItem、组成、模型／缓存指纹和 Owner Grant。unknown 对象、索引缺失、重复删除和新 generation 分开诊断，不重发未知操作。
- Transfer 删除任务保留 Engine 定义和 DLQ，显式删任务才清 DLQ；Capture 必须核停用、运行体已停和 producer 拒绝。`transfer_cleanup_unresolved` 使用 409，外部清理失败保持 503。
- Graph 清理只处理本次 execution/attempt 的图资源和保护投影，禁止借 cleanup 重新打开旧执行。Service/Develop/Quality 的专业结果读取、导出和页面缓存各自清理。
- Security 的退出是字段级策略撤销与 Graph 激活屏障，不是删除历史审计。Standard/Model 的发布修订、依赖快照和血缘事实默认保留，按各自墓碑规则处理。

## 5. 结果模型与安全投影

System 页面与任务 API 只返回资源身份、阶段、稳定状态、授权结果和清理摘要，不返回 Token、路径、原始 payload、连接配置、SQL 或私有异常。Owner 专业读取按当前 Owner 权限投影；协调关闭时区分未开始、已停止、未知和已清理，不能把未知展示为零。

同一次读取顺序为：核身份和权限 → 核资源、版本、attempt → 读取 Owner 安全状态 → 读取清理步骤和终态 → 重新核当前事实。任何中间事实变化都清空旧投影并要求重新读取。Graph 领域状态与公共清理状态分开，不能用 Graph unknown 改写全局成功。

## 6. Monitor、审计与生命周期

Monitor 只读 Owner 已授权的安全 DTO、事件和概览，敏感诊断留在 Owner 私有日志。审计记录请求人、资源、版本、稳定 error code、阶段和结果，不记录凭据或原始响应。事件保留和物理删除分别按运行观测规范与数据库保留规范执行。

Engine 删除先停运行体、撤销使用、禁用定义，再按 Owner 清理节点、索引、缓存和成果。Standard 被引用资源删除先解除引用或写墓碑，不能静默删被其他修订使用的资源。全流程应可重入、可恢复、可取消，并保留首个失败。

## 7. 验收、迁移与禁止规则

运行态验收至少覆盖权限拒绝、版本冲突、停止失败、未知结果、重复请求、迟到响应、物理零残留和审计脱敏。平台／页面通过不能替代 Owner 物理效果。迁移只清理已确认的旧状态和兼容字段，不能在启动路径自动删历史审计或未核实资源。

禁止：按名称或路径猜资源、用管理员身份代 Owner、把 API 200 当物理完成、重试未知删除、全局 prune、删除其他会话或生产资源、为了制造通过而改写原始失败。

<a id="一、定位"></a><a id="二、核心术语"></a><a id="三、职责边界"></a><a id="四、架构模型"></a><a id="五、请求语义"></a><a id="六、scan-与-execute"></a><a id="owner-原-scan-基线与严格影响比对"></a><a id="七、清理模式"></a><a id="八、结果模型"></a><a id="状态与通过判定"></a><a id="system-页面与任务-api"></a><a id="owner-专业结果读取"></a><a id="协调关闭与模块未开始的安全展示"></a><a id="读取与裁决边界"></a><a id="同一次读取的处理顺序"></a><a id="唯一安全投影"></a><a id="观察变化与graph领域含义"></a><a id="界面、失效与职责"></a><a id="九、监控与审计"></a><a id="十、生命周期事件"></a><a id="engine-删除工作流"></a><a id="standard-被引用资源删除工作流"></a><a id="十一、与任务体系的关系"></a><a id="十二、禁止规则"></a><a id="十三、运行态验收"></a><a id="十四、迁移状态"></a><a id="十五、已确认决策"></a>


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="1-Monitor"></a>
<a id="1-monitor"></a>
<a id="1-system"></a>
<a id="2-common"></a>
<a id="2-审计"></a>
<a id="3-meta"></a>
<a id="3-协调状态与历史保留"></a>
<a id="4-manager"></a>
<a id="5-transfer-和其他模块"></a>
<a id="Engine删除工作流"></a>
<a id="Owner专业结果读取"></a>
<a id="Owner原scan基线与严格影响比对"></a>
<a id="asset"></a>
<a id="cleanup执行授权"></a>
<a id="commonsystemgraph职责核对"></a>
<a id="develop"></a>
<a id="engine-删除影响模型"></a>
<a id="executor-参与范围"></a>
<a id="graph"></a>
<a id="model"></a>
<a id="quality"></a>
<a id="security"></a>
<a id="service"></a>
<a id="standard"></a>
<a id="transfer"></a>
<a id="一定位"></a>
<a id="七清理模式"></a>
<a id="三职责边界"></a>
<a id="九监控与审计"></a>
<a id="二核心术语"></a>
<a id="五请求语义"></a>
<a id="八结果模型"></a>
<a id="六scan-与-execute"></a>
<a id="准入事实与时刻"></a>
<a id="十一与任务体系的关系"></a>
<a id="十三运行态验收"></a>
<a id="十二禁止规则"></a>
<a id="十五已确认决策"></a>
<a id="十四迁移状态"></a>
<a id="十生命周期事件"></a>
<a id="四架构模型"></a>
<a id="持久队列与完成回执"></a>
<a id="未领取子项的终结规则"></a>
<a id="父关闭与子领取协议"></a>
<a id="界面失效与职责"></a>
<a id="锁顺序与提交规则"></a>
