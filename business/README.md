# Business Database

Business 目录提供隔离的业务数据库、对象存储和格式夹具。它不拥有平台系统库、Meta 资源身份或跨模块权限。容器项目、网络、卷、凭据和清理范围必须按场景独立登记。

## RustFS Business 部署

RustFS 只用于 Business 对象数据。开发/验收使用独立项目和 bucket，凭据来自受控环境，业务容器不得读取平台 MinIO 的内部凭据。对象键、前缀、首尾空格和清理结果必须原样保留。

## Business 存储引擎的数据授权接入顺序

先创建来源与最小权限，再验证真实读取、撤权、恢复和清理。来源健康或对象存在不代表当前用户可读。新来源、权限和版本变化必须重新预检。

## 部署来源清单

实际服务和来源以 Compose/fixture 登记为准，不在本文维护第二份固定清单。每项记录项目、镜像 digest、端口、网络、账号、卷和清理入口。

## Trino 484 普通表只读连接器

### 部署与配置边界

Trino 使用只读连接和独立 Catalog/Schema，凭据不写入代码。普通表只读能力不扩展为空间写入或跨租户查询。

### 来源能力与安全限制

查询核 Tenant、User/Service identity、Catalog、Schema、表、字段和数据保护。未知来源、超范围 SQL、凭据失败和连接失败分别返回，不以空结果隐藏。

### 已登记 Trino 的部署验收

固定版本验收包含连接、表发现、真实查询、权限拒绝、清理和未覆盖项。本机/CI 不能替代 Hosted 或产品入口。

### 刚重启时 Develop 来源目录返回 503

来源目录在依赖未就绪时应返回 503/明确错误，不能把短暂不可达改成空目录。恢复后重新发现并核对版本。

### Doris 只读副本隔离实验

Doris 副本只用于受控只读实验，独立账号和网络。实测结果不外推生产支持范围。

## StarRocks Business 部署

StarRocks 使用独立 Compose/Namespace、卷和用户。启动、健康、SQL 只读和清理按同一隔离规则，未登记能力不声明已支持。

## GaussDB Business 部署

GaussDB 连接、版本、TLS、Schema 和权限独立于平台库。建立连接后只验证登记样例，失败保留首因和恢复入口。

## 概述

Business 模块的真实数据、试用库、对象存储和引擎夹具均是可清理的独立环境。测试只使用允许的 disposable 资源，不执行未授权的生产写入。

## 瀚高 V4.5 本地业务库

使用标准入口 `bash scripts/start.sh -kingbase` 启动独立实例。

使用独立端口、账号和卷，启动后核版本、连接、样例写入、重启保留和删除样例。密码只从 Business 受控配置读取。

## 快速开始

### 容器重启策略

使用标准 `scripts/start.sh`、`stop.sh`、`restart.sh`，先核项目归属和生命周期锁。停止容器不删除卷，删卷须显式确认。

### 默认启动（PostgreSQL + MinIO）

```bash
bash scripts/start.sh
bash scripts/status.sh
```

验证容器状态、业务健康、真实连接和样例读写。状态命令成功不代表全部业务验收完成。

### 按需启动特定服务

只启动登记的服务和必要依赖。fixture 不进 `-all`，使用独立项目、端口和清理。

## 目录结构

```text
business/
├── compose/       Business 服务与卷
├── scripts/       启停、状态和 fixture
├── mysql/         MySQL 测试源
├── oracle/        Oracle Spatial/CDC 测试源
└── data/          受控样例和校验
```

## 架构说明

### 与 ADDP 系统库的区别

Business 保存业务样例和试用数据，System/Manager/Meta 保存平台事实。Business 重启、恢复或清理不能修改平台数据库。

### CPU 架构自适应

镜像和依赖按 `linux/amd64|arm64` 登记，不能用另一架构镜像冒充成功。多架构构建只保留 digest 和实际运行结果。

## 脚本说明

### scripts/start.sh - 启动服务

启动前检查配置、端口、卷和依赖。失败退出非零并保留日志，不覆盖已有数据。

### scripts/online-workbench-mysql-fixture.sh - Workbench T4 MySQL Fixture

创建独立 MySQL 来源和最小数据，返回实际身份、端口、任务和清理入口。仅用于 Workbench T4 预置，不代表所有 MySQL 场景通过。

### scripts/online-oceanbase-consumer-fixture.sh - OceanBase 消费链路 T4 Fixture

只准备登记的 OceanBase 消费链路，记录版本、账号、来源和清理。资源不足或未运行标为未覆盖。

### scripts/online-tidb-consumer-fixture.sh - TiDB 消费链路 T4 Fixture

TiDB 夹具与其他 Business 项目隔离，验证连接、查询、权限和清理，不扩展为生产支持声明。

