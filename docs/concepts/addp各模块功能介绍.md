# ADDP 各模块简要介绍

本文只给出模块职责、主要能力和文档入口。实现细节、端口实际值、权限与验收以各模块契约和[端口规范](../spec/addp端口分配.md)为准，首选端口不代表实际可达。

## 平台概览

ADDP 是多租户 Data Fabric 平台，提供统一认证/IAM、资源发现、数据接入、处理、服务发布和监控。模块通过 Provider、TaskProvider 和统一 AuthContext 协作，业务资源的 Grant/Policy 由 owner 模块裁决。

## 核心模块

| 模块 | 职责与边界 | 文档入口 |
|---|---|---|
| Console | 统一登录、导航、iframe 模块加载和 Browser AuthSession | `console/CLAUDE.md` |
| System | 唯一 IAM 权威、组织/角色/Permission、引擎注册、AuthContext、审计和模块注册 | `system/CLAUDE.md` |
| Gateway | API 路由、透明转发、CORS、存活/就绪探测 | `gateway/docs/gateway架构说明.md` |
| Manager | 数据目录、对象存储、表/空间/文件预览、瓦片、向量和检索；不拥有安全策略或目录语义 | `manager/CLAUDE.md` |
| Meta | 统一扫描、目录层级、Provider 事实、索引和定时/事件扫描 | `meta/CLAUDE.md` |
| Transfer | bounded/continuous 同步、CDC、格式转换、原始复制和任务控制；能力矩阵以 Transfer 正式规范为准 | `transfer/README.md`、`transfer/CLAUDE.md` |
| Orchestrator | DAG、依赖、调度、执行参数和 TaskProvider 能力发现 | `orchestrator/CLAUDE.md` |
| Develop | SQL/MQL、算子 DAG、Notebook、代码编辑和执行历史 | `develop/CLAUDE.md` |
| Copilot | 租户隔离的自然语言 SQL/工作流生成与多轮会话；普通用户、Agent 委托和服务身份按正式协议区分 | `copilot/CLAUDE.md` |
| Service | 查询/瓦片/注册服务、外部代理、健康和元数据刷新，公开消费按 AuthContext 与服务策略裁决 | `service/CLAUDE.md` |
| Standard | 数据域、术语、数据元、码值集和质量规则 | `standard/CLAUDE.md` |
| Model | 概念/逻辑/物理模型、实体关系、字段与 Standard 引用 | `model/CLAUDE.md` |
| Quality | 规则绑定、质量任务、SQL 检查、评分和问题工单 | `quality/CLAUDE.md` |
| Monitor | common execution 监控、统计、健康、日志和取消/重试；不读取 owner 私表 | `monitor/docs/Monitor模块架构说明.md` |
| Catalog | 稳定目录身份、业务语义、责任、治理和权限感知发现；不复制 Meta 技术事实 | `docs/concepts/addp企业资源目录体系图.md`、`docs/spec/addp企业资源目录实现规范.md` |
| Security | 敏感发现、Assessment、ProtectionPolicy 和 Owner-specific 投影；不代理原始数据 | `docs/concepts/addp数据安全与隐私保护体系图.md`、`docs/spec/addp数据安全与隐私保护实现规范.md` |
| Asset | 组合 CatalogEntry，形成可发布、申请、授权和评价的资产 | `asset/CLAUDE.md` |
| Portal | 面向消费者展示和申请已发布资产，不绕过 Asset 授权 | `portal/CLAUDE.md` |

## 扩展运行时

- **GeoPython Workflow**：Python 原生依赖的单节点空间工作流，适合中小规模，生产和开发边界见 `engines/geopython-workflow/README.md`。
- **Spark Workflow**：绑定登记 Master/Worker 的分布式工作流，Driver/Worker 地址和 JDK 约束见 `engines/spark-workflow/README.md`。
- **Jupyter Engine**：交互 Notebook 运行时；排队派发、交互 Session 和 Provider 会话按任务契约区分，见 `engines/jupyter/README.md`。

## 共享模块

- **common**：SystemClient、共享模型、AuthContext、配置加载、加密、日志和类型工具。业务模块不解析用户 Token，不从 System 读取 owner 普通运行配置建立 fallback。
- **common-frontend**：共享基础表单、预览、地图组件和类型定义。使用 peer dependency 与单一 Vue 实例，不保留独立 `node_modules`。

## 相关文档

- [核心概念关系图](addp核心概念关系图.md)
- [模块架构图](addp模块架构图.md)
- [开发原则](../spec/addp开发原则.md)
- [部署和开发步骤](../guide/addp部署和开发步骤.md)
- [配置规范](../spec/addp配置介绍.md)
- [技术栈规约](../spec/addp技术栈规约.md)
- [共享模块介绍](addp共享模块介绍.md)

## 兼容旧链接

<a id="平台概览"></a><a id="核心模块"></a><a id="console控制台"></a><a id="system核心系统"></a><a id="gateway-api-网关"></a><a id="manager数据管理"></a><a id="meta元数据服务"></a><a id="transfer数据传输"></a><a id="orchestrator任务编排"></a><a id="develop数据开发"></a><a id="copilotai-助手"></a><a id="service数据服务"></a><a id="standard数据标准管理"></a><a id="model数据模型管理"></a><a id="quality数据质量"></a><a id="monitor执行监控"></a><a id="catalog企业资源目录"></a><a id="security数据安全"></a><a id="asset数据资产"></a><a id="portal资产门户"></a><a id="扩展运行时"></a><a id="共享模块"></a><a id="相关文档"></a>
