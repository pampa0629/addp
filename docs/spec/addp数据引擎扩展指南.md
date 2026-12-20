# ADDP 数据引擎扩展指南

本文只维护新增数据引擎的共用步骤和已登记引擎的长期边界。接口见[引擎插件接口规范](addp引擎插件接口规范.md)，能力结构见[引擎能力声明规范](addp引擎能力声明规范.md)，路径见[存储引擎路径体系](addp存储引擎路径体系规范.md)。

## RustFS 接入范围

RustFS 使用独立 `engine_type=rustfs`，目录模型为 `service → bucket → prefix → object`。endpoint、Access Key、Secret Key 和可选 bucket 探针按对象存储 ConnectionSpec 管理，bucket 不自动成为权限边界。首期只支持 S3 V4、桶/前缀目录、对象事实、完整/Range 读取、流式写入和删除，不能继承 MinIO 管理 API、事件、SQL、Spark 或 DuckDB 能力。

System 插件描述负责登记和动态表单。Meta/Manager 复用对象 Provider 和格式解析器。真实内容读取必须使用 Meta 已确认的单对象 `native_target`、当前租户、启用引擎和精确对象路径，不能以连接探针或 metadata Grant 代替内容授权。同步读取和后台转换分别验收。

`common/engine/plugins/objectstore` 是 S3/RustFS 的唯一协议实现归属。T2 使用 `make test-common-rustfs` 和独占临时 RustFS/PostgreSQL，覆盖对象版本、9 字段/20 行 Parquet、日期、Decimal、ReadSet、连接版本、读取前拒绝、批间撤权回滚和目标变化提示。System Grant/EA/lease 与普通 User Hosted 页面另行验收。

