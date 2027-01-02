# ADDP 文档总览

这是 `docs/` 目录的入口页，用来快速找到平台概念、规范、规划和运行指南。

## 目录定位

- `concepts/`：概念层面介绍，解释平台“是什么”“为什么这样设计”。
- `spec/`：实现层面规范，定义开发约束、接口边界和统一规则。
- 模块目录下的 `README.md`、`CLAUDE.md`、`docs/`：记录只在单个模块内部生效的技术实现、helper 边界和局部流程。
- 仓库根目录 `skills/`：平台共享任务方法，由 Agent Runtime 按需加载；本目录 `docs/skills/` 保存 Skill 规范与使用说明。
- `pr/`：宣传文章与对外材料。
- `ppt/` 收录专题报告。《[一体化平台建设思路](ppt/一体化平台建设思路.md)》提供 [Word 正文](ppt/一体化平台建设思路.docx)、[演示文稿](ppt/一体化平台建设思路.pptx)、[HTML 放映版](ppt/一体化平台建设思路.html)和[七章思维导图](ppt/一体化平台建设思路（七章完整思维导图）.xmind)。
- `plan/`：进行中的工作、待确认设计、远期候选和验收缺口；稳定结论回写概念或正式规范，历史过程由 Git 和 CI 保存。
- `guide/`：部署、开发、排障等操作指南。

## 推荐阅读顺序

