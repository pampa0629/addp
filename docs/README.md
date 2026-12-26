# ADDP 文档总览

ADDP 文档按“概念 → 正式规范 → 指南/测试 → 计划/证据”组织。长期有效的契约只保留在 `docs/concepts` 和 `docs/spec`，`docs/plan` 存待决方案，`docs/spec/testing/evidence` 只保留代表性结论、失败和未覆盖项。`docs/books` 为独立书稿，不纳入本清单。

## 推荐阅读顺序

1. [开发原则](spec/addp开发原则.md) 与[模块架构](concepts/addp模块架构图.md)
2. [账号与权限](concepts/addp账号与权限体系图.md)、[数据项与授权](spec/addp授权上下文规范.md)
3. [任务体系](spec/addp任务体系规范.md)、[执行记录与租约](spec/tasks/执行记录与租约.md)、[编排与调度](spec/tasks/编排与调度.md)
4. [引擎体系](concepts/addp引擎体系图.md)、[插件接口](spec/addp引擎插件接口规范.md)、[路径语义](spec/addp存储引擎路径体系规范.md)
5. 目标模块的 `CLAUDE.md`、README、测试专题和验收证据

## 常用入口

- [配置与端口](spec/addp配置介绍.md) · [端口分配](spec/addp端口分配.md) · [开发服务生命周期](spec/addp开发服务生命周期与构建身份规范.md)
- [API 设计](spec/addp-API设计规范.md) · [Swagger](spec/addp-Swagger集成指南.md) · [网关架构](../gateway/docs/gateway架构说明.md)
- [前端路由与可恢复状态](spec/addp前端路由与可恢复状态规范.md) · [国际化](concepts/addp国际化体系图.md)
- [运行观测](spec/addp平台运行观测规范.md) · [Cleanup](spec/addp-cleanup体系规范.md) · [故障排查](guide/addp常见故障排查.md)
- [测试与验收](spec/addp测试与验收规范.md) · [T0–T3](spec/testing/T0-T3测试规范.md) · [T4 Online](spec/testing/T4-Online验收规范.md) · [T5 发布认证](spec/testing/T5-发布认证规范.md) · [验收证据索引](spec/testing/验收证据索引.md)

## 规划与进行中专题

计划文档只表达未决设计、迁移步骤或未完成项，收口后回写正式规范并保留证据来源：

- [身份、安全与平台运行](plan/ADDP IAM协议与身份联合后续设计.md) · [数据安全专题](plan/ADDP数据安全与隐私保护体系专题.md) · [平台观测设计](plan/ADDP平台运行监控与可观测性设计.md)
- [任务执行收口](plan/ADDP任务执行管理统一收口专题.md) · [调度改造](plan/ADDP调度与任务编排统一改造专题.md) · [Transfer 后续能力](plan/transfer后续能力清单.md)
- [格式矩阵](plan/common-format格式完善矩阵.md) · [Iceberg 系列](plan/Iceberg接入验收清单.md)

## 主题导航

### AI 智能体与推理
[智能体交互协议](spec/addp智能体交互协议规范.md) · [Tool 开放](spec/addp智能体Tool开放规范.md) · [智能体评测](spec/addp智能体评测规范.md) · [AI 推理接口](spec/addp AI推理接口规范.md) · [推理与模型](concepts/modules/配置管理与AI推理.md)

### 资源定位、目录与数据检索
[企业资源目录实现](spec/addp企业资源目录实现规范.md) · [扫描深度与授权事实](spec/扫描深度与授权事实.md) · [数据项探测器](spec/addp数据项探测器规范.md) · [资源定位](spec/资源定位与扫描路径.md) · [Catalog 接口](spec/Catalog管理与查询接口.md)

### Workbench、服务与应用
[数据服务消费](spec/addp数据服务消费与数据应用规范.md) · [Workbench 渲染](spec/Workbench渲染与交互.md) · [Workbench 组件模型](spec/Workbench组件与应用模型.md) · [服务体系图](concepts/addp数据服务体系图.md)

### 任务、执行、编排与监控
[任务定义与授权](spec/tasks/任务定义与授权.md) · [模块任务契约](spec/tasks/模块任务契约.md) · [生产来源与产物扫描](spec/tasks/生产来源与产物扫描.md) · [Transfer 同步](spec/tasks/Transfer同步执行.md) · [执行监控](spec/tasks/执行监控.md) · [运行观测规范](spec/addp平台运行观测规范.md)

### 数据类型、格式与空间计算
[数据类型事实](spec/元数据类型事实.md) · [格式能力](spec/addp数据类型与文件格式能力规范.md) · [内置格式](spec/addp内置数据类型与文件格式规范.md) · [栅格算子契约](spec/workflow/栅格算子契约.md) · [DEM 与水文](spec/workflow/DEM与水文算子.md) · [数据质量](spec/addp数据质量规范.md)

### 数据安全、授权与生命周期
[授权上下文](spec/addp授权上下文规范.md) · [登录认证](spec/addp登录认证的统一要求.md) · [权限与角色发布](spec/addp权限与角色发布规范.md) · [数据安全实现](spec/addp数据安全与隐私保护实现规范.md) · [Cleanup](spec/addp-cleanup体系规范.md)

### 空间成果、三维与引擎消费
[Manager 文件与预览](spec/testing/scenarios/Manager文件与预览.md) · [Manager 与空间成果](spec/testing/scenarios/Manager与空间成果.md) · [引擎模块消费关系](concepts/引擎模块消费关系.md) · [科学容器验收](spec/testing/scenarios/科学容器只读验收.md) · [Spark 与 HDFS](spec/testing/scenarios/Spark与HDFS消费验收.md)

## 维护规则

同一规则只维护一份权威正文，其他入口只做短导航和边界提示。历史证据保留固定版本、代表性结果、首败/未覆盖和旧链接，不保留逐轮聊天或重复命令。链接失效、规范冲突和实现变化优先修正权威正文，再同步导航。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="ai-智能体能力开放主题"></a>
<a id="supermap-工作流运行时主题"></a>
<a id="workbench-数据服务消费与数据应用主题"></a>
<a id="三维模型倾斜摄影与点云主题"></a>
<a id="任务执行编排与监控主题"></a>
<a id="企业资源目录主题"></a>
<a id="数据安全与隐私保护主题"></a>
<a id="数据标准与建模主题"></a>
<a id="数据类型与格式主题"></a>
<a id="数据血缘与服务依赖主题"></a>
<a id="数据质量主题"></a>
<a id="智能计算工作流"></a>
<a id="栅格tiff-cog-与空间快显主题"></a>
<a id="格式预览与空间成果"></a>
<a id="目录定位"></a>
<a id="目录语义与应用"></a>
<a id="编排执行与数据同步"></a>
<a id="资源回收与生命周期主题"></a>
<a id="资源定位资源树与数据检索主题"></a>
<a id="身份安全与平台运行"></a>
<a id="远期设计入口"></a>
