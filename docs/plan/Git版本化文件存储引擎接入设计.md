# Git 版本化文件存储引擎接入设计

本文定义 ADDP 接入 GitHub、GitLab 及兼容 Git 服务的只读存储引擎方案。首期目标是直接浏览仓库文件、读取文件内容，并为后续历史版本读取保留稳定的版本边界。写入、提交、合并请求、代码搜索和本地镜像不属于首期范围。

## 1. 已确定的设计结论

- 统一使用 `git` 引擎类型，不为 GitHub 和 GitLab 各复制一套引擎契约。
- GitHub、GitLab 和自建服务通过 Provider Adapter 适配各自 API。
- Engine 表示 Git 服务端、凭据和访问作用域。Repository 不单独注册为 Engine。
- 目录结构根固定为 `service`。
- 目录模型采用 `service -> namespace* -> repository -> ref -> directory* -> file`。
- `namespace` 支持重复层级，以覆盖 GitLab 多级 group。
- `ref` 明确区分 `branch`、`tag` 和 `commit`。
- 当前 branch 或 tag 读取前解析为 commit SHA，实际读取使用冻结的 commit SHA。
- 历史版本使用 commit SHA 定位，不能使用会移动的 branch 名称代替版本。
- 首期使用服务级 Token。Token 由 System 加密保存，公共 DTO、日志、缓存键和 URL 不包含凭据。
- 首期通过 Git 服务 API 直接读取，不把本地 clone 或工作树作为主存储路径。
- Git 文件进入现有 Meta DataItem、System Grant 和受控内容读取边界。

## 2. 目录根和层级语义

```text
service
└── namespace
    └── repository
        └── ref
            └── directory
                └── file
```

`service` 是 Engine 的结构根，代表已注册的 GitHub、GitLab 或自建 Git 服务入口。它只表示目录起点，不自动授予全部仓库或文件的访问权。

`namespace` 表示 GitHub 的用户或组织，以及 GitLab 的 group 或 subgroup。GitLab 的多级 group 使用重复的 `namespace` 层级。Console 可以在只有一个可见子项时自动展开服务根，但 EngineCatalogModel 保持统一，不随配置动态改变。

`repository` 是仓库目录节点。目录事实应保存服务端返回的不可变 native repository ID、namespace path、slug、默认分支、可见性和归档状态。名称变化或仓库迁移不能生成新的资源身份。

`ref` 是仓库下的版本入口。branch 和 tag 是可移动引用，commit 是不可变引用。提交历史不直接枚举为普通目录子节点，而通过内容历史 Provider 分页读取。

## 3. Engine 配置和身份

建议的连接字段包括：

| 字段 | 语义 |
|---|---|
| `provider` | `github`、`gitlab` 或后续兼容服务标识 |
| `base_url` | GitHub Enterprise 或自建 GitLab 的 API 根地址 |
| `token` | PAT、GitHub App Token 或 GitLab Token，敏感字段 |
| `account_scope` | 当前凭据代表的账号、组织或安装实例 |
| `repository_allowlist` | 可选的仓库限制，用于收窄目录范围 |
| `tls_ca_cert` | 自建服务的可选证书，后续阶段接入 |
| `timeout` | API 请求和内容读取预算，后续阶段接入 |

Engine 身份使用 Provider、服务地址和非敏感的账号或安装实例标识。Token 轮换增加 Engine 版本并触发重新探测，但不改变服务资源身份。

## 4. Provider 分层

Git Provider 复用现有 `EngineCatalogProvider`、`EngineCatalogFactsProvider` 和 `ContentReadableProvider`，并增加服务无关的 `ContentRevisionProvider` 公共契约。Range 读取保留为后续能力，未在首期声明：

- 解析 branch 或 tag 为当前 commit SHA
- 按精确文件列出历史提交
- 按 commit SHA 打开文件内容
- 返回提交 SHA、父提交、作者、提交者、时间和消息
- 区分文件新增、修改、删除和重命名

GitHub 和 GitLab Adapter 负责 API 路径、分页、鉴权、ETag、限流和服务端错误转换。Common 层只接收统一的仓库、ref、目录、文件、blob 和提交模型。

## 5. 文件定位和版本边界

Git 文件的内部资源引用至少包含：

```text
engine_id
repository_native_id
repository_full_name
ref_kind
ref_name
resolved_commit_sha
file_path
blob_sha
file_mode
```

目录浏览选择 branch 或 tag 后，Provider 先解析当前 commit SHA。System 在授权准备阶段保存该 SHA，实际读取再次核验 Engine 版本、Grant、边界摘要和 commit 事实，随后只读取已冻结的提交。