Transfer 首期只支持单对象 bounded/snapshot Parquet→PostgreSQL，沿[精确对象执行授权](addp授权上下文规范.md#525-transfer-单对象导入执行授权)冻结 DataItem、版本和每批 ReadSet。不支持历史版本、目录、多对象或自动初始授权。

## FTP／显式 FTPS 接入范围（2026-10-20 正式只读插件）

FTP 使用独立 `engine_type=ftp`，目录模型 `root → directory → file`。首期仅用户名/密码、被动模式、目录、扫描、预览、下载和 REST+RETR Range。默认显式 FTPS，证书链/主机名校验和 CA 必须有效，失败不降级；SFTP、隐式 FTPS、主动模式、写删和 Spark 适配未支持。

采用 Common 内部窄范围纯 Go 适配层，不保留会把 MLST 未知类型误读为普通文件的第三方客户端。严格校验 EPSV/PASV、NLST+逐项 MLST、REST、取消、超时、账号根、路径穿越、协议明确链接/未知类型、非法 UTF-8、CR/LF/NUL。不能证明服务器已解引用的原生软链接不存在，因此仅拒绝协议明确公布的链接/未知/缺失类型。账号根固定为服务端 `/`，需要子目录隔离时由服务端为账号设置主目录/chroot，Catalog `full_name` 不包含物理主目录。

Business 使用固定 SFTPGo 版本和独立 `-ftp` profile，控制端口 2121、被动端口 50000–50009 仅回环绑定，数据目录直接 bind mount 到 `/srv/sftpgo/data/`。初始化器只补缺失样例，不覆盖用户文件、不复制第二套种子目录。宿主 UID 必须可遍历和读取，脚本不递归改权限。T1、双架构 T2、Hosted T4 和个人环境分别记账。

固定本机 `make test-common-ftp` 证据覆盖 FTP/FTPS 根、子目录、文件事实、完整/Range 下载、CSV/JSON/Parquet 解析、卷重建和零残留。Linux ARM64/amd64 首轮曾在重建欢迎响应处 EOF，保留为首败，后续双架构固定源码门禁已解决。协议通过不等于插件登记或 Hosted 页面通过。

## StarRocks 接入范围（2026-10-20 验收）

StarRocks 使用独立 `engine_type=starrocks`，首期只读 `default_catalog` 普通表目录、字段/键事实、扫描、预览和参数化 SQL。禁止继承 MySQL/Doris 的写入、事务、CDC、外部 catalog、Spark、Stream Load 或空间能力。官方 `starrocks/allin1-ubuntu:3.5.21` 必须在 Linux ARM64/amd64 原生启动验证，不能用 manifest 或交叉编译替代。

采用 `validated_statement` 单语句路线。首期使用专用 SELECT 账号，不包显式事务，不做客户端插值，参数继续由服务端绑定；写入、DDL、导出、锁定读和多语句均拒绝。目录必须按当前账号的 Information Schema 可见范围过滤，SHOW CREATE/DESC 的字段、主键和键事实分别核对。DECIMAL 以 StarRocks 原生协议长度和精度为准，不能按通用 MySQL 假设。

历史准入曾因显式事务参数预处理失败和 Decimal 协议长度误判未通过，保留为失败证据，不能回退、插值或按结果猜类型。后续固定源码已完成双架构协议、Provider、Business 持久化和 Hosted 普通 User 页面验收，具体作业见[关系型引擎消费验收](testing/scenarios/关系型引擎消费验收.md#starrocks-consumer-flow)。

Business 使用独立 `-starrocks` profile 和独立卷，首选端口 9031/8031/8041。测试使用带归属标签的临时资源并核对零残留，不能操作个人 Business 服务。

## 一、扩展步骤

1. 对厂商介质或受架构限制的引擎，先做 T5 官方介质、许可、原生启动、驱动和关键 SQL 认证。
2. 在 `common/engine/plugins/<engine_type>/` 建立插件，实现 `EnginePlugin` 和需要的 `ConnectionSpecProvider`。
3. 实现对应 Catalog、Facts、Content、Table、Query、Workflow 或 Script provider，并返回 `engine.capabilities/v1`。
4. 通过 `EngineOrigin()` 加入 general/extension 聚合包，补单元、集成和真实依赖测试。
5. 让 System、Meta、Manager、Develop、Service、Transfer 通过能力接口自动消费，不在上层按 `engine_type` 复制分支。

官方介质版本、架构地址和 SHA 只能由 `scripts/lib/<engine>-official-media.sh` 持有。协议断言放 `common/engine/certification/<engine>/`，Release owner 脚本负责介质、夹具和清理。认证通过后仍需独立插件、T2 和 T4，不把协议认证写成平台已支持。

GaussDB、HighGo、KingbaseES 等厂商兼容引擎必须使用独立 `engine_type`、独立连接身份和版本校验，不直接登记为 PostgreSQL。正式只读能力、写入/COPY、目录过滤、连接取消和原生授权均需对应架构和 Hosted 证据。官方介质、License SHA、原生架构和清理缺一项，保持未通过。

## 二、接口选择

| 引擎 | 必选接口 | 常用可选 |
|---|---|---|
| 关系型/SQL | `EnginePlugin`、`ConnectionSpecProvider`、Catalog Model/Catalog/Facts、`SQLQueryRuntimeProvider` | `ConnectionPoolPlugin`、Table Read/Write Session |
| 动态记录集合 | `EnginePlugin`、ConnectionSpec、Catalog Model/Catalog/Facts、`QueryRuntimeProvider` | `DynamicSchemaSamplingProvider` |
| Redis | `EnginePlugin`、ConnectionSpec、Catalog Model/Catalog/Facts | `KeyValueReadableProvider` |
| 图数据库 | `EnginePlugin`、ConnectionSpec、Catalog Model/Catalog/Facts、Query Runtime | `GraphSampleProvider`、`GraphQueryProvider` |
| 对象/文件 | `EnginePlugin`、ConnectionSpec、Catalog Model/Catalog/Facts | `ContentReadableProvider`、`ContentWritableProvider` |
| Workflow/Notebook | `EnginePlugin` | `WorkflowRuntimeProvider`、`ScriptRuntimeProvider` |

旧 `ListSchemas/ListTables/ListColumns/ListBuckets/ListObjects/ListCollections` 只能作为插件内部 helper，不能作为上层扩展点。存储引擎必须先定义显式 root、full_name 和 ResourceLocator path segments。对象存储与文件系统不能共享 Catalog Model，最多共享流和格式解析 helper。

## 三、Capabilities 要求

`Capabilities()` 必须与实现一致。`catalog.supported` 对应 Catalog provider，`facts.supported` 对应 Facts provider，`stream/range/batch/table read/write` 对应相应 provider，`query.supported` 对应 Query runtime。新增插件只维护当前 capabilities 字段，不再新增 `filetable/laketable`、`storage.families` 或按引擎判断的重复分支。

`TableWritePreparer` 如声明稳定类型上限，必须用结构化 `limits`（包括 Decimal precision/scale），上层不得按 `engine_type` 硬编码。目录、能力和运行时版本是不同事实，不能用连接探针、镜像 tag 或页面显示替代。

## 四、路径和目录

- 对象存储固定 `service → bucket → prefix → object`，bucket/prefix/object 由精确授权和 scope 规则管理。
- 文件系统固定 `root → directory → file`，NFS root 的 `full_name` 为空，物理挂载根只写入 native facts，`.` 不进入业务 path。
- 容器、表、collection、graph 和文件均由各自 Catalog Model 表达，不能把目录临时拼装成另一个布局。

## 五、模块自动消费

System 负责登记、连接测试和能力刷新；Meta 负责 Catalog/Facts 快照；Manager 负责浏览和受授权预览；Develop 选择 Query/Workflow/Script；Service 发布查询/空间服务；Transfer 通过 Provider 消费 native table、query、change stream 和 content。模块不维护一份按引擎类型复制的 Reader/Writer。

## 六、验证命令

```bash
make test-changed
make test-engine-plugin-registration
git diff --check
```

数据库、厂商介质和跨模块真实消费按独立 T2/T4/T5 执行。失败、取消、跳过和环境缺失不计通过。普通协议、本机运行、CI、Hosted 页面和产品验收必须分层记录。

### Redis 键值数据集扫描与原生预览

Redis 固定 `go-redis/v9@v9.17.2`，连接只支持单端点 ACL、逻辑数据库和可选 TLS CA。ConnectionSpec 包含 host/port/user/password/database/use_ssl；TLS 必须验证链和主机。连接检测只做 HELLO、SELECT、DBSIZE，不读写业务 key。

目录模型为 `server → keyspace`，不逐键登记 Meta。内容浏览只做有界 SCAN，批次最多 1000 key、输出 1 MiB、10 秒截止；空批、重复、游标、取消和权限失败按原生语义返回，不能承诺稳定分页。key 编码为 `k:` 加无填充 Base64URL，空 key 为 `k:`。

Facts/内容读取保留类型、字节长度、元素数和 PTTL。string 最多 64 KiB，复杂值最多 50 项，单 RESP 响应 1 MiB。读取前检查长度、元素和嵌套深度，字段和值用显式 UTF-8/Base64，不自动转换 JSON/数值/stream ID。Key 消失、类型变化和权限拒绝明确失败，不返回半批次。

Meta 完整重扫成功后清理旧逐 key 事实，只保留一个 key-value 数据集。Manager 需要 Meta item 身份和独立原生键值预览。首期不支持 Cluster、Sentinel、写入、搬运、查询或字段级保护。

标准入口为 `make test-common-redis-unit`、`make test-common-redis`、`make test-business-redis`、`make test-engine-plugin-registration` 及相关前端门禁。共享聚合依赖由 `make test-go` 验证，真实身份 Hosted 另行记账。
