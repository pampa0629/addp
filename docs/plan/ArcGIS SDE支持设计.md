# ArcGIS SDE 支持设计

[返回文档总入口](../README.md) · [返回 Transfer 任务语义](../spec/tasks/Transfer同步执行.md) · [返回数据类型与格式规范](../spec/addp数据类型与文件格式扩展指南.md)

## 一、目标与非目标

本专题定义 Oracle Engine 上 ArcGIS SDE workspace 的识别、受限读取、非版本化写入和变化源边界。第一阶段只支持明确绑定的 SDE workspace 和已登记能力，不把 FileGDB、普通 Oracle schema 或未声明许可的 workspace 当作 SDE。Branch Versioning、无许可环境的正式变更源、任意 SQL 和跨 workspace 自动发现均不在当前范围。

## 二、核心概念与架构决策

- SDE workspace 是 Oracle Engine 的一种业务事实，连接身份、workspace 名称、许可状态和能力快照共同组成来源身份。
- 读取、非版本化写入、Traditional Versioning 变化源和 Branch Versioning 必须分开授权、实现和验收。一个能力通过不代表其他能力可用。
- FileGDB 使用文件格式路径和目录完整性规则，不能套用 SDE 的 workspace、版本表或 Oracle 连接规则。
- 所有能力都由 Catalog/Meta 先保存来源事实，Transfer 或算子只消费冻结快照，禁止按空字段、表名或 SQL 内容猜测模式。

## 三、总体架构

```mermaid
flowchart LR
  O[Oracle Engine] --> W[SDE workspace]
  W --> C[Catalog 来源与能力快照]
  C --> M[Meta 结构事实]
  M --> T[Transfer bounded/continuous]
  T --> D[目标提交与公开结果]
```

Oracle Engine 负责连接和许可边界，Catalog 负责来源身份与 workspace 归属，Meta 负责结构事实和版本化读取，Transfer 负责冻结计划、租约、提交和恢复。任何层都不得复制另一层的授权裁决或绕过冻结快照。

## 四、Workspace 探测与能力门控

探测只读取已授权连接中的 workspace 名称、版本化标记、许可状态、注册表和必要空间元数据。探测失败、身份漂移、许可不可用、对象重复或 workspace 被替换时发布 `unavailable`，不沿用旧能力。能力快照必须带来源身份、读取时间、版本或修订摘要，并在消费前复核。

当前基线支持只读结构发现、bounded 读取和明确登记的非版本化写入。开放条件是对应 Provider、最小权限、格式回读、失败清理和正式验收入口均已登记。没有证据的能力只能列为规划，不在 API 或支持矩阵写成已实现。

## 五、Catalog 与元数据模型

`ResourceLocator` 保持统一资源身份。SDE 事实额外保存 Oracle Engine ID、workspace 名称、schema/table、ObjectID/GlobalID 能力、几何列和空间参考。系统对象、版本表、历史表和内部维护表必须按固定白名单过滤，过滤规则属于 Provider 规范，不能由前端传入。

结构事实与权限事实分离。Meta 扫描只提交当前来源允许读取的字段、几何类型、SRID、范围和稳定标识，不能把连接密码、版本表内容或未授权的业务行写入公开 DTO。

## 六、Bounded 读取设计

输出使用统一结构化查询内核和稳定排序键。请求必须绑定已登记 Engine、workspace、表和 revision，按 keyset/cursor 分页，页大小和总预算有界。几何存储、SRID、字段类型和 NULL 语义按 Provider 解析值返回。来源、快照或权限在续页时变化，返回稳定错误，不继续读取新来源。

读取完成后至少核对结果计数、排序连续性、几何有效性、空间参考和来源摘要。页面预览、离线文件和本地 SQL 结果不能代替实际 Provider 读取验收。

## 七、非版本化写入设计

第一版只接受显式目标、固定字段映射和稳定主键。写入前执行 workspace、表、字段、几何类型、SRID、权限和版本摘要校验。目标使用幂等键或明确的 upsert 语义，禁止按行顺序推断身份。ObjectID 由目标生成时必须回读并记录，GlobalID 若由来源提供则校验唯一性和格式。

