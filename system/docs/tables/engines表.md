# Engines 表结构和 API 说明

本文定义 System 引擎登记、连接身份、能力、健康、权限和 API 边界。引擎迁移、删除和重绑以[引擎身份契约](../../../docs/concepts/addp引擎体系图.md#engine-instance-身份与生命周期)为准，凭据只保存加密事实或引用。

## 一、表结构概览

`engines` 保存 Tenant、Owner、engine type、永久 ID、地址、连接身份、能力摘要、状态、版本、审计和时间。扩展字段只保存已登记 schema，不能用自由 JSON 绕过权限或版本。

## 二、表结构定义

### 2.1 核心字段

核心字段包括 `id`、`tenant_id`、`name`、`type`、`host/port`、`status`、`version`、`created_by` 和时间。永久 ID 不因搬迁变化。

### 2.2 扩展引擎字段

Extension 字段只描述 provider 所需配置和能力，敏感内容按插件声明加密/脱敏。新字段须同步迁移、DTO、Swagger 和消费者。

### 2.3 最近连接检测字段

保存最近检测时间、结果、错误摘要和引擎版本。健康结果不是权限或公开代理授权。

### 2.4 数据库索引

唯一约束按 Tenant、永久 ID、业务名称/地址和 provider 需要建立。索引存在不代表业务支持，实库 migration 是最终约束。

## 三、引擎来源说明

### 3.1 General 引擎（通用引擎）

PostgreSQL、MySQL、MinIO/S3 等通用引擎使用标准连接字段、凭据、TLS、能力和 health provider。实际端口来自运行态配置。

### 3.2 Extension 引擎（扩展引擎）

GeoPython、Spark、Model3D、SuperMap、Document 等扩展引擎使用 provider 专属配置。开发原生依赖和产品容器边界分别验收，未登记能力不声明已支持。

## 四、JSON 字段详细结构

### 4.1 ConnectionInfo（连接信息）

#### 加密字段（自动处理）

密码、token、AK/SK 和私钥由统一加密层处理，API 只返回脱敏占位。更新未提供字段时保留原值，空值是否清除由正式 API 契约明确。

#### PostgreSQL 示例

示例只说明 host、port、database、schema、TLS 和用户名，不包含真实凭据或固定运行端口。

#### MinIO/S3 示例

保存 endpoint、bucket/prefix、region、TLS 和凭据引用。对象来源、范围和权限由 access plan 再核验。

#### Extension 引擎示例

保存 provider 版本、服务地址、工具路径或运行参数。路径必须可达且属于已登记部署，不能依赖宿主 PATH 猜测。

### 4.2 Capabilities（能力声明）

#### 数据结构

能力声明是 provider 的静态/运行时摘要，区分 planned、available、degraded 和 unsupported。声明不替代真实调用验收。

#### 顶层字段

统一包含 `type`、`version`、`features`、`limits`、`protocols`、`health` 和来源版本。未知字段忽略或拒绝按 API 版本决定。

#### PostgreSQL 示例

示例只说明空间、查询、写入和结构能力，实际能力依引擎版本、扩展和权限。

#### 自研 Workflow 示例

Workflow capability 由 Runtime registry 生成，Operator/Provider 缺失时实例不可执行。

### ~~4.3 ExtensionAPIConfig（扩展引擎 API 配置）~~

已废弃，扩展连接统一进入 `ConnectionInfo` 和 provider 配置，不保留旁路 API 字段。

### 4.4 元数据扫描策略边界

扫描策略只声明 basic/deep、范围和授权入口，不保存扫描结果。Meta 负责 scan receipt、版本和失败。

### ~~4.5 HealthCheckConfig（健康检查配置）~~

已废弃，health provider 和统一健康契约负责实际检查。

## 五、API 端点说明

### 5.1 外部 API（需要认证）

#### 列表查询

按 Tenant、Permission 和脱敏 DTO 列表，稳定分页，不返回凭据。

#### 获取单个引擎

返回连接身份摘要、能力和健康，隐藏敏感字段。

#### 创建引擎

创建时核地址、身份、权限、版本和 provider 能力，冲突返回稳定 409。

#### 更新引擎

更新 body 必须带 `version`。同一引擎搬迁与新建实例分开，永久 ID 不可随意替换。

#### 删除引擎

要求 Owner、精确 Permission、版本和确认。删除前核运行任务、来源和墓碑地址，不能自动删除租户数据。

#### 测试连接（创建前）

只在受控环境临时测试，不持久化凭据或连接结果为引擎事实。

#### 测试连接（已创建）

核当前引擎、版本和权限，结果写健康摘要和日志，不授予访问权限。

### 5.2 Tenant Service Runtime API

#### 引擎列表（脱敏）

运行身份只读其授权范围内的 engine 摘要。

#### 引擎详情

返回可执行所需的最小配置和能力，不返回用户凭据。

### 5.3 Platform Workflow Runtime 注册

Runtime 注册固定服务身份、版本和 capabilities。注册成功不等于每个 Operator 或工具可执行。

## 六、权限控制

### 6.1 权限模型

Engine read/create/update/delete、connect/test、admin 和 runtime access 使用精确 Permission；Platform/ Tenant/Service Context 分开。

### 6.2 租户隔离

所有查询、写入、任务和健康读取核 Tenant 和 Owner。全局 engine 仅由 Platform 管理。

## 七、数据安全

### 7.1 敏感字段加密

敏感字段使用统一密钥/加密服务，日志和 DTO 脱敏。加密失败阻断写入。

### 7.2 占位符保护

更新请求中的占位符表示保留原值，不能落库为字面量。清除需显式动作。

## 八、连接状态管理

### 8.1 状态值

`registered|healthy|unhealthy|degraded|disabled|deleted` 等状态由 health/provider 写入；持久状态、上游结果和公开消费授权分开。

### 8.2 更新策略

健康检查、元数据刷新和人工变更均带 engine version/代次。部分失败保留旧事实、失败原因和未完成项，不原子伪装成成功。

## 九、使用示例

### 9.1 创建 Standard 引擎（PostgreSQL）

示例仅展示脱敏请求结构、Tenant、连接身份和 version，凭据由受控 Secret 注入。

### 9.2 通过 Engine API 创建自研 Extension 工作流引擎

使用 provider 类型、实际可达地址、版本和 capability，创建后再做连接/健康核验。

### 9.3 测试连接

测试结果分为连接成功、凭据失败、网络失败、能力不符和未执行，不等于业务查询通过。

### 9.4 查询 Workflow Runtime Descriptor

Descriptor 只读显示已登记能力和版本，不授予执行权限。

## 十、重要说明

### 10.1 命名约定

显示名称可修改，永久 ID、地址身份和资源绑定需显式契约。

### 10.2 元数据扫描策略

扫描由 Meta/Owner 触发并回写 receipt，Engine 表不保存扫描正文。

### 10.3 内置引擎保护

平台内置 engine 不能被普通 Tenant 用户删除或改写，回收需 Platform/Owner 权限和确认。

## 十一、相关文档

- [引擎身份与地址变更契约](../../../docs/concepts/addp引擎体系图.md#engine-instance-身份与生命周期)
- [端口规范](../../../docs/spec/addp端口分配.md)
- [元数据扫描机制](../../../docs/spec/addp元数据扫描机制规范.md)
- [运行观测规范](../../../docs/spec/addp平台运行观测规范.md)
