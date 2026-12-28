# 存储引擎路径体系规范

[返回数据项探测器](addp数据项探测器规范.md) · [返回存储读写](providers/存储读写与变更流.md) · [返回授权上下文](addp授权上下文规范.md)

本文定义引擎配置、数据路径、`full_name`、`storage_ref`、ResourceLocator 和树节点的唯一语义。路径不能替代资源身份、授权或版本。

## 1. 核心概念

引擎配置回答“连接到哪里”，数据路径回答“引擎内哪个资源”。`engine_id`、`item_id`、Tenant、版本和 fingerprint 组成稳定身份。`item_type` 描述引擎原生叶子，`data_type/layout/format` 描述内容事实，不能互相替换。

`storage_ref` 保存引擎类型、作用域、物理/逻辑路径、版本和访问所需的非敏感引用。凭据、Token、连接密码和临时 URL 不进 `full_name`、DTO、日志或 Meta attributes。

## 2. full_name 规则

- **MinIO/S3**：bucket/作用域由 engine 绑定，`full_name` 是 object key 或 whole prefix 的完整路径，不能重复拼 bucket，也不能把签名 URL 当身份。
- **NFS/本地/FTP**：`full_name` 是引擎根下的规范相对/逻辑路径，首尾空白、大小写和分隔符按来源规则保真。物理绝对路径不公开。
- **关系型数据库**：表/视图/集合使用 catalog/schema/table 等原生稳定定位，遵循实际 session/database/search_path。不能从展示名称猜测对象。
- **MongoDB/Neo4j/图**：database/branch/label/collection 等叶子定位必须显式绑定 engine 和 scope，不能把内部索引或实现节点当业务资源。
- **Kafka/Redis/Elasticsearch/HDFS**：topic/keyspace/index/path/namespace 分别按引擎契约保存，分区、offset、consumer group 和内部 key 不能混为 item 身份。

扫描请求可接受用户输入路径，但必须在 Engine owner 侧规范化、检查根范围、版本和权限，再生成 `full_name/storage_ref`。Meta 内部路径不把用户原始路径当可信身份。

## 3. 元数据树

树节点是导航聚合，叶子 DataItem 才拥有完整资源身份。对象/文件目录、数据库 schema、图分支、消息 topic 和 whole scope 的父子语义分别由引擎定义。选中目录不自动授予所有叶子；whole item 使用根 scope + claims/refs 事实。

`name` 是当前层显示名，`full_name` 是可重读的规范路径。目录、bucket、schema、prefix 和 branch 不能依靠拼字符串跨引擎互换。页面显示、搜索索引和缓存必须引用稳定 item/engine ID。

## 4. ResourceLocator 与特殊引擎

ResourceLocator 只传稳定 engine、scope、item/full_name、版本和必要的组件 ref，禁止携带凭据、任意 URL、SQL 片段或未经核验的本地路径。FTP 账号根、HDFS root、Redis key 数据集、Elasticsearch index、FalkorDB 业务图和 object prefix 均使用独立 scope 字段，不能复用文件路径规则。

读写、下载、扫描、授权、重绑和清理都必须先核当前 locator/版本/Owner。地址迁移同一引擎保留稳定 ID 并显式确认；新引擎新建实例。路径冲突、来源变化、版本失配或 Owner 不可达稳定拒绝，不按 basename/端口猜测。

## 5. 验收边界

最低证据包括固定 Engine/Item identity、真实来源、路径原样、权限、版本、物理读取/写入、失败和清理。路径展示、Meta 扫描或页面打开不能证明内容可读或公开入口可达。旧链接通过兼容锚点保留，具体格式组成和 detector 规则沿数据项探测器规范。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="addp-infra-locator-与业务-resourcelocator-的边界"></a>
<a id="branchleaf-型引擎mongodb-neo4j"></a>
<a id="elasticsearch-索引路径"></a>
<a id="falkordb-业务图引擎"></a>
<a id="ftp-账号根路径契约"></a>
<a id="hdfs-路径目标契约"></a>
<a id="itemtype-与-datatype-分工"></a>
<a id="kafka-扫描流程"></a>
<a id="meta-scan-内部路径语义"></a>
<a id="mongodb--neo4j-扫描流程"></a>
<a id="nfs-rootname-与-fullname-的语义定位"></a>
<a id="nfs-扫描流程"></a>
<a id="redis-键值数据集路径"></a>
<a id="storageref"></a>
<a id="whole-范围根的持久归属与名称"></a>
<a id="一核心概念"></a>
<a id="七对象存储与文件系统模型边界"></a>
<a id="三元数据树结构"></a>
<a id="二fullname-规则"></a>
<a id="五扫描行为规范"></a>
<a id="六full_name-自动计算规则"></a>
<a id="关系型数据库postgresql-mysql-oceanbase-tidb-doris-clickhouse"></a>
<a id="关系型数据库postgresql-oracle-mysql-oceanbase-opengauss-tidb-doris-clickhouse"></a>
<a id="关系型数据库扫描流程"></a>
<a id="四resourcelocator-路径规则"></a>
<a id="声明层级与公共路径转换"></a>
<a id="对象存储minio-s3"></a>
<a id="对象存储扫描流程"></a>
<a id="引擎目录根与业务路径"></a>
<a id="引擎配置-vs-数据路径"></a>
<a id="扫描触发粒度"></a>
<a id="扫描请求路径字段"></a>
<a id="文件系统nfs"></a>
<a id="消息系统kafka"></a>