空间写入拒绝 SRID 冲突、非法几何、不可表示坐标、越界精度和未知字段。失败必须回滚当前事务并清理临时产物，不能把部分成功包装为完成。正式验收需同时证明业务结果、物理回读、Meta/血缘和清理。

## 八、Traditional Versioning 逻辑变化源

只保留一条变化源路线。Source descriptor 冻结 workspace、版本、表集合、主键、捕获窗口和来源身份。初始快照必须无空洞，变化按稳定主键归一化，删除、更新和新增均保留来源版本及顺序。恢复必须以父 execution、租约和 fencing 校验为前提，禁止跨来源续读或自动选择最新版。

变化源健康、延迟、事务压力和恢复窗口分别观测。停止、撤权、版本漂移或来源替换时，任务进入明确失败/暂停状态，待显式恢复，不删除历史事实。Branch Versioning 暂不宣称支持，待许可、版本树、冲突合并和 Hosted 证据齐备后另立专题。

## 九、Transfer 任务语义

- **Bounded**：创建时冻结 Engine、workspace、对象集合、字段计划和来源摘要。执行完成或失败后保留结果、错误和清理事实。
- **Continuous**：固定 descriptor、捕获租约、fencing、提交顺序和恢复游标。暂停、停止、取消和断点恢复是独立动作，恢复必须重新授权并复核来源。
- **共同约束**：任务表、执行记录、扫描/审批和 DLQ 公开字段沿正式 Transfer 契约，本文只保留 SDE 独有条件。

| 能力 | 当前状态 | 通过条件 |
| --- | --- | --- |
| Workspace 发现 | 可规划 | Provider 白名单、来源身份和权限证明 |
| Bounded 读取 | 以实现为准 | 分页、空间参考、物理回读和清理 |
| 非版本化写入 | 受限支持 | 主键/几何/事务/回读证据完整 |
| Traditional Versioning | 设计中 | 无空洞快照、变化归一化、恢复与 Hosted 验收 |
| Branch Versioning | 未支持 | 另行评审许可、冲突和分支语义 |

## 十、安全、权限与许可

连接身份由部署者和 Engine 资源管理边界提供。运行时使用服务身份读取冻结来源，普通用户权限只决定其可见资源和任务操作。最小权限至少区分连接、结构读取、行读取、写入、版本读取和诊断读取。凭据不进入任务定义、日志、Meta 或公开证据。

许可状态是能力门控事实。缺许可、过期、账号被撤权或 workspace 被替换都应明确拒绝，不降级为普通 schema 读取。审计记录操作者、来源身份、版本、结果和脱敏错误。

## 十一、验证环境与实施阶段

无许可环境可完成格式解析、拒绝条件、分页、几何/CRS 纯函数和 Provider 单元测试。正式许可环境验证 workspace 发现、读取、写入、Traditional Versioning 和恢复。每阶段至少保留固定源码、实际 Run/Job、首败、清理结果、未覆盖项。Native、CI、受控页面、Hosted 和产品验收分开记账。

实施顺序为：

1. Provider 连接和 workspace 事实。
2. Meta 结构扫描与过滤。
3. bounded 读取和分页。
4. 非版本化写入与物理回读。
5. Traditional Versioning 变化源。
6. Branch Versioning 评审。

## 十二、阻塞条件与收口

以下任一条件未满足时不得标记已支持：来源身份不可复核、许可边界不明、权限无法最小化、快照存在空洞、恢复没有 fencing、写入没有物理回读、失败没有清理、Hosted 业务证据缺失。本文收口以正式 Provider/Transfer 契约和验收专题为准，新的历史过程放入证据专题并只在本页保留结论与链接。


<!-- 历史链接兼容锚点，详细过程归档到主题证据页。 -->
<a id="phase-1真实-workspace-发现与只读-catalog"></a><a id="phase-2非版本化-bounded-read"></a><a id="phase-3非版本化-bounded-write"></a><a id="phase-4traditional-versioning-logical-source"></a><a id="phase-5sde-continuous-target"></a><a id="phase-6branch-versioning-独立专题"></a>

## 兼容旧链接

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="十三实施阶段"></a>
