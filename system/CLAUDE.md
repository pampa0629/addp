# System 模块说明

## 项目概述

System 负责身份、租户、Permission、引擎注册、公共执行上下文、平台配置和资源回收。它拥有 IAM 与平台级事实，不拥有各业务模块的领域资源、任务结果或业务数据。

## System 准入与采集

### 源规则与受理

来源登记必须核来源身份、Owner、Tenant、权限、版本和可读性。采集来源按标准 access plan 运行，未知、部分失败和撤权分别记录。

### 引擎授权与委派

用户与服务身份分离，委派只授予显式范围。引擎连接身份、凭据、租户和资源权限在实际操作处复核，不能按显示名称或固定端口猜测。

### 安装与隔离验收夹具

夹具使用隔离数据库、对象、用户和清理。通过 T0–T3/CI 不外推 Hosted T4，未执行项保留。

## 多租户架构

### 统一身份与上下文

AuthContext 携带 User/Service principal、Tenant、角色、Permission、版本和请求关联。后台调用不能绕过当前租户。

### 数据隔离

Repository、Service、外部 Provider 双重核 Tenant 和资源归属。父子资源写入需完整归属和版本 CAS。

## 平台模块运行日志

平台日志按来源、权限、保留、敏感字段和清理边界管理。日志查看不等于业务健康。

## 模块实例运行日志

模块正文日志由模块 Owner 产生，System 只管理登记、访问授权和聚合导航。未登记实例的日志明确标为不可用。

### 未登记实例的运行日志

没有登记、来源或授权时返回未知/不可用，不能返回空日志冒充无记录。

## 资源观测的身份投影

观测投影只保存资源身份、状态、版本、来源和有界诊断，不保存凭据或原始 payload。Monitor/Infra 维护采集来源和留存。

## 平台本体机器发布核验

平台本体、权限 Manifest 和机器身份在构建/发布期聚合。运行时只读取冻结事实，变更需同步消费者和门禁。

## 常用命令

使用标准 `scripts/infra/status.sh`、`scripts/dev/start.sh`、`scripts/dev/stop.sh` 和迁移/准备入口。实际端口和进程归属以运行态检查为准。

## 项目结构

### 后端架构（Go）

API、Service、Repository、迁移、AuthContext 和 Provider 按职责分层，共享错误码和版本规则。

### 前端架构（Vue 3）

Console 统一入口、共享 AuthContext、主题和组件。页面不复制权限判断或后端事实。

## 数据库文档

### 架构说明

System schema 使用版本化 migration，不 AutoMigrate。

### 数据库表概览

用户、租户、Principal、Role、Permission、引擎、版本、清理和审计表均按 Tenant/Owner/版本约束。

### 单表文档

字段归属、索引、唯一性、级联和实际迁移约束以 `docs/tables` 现行专题为准。

### 审计归档专题导航

审计证据保留固定版本、请求、结果、首败和未覆盖项，已闭环的过程记录归历史专题，不在本文件展开。

## 核心功能实现

### 认证流程

认证建立 AuthContext，MFA、Token family、过期、撤销和恢复按正式认证规范执行。

### 数据库设计

并发写入使用服务端 version 和事务 CAS，旧版本返回稳定 409，无子项或回收副作用。

### 日志中间件

日志记录请求/执行关联、状态和错误码，敏感字段脱敏，正文 payload 按 Owner 规则处理。

### 安全机制

Permission、Tenant、来源、版本和状态在实际操作处核验，不能只依赖路由守卫。

## 开发注意事项

遵循生命周期、Swagger、迁移、错误码和权限 Manifest。不要直接 `go run` 启动临时进程，不在持锁事务内调用远程服务，不用缓存替代事实。

## 安全机制

### 密码安全

密码只存安全哈希，重置、MFA 和紧急恢复使用独立入口和审计。

### 访问控制

Permission 精确到动作和资源，Tenant/Owner 双重校验，服务身份不能扩大用户权限。

## API 端点

### 认证

登录、MFA、Token family、刷新和撤销按认证规范。

### 授权上下文（需认证）

获取当前 User、Tenant、Role、Permission 和版本上下文。

### 当前用户（需认证）

读取/更新当前用户资料和安全设置，更新带版本。

### Platform 管理（Platform Context + 精确 Permission）

平台管理员管理租户、模块、引擎和全局配置，操作均核 Platform Context。

### Tenant IAM 管理（Tenant Context + 精确 Permission）

租户管理员管理成员、角色、权限和来源，不跨租户读取。

### 引擎管理（需认证）

引擎登记、健康、凭据装配和显式地址变更受引擎身份契约约束。

### Service Runtime（Service Access Token + 精确 Permission）

运行时只读取其委托范围内的配置、来源和任务事实。

### API 消费方（Tenant User + 精确 Permission）

普通用户 API 读取当前租户和已授权资源，拒绝语义使用稳定错误码。

### 资源回收（Tenant User + 精确 Permission）

资源回收要求资源 Owner、Tenant User、精确 Permission、版本和明确确认。删除引擎与删除租户分开处理，墓碑地址不自动复用。

### 前端公开路由

路由最终以 Console/System 前端登记为准，公开入口由 Nginx/Gateway/HTTPS 决定，首选端口不等于公开地址。


<!-- 兼容旧导航锚点，现行正文已收敛到本文件或正式专题。 -->
<a id="claudemd"></a>
<a id="资源回收tenant-user--精确-permission"></a>