### scripts/online-manager-minio-fixture.sh - Manager 内部产物血缘 T4 Fixture

准备 Manager 内部产物和 MinIO 来源，保留物理对象、Range、血缘、浏览器和清理证据。缺少原始 GLB 或 Hosted 未运行继续列为缺口。

### scripts/online-security-transfer-fixture.sh - Security/Transfer T4 Fixture

准备保护、Transfer、撤权和恢复链路。脚本不修改平台权限模型，失败保留来源、execution、清理和未覆盖项。

### mysql/test-data.sh - MySQL Spatial 测试数据

只写允许的 disposable 测试库。写入后核真实值、空间字段、权限和清理。

### Oracle Spatial 测试源

Oracle Spatial 只在登记 Hosted/专用环境验证。未执行时不算支持。

### Oracle CDC 测试源

Oracle CDC 需要独立 capture、日志窗口、权限和清理。普通 Oracle 表查询结果不能替代 CDC 验收。

### scripts/stop.sh - 停止服务

停止当前 Business 项目，先停 Worker/消费者，再停业务容器。默认保留卷和数据。

### scripts/restart.sh - 重启服务

重启等于标准停止时序加启动和健康检查，不等于简单 shell `stop + start`。失败时保留旧进程、日志和清理边界。

### Spark 计算集群

Spark 使用原生 Driver/Worker 地址约束和产品容器验收。Business 只提供样例或连接，不复制 Spark 集群管理。

## 常用操作

### 查看日志

区分容器状态、健康探测、应用正文日志、Gateway/Nginx 记录和来源日志。凭据、原始 payload 和敏感字段脱敏。

### 数据备份

备份明确范围、版本、卷、对象、数据库、校验和和恢复时间。备份存在不等于已恢复，恢复需实际回读和清理。

### PostGIS 验证

核扩展版本、SRID、几何列、真实查询和权限。空间算子规则以正式栅格/矢量契约为准。

## 生产部署

### 1. 部署到服务器

生产使用固定镜像、Secret、卷、网络、HTTPS 和发布清单。先准备数据库和迁移，再启动服务。

### 2. 安全加固（必须！）

最小账号、隔离网络、TLS、卷权限和日志脱敏必须核对。禁止默认密码、公开数据库端口和未授权对象访问。

## 故障排查

### 端口冲突

以实际监听和 `.dev-state/ports.env` 为准，不能直接改端口绕过登记。

### 架构不匹配

核镜像平台、运行节点和原生依赖，失败不回退到未验证镜像。

### 数据恢复

使用固定恢复脚本和新运行目录，保留原目录、首败、回读和清理结果。

## 技术细节

数据库、对象存储、搜索、缓存和引擎连接均由各自 Owner 维护。Business 不实现平台认证、权限、Meta scan 或任务执行。

## 常见问题

健康只代表对应探针；来源发现、业务查询、浏览器、公开 HTTPS、清理和产品验收必须分别核对。

## Elasticsearch

仅在登记的 Business/Manager 场景使用。索引身份、租户和凭据独立，批量成功需逐项回读。

## Business Redis

Redis 只保存 Business 缓存或测试状态，按项目和键前缀隔离。AOF/快照和 Safari 证据分开，静态 Pub/Sub 清单不能证明事件链路。

## HDFS Simple 实验环境

HDFS 只用于隔离实验，验证 NameNode/DataNode、权限、真实读写和清理。实验结果不外推生产集群。

## Business FalkorDB

FalkorDB 只用于登记图查询/消费场景，核连接、版本、身份、图数据和清理，不替代 Graph/Neo4j Hosted。

### 工作关系对照样例（本机）

本机样例只用于确定性关系查询和页面诊断，记录固定版本与未覆盖范围。

## FTP／显式 FTPS Business 部署

FTP/FTPS 来源必须明确身份、TLS、路径、原始文件名和权限。首尾空白保真、下载完整性、清理和 Hosted 结果分开验收。

## Apache Polaris（Iceberg REST Catalog）

Polaris 只提供登记的 Iceberg REST Catalog 试验能力，核认证、表发现、字段保护、版本和清理。未完成的生产多引擎能力不在 Business README 声明。


<!-- 兼容旧导航锚点，现行正文已收敛到本文件或正式专题。 -->
<a id="1-配置环境变量"></a>
<a id="2-启动服务"></a>
<a id="3-验证服务"></a>
<a id="下列受控夹具各自独立不进--all"></a>
<a id="修改-env-中的-postgresport"></a>
<a id="在-businessenv-中设置独立的-highgopassword-和-highgoapppassword端口默认-5866"></a>
<a id="如需重启由用户执行"></a>
<a id="编辑-env-修改密码"></a>
