# Asset 模块说明

## 模块定位

Asset 模块负责数据资产管理，包括资产类型、`AssetCategory` 多级资产目录、一个或多个企业 CatalogEntry 的资产组合、资产上下架、授权申请、授权有效期、评价反馈和运营。AssetCategory 只组织 Asset，不复制企业资源目录、业务域或引擎资源树；CatalogEntry 是唯一资源组合入口。

## 技术栈与端口

- 后端：Go + Gin + GORM，默认端口 `8183`，环境变量 `ASSET_BACKEND_PORT`。
- 前端：Vue 3 + Element Plus，开发端口 `5184`，启动脚本环境变量 `ASSET_FE_PORT`。
- 平台数据库在部署时选定 PG 或 MySQL。`asset-backend prepare-database` 由根发布入口调用，安装 Asset 表、分类同名约束、授权状态约束及内置资产类型。运行账号只核验 Common 与 Asset 版本。
- 依赖：System 认证与模块注册，Redis 认证缓存，Meilisearch 资产全文搜索可选。
- Elasticsearch 适配复用同一已上架资产文档和租户、状态、类型、分类过滤。Asset 负责索引映射与重建，Common 提供连接与请求传输。生产启动继续使用 Meilisearch，候选资产回查仍由 Asset 关系库处理。真实索引门禁为 `make test-common-elasticsearch COMMON_ELASTICSEARCH_TEST_ARGS='--test platform-asset'`。

## 重要目录

```text
asset/
├── authorization/
│   └── permissions.yaml       # Asset Permission Manifest，发布期聚合事实源
├── backend/
│   ├── cmd/server/main.go
│   ├── internal/api/router.go
│   ├── internal/api/handlers.go
│   ├── docs/                  # 由 swag 生成的发布检查文档
│   ├── internal/models/models.go
│   ├── internal/service/      # asset/category/type/application/authorization/rating
│   └── internal/search/       # Meilisearch indexer
└── frontend/src/
    ├── views/                 # AssetManager、CategoryManagement、ApplicationList
    ├── api/asset.js
    └── components/Layout.vue
```

## API 与数据

- Asset 是 `asset.management.read`、`asset.category.*`、`asset.entry.*`、`asset.application.*`、`asset.authorization.*` 和 `asset.rating.*` 的 Permission owner；定义只存在于 `authorization/permissions.yaml`，通过 `common/authorization` 发布期聚合，不在服务启动时动态注册。
- 路由前缀：`/api/v1/asset`。
- 主要资源：`type-definitions`、`categories`、`assets`、`applications`、`authorizations`、`ratings`。
- 公开业务路由只绑定 `internal/api/handlers.go` 中的真实 Handler；类型定义只读，不发布永久返回 403 的写路由。
- 每个公开 Operation 必须在 Swagger 中声明 `x-addp-auth-mode`，Permission 模式使用 Asset Manifest 中的精确 Key。
- 管理路由必须同时要求 `asset.management.read` 和对应资源 Permission；消费路由位于唯一的 `/consumer` 子资源下，只允许已发布资产，并把申请、授权和评价主体固定为当前 User AuthContext。
- 管理端 `/assets?category_id=` 只筛选直接归属该 AssetCategory 的资产；消费端 `/consumer/assets?category_id=` 表示 Asset Directory 子树，必须包含当前节点及全部后代节点的已发布资产。两者是不同使用场景下的唯一明确语义，不增加兼容参数。
- AssetCategory 名称、父节点、说明和排序作为同一聚合状态，统一通过 `PUT /categories/:id` 完整更新并携带 `version`；`parent_id=null` 表示移动到根目录。不增加第二个 move 路由，不允许移动到自身或任一后代，不要求用户输入内部 ID。
- AssetCategory 创建、完整更新和删除必须共享同一 Tenant 目录图事务锁，不能让并发移动、挂接和删除破坏树结构。
- Portal 仅在同步请求栈内向 Asset 消费路由转发当前 User Bearer；Asset 不接受调用方提交的 `applicant_id`、`user_id`、Tenant Header 或内部密钥。
- 目标来源模型是 `Asset -> AssetComponent[] -> catalog_entry_id`。Asset 不复制 Catalog 的来源绑定、语义关联或责任事实；发布时校验 CatalogEntry 有效性，发布承诺和需要冻结的说明由 Asset 自己版本化。
- Asset 只通过 Catalog 选择和组合目录对象，不调用 Meta、Service、Standard 或 Develop 自动创建草稿，也不保留 `{source_module, source_reference}` 或 fallback。
- 资产发布、授权和评价均按租户隔离，认证信息通过 `common/middleware/auth` 获取。
- 已上架资产投影使用 Common 选定的全文检索后端，物理索引由 `ASSET_SEARCH_INDEX` 指定。运行进程仅使用本模块的检索凭据；关键词投影故障只影响搜索功能。
- Meilisearch 搜索索引初始化先读取现有索引，仅结构化 `index_not_found` 错误允许创建；其他读取错误及错误主键必须拒绝。创建、设置安装和启动时已上架投影重建均在有界上下文内等待任务成功，不能将异步入队当作已完成，也不能在重启时重复创建已有索引。该初始化失败只禁用可选关键词搜索，不改变资产事实或授权。
- 关键词搜索只检索已上架资产投影，命中 ID 只是候选；返回前必须在 Asset 数据库重新核实当前租户、上架状态以及请求的状态、类型和分类，不能因索引更新延迟展示已经下架或已不符合筛选的资产。关键词和普通列表复用同一组数据库筛选条件，不增加 SQL 关键词搜索旁路。搜索总数仍为索引估计值，不代表数据库复核后的精确计数；这一分页限制不能作为扩大返回范围的理由。

## 开发与验证

```bash
bash scripts/dev/start.sh -asset
bash scripts/dev/restart.sh -asset
curl http://localhost:8183/health/ready
```

API 或路由变更后运行：

```bash
bash scripts/swagger/gen-swagger.sh asset
bash scripts/swagger/check-route-coverage.sh asset
```

Portal「我的申请」通过 Asset 消费入口读取当前租户内当前已认证 User 的申请。本人入口要求有效 User 身份并始终限定申请人。Asset 管理端按租户处理审批，可显式按申请人筛选。

## 相关文档

- [企业资源目录实现规范](../docs/spec/addp企业资源目录实现规范.md)
- [企业资源目录后续事项](../docs/next/ADDP企业资源目录能力专题.md)
- `docs/spec/addp-API设计规范.md`
- `docs/spec/addp-Swagger集成指南.md`

## 前端公开路由

- 模块内 Router 使用 `/assets`、`/applications`、`/categories` 等无模块前缀路径；Console 公开 URL 统一加 `/asset` 前缀。
- 独立访问 Asset 根路径或登录后未指定回跳地址时，在 AuthContext 加载后按侧栏顺序选择第一个有权进入的页面：`/type-definitions`、`/categories`、`/assets`、`/applications`、`/dashboard`。准入条件复用 Console 页面权限映射；均不可访问时进入 `/forbidden`。显式业务地址保持原目标并独立校验权限。
- 资产公开路由为 `/assets/new`、`/assets/:id` 和 `/assets/:id/edit`；创建与编辑都基于 CatalogEntry 选择和组合。
- 资产列表分类使用 `category_id`；申请与授权默认 `applications` Tab 省略，问题反馈使用 `?tab=feedbacks`。
- 业务导航统一调用 `frontend/src/utils/moduleNavigation.js`；编辑保存和取消均用 `replace` 回到详情。