[Git 文件身份和迁移规则](../spec/addp元数据attributes规范.md#git-文件身份)规定了同名引用的独立存储。显式注册的固定提交使用 `ref_kind=commit` 和完整 SHA，可独立于分支或标签。通过现有文件查看历史时，Manager 保留原始引用身份，并从该引用的文件历史中核实所选 SHA。

DataItem 的授权边界以 repository、ref 类型和名称、文件路径及组成规则为主。commit SHA 和 blob SHA 作为内容版本事实保存。branch 内容更新可以刷新同一资源的当前事实，仓库、ref、路径或组成变化时重新识别并重新核验边界。

ResourceLocator 的扁平 `path` 只承担显示和旧消费者兼容职责。Git 文件还要在 `catalog_path` 中保留完整的 `EngineCatalogPath`，包括每个 segment 的 term、kind 和 name。该结构以 base64url 编码放入 locator URI，System 受控读取和后续 Meta、Manager 消费时以结构化路径为准，避免从文件叶子名称猜测 branch、tag 或 commit。

## 6. Meta 扫描和内容展示

Basic 扫描保存仓库 native ID、ref、commit SHA、文件路径、blob SHA、文件模式、大小、MIME、扩展名、最近提交时间和特殊文件状态。用户必须明确选择仓库和 ref，扫描不默认展开整个 Git 服务。

Git 服务返回截断 tree 或超出预算时，执行结果标记为 `incomplete` 或 `unsupported`，不能把部分目录当作完整事实。

Deep 扫描复用 `common/format` 识别 Markdown、JSON、CSV、GeoJSON、图片和其他已接入格式。文件预览通过受控内容流返回，前端不直接访问 Git 服务的 raw URL。

## 7. 特殊文件和首期边界

| 情况 | 首期处理 |
|---|---|
| Git LFS | 识别 LFS 指针，未接入 LFS 内容读取时明确返回 unsupported |
| 子模块 | 展示子模块事实，不跨仓库跟随读取 |
| 符号链接 | 不跟随仓库外路径，可展示链接事实 |
| 大文件 | 首期受 API 响应预算限制并返回明确错误，Range 和配置化大小预算后续接入 |
| API 限流 | 处理 403、429 和 Retry-After，返回可识别的 unavailable |
| 仓库分页 | 仓库、ref、提交和目录统一分页 |
| 缓存 | commit、tree、blob 以内容地址缓存，branch 和 tag 使用短期缓存或 ETag |
| 本地 clone | 首期不作为主读取路径 |

## 8. 实施顺序

### 阶段一

固化 Common 插件契约、目录模型、连接字段、能力声明、版本对象和 GitHub/GitLab Adapter 边界。

### 阶段二

实现连接测试、仓库和 ref 目录浏览、文件事实、受控流读取和内容历史契约。先使用 HTTP Mock 覆盖 API 分页、鉴权、版本冻结和错误映射。Range 读取另行设计和验收。

### 阶段三

接入 Meta Basic/Deep 扫描、DataItem 指纹、System Grant、撤权复核和分支移动后的刷新。

### 阶段四

Manager 数据探查中的 Git 文件提供「历史版本」页签。按[Git 版本范围](../spec/authorization/数据项与组成授权.md#git-版本范围)核验，不额外扫描历史或创建历史 DataItem。

- `GET /api/v1/manager/git-history` 按当前文件定位符查询同一引用、同一路径的提交，每页 20 条。
- `GET /api/v1/manager/git-history/content` 复核完整 SHA 在所选页中。引用移动导致提交移出该页时须刷新。文件在该提交中已删除时无法预览。
- 单次预览上限为 16 MiB，支持 UTF-8 文本、Markdown 和常用位图。内嵌图片以 `image_locator` 单独核权，缺失或无权时不显示该图。历史预览不直接加载外链或原始 HTML 中的图片。符号链接、子模块、LFS 实体及其他二进制内容不在预览范围内。

### 阶段五

根据真实使用情况评估 Webhook 刷新、代码全文搜索、提交 diff、Git LFS、用户 OAuth 和大仓库镜像。

## 9. 直接读取能力的现有影响

当前 System 文件读取路径仍有 NFS、MinIO 和具体格式的专门判断。Git 文件如果只用于 Console、Meta 和 Manager，影响范围可以先控制在 Git 插件、System 目录、Meta 扫描和 Manager 预览。

如果后续要求 Develop、Transfer 或 Service 把 Git 文件当作普通文件源，需要将这些专门判断收敛为通用能力检查，包括 Store capability、Meta 完整边界、格式 Reader、当前 Grant、Engine 版本和内容版本。不能继续按引擎类型追加白名单。

## 10. 验收重点

- GitHub 和 GitLab 的连接认证、服务端版本和凭据脱敏
- 多 namespace、GitLab 多级 group 和仓库分页
- branch、tag、commit 的解析和冻结
- branch 移动期间的授权准备与实际读取一致性
- 文件历史和指定 commit 的内容回读
- 私有仓库、Token 撤销、ADD P 撤权和 Engine 下线
- tree 截断、API 限流、网络超时、文件删除和仓库迁移
- LFS、子模块、符号链接和大文件的明确边界
- Meta 扫描事实、System Grant、Manager 预览和清理结果
