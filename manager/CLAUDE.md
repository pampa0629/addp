# Manager 模块说明

## 模块定位

Manager 负责资源预览、搜索、剖析、向量化、空间快显、瓦片和导出编排。Meta 拥有资源树事实，Transfer/Infra 拥有任务执行和暂存，Manager 只保存自身派生结果、任务配置和当前用户交互状态。

## 领域事实与任务边界

资源身份通过 ResourceLocator 和 Meta facts 读取，不复制资源树。任务统一由 TaskProvider/Orchestrator 编排，execution、lease、fencing、取消、恢复和留存归公共执行规范。Manager 结果发布前必须核 source version、权限、目标 owner、Meta scan 和清理。

## 技术栈与端口

Manager Backend/Frontend 的首选端口来自端口规范，实际运行端口以 `.dev-state/ports.env`、进程和 Gateway 输出为准。公开入口由统一 Nginx/HTTPS 提供，不能把首选端口写成公开地址。

## 重要目录

```text
manager/
├── backend/        API、领域服务、Provider、迁移
├── frontend/       资源树、预览、任务、结果页面
├── docs/           数据库、快显、预览和测试专题
└── authorization/  权限 Manifest
```

## 核心 API

API 按资源身份、租户、权限和版本处理。资源树、预览、剖析、搜索、向量化、快显、瓦片、导出和任务入口分别引用各自专题，不在本文件重复端点表。公开/私有下载、代理、原始端点和浏览器直连需按测试专题分别验收。

## 开发规则

- 使用共享 AuthContext、ResourceLocator、access plan、TaskProvider 和错误码。
- 预览、下载、剖析和快显都核当前 User、Tenant、Permission、来源版本和目标边界。
- 任务写入使用父版本 CAS，过期 execution 不重放，重试新建 execution。
- 产物失败保留首因、旧有效结果和清理状态，不把未知显示为成功。
- Manager 不读取 engine 配置或凭据，不复制 Meta/Transfer/Infra 的事实。
- 运行日志、指标和权限敏感字段按安全 DTO 脱敏。

## 前端公开路由

最终路由以 `manager/frontend/src/router` 为准。资源树快捷操作、预览、任务和结果页面必须复用同一职责入口，不维护第二套路由或 API。

## 开发与验证

按影响选择最小充分门禁：

```bash
make test-module MODULE=manager GO_ONLY=1
make test-manager-postgres
make test-manager-frontend
make test-manager-online-runner
```

数据库、Hosted、浏览器和产品镜像结果分层记录。文档导航或本地单测不能替代真实消费验收。缺少环境变量、真实来源或清理回执时标为未执行。

## 相关文档

- [Manager 数据库架构](docs/数据库架构.md)
- [数据预览与资源树实现规范](docs/数据预览与资源树实现规范.md)
- [矢量快显与物化视图](docs/quick-view/矢量快显与物化视图.md)
- [数据下载专题](docs/存储流与原始下载语义.md)
- [Service 协议测试](../service/docs/testing/查询与要素协议.md)

### 全量导出旧观测失效（2026-11-13）

保留该历史入口只用于回查固定版本、首败、清理和未覆盖项。现行导出规则以数据下载规范和 Transfer 契约为准，不把旧观测过程当作当前能力声明。
