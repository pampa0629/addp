# Develop 模块说明

Develop 负责工作流、查询、固定目标写入、执行监督、Notebook 派发和结果读取。任务执行由公共 TaskProvider/Monitor 负责，资源和权限由 Meta/System/Service/Quality 等 Owner 维护。

## 核心职责

保存公开工作流/查询定义，运行时绑定可信 ResourceLocator、access plan、execution 和输出血缘。普通用户、Agent 委托、服务身份分开核验。

## 关键架构

### 统一执行架构

节点、端口、依赖、租约、fencing、取消、恢复和 execution 使用统一任务契约。失败不自动重放，重试新建 execution。

### 执行过程事件与当前边界

事件只保存状态、来源、时间和有界诊断，敏感 payload 脱敏。Monitor 读取事件，Develop 不复制留存逻辑。

### 算子发现服务

通过 WorkflowRuntimeProvider 和 `/api/operators` 发现当前注册算子。发现成功不代表真实算子、原生工具或业务来源可执行。

### 专业执行结果读取

专业结果必须绑定 execution、Owner、资源和权限。成功读取不等于浏览器或 Hosted 验收。

### TaskProvider 边界

TaskProvider 负责创建、领取、执行、取消、恢复和状态；Develop 只提供领域配置和消费结果。

### 前端任务路由

路由以当前前端登记为准，组件复用共享 Console/AuthContext，不维护第二套路径。

### 查询工作台与预检

查询预检只做能力、权限、参数和计划校验，不执行业务查询。真实结果和导出分别验收。

### 查询保护与结果交付

#### 原生查询来源授权

来源、引擎、表/字段、租户和当前用户同时核验，拒绝未知或不可达来源。

#### 读取计划与保护范围

ReadSet、OutputLineage、分页令牌和导出范围冻结在修订中，不能从空字段或 SQL 内容猜执行模式。

#### 角色选择与独立导出

角色选择失效返回稳定 409；导出与查询共用授权但有独立数量、分页和审计边界。

#### 实时结果、历史与日志

实时结果按当前授权，历史结果按脱敏和保留规则。日志只保留有界诊断。

#### 受控失败与验证

失败必须保留首因、错误码、旧结果清理和未覆盖项。

### 固定目标写入契约

#### 任务输入与编排端口

输入使用稳定 locator 和端口类型，不接受原始路径或 SQL 片段。

#### 绑定编译与事务写入

编译在事务外完成，写入前复核版本、来源和目标。目标表、覆盖/追加和结构漂移按正式契约。

#### 成功事实与预览边界

提交成功、Meta scan、页面预览和产品业务验收分开记录。

### 查询全量导出

导出使用有界、权限一致、完整响应和清理要求，不把 HTTP 200 视为文件完整。

### 执行输出与运行监督

输出记录 execution、来源、目标、状态和清理。Monitor 负责事件、告警、Trace 和留存。

### Copilot 范围与资源事实

Copilot 只能使用已授权资源和工具。普通用户直调、Agent 委托和服务身份边界以现行推理/Tool 规范为准，守卫缺口明确列出，不在此放宽权限。

### 执行授权与效果

授权计划绑定执行、来源和目标，完成后回读实际产物和血缘。权限通过不等于执行成功。

### Notebook 会话与排队执行

#### 会话入口与凭据

Provider 会话、交互 Session 和排队任务分开，凭据由服务端装配。

#### 数据访问与 Native Facade

Native Facade 只暴露其所有权范围，不能绕过图查询、保护或租户边界。

#### 文件与运行时重绑

文件 locator 和运行时绑定按次核验，不复用旧授权。

#### Copilot 生成与插入

生成内容必须经过参数、权限和来源校验，插入页面只写草稿。

#### 排队执行与内容摘要

排队任务保存摘要和 execution，不保存敏感原文；取消、恢复和失败按公共契约。

### IAM Permission

Develop 使用 Manifest 中的精确 Permission，不动态注册或复制其他 Owner 权限。

### 企业 Catalog 发布边界

Catalog 只读同步摘要和变化流，Develop 不写回 Catalog。

## 数据库文档

### 架构说明

Develop schema 使用版本化 migration，任务、execution、输出和查询保护按正式表说明。

### 单表文档

字段、索引和实际约束以对应表专题为准，模型声明不替代 migration/实库。

## 重要文件位置

### 核心服务文件

API、查询服务、任务服务、权限和 Provider 按代码登记查找。

### API 路由文件

路由以当前 router/Swagger 登记为准，文档不维护过时兼容路径。

### 前端视图文件

Workbench、查询、任务、Notebook 页面复用共享组件和 AuthContext。

### Notebook 实现导航

Notebook Provider、Session、Runtime 和派发入口按正式契约导航。

### 配置文件

配置来源、端口和 Secret 以配置规范和运行态检查为准。

## 常见开发场景

### 场景 1：执行 SQL 查询

先预检 capability/权限/参数，再执行并核结果、分页、血缘和清理。

### 场景 2：创建算子工作流

声明节点、端口、依赖、资源和输出，再通过 TaskProvider 运行。

### 场景 3：调试工作流执行失败

保留固定源码、execution、首败、日志来源、清理和未覆盖项，不手工重放任务。

### 代码修改后的最小检查

```bash
make test-module MODULE=develop GO_ONLY=1
make test-develop-postgres
make test-develop-frontend
```

## 注意事项

### 3. GeoPython Workflow 内存管理

GeoPython 使用标准 Runtime 和分块/临时清理，不在 Develop 复制栅格实现。

### 5. 执行记录清理

清理遵循公共 retention 和物理删除边界，事件与概览保留期不同。

## 开发与验证

### Notebook 验证分工

确定性 Provider、交互 Session、排队派发和真实 Notebook 页面分别验收，跳过不计通过。

### 历史证据

历史证据只保留固定版本、实际 Job/Run、首败、修复/清理和未覆盖项，过程记录归专题。

## 相关文档

- [任务契约](../docs/spec/tasks/模块任务契约.md)
- [查询保护与 Service 协议](../service/docs/testing/查询与要素协议.md)
- [工作流与算子规范](../docs/spec/workflow/)
- [开发服务生命周期](../docs/spec/addp开发服务生命周期与构建身份规范.md)

### 前端到期、任务切换与导出

到期、撤权、任务切换和导出需重新核授权，旧结果和令牌失效。

### Notebook 平台文件绑定

Notebook 文件绑定使用稳定 locator、当前身份和执行期 access plan，禁止传原始路径。

## 兼容导航

旧入口只保留导航和历史证据，不作为新实现或兼容 API 的承诺。


<!-- 兼容旧导航锚点，现行正文已收敛到本文件或正式专题。 -->
<a id="1-sql-注入防护"></a>
<a id="1-查看本人可读的失败执行"></a>
<a id="2-工作流版本管理"></a>
<a id="2-查看同一-execution-的详情与受控诊断"></a>
<a id="4-与其他模块的交互"></a>
<a id="修改-develop-后端代码后"></a>
<a id="全量导出在途观测失效2026-11-12"></a>
<a id="典型开发工作流"></a>
<a id="原值复核跨截止时间的前端修正2026-11-12"></a>
<a id="查询任务切换后的旧提交失效2026-11-12"></a>
<a id="添加新算子到工作流编辑器"></a>
