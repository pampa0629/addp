# Ontology 模块

Ontology 负责本体、实体类型、关系类型、版本和图谱语义管理。平台库由 `ontology-backend prepare-database` 准备，图引擎连接、权限和任务执行复用共享契约。本文保留模块边界与验收入口，历史过程放入证据专题。

## 已确认的设计与依赖边界

本体版本是不可变快照，草稿可编辑，发布后只能通过新修订或显式退回。实体、关系、版本、来源和租户均由服务端校验，不能按名称猜测身份。Graph 消费已发布本体，Catalog 只读同步摘要，不回写 Ontology。

## 当前交付范围

### Transfer 能力与来源审查

Transfer 只消费已发布且通过来源审查的本体/关系配置。来源身份、授权、版本和清理由 Transfer 契约定义，Ontology 不复制任务状态。来源变更需重新审查，失败不能继续沿用旧来源假装成功。

### 目录、发布与语义消费

Catalog 展示稳定身份、名称、状态和当前摘要。发布后的版本、权限和关系事实由 Ontology 维护；Workbench/Graph 读取必须携带当前 User、Tenant 和精确 Permission。

## PG 修订与发布

PostgreSQL 迁移使用版本化 migration，启动不 AutoMigrate。修订、关系和版本写入均带父版本 CAS，旧版本返回稳定 409 且无部分副作用。迁移失败保留已落库事实和精确恢复入口，不执行盲目回滚或重复初始化。

## 代码与测试

代码按领域 API、服务、Repository、迁移、前端和权限 Manifest 分层。前端复用共享 AuthContext、主题和清理规则。权限事实源为 `authorization/permissions.yaml`，构建/发布期聚合，不在服务启动时动态注册。

### FalkorDB 适配边界

FalkorDB 仅提供已登记图能力，连接、TLS、版本和索引状态按引擎 provider 核验。FalkorDB 通过不代表 PostgreSQL 迁移、Graph 浏览或 Hosted 通过。

### 管理 API 与部署

管理 API 使用当前 AuthContext、租户和版本。部署入口负责准备数据库、启动顺序、端口和健康检查，开发可原生运行，产品部署保留容器方式。

### 标准门禁

# 并发安全与覆盖率仍走同一标准入口：

```bash
make test-ontology-postgres
make test-ontology-falkor
make test-module MODULE=ontology
```

# 图适配及 PG/FalkorDB 联动门禁；无需传入个人图数据库地址或密码：

门禁使用受控环境变量和隔离资源，未配置时标为未执行，不写入个人凭据。

# System 独立 IAM 测试库，只验证本切片的两步向前迁移：

IAM 迁移使用 System 标准测试库和现行迁移规范，不与 Ontology 业务库混用。

# 共享严格 JSON 绑定器与授权覆盖变更需扩散到 Go 消费方：

公共绑定、权限和 DTO 变化必须同步消费者、Swagger 和相应门禁，不能只改 Ontology。

### 正式 Online 验收入口

Online 套件按固定源码、镜像、用户身份、公开入口和清理执行。受控页面、CI 或本地服务不能替代正式 Hosted。未执行项保留原状态。

### Transfer 创建能力的来源变更

Transfer 创建只允许通过当前来源契约和授权计划。来源、版本、目标或权限变化必须重新预检并生成新 execution，不能修改历史任务事实。

### 来源变更复核

复核最小集合包括来源身份、实际可读权限、版本/摘要、执行结果、清理和未覆盖项。页面显示或数据库存在不等于来源可消费。


<!-- 兼容旧导航锚点，正文已归入现行专题。 -->
<a id="transfer-rustfs-预检来源复核2026-11-18"></a>
<a id="transfer-创建来源复核2026-11-13"></a>
<a id="transfer-验收导航来源复核2026-11-17"></a>
<a id="平台对象解耦来源复核2026-11-14"></a>