1. [核心概念总览](concepts/addp核心概念关系图.md)
2. [账号与权限体系](concepts/addp账号与权限体系图.md)
3. [模块架构图](concepts/addp模块架构图.md)：平台总览、模块职责、共享能力与运行机制的专题入口。
4. [国际化体系图](concepts/addp国际化体系图.md)
5. [开发原则](spec/addp开发原则.md)
6. [新模块开发指南](spec/addp新模块开发指南.md#阅读导航)：按篇首导航选择接入步骤、排查与交付检查清单。
7. [测试与验收规范](spec/addp测试与验收规范.md)
8. [国际化开发规范](spec/addp国际化开发规范.md)
9. [前端路由与可恢复状态规范](spec/addp前端路由与可恢复状态规范.md)
10. [部署和开发步骤](guide/addp部署和开发步骤.md)
11. [常见故障排查](guide/addp常见故障排查.md)
12. [开发服务生命周期与构建身份规范](spec/addp开发服务生命周期与构建身份规范.md)

## 常用入口

同一主题的概念、规范、操作和待办按下方主题分组。验收层级以[标准入口](spec/addp测试与验收规范.md#三标准入口)和固定版本的实际结果为准。

- **目录与术语**　[概念文档](concepts/) · [规范文档](spec/) · [术语表](concepts/addp术语表.md) · [核心对象 ER 图（元模型）](concepts/addp核心对象ER图（元模型）.md)
- **身份与授权**　[授权上下文规范](spec/addp授权上下文规范.md) · [权限与角色发布规范](spec/addp权限与角色发布规范.md) · [数据创建、写入与覆盖权限契约](spec/authorization/数据创建写入覆盖权限契约.md) · [OAuth 授权规范](spec/addp%20OAuth授权规范.md) · [System IAM 数据模型与迁移规范](../system/docs/IAM数据模型与迁移规范.md) · [System OAuth 与 Fosite 实现说明](../system/docs/OAuth与Fosite实现说明.md) · [IAM 三员初始化操作指南](guide/addp%20IAM三员初始化操作指南.md)
- **目录与扫描**　[元数据体系图](concepts/addp元数据体系图.md) · [企业资源目录体系图](concepts/addp企业资源目录体系图.md) · [企业资源目录实现规范](spec/addp企业资源目录实现规范.md) · [数据项体系图](concepts/addp数据项体系图.md) · [数据类型和格式体系图](concepts/addp数据类型和格式体系图.md) · [元数据扫描机制规范](spec/addp元数据扫描机制规范.md)
- **任务与治理**　[任务体系规范](spec/addp任务体系规范.md) · [数据服务消费与数据应用规范](spec/addp数据服务消费与数据应用规范.md) · [数据质量规范](spec/addp数据质量规范.md) · [数据血缘能力规范](spec/addp数据血缘能力规范.md) · [资源回收（Cleanup）体系规范](spec/addp-cleanup体系规范.md)
- **格式与存储**　[数据类型与文件格式扩展指南](spec/addp数据类型与文件格式扩展指南.md) · [数据项探测器规范](spec/addp数据项探测器规范.md) · [元数据 attributes 规范](spec/addp元数据attributes规范.md) · [数据类型与格式能力规范](spec/addp数据类型与格式能力规范.md) · [内容 I/O 抽象规范](spec/addp内容IO抽象规范.md) · [内置数据类型与文件格式规范](spec/addp内置数据类型与文件格式规范.md) · [Iceberg REST Catalog 接入验收清单](plan/Iceberg接入验收清单.md)
- **开发与验证**　[数据库无关分析计算契约](spec/addp引擎插件接口规范.md#数据库无关分析计算契约) · [Online 场景索引](spec/addp测试与验收规范.md#online-场景索引) · [新模块开发指南](spec/addp新模块开发指南.md)
- **观测与预览**　[模块服务运行日志规范](spec/addp模块服务运行日志规范.md) · [平台运行观测规范](spec/addp平台运行观测规范.md) · [主机接入与采集发现](spec/addp平台运行观测规范.md#四主机接入与采集发现) · [指标查询与展示](spec/addp平台运行观测规范.md#六指标查询与展示口径) · [平台告警与通知](spec/addp平台运行观测规范.md#七平台告警与通知) · [Manager 预览浏览器门禁](spec/testing/Owner补充门禁.md#manager-预览浏览器门禁) · [Engine Catalog 概念与读取边界](concepts/addp引擎体系图.md#实时-engine-catalog元数据快照和数据预览的边界)
- **业务与规划**　[本体定义与发布规范](spec/addp本体定义与发布规范.md) · [Outdoor 业务语义](concepts/Outdoor业务语义.md) · [Outdoor 数据治理与指标实现规范](spec/Outdoor数据治理与指标实现规范.md) · [栅格计算与成果契约规范](spec/addp栅格计算与成果契约规范.md) · [规划与进行中专题](#规划与进行中专题) · [技能文档](skills/) · [平台 Skill 规范](skills/addp-Skill规范.md) · [个人 Claude Code 环境](skills/Claude-Skills使用指南.md) · [识别问题排查](skills/Skills问题排查.md)
- **接口专题**　[引擎插件](spec/addp引擎插件接口规范.md) · [格式插件开发示例](guide/format-runtime/README.md) · [查询与联邦执行](spec/providers/查询运行与联邦执行.md) · [数据项与组成授权](spec/authorization/数据项与组成授权.md) · [上传与任务产出](spec/authorization/上传与任务产出初始授权.md)

<a id="远期设计入口"></a>

## 规划与进行中专题

[专题目录](plan/)统一维护待确认设计、进行中工作和验收缺口。实施与验收状态按各专题认定，现行能力以概念、正式规范和模块文档为准。

### 身份、安全与平台运行

- [ADDP IAM 协议与身份联合后续设计](plan/ADDP%20IAM协议与身份联合后续设计.md) · [OIDC 启用](plan/ADDP%20IAM协议与身份联合后续设计.md#addp-iam-oidc-启用设计) · [外部 IdP 与账号供应](plan/ADDP%20IAM协议与身份联合后续设计.md#addp-iam-外部-idp-与账号供应设计)
- [ADDP 数据安全与隐私保护后续事项](plan/ADDP数据安全与隐私保护体系专题.md)
- [ADDP 系统安全扫描与漏洞治理](plan/ADDP系统安全扫描与漏洞治理.md)
- [ADDP 平台运行监控后续事项](plan/ADDP平台运行监控与可观测性设计.md) · [能力状态和剩余工作](plan/ADDP平台运行监控与可观测性设计.md#一当前实现与剩余工作) · [验收缺口与历史证据入口](plan/ADDP平台运行监控与可观测性设计.md#三验收状态与剩余缺口)
- [ADDP 模块服务运行日志验收与后续事项](plan/ADDP模块服务运行日志设计.md) · [历史验收证据](plan/ADDP模块服务运行日志设计.md#三已留存的验收证据) · [待验收范围](plan/ADDP模块服务运行日志设计.md#四剩余验收与范围准入)
- [平台数据库与对象存储解耦设计](plan/平台数据库与对象存储解耦设计.md)
- [ADDP 模块与引擎注册治理后续验收](plan/ADDP模块与引擎注册治理专题.md) · [模块与引擎注册治理后续验收](plan/ADDP模块与引擎注册治理专题.md#剩余证据) · [Hosted 模块注册恢复](spec/testing/scenarios/部署与执行恢复.md#module-registry-recovery) · [专用 macOS 消费方与引擎恢复](spec/testing/scenarios/部署与执行恢复.md#consumer-engine-recovery)
- [ADDP CI 治理与 Online 验收待办](plan/ADDP%20CI治理与Online验收待办.md) · [GitHub 外部治理](plan/ADDP%20CI治理与Online验收待办.md#addp-github-外部治理待办) · [专用 Runner 准备](plan/ADDP%20CI治理与Online验收待办.md#addp-online-验收后续事项) · [尚缺实机报告的场景](plan/ADDP%20CI治理与Online验收待办.md#三待取得专用环境报告的范围)
- [Service 发布服务访问路径待决事项](plan/api-module-prefix专项清理记录.md)

### 编排、执行与数据同步

- [ADDP 调度与任务编排统一改造专题](plan/ADDP调度与任务编排统一改造专题.md) · [待确认问题](plan/ADDP调度与任务编排统一改造专题.md#六待决事项)
- [ADDP 任务执行管理统一收口专题](plan/ADDP任务执行管理统一收口专题.md) · [剩余工作与共享环境](plan/ADDP任务执行管理统一收口专题.md#六剩余工作与共享环境)
- [Transfer 后续能力清单](plan/transfer后续能力清单.md)
- [ADDP 跨网离线表同步设计](plan/跨网离线表同步设计.md)
- [ADDP 数据导入后续事项](plan/数据导入流程设计.md)
- [ArcGIS SDE 支持设计](plan/ArcGIS%20SDE支持设计.md)

### 格式、预览与空间成果

- [ADDP 第三方插件扩展与能力发现](plan/ADDP第三方插件扩展与能力发现.md)
- [文件系统与目录表格后续事项](plan/文件系统与目录表格后续事项.md)
- [common/format 后续事项与验收边界](plan/common-format格式完善矩阵.md)
- [Manager 浏览器回归后续验收](plan/Manager前端浏览器回归测试专题.md) · [Manager 浏览器回归后续验收](plan/Manager前端浏览器回归测试专题.md#尚需核对的场景覆盖)
- [ADDP CAD 后续路线](plan/addp-CAD数据支持设计.md)
- [栅格算子：当前能力与待验事项](plan/栅格算子体系后续专题.md)
- [算子中间成果与血缘待办](plan/算子中间成果与血缘待办.md)：单次执行只读加工过程已验收，实际端口贡献和中间结果摘要待确认。
- [铁路两侧耕地面积计算的 AI 自动化实验](plan/铁路占耕地面积计算-AI自动化实验.md)

### 目录、语义与应用

- [Knowledge 接入与验收边界](plan/Knowledge知识库接入.md) · [WeKnora 版本与定制记录](../knowledge/weknora/README.md)
- [ADDP 企业资源目录能力专题](plan/ADDP企业资源目录能力专题.md) · [当前能力边界](plan/ADDP企业资源目录能力专题.md#二当前能力边界) · [未决设计与剩余工作](plan/ADDP企业资源目录能力专题.md#三剩余工作) · [验收与维护方式](plan/ADDP企业资源目录能力专题.md#四验收与维护方式)
- [Asset 数据产品生命周期与授权（待评审）](plan/Asset数据产品生命周期与授权.md) · [下架与退出](plan/Asset数据产品生命周期与授权.md#普通下架退出与紧急处置) · [实施顺序与验收](plan/Asset数据产品生命周期与授权.md#实施顺序与验收)
- [ADDP Ontology 后续设计与验收](plan/ADDP%20Ontology最小设计契约.md) · [Graph 与 Agent 后续方向](plan/ADDP%20Ontology最小设计契约.md#graph-与-agent-后续能力方向) · [当前边界与验收缺口](plan/ADDP%20Ontology最小设计契约.md#一当前边界与待办) · [待确认的 Graph 职责迁移](plan/ADDP%20Ontology最小设计契约.md#五graph-职责迁移待确认) · [正式场景](spec/testing/scenarios/平台观测与语义生命周期.md#ontology-revision-lifecycle)
- [Outdoor 数据治理与语义闭环后续事项](plan/Outdoor业务数据治理推进方案.md)
- [ADDP 智能体能力开放后续事项](plan/ADDP智能体能力开放体系专题.md)
- [ADDP Workbench 后续事项与验收](plan/ADDP%20Workbench数据服务消费与数据应用专题.md) · [延期能力](plan/ADDP%20Workbench数据服务消费与数据应用专题.md#一延期能力) · [Power Query Connector 待实施设计](plan/ADDP%20Workbench数据服务消费与数据应用专题.md#四power-query-connector-待实施设计) · [历史验收及覆盖边界](plan/ADDP%20Workbench数据服务消费与数据应用专题.md#二验收与证据边界)

## AI 智能体能力开放主题

先确认 Agent 与 Tool 的调用边界，再看交互、评测与授权。

- [智能体 Tool 开放规范](spec/addp智能体Tool开放规范.md)
- [ADDP Skill 规范](skills/addp-Skill规范.md)
- [智能体交互协议规范](spec/addp智能体交互协议规范.md)
- [智能体评测规范](spec/addp智能体评测规范.md)
- [授权上下文规范](spec/addp授权上下文规范.md) · [OAuth 授权规范](spec/addp%20OAuth授权规范.md)
- [API Agent 友好性](spec/api/AI-Agent友好性.md) · [响应与错误](spec/api/响应与错误.md)
- [Agent 模块说明](../agent/CLAUDE.md) · [common-python 模块说明](../common-python/CLAUDE.md) · [common-frontend 说明](../common-frontend/README.md)
- [ADDP 智能体能力开放体系专题](plan/ADDP智能体能力开放体系专题.md)
- [铁路占耕地面积计算 AI 自动化实验](plan/铁路占耕地面积计算-AI自动化实验.md)
- [本体定义与发布规范](spec/addp本体定义与发布规范.md) · [Ontology 后续设计与验收](plan/ADDP%20Ontology最小设计契约.md#一当前边界与待办)

AI 模型接入、在线厂商账号、内网模型服务、模型档案、场景绑定或推理密钥管理，应先阅读 [ADDP AI 推理接口规范](spec/addp%20AI推理接口规范.md)；资源归属、授权、凭据、接口与验证的专题索引见 [Inference 模块导航](../inference/CLAUDE.md#专题导航)。Agent 与 Copilot 只消费统一推理数据面，不拥有 Provider 或 API Key。

## 资源定位、资源树与数据检索主题

按资源身份、定位、搜索和预览的顺序排查。

- [数据项体系图](concepts/addp数据项体系图.md)
- [路径统一和指纹计算](spec/addp路径统一和指纹计算.md)
- [存储引擎路径体系规范](spec/addp存储引擎路径体系规范.md)
- [共享模块介绍](concepts/addp共享模块介绍.md)
- [元数据 attributes 规范](spec/addp元数据attributes规范.md)
- [Manager 数据预览与资源树实现规范](../manager/docs/数据预览与资源树实现规范.md)
- [Manager 数据预览语义协议](../manager/docs/数据预览语义协议.md)
- [Git 版本化文件存储引擎接入设计](plan/Git版本化文件存储引擎接入设计.md)
- [Manager 数据剖析规范](../manager/docs/数据剖析规范.md)
- [Manager 快显概念说明](../manager/docs/快显概念说明.md)
- [Manager 快显实现规范](../manager/docs/快显实现规范.md)
- [Manager 向量化概念说明](../manager/docs/向量化概念说明.md)
- [Manager 向量化能力说明](../manager/docs/向量化能力说明.md)

- [一张图与 Portal 改造规划](plan/一张图与Portal改造规划.md)

## Workbench 数据服务消费与数据应用主题

从发布契约查到运行端。资产授权与组件查询分别核验。

- [Service 统一授权模型](spec/addp数据服务消费与数据应用规范.md#94-服务统一授权模型) · [服务来源读取授权](spec/addp数据服务消费与数据应用规范.md#95-服务来源读取授权) · [存量影响与验收](plan/Service统一授权迁移与验收.md)

- [模块架构图](concepts/addp模块架构图.md)
- [数据服务体系图](concepts/addp数据服务体系图.md)
- [API 设计规范](spec/addp-API设计规范.md)
- [企业资源目录实现规范](spec/addp企业资源目录实现规范.md)
- [正式规范](spec/addp数据服务消费与数据应用规范.md) · [后续事项与验收](plan/ADDP%20Workbench数据服务消费与数据应用专题.md) · [外部 AI 应用工作区与回流协议](plan/Workbench外部AI应用工作区与回流协议.md)
- [Outdoor 数据治理与指标实现规范](spec/Outdoor数据治理与指标实现规范.md)

## 企业资源目录主题

Catalog 管编目与责任，专业事实和最终访问裁决归对应 Owner。

- [企业资源目录体系图](concepts/addp企业资源目录体系图.md)
- [企业资源目录实现规范](spec/addp企业资源目录实现规范.md)
- [账号与权限体系](concepts/addp账号与权限体系图.md)
- [剩余工作](plan/ADDP企业资源目录能力专题.md#三剩余工作) · [验收与维护方式](plan/ADDP企业资源目录能力专题.md#四验收与维护方式)

## 数据安全与隐私保护主题

分别核对源授权、纳管状态、保护投影和实际输出。

- [数据安全与隐私保护体系图](concepts/addp数据安全与隐私保护体系图.md)
- [数据安全与隐私保护实现规范](spec/addp数据安全与隐私保护实现规范.md)
- [账号与权限体系](concepts/addp账号与权限体系图.md)
- [企业资源目录体系图](concepts/addp企业资源目录体系图.md)
- [数据安全与隐私保护体系专题](plan/ADDP数据安全与隐私保护体系专题.md)
- [数据保护待办与验收缺口](plan/ADDP数据安全与隐私保护体系专题.md#保护能力待办与验收缺口)

## 栅格、TIFF / COG 与空间快显主题

先核来源组成与空间事实，再核预览、任务及成果。

- [数据类型和格式体系图](concepts/addp数据类型和格式体系图.md)
- [数据项探测器规范](spec/addp数据项探测器规范.md)
- [元数据 attributes 规范](spec/addp元数据attributes规范.md)
- [Manager 快显概念说明](../manager/docs/快显概念说明.md)
- [Manager TIFF 与 COG 快显](../manager/docs/quick-view/TIFF与COG.md) · [共用契约](../manager/docs/quick-view/共用契约.md#快显能力)
- [Manager raster_cog 表](../manager/docs/tables/raster_cog表.md) · [task_definitions 表](../manager/docs/tables/task_definitions表.md)
- [栅格计算与成果契约规范](spec/addp栅格计算与成果契约规范.md) · [后续专题](plan/栅格算子体系后续专题.md)

## 智能计算工作流

- [AI Workflow 设计、职责与验证](spec/workflow/智能计算工作流.md)
- [离线模型包与工作流推理](<spec/addp AI推理接口规范.md#离线模型包与工作流推理>)

## SuperMap 工作流运行时主题

按平台、许可、依赖与部署环境核对。

- [引擎体系图](concepts/addp引擎体系图.md)
- [ADDP 工作流计算引擎接口规范](spec/addp工作流计算引擎接口规范.md)
- [SuperMap Workflow Engine README](../engines/supermap-workflow/README.md)
- [数据血缘能力规范](spec/addp数据血缘能力规范.md)

## 数据血缘与服务依赖主题

区分执行事实、服务发布依赖与页面展示。

- [数据血缘能力规范](spec/addp数据血缘能力规范.md)
- [数据项体系图](concepts/addp数据项体系图.md)
- [任务体系规范](spec/addp任务体系规范.md)
- [数据服务体系图](concepts/addp数据服务体系图.md)
- [共享模块介绍](concepts/addp共享模块介绍.md)

## 三维模型、倾斜摄影与点云主题

从格式和精确组成查到成果转换、读取与部署。

- [数据类型和格式体系图](concepts/addp数据类型和格式体系图.md)
- [内置数据类型与文件格式规范](spec/addp内置数据类型与文件格式规范.md)
- [数据项探测器规范](spec/addp数据项探测器规范.md)
- [元数据 attributes 规范](spec/addp元数据attributes规范.md)
- [Manager 三维模型、点云与高斯泼溅预览说明](../manager/docs/三维模型、点云与高斯泼溅预览说明.md)
- [Model3D Workflow](../engines/model3d-workflow/README.md)
- [PointCloud Workflow](../engines/pointcloud-workflow/README.md)
- [电力 GIM 格式插件接入设计](plan/电力GIM格式插件接入设计.md) · [工程模型通用读取示例](guide/engineering-model-reader/README.md)
- [三维与点云后续路线](plan/common-format格式完善矩阵.md#三维点云与高斯后续路线)

## 数据类型与格式主题

引入格式时依次核对身份、检测、能力与内容读写。

- [数据项体系图](concepts/addp数据项体系图.md)
- [数据类型和格式体系图](concepts/addp数据类型和格式体系图.md)
- [元数据体系图](concepts/addp元数据体系图.md)
- [元数据扫描机制规范](spec/addp元数据扫描机制规范.md)
- [数据类型与格式能力规范](spec/addp数据类型与格式能力规范.md)
- [数据项探测器规范](spec/addp数据项探测器规范.md)
- [元数据 attributes 规范](spec/addp元数据attributes规范.md)
- [内容 I/O 抽象规范](spec/addp内容IO抽象规范.md)
- [内置数据类型与文件格式规范](spec/addp内置数据类型与文件格式规范.md)
- [数据类型与文件格式扩展指南](spec/addp数据类型与文件格式扩展指南.md)

## 任务、执行、编排与监控主题

先查任务契约，再定位生产者、执行监控与恢复边界。

- [任务体系规范](spec/addp任务体系规范.md)
- [任务编排体系图](concepts/addp任务编排体系图.md)
- [监控与执行体系图](concepts/addp监控与执行体系图.md)
- [元数据扫描机制规范](spec/addp元数据扫描机制规范.md)
- [Transfer 模块入口](../transfer/README.md) · [启动与验证](../transfer/README.md#启动与验证)
- [Transfer 任务语义与同步模式](../transfer/docs/transfer-任务语义与同步模式.md)
- [Transfer 后续能力清单](plan/transfer后续能力清单.md)
- [ArcGIS SDE 支持设计](plan/ArcGIS%20SDE支持设计.md)
- [调度与任务编排统一改造专题](plan/ADDP调度与任务编排统一改造专题.md#六待决事项)
- [任务执行管理统一收口专题](plan/ADDP任务执行管理统一收口专题.md#六剩余工作与共享环境)

## 数据质量主题

核对规则、冻结来源及专业结果读取。

- [数据质量规范](spec/addp数据质量规范.md) · [专业执行读取与安全 DTO](spec/addp数据质量规范.md#专业执行读取与安全-dto)
- [任务体系规范](spec/addp任务体系规范.md)
- [授权上下文规范](spec/addp授权上下文规范.md)
- [Standard 模块说明](../standard/CLAUDE.md) · [Quality 阅读导航](../quality/CLAUDE.md#阅读导航)
- [Quality 标准入口与 CI 登记](../quality/CLAUDE.md#标准入口与-ci-登记) · [隔离、身份与清理](../quality/CLAUDE.md#隔离身份与清理)
- [Quality 固定版本验收证据](../quality/CLAUDE.md#固定版本验收证据)

## 数据标准与建模主题

Standard 管标准定义，Model 管实现与发布修订。

- [Standard 阅读导航](../standard/CLAUDE.md#阅读导航)
- [Model 模块说明](../model/CLAUDE.md)
- [Model 概念与数据约束规范](../model/docs/model概念与数据约束规范.md) · [授权边界](../model/docs/model概念与数据约束规范.md#二授权边界) · [数据元修订冻结](../model/docs/model概念与数据约束规范.md#数据元修订冻结)
- [Standard 标准测试入口](../standard/CLAUDE.md#标准测试入口与范围)
- [Model 开发与验证](../model/CLAUDE.md#开发与验证) · [完成条件](../model/docs/model概念与数据约束规范.md#六完成条件)

## 资源回收与生命周期主题

System 协调各 Owner 清理资源。Cleanup 不进入 TaskProvider 或 Orchestrator 编排。

- [资源回收（Cleanup）体系规范](spec/addp-cleanup体系规范.md)
- [任务体系规范](spec/addp任务体系规范.md)
