# Iceberg 来源与字段保护

[返回 Iceberg 接入验收清单](Iceberg接入验收清单.md#公有云准入与来源验证) · [四组 Hosted 证据](#develop-四组-minio-hosted-结果) · [本机样表与授权](#本机-console-双引擎直接投影复验) · [条件过滤](#本机-console-条件过滤复验) · [多字段 AND](#本机-console-多字段-and-复验) · [聚合](#本机-console-双引擎聚合复验)

## 公有云准入与来源验证

### Iceberg 字段演进与 Security 保护审查

字段保护以表 UUID、原生字段 ID、路径、标准类型、元素类型和可空性组成的结构快照与组件指纹为准。仅能按字段 ID 读取不足以证明保护连续。Meta 负责提供结构事实，Security 负责保护快照，Manager 在预览交付前复核当前页字段，Develop 不能把 Manager 结论当作联邦查询授权。

本地 T1 覆盖普通主体与临时原值主体。原结构及仅列重排保持指纹，普通主体看到掩码，获准主体看到原值。改名、删除后同名重建、交换列名、表 UUID 变化、字段身份缺失或类型／可空性变化均拒绝交付，要求重新扫描和复核。REST Catalog、现场审批、Polaris 实库和 Hosted 页面另验。

### AWS S3 准入核查

当前仓库没有 AWS 凭据、角色或 warehouse 的实测证据，Hosted 只覆盖 MinIO／RustFS。AWS 登记、STS、前缀授权、扫描、预览和撤权仍待正式环境验收。

正式接入须显式 bucket、region、Catalog 角色和 External ID。凭据只授目标表位置，邻表读取和写入均应拒绝。必须保存来源身份、有效期、撤权和清理回执，不能以 MinIO 结果替代 AWS 验收。

### Iceberg 字段身份与保护复核

字段保护不按同名继承旧例外。缺字段身份或表 UUID 不一致时拒绝事实投影。字段变更后的旧 Finding 保留待审，复核新字段后旧例外进入 `superseded`，原主体恢复脱敏。多字段只复核一项不能替换其余未审规则。

本地 DuckDB／Polaris／MinIO、Manager 和 Security 测试已覆盖结构变更、租约、撤权、历史结果脱敏和浏览器提示。首次下载依赖曾出现 EOF，后续固定 DuckDB 版本复验通过，资源均清理。该组不证明 AWS 或真实 Hosted 产品链路。

### MinIO Hosted 字段演进与保护复核

Hosted 已覆盖改名、删除后同名重建和交换列名三类演进。每轮先拒绝旧保护，再在复核新字段后恢复脱敏。撤销表 Grant 后 System 返回 403，工件中的 `field_security.result=passed`、`cleanup=passed` 和 `infra_cleanup=zero_residuals` 是该轮最小证据。

保留的代表性证据为 [完整部署作业](https://github.com/pampa0629/addp/actions/runs/50120104019/job/154539743169)、官方工件（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/50120104019)；原链接：`https://github.com/pampa0629/addp/actions/runs/50120104019/artifacts/17149937942`） 和两轮前置失败 [首轮](https://github.com/pampa0629/addp/actions/runs/50099685287/job/154467715479)、[第二轮](https://github.com/pampa0629/addp/actions/runs/50108006142/job/154497190948)。前置失败不计通过，但清理结果保留。

### Develop 纳管与旧执行回读

修复前的纳管 Hosted 记录证明旧执行仍可返回原值，属于已关闭缺陷。正式规则是历史详情可保留身份和状态，但不得继续交付 `metadata.result`，当次 `/result` 在当前表授权失效时返回 403 `data_protection_required`。修复版 Hosted 记录已按该判据通过，撤权后历史与当次结果均无原值，清理和 Infra 零残留通过。

代表性证据保留 [修复版 MinIO Hosted T4](https://github.com/pampa0629/addp/actions/runs/50475158061/job/155744815145) 及 工件（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/50475158061)；原链接：`https://github.com/pampa0629/addp/actions/artifacts/17306681499`）。别名和表达式仍在提交阶段返回 `query read set unresolved`，未创建执行，此错误属于能力限制，不计作保护拒绝。

### Develop 直接字段冻结与全列读取隔离

Develop 当前冻结策略是全列读取，显式选列、别名、表达式和过滤在授权前拒绝，不得降级为 `*`。本地模块测试覆盖字段身份、重复列、错表 UUID、非法字段 ID、快照复制和撤权。Hosted 或真实引擎按列读取尚未开放，保留 [第一阶段合入版本](https://github.com/pampa0629/addp/pull/633) 作为实现证据。

### System 读取范围核验

System 在申请 Catalog 租约前核对表 UUID、字段摘要、指纹和边界哈希。缺列、子集、重复、重排、交换列名、同名重建、别名、类型或可空性不符均拒绝。Catalog 发生变化而 Meta 尚未更新时，现场也必须拒绝或拦截，不能重放旧引用。

本地 Polaris、Meta、Manager、Develop 和双引擎门禁已覆盖该边界。曾因本机缺 CA 文件导致依赖下载阻断，补充系统 CA 后同一入口通过，保留原失败作为环境缺口；该组不开放直接选列。

### Develop 四组 MinIO Hosted 结果

四组 Hosted 结果覆盖直接投影、条件过滤、多字段 AND 和原生聚合。共同结论是撤权后旧游标、历史 `/result` 和新提交均不得交付原值，Security 纳管场景对不支持的字段操作返回 `protection_operation_unsupported`。每轮最小证据为固定源码、Run／Job、`iceberg-browser.json`、`summary.txt`、清理状态及代表性页面结果。

各轮详细链接仍保留在原专题入口：[双引擎直接字段投影](#develop-双引擎直接字段投影)、[双引擎条件过滤](#develop-双引擎条件过滤)、[多字段 AND 联验](#develop-多字段-and-联验)、[双引擎原生聚合](#develop-双引擎原生聚合)。失败、取消和未覆盖项只在对应主题下保留一条结论，不再重复完整流水。

### 双引擎直接字段投影

本机确认输出列、原生 ID、行数、空结果结构和两引擎差异，撤权后重提失败且无结果。该组不承诺用户排序下两引擎前 N 行一致，详见[逐例记录](https://github.com/pampa0629/addp/blob/8175b2e8038e0a1021811a098863f166a120dd60/docs/plan/Iceberg来源与字段保护.md#L312-L317)。

### 双引擎条件过滤

本机覆盖空值、范围、LIMIT 和空结果，过滤列保留结构身份，撤权后新提交返回权限失败。多字段 AND 的完整组合见[多字段 AND 安全设计](Iceberg条件过滤安全设计.md#多字段-and-安全设计)。

### 多字段 AND 联验

修复后两引擎在 `Iceberg_Local_Polaris` 别名下完成五组条件验证，保留空集结构和列身份，撤权后执行在授权阶段失败。首次使用显示名导致预检／提交失败，保留为别名提示证据，不计入业务失败。详例见[逐例执行 UUID](https://github.com/pampa0629/addp/blob/8175b2e8038e0a1021811a098863f166a120dd60/docs/plan/Iceberg来源与字段保护.md#L349-L355)。

### 双引擎原生聚合

本机与 Hosted 均覆盖 COUNT、MIN、MAX、NULL、空集、分组、过滤和跨文件合组。计数以十进制文本传输，空集保留列结构，超限整批拒绝。撤权后新提交 `permission_denied`，历史结果不交付。Hosted 只保留首个超时和后续通过结论，不列轮询流水。

### 整数求和与平均值原型

原型只确认整型 SUM/AVG、NULL 和十进制传输，不构成独立产品能力，正式边界沿当前聚合规范和[双引擎原生聚合](#双引擎原生聚合)。

### 整数求和与平均值正式执行

两引擎返回类型、空集和撤权已验证，Hosted 证据沿四组聚合总表和工件定位。

### 本机 Console 整数 SUM 与 AVG 复验

本机 Console 只证明页面提交、结果结构和撤权失败，不能代替 Hosted，固定源码与页面结果沿旧链接定位。

### Develop 原生分组聚合

分组聚合支持单键、复合键、过滤、NULL 和空集，结果字段由冻结计划派生。跨文件合组、上限拒绝、撤权和历史结果保护已覆盖。一次 Hosted 超时首败及同版通过工件保留，不重复过程日志。

### 本机 Console 分组复验

本机页面覆盖五组分组和过滤场景，十次执行成功，撤权后重提失败。该结果仅证明当前本机页面与执行响应一致，不代替 Hosted 证据。

### 本机 Console 双引擎聚合复验

本机双引擎五组聚合结果一致，撤权后执行失败。环境版本、清理和逐请求 UUID沿旧链接保留，正文只保留结果口径和限制。

### Meta 命名空间快捷扫描复验

Meta 快捷扫描已从名称行和选择器分别提交精确 namespace 目标，子命名空间只扫描自身，父命名空间才覆盖分支。该组只证明基础扫描范围，不签发内容读取 Grant。

### RustFS 单表临时凭据

本地 Polaris 1.9.1／RustFS 1.0.5 已验证精确表临时凭据、邻表拒绝、写入拒绝、Catalog 重启后 UUID 保持和零残留。完整数据读取与撤权见[完整部署回执](Iceberg逻辑表读取与撤权.md#rustfs-完整部署读取与撤权)。

[doc1]: ../spec/Security投影同步与出口执行.md#102-develop-当次原值结果与脱敏历史

## 兼容导航

以下锚点保留用于历史证据和外部链接，正文已归并到主题结论：

<a id="decimal-源列身份与聚合原型"></a>
<a id="develop-双引擎原生聚合"></a>
<a id="develop-双引擎条件过滤"></a>
<a id="develop-双引擎直接字段投影"></a>
<a id="develop-多字段-and-联验"></a>
<a id="本机-console-双引擎直接投影复验"></a>
<a id="本机-console-多字段-and-复验"></a>
<a id="本机-console-条件过滤复验"></a>

详见[双引擎直接字段投影](#双引擎直接字段投影)、[双引擎条件过滤](#双引擎条件过滤)、[多字段 AND 联验](#多字段-and-联验)和[双引擎原生聚合](#双引擎原生聚合)。
