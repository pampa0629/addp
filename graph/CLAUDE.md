# Graph 模块说明

## 一、模块定位

Graph 负责本体建模、图谱构建、浏览、分析和知识服务。平台库结构由 `graph-backend prepare-database` 准备，普通启动只核对 Common/Graph 版本；业务图数据由选定图引擎读写。`conflict=overwrite`、构建重跑和资源 reconcile 是不同动作，按[数据创建、写入与覆盖权限契约](../docs/spec/authorization/数据创建写入覆盖权限契约.md)分别授权。

## 二、端口配置

| 服务 | 开发 | Docker |
|---|---:|---:|
| Backend | 8186 | 8186 |
| Frontend | 5187 | 80 |

实际监听端口以 `.dev-state/ports.env` 和启动输出为准，公开入口由 Gateway/Nginx 决定。

## 三、架构决策

Graph Backend 统一承载本体、构建、浏览和分析 API，前端只通过共享 AuthContext 和 Gateway 访问。图引擎连接由 engine provider 负责，Graph 不复制连接池、凭据和数据保护逻辑。本体版本是不可变快照，图构建 execution 由 TaskProvider/Orchestrator 编排。

## 四、数据库设计

本体、实体类型、关系类型、版本快照、图谱配置、构建任务、材料、审核项和平台保护投影使用 Graph schema。所有写入带租户、权限和版本校验，删除和覆盖必须显式确认。引擎 ID、租户 ID、资源版本和 execution ID 是事实身份，不用显示名称替代。

## 五、代码结构

```text
graph/
├── backend/     API、领域服务、Repository、迁移
├── frontend/    Vue、路由、G6 图画布
├── authorization/permissions.yaml
└── tests/       单元、集成和浏览器门禁
```

前端组件复用共享 Console 布局、AuthContext、主题和清理规则。图画布只负责展示与交互，数据加载、权限和错误分类由 API 层完成。

## 六、API 路由

所有路由经 Gateway `/api/v1` 转发，管理和私有知识服务使用 System User Access Token 与权威 AuthContext。仅显式公开的知识服务可匿名访问，数据保护仍生效。

```text
GET/POST/PUT/DELETE /graph/ontologies[/:id]
GET/POST/PUT/DELETE /graph/ontologies/:id/entity-types[/:eid]
GET/POST/PUT/DELETE /graph/ontologies/:id/relation-types[/:rid]
GET/POST            /graph/ontologies/:id/versions
GET/POST/PUT/DELETE /graph/graphs[/:id]
GET                  /graph/graphs/:id/analysis/capabilities
POST                 /graph/graphs/:id/analysis/run|sync-spatial
GET/POST             /graph/graphs/:id/browse-snapshot|search|expand|path
GET/POST/DELETE      /graph/graphs/:id/build/tasks[/:tid]
POST                 /graph/graphs/:id/build/tasks/:tid/run|cancel|rerun
GET/POST/DELETE      /graph/graphs/:id/build/tasks/:tid/materials[/:mid]
GET/POST/PUT         /graph/graphs/:id/review[/:iid]
GET                  /graph/task-provider/tasks[/:task_type/:id]
POST                 /graph/task-provider/tasks/:task_type/:id/execute
GET                  /graph/task-provider/executions/:execution_id
GET                  /graph/executions/:execution_id
GET/POST             /graph/kg/:graphId/*
```

### IAM Permission 所有权

Graph 唯一拥有 `graph.ontology.*`、`graph.graph.*`、`graph.build_task.*`、`graph.analysis.*` 和 `graph.review.*`。机器事实源是 `authorization/permissions.yaml`，由 `common/authorization` 在构建/发布期聚合，服务启动不动态注册。Repository 和 Service 仍按租户、资源、子资源核验。

### 图谱构建 execution 语义

创建、领取、运行、取消、重跑和完成均通过标准 TaskProvider。execution 携带资源版本、访问计划、lease 和 fencing，过期执行不重放，重试新建 execution。构建输入、产物、审核和清理必须留有血缘。

## 七、开发与调试

使用标准生命周期入口，不直接 `go run` 或手工创建临时二进制：

```bash
bash scripts/dev/restart.sh -graph
```

# 独立启动

独立启动只用于调试，仍需加载标准环境和权限。

# 重启后端

重启前确认进程归属和生命周期锁，重启后核对端口、版本和 `/health/ready`。

# 访问

# 前端：http://localhost:5187
# API：http://localhost:8186/health/ready

实际端口以运行态配置为准，上述地址只作开发默认示例。

## 八、实施阶段状态

实现状态以当前代码、注册表和测试入口为准。历史阶段记录不作为能力声明。未完成能力必须在对应专题保留具体缺口、失败证据和下一步入口。

## 九、相关文档

- [Graph 正式规范](../docs/spec/tasks/Graph构建与执行契约.md)
- [TaskProvider 接口](../docs/spec/tasks/TaskProvider接口.md)
- [数据保护规范](../docs/spec/addp数据安全与隐私保护实现规范.md)
- [开发服务生命周期](../docs/spec/addp开发服务生命周期与构建身份规范.md)

## 十、前端公开路由

Graph 前端通过 Console 统一入口访问。路由清单以 `frontend/src/router` 为准，页面权限使用 Graph Manifest，不能在此维护第二份路径表。

## 业务图引擎与索引管理

图引擎选择、索引、全文搜索和浏览快照均由 Graph provider 与正式引擎契约定义。Graph 只保存引擎身份、能力摘要和任务配置，不保存引擎凭据或伪造索引状态。

### 密集图与原生基准

密集图和原生基准属于专项性能验收。结果需区分本地、CI、Hosted 和产品层级，不能把算法单测当作真实引擎验收。

### 布局与命中

布局、节点选择、命中测试和视口状态由共享前端专题管理。Graph 只提供稳定节点、关系和权限过滤结果。

### 完整图的浏览器证据

浏览器证据须记录固定版本、用户身份、实际页面、请求结果、清理和未覆盖项。受控页面不等于公开 HTTPS 或产品验收。

### 近邻端点专项

近邻端点、路径和展开查询按权限、节点上限、关系上限和失败语义验收。超限明确失败，不静默截断。
