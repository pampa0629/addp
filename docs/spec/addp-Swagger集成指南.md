# ADDP Swagger 集成指南

[返回文档总入口](../README.md) · [API 设计规范](addp-API设计规范.md) · [生命周期与构建身份](addp开发服务生命周期与构建身份规范.md)

## 强制同步要求

API 路由、请求/响应 DTO、认证/权限、Swagger 注解、生成产物和覆盖检查必须同一变更同步。生成成功不代表路由已覆盖，Swagger UI 可访问不代表契约正确。已移除、改路径或改 method 的接口必须删除旧注解和旧产物，不能保留兼容描述。

## 单模块、多模块与全模块

- **单模块**：仅在模块已有唯一 venv/依赖和标准入口下生成该模块，再做静态覆盖和 `git diff`。
- **多模块**：按受影响模块顺序生成，依赖共享 DTO/路由的模块一起校验，不复用其他工作树产物。
- **全模块**：按开发生命周期规范先停止受影响服务、准备依赖、生成 Swagger、编译，再按标准入口启动。未受影响服务不重复重启。

生成失败先修复依赖、注解或导入，不跳过覆盖检查。失败、取消、未执行分别记录。

## 开发期增量生成

Go 增量生成应绑定当前源码和依赖指纹，使用仓库标准 Make/脚本，不能裸跑 `swag init`。生成物与注解同提交，缓存、临时 venv 和未跟踪产物不提交。Python 模块使用已有 venv，不能隐式安装依赖或切换系统 Python。

## 文档边界与路由一致性

公开 HTTP API 应有注解，内部接口是否纳入按模块规则判定。覆盖检查对照真实 Gin route group、`@BasePath`、相对 `@Router`、method、路径参数和实际路由登记。旧路径、错误 BasePath、缺参数和孤立注解均失败。

双语摘要使用 `中文 | English`，Tags 按模块领域复用，示例不含真实账号、Token、密码或连接 Secret。授权声明另按 IAM 契约校验，不能用 Swagger 注解代替 Permission。

## Go 模块步骤

1. 在模块已有 go.mod 中声明兼容的 swag 依赖。
2. 在 `main.go` 写 API 总注解、BasePath、认证说明和版本。
3. 在 Handler 紧邻位置写 Summary、Description、Param、Success、Failure、Router。
4. 复用通用响应结构，必要时定义模块 DTO。
5. 在 router.go 注册 Swagger 路由和静态文档。
6. 走标准生成入口提交三份 docs 产物。
7. 运行覆盖检查、编译和受影响模块门禁，核对 `git diff --check`。

## Python FastAPI

Agent、Copilot、Knowledge 使用 `/docs`、`/redoc`、`/openapi.json`。新增/删除/修改路由必须同步描述、模型、认证和 `openapi_extra`，用标准脚本重新导出并提交 `backend/openapi.json`。覆盖检查比较实时 `app.openapi()` 和投影。全量生成按停服→准备依赖→生成→校验顺序，局部只准备所选 Backend。Knowledge 仅参与文档检查。

## 常见故障

| 现象 | 处理 |
| --- | --- |
| 生成成功但接口缺失 | 检查真实 Handler、紧邻注解和标准生成入口。 |
| 旧路径/BasePath | 对照真实路由组，删除旧注解和旧产物后全量生成。 |
| 类型定义缺失 | 核对 DTO、导入、共享依赖，不另写裸命令。 |
| FastAPI 无法导入 | 使用模块唯一 venv，保留原始错误，不换系统 Python。 |
| UI 可用但内容错误 | 继续做静态覆盖和生成产物核对。 |
| 受保护接口调用 | 正式登录/MFA/Context 后，在 Authorize 填短期 `Bearer`，不使用 Refresh Cookie。 |

## 依赖与验证

依赖锁、指纹、Swagger 预检、生成/编译顺序和失败边界以[生命周期规范](addp开发服务生命周期与构建身份规范.md#python-依赖同步)为准。纯文档变化只跑文档门禁，API/DTO/路由变化需跑对应生成、覆盖、编译和模块测试。

## 兼容旧链接

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="文档边界"></a>
<a id="iam-授权扩展"></a>
<a id="路由注解一致性"></a>
