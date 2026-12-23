# Service 模块核心概念和架构设计

Service 负责将受管数据或确定计算来源发布为可消费服务，并登记第三方服务端点。专业定义归 Service，Engine 与身份归 System，资源与结构事实归 Meta，指标定义与实现修订由对应 owner 维护。

## 服务对象与职责

| 对象 | 保存和提供的能力 | 详细说明 |
| --- | --- | --- |
| QueryService | 表、普通/联邦 SQL 或确定指标实现修订的查询与有界导出。 | [查询发布与执行](architecture/查询发布与执行.md)、[指标来源与版本](architecture/指标来源与版本.md) |
| TileService / TileServiceLayer | 多图层二维动态 MVT 或业务 PMTiles 发布。 | [瓦片发布与缓存](architecture/瓦片发布与缓存.md) |
| RegisteredService / RegisteredServiceLayer | 第三方端点、上游认证配置和能力解析结果；登记人可通过独立入口自测代理。 | [注册服务](tables/registered_services表.md)、[注册图层](tables/registered_service_layers表.md) |
| GraphQueryService | 图引擎的 shape / cypher 查询定义与输出配置。 | [当前图服务模型](../backend/internal/models/graph_query_service.go)、[模块契约](../CLAUDE.md)、[验收入口与边界](testing/验收方法与排查.md#图查询服务验收入口) |

服务分类不等于所有协议、格式和权限路径均已接通。当前入口、Consumer Descriptor 与未决消费边界以各专题及模块契约为准。

## 多服务引擎发布

租户管理接口 `GET /api/v1/service/serving-engines` 按必填参数 `service_type` 返回候选实例、连接状态和发布组合。瓦片创建页传 `tile`，展示当前绑定的 ADDP 原生实例。传 `map` 可查询已登记的项目 iServer 及其 WMS 能力。地图定义管理使用 `/api/v1/service/maps`，发布动作使用 `POST /api/v1/service/maps/{id}/publish`，WMS 由独立发布入口 `/wms/{serviceName}` 提供。

已确认的目标设计。发布入口先选择服务类型，再选择声明匹配组合的服务引擎实例；从数据探查或引擎详情进入同一向导时预填已有来源或实例。只有一个可用实例时可预选并展示名称。创建时核对 System 中的实例和来源对象，保存选定的引擎 ID。已发布定义始终按原绑定执行；实例失效时保留绑定与原因。平台地址、租户、发布版本、来源依赖、授权、启停和远端对象归属由 Service 管理。引擎配置和凭据由 System 管理。

| 发布材料与对象 | 服务类型和消费协议 | 引擎职责及发布边界 |
| --- | --- | --- |
| 受管存储中的 PMTiles 矢量瓦片集 | 瓦片；XYZ、OGC Tiles | 原生服务引擎与 Service 同进程，读取沿用源引擎 Range Read 和数据保护。保留协议开关、原地址及 WMTS 能力文档的既有语义。 |
| SuperMap 工作空间中的指定地图 | 地图；首例 WMS 1.1.1 | iServer 打开受管工作空间及其配套数据并渲染选中地图。服务只暴露经验证的地图与操作；数据集另行发布和授权。 |
| GeoServer 绑定存储中的受管 PostGIS 空间表 | 地图；WMS 1.1.1 | 登记的服务引擎绑定受管 PostgreSQL 引擎及预置存储。发布时为选中的表落实只读访问，自动建立缺失的原生图层；已有图层须匹配同一物理表。 |
| 受管 MapServer 绑定的 PostGIS 空间表 | 地图；WMS 1.1.1 | Service 为选中的表生成 Mapfile，受管 MapServer 通过只读挂载渲染。仅提供 WMS URL 的项目走已有服务登记。 |

受管 MapServer 在 `addp-runtimes` 中可选启用。部署管理员将同一专用目录挂载给 Service 写入和 MapServer 只读访问，在 System 登记 Runtime 和来源引擎，并为该来源一次配置渲染账号及按表授权委托。WMS 连接凭据和 PostgreSQL 密码独立于 Mapfile 注入。发布人从地图服务页选择有整表读权的 PostGIS 空间表，不操作 MapServer、数据库账户或配置文件。

Service 复核发布权限、来源当前读权和保护策略后，对渲染账号落实所选表的读取权，依据扫描所得几何字段、EPSG 坐标系和范围生成 Mapfile。首期接受有单列整数主键的普通点、线或面空间表。内部别名由 Service 分配，独立于公开服务名。MapServer 仅允许认证后的 `GetCapabilities`、`GetMap` 调用受管别名。Service 验证单层范围和 PNG 再标记已发布，启停与访问鉴权复用现有地图服务和固定 WMS 地址。

SuperMap 地图发布绑定工作空间数据项和选定地图。普通编辑者可保存定义，向 iServer 发布或重新发布须另有租户发布人角色的 `service.definition.publish` 权限。首次发布时，发布人须有工作空间内容读取权限，以及该地图实际引用的每个来源数据项的读取权限。连接信息用于定位来源，来源身份与成员范围由平台核验。若地图实际出图范围超出发布人可读范围，拒绝发布。WMS 向有调用资格的服务负责人、管理者、获授权租户成员和获该服务授权的 API 消费方提供所选整图的 GetCapabilities 和 GetMap，能力描述和请求参数均限定到该地图；同工作空间其他地图、单独图层与 GetFeatureInfo 不在此次授权范围内。

GeoServer 实例在 System 登记私有工作区、PostGIS 存储和受管 PostgreSQL 引擎，存储绑定数据库、schema、数据库侧地址和只读账号。用户在 ADDP 选择空间表。点击发布时，Service 先核对租户、发布权限、数据项当前整表读权和保护策略，再检查绑定的物理表。若存储账号缺少读取权限，使用数据源管理员在一次性接入中生成、由 ADDP 引擎管理员导入的专用委托账号执行受限数据库函数。委托按存储账号和 schema 配置，函数只为选定的普通空间表补齐读取所需权限。已有读权直接复用。业务表清单由用户的实际发布决定。发布页仅显示自动只读授权是否已接入。管理员步骤见[部署指南](../../docs/guide/addp部署和开发步骤.md#geoserver-私有-postgis-图层的-rest-规则)。

Service 在已绑定存储中为缺失的图层分配专属 `addp-wms-` 名称并持久化。首次创建使用 `EXCLUDE` 过滤所有要素，核对归属标记、原生表和匿名 GetMap 拒绝后，才将该图层更新为 `INCLUDE`，同时让 GeoServer 重算原生坐标及经纬度范围。出图验证和页面自测使用更新后的 WMS 范围。匿名可出图时保留空图层供修复后重试。已有图层需核对名称、原生表名、工作区及存储，拒绝 SQL 虚拟表和过滤图层。私有工作区应对新图层默认禁止匿名访问；发布及恢复须确认匿名请求被拒绝、专用账号可取得 PNG。首次发布按 [GeoServer 来源授权](../../docs/plan/Service统一授权迁移与验收.md#来源授权第二阶段)绑定服务版本。自测和恢复复核该授权，未绑定的已发布版本仍复核原发布人的数据读权。数据源一次委托的安装入口见 [PostGIS 读权委托](../backend/internal/postgis/delegate.sql)。

本机启动使用 `docker-compose.runtimes.yml` 与 `scripts/dev/docker-compose.geoserver.yml`。设置 `GEOSERVER_ADMIN_PASSWORD_FILE` 为部署管理的密码文件绝对路径，再用两份 Compose 文件执行 `up -d --no-deps geoserver`。密码文件用于首次初始化 `geoserver-data` 卷的安全目录。已有安全目录的实例从卷读取账号、角色和权限，管理员密码轮换在 GeoServer 中完成。System 中登记 `http://127.0.0.1:18092/geoserver`，使用专用账号。GeoServer 对存储 REST 查询要求工作区目录管理资格。部署方在专用工作区为该角色开放目录资格、目标存储与其要素类型的 REST GET、该存储 featuretypes 集合的 POST、仅限 `addp-wms-*` 要素类型的 PUT，以及私有 WMS。工作区、数据库存储、安全规则及其他 REST 写操作归管理员。独立部署使用其实际 URL。[GeoServer 容器说明](https://docs.geoserver.org/stable/en/user/installation/docker/) · [GeoServer 图层安全](https://docs.geoserver.org/stable/en/user/security/layer/)

首期 iServer 通过预先配置的只读共享目录，直接打开 ADDP 受管的原 SMWU。工作空间中引用 UDB 的连接也须设为只读。发布记录保存工作空间数据项、选定地图，以及本次发布时核准的来源数据项和成员范围。数据源别名只用于匹配地图内的引用，实际存储身份由 ADDP 核对。发布无需另存 SMWU 或复制 UDB/UDD。

查询和地图的基本信息按[服务版本管理](../../docs/spec/addp数据服务消费与数据应用规范.md#96-服务版本管理)单独保存。查询沿用 `PUT /api/v1/service/query/{id}`。地图使用 `PUT /api/v1/service/maps/{id}/title`，提交 `title` 和正整数 `version`，要求服务管理资格和 `service.definition.update`。发布与停用请求体同样必传 `version`。过期写入返回 409 和 `resource_version_conflict`，由用户主动重载。

地图服务保留草稿、已发布和已停用三种状态。服务负责人或指定管理者持有 `service.definition.offline` 时，可通过 `POST /api/v1/service/maps/{id}/offline` 停用 WMS。停用期间，有调用权的用户访问原地址返回 503。停用保留发布身份、来源绑定和上游对象。恢复需要 `service.definition.publish` 和该服务的管理资格，通过 `POST /api/v1/service/maps/{id}/publish` 复核原来源授权和 WMS 就绪状态后恢复原地址。

多副本发布先提交远端对象名和来源绑定，再按租户和地图定义锁定对应记录，复核管理资格与发布状态。外部写入、就绪核验和本地状态提交期间，同一地图的竞争发布或恢复中的停用返回 HTTP 409。不同地图可独立操作。上游已创建对象但回包丢失时，原绑定保留。获授权的用户重新发起发布后，任一副本可按原名核验并续办，来源读权已撤销时拒绝继续。数据库连接丢失无法撤回已发送的外部请求，因此不保证外部调用只发送一次，也不根据超时自动删除远端对象。

新版本以工作空间数据项为来源授权的管理入口。Service 从 Meta 深扫结果重新解析选定地图，核对只读依赖、挂载路径与 iServer 地址。System 在发布人取得完整读取资格后，核对 SMWU 实际内容与深扫摘要，并在写入授权时再次核对个人资格。每次出图和恢复原版本时复核服务授权。原发布人个人读权变动不影响已生效版本，未绑定的存量服务仍按原发布人复核。

System 在 NFS 上核对每个文件的原生身份，另核对工作空间文件大小和变更时间。工作空间变更、文件替换或组成变化均须重新核实。维护方在原 UDB 上更新要素时可继续使用原 WMS 地址，图面随 iServer 的读取和缓存刷新更新。

项目管理员在 System 的「引擎管理 → 注册通用引擎 → 服务引擎」登记 SuperMap iServer 的地址、专用账号和角色。连接测试使用该账号登录并结束会话。发布配置另外绑定一个 ADDP NFS 引擎 ID 及该引擎根目录在 iServer 上的绝对挂载路径。项目方预置只读挂载，Service 从受管路径拼接工作空间位置。Service 以该账号创建停用的 WMS，将实例访问范围设为仅该角色可用，读回权限配置后启用。所选地图的 WMS 能力文档可读后，Service 才在管理页显示已发布。ADDP 发布人用自己的平台会话自测，iServer 凭据仅在后端使用。

同一个 iServer 实例可发布多个工作空间中的地图。实例名称可用 `SuperMap iServer`，专用账号和角色按发布用途命名。地图名与服务名在发布定义中指定。项目已有 iServer 时直接登记其端点。本机 Linux ARM64 iServer 以官方镜像作为 `addp-runtimes` 的可选服务启动。新部署先创建配置卷。迁移已有部署时，使用现有卷名作为 `ISERVER_OPTIONS_VOLUME`，保留原端口、许可和数据挂载，先停止旧容器再启动此服务。

```sh
export ISERVER_OPTIONS_VOLUME=addp-runtimes_iserver-options
docker volume create "$ISERVER_OPTIONS_VOLUME"
export ISERVER_LICENSE_FILE=/absolute/path/to/supermap.lic12
export ISERVER_NFS_ROOT=/absolute/path/to/nfs-export
export ISERVER_DATA_SUBDIR=maps/project
docker compose -f docker-compose.runtimes.yml -f scripts/dev/docker-compose.iserver.yml up -d supermap-iserver
```

`ISERVER_DATA_SUBDIR` 使用相对于登记 NFS 根目录的项目目录。容器只读挂载该子目录，以及指定的单个许可文件。在 System 中将挂载根配置为 `/mnt/addp-business-nfs`。本机管理端点为 `http://127.0.0.1:18091/iserver`，宿主端口可用 `ISERVER_PORT` 指定。外部命名卷保存厂商配置，停止运行时项目时保留。使用同一份本机 Compose 配置和 `stop supermap-iserver` 可单独停止该实例。由项目管理员完成 iServer 初始化和发布账号配置后再登记实例。引擎详情的描述可记录最近一次核查日期、发行包版本、`bin/iserver.sh -v` 报告的内核及 Java 版本。更换上游部署后重新核查并更新描述。发布能力项中的版本表示服务协议版本。

可在同一个项目挂载目录下放置多份 SMWU。每次发布选择其中一张地图，分配独立的 WMS 地址，经网关按各自的工作空间与来源绑定核权。在此 ARM64 镜像上使用文件许可时，首次启动实测厂商脚本先等待 1947 端口约五分钟，之后加载文件许可并启动应用。用专用账号实际出图来核查就绪状态。

地图的坐标系和范围取自 iServer 对所选整图返回的 WMS 能力文档。Service 转发已声明且具有有效范围的 `EPSG:4326`、`EPSG:3857` 和超图本地平面标识 `EPSG:0`。GetCapabilities 仅返回该地图实际可用的 SRS 及其 BoundingBox。平面地图沿用超图 WMS 1.1.1 出图约定，范围使用地图原生坐标，自测使用独立平面视图。可用的地理范围来自上游的经纬度声明。GetMap 复核请求的 SRS 属于该地图已声明的能力。[超图 WMS 坐标系](https://help.supermap.com/iPortal/en/Appendix/Iserver_OGC_Support_EPSG.htm)

Meta 深扫通过已配置的 Workflow Runtime 读取工作空间内的地图定义和直接图层引用。SMWU 内容摘要固定本次解析的文档版本；引用按工作空间在受管引擎中的实际目录定位到 UDB 数据项。解析结果只记录技术事实。Service 发布与渲染只调用所选 iServer；已有 WMS 仍由服务登记入口接入。

验证 UDB 地图发布时，以 iServer 冷启动后的所选整图 GetMap 为准。检查响应类型、PNG 解码结果和样例图面内容。工作空间可列出地图、GetCapabilities 成功、HTTP 200 均可能与数据源打开失败同时出现。相邻地图也应单独验证无法出图。

iServer 2026 Update1 隔离验证中，发布专用账号从只读挂载打开原 SMWU，挂载两侧为同一个文件。保持 WMS 请求、地图定义和数据源路径不变，更新 China 测试 UDB 的要素后，首轮请求仍返回旧图。专用角色调用工作空间刷新接口返回 401；项目运维账号刷新该测试工作空间后，原 URL 返回了更新后的 PNG。数据更新需要立即可见时由有权的项目维护方刷新。该操作影响指定工作空间，Service 的逐服务权限不包含它。此项证据覆盖 iServer 直连，ADDP 发布页、网关及重新核权需单独验收。[超图工作空间刷新接口](https://help.supermap.com/iserver/zh/mergedProjects/SuperMapiServerRESTAPI/manager/workspaces/workspacereload.htm)

Service 的 iServer 适配器已实测私有发布和整图 GetMap。隔离版 2026 Update1 使用专用账号读取只读挂载的 China 工作空间。发布后同一个远端对象可以按保存的名称续办。未登录直连返回 302。已接入 Console 的「地图服务」页。创建时保存定义，发布动作独立发起。旧扫描记录若缺少 UDB 的 `catalog_path`，先对原 SMWU 做一次深扫。

隔离联验使用真实租户发布人、System PostgreSQL 授权记录、Service、Gateway 和 iServer，资源树和引擎登记数据由测试夹具提供。发布人在 Chromium 保存并发布 China 后，首击「自测」可出图。撤回再恢复该用户的 UDB 读权，同一发布网关地址和同一 GetMap 参数返回 200 → 403 → 200，两次 741 × 593 PNG 的 SHA-256 一致。无会话请求发布入口返回 401，请求交换到错误的网关入口返回 404。

外部引擎成功创建后，由 Service 核对实际暴露范围，再启用稳定的消费地址。WMS 能力文档中的操作链接均经服务调用网关。首次验证使用发布人第一方会话。远端创建成功、本地确认中断时必须按本次发布身份核对结果后续办。现有注册服务只管理 ADDP 入口；上游自有资源由项目方管理。各行是设计与验收目标，已接通的能力以对应模块门禁和真实实例证据为准。

## 阅读导航与正文归属

| 阅读目的 | 文档 |
| --- | --- |
| 来源、引擎绑定、依赖指纹、统一查询与命名参数 | [查询发布与执行](architecture/查询发布与执行.md) |
| 查询与指标的操作、页面验证及契约导航 | [查询服务创建与详情](architecture/管理界面与模块协作.md#查询服务创建与详情) |
| REST/Features 请求、地址来源、身份与失败分支 | [查询与要素协议](testing/查询与要素协议.md) |
| 角色生命周期、CSV 失败修复及分版本本地验收证据 | [角色与 CSV 的历史验收证据](testing/查询与要素协议.md#角色与-csv-的历史验收证据) |
| 默认保护下两页 JSON/CSV 续读的证据、401/截断输出判定与未覆盖项 | [游标续页本地验收证据](testing/查询与要素协议.md#默认保护下的游标续页本地验收) |
| 角色方式撤销后旧游标：`409/query_protection_choice_invalid`、恢复清理与未覆盖项 | [旧游标撤销本地验收证据](testing/查询与要素协议.md#角色方式撤销后的旧游标本地验收) |
| 方式撤销旧游标的隔离 suite 接入（v26）：本地、Runner 与真实 Hosted 的覆盖区别及未运行边界 | [接入范围与未运行边界](testing/查询与要素协议.md#旧游标场景的隔离套件接入) |
| 角色资格撤销／自然到期（v27/v28）：`403/query_protection_roles_unavailable`、会话差异、恢复清理及未运行边界 | [角色资格场景接入](testing/查询与要素协议.md#角色资格场景的隔离套件接入) |
| 发布血缘身份、实际同步范围、失败重试与验收边界 | [发布血缘同步边界](architecture/查询发布与执行.md#发布血缘同步边界) |
| 指标修订、管理并发号、消费版本、重绑及编译预览 | [指标来源与版本](architecture/指标来源与版本.md) |
| 动态/静态来源、协议、存储缓存与待核对的失效边界 | [瓦片发布与缓存](architecture/瓦片发布与缓存.md) |
| 第三方注册、后端代理与客户端直连的职责、未完成项和验收范围 | [外部服务架构](外部服务架构设计.md) |
| Console 入口、表单流程、模块分层与协作 | [管理界面与模块协作](architecture/管理界面与模块协作.md) |
| 当前表、字段、索引及写入一致性 | [数据库架构](数据库架构.md)及其表说明 |
| 启动迁移阶段、账本归属与历史 SQL 用途 | [迁移说明](migrations/README.md#当前入口) |
| 启动迁移失败排查、持久化断言与未覆盖项 | [启动迁移失败](testing/验收方法与排查.md#失败定位)、[迁移与持久化覆盖](testing/验收方法与排查.md#迁移与持久化覆盖) |
| 当前 API 路由、DTO 与模块规则 | [Service 模块说明](../CLAUDE.md)、[当前 Router](../backend/internal/api/router.go) |
| 协议样例、入口/身份、代理完整性与能力验收边界 | [API 测试指南](API测试指南.md)及其现行测试专题 |
| 本机构建历史（2026-10-24，`3bcc59158`）：不代表当前版本、启动或业务输出已验收 | [历史构建证据](testing/验收方法与排查.md#历史构建证据) |
| 模块门禁、真实链路、客户端互通与故障排查 | [标准入口与证据](testing/验收方法与排查.md#标准入口与证据)、[验收方法与排查](testing/验收方法与排查.md) |
| 待确认的能力范围与专题归属 | [后续能力清单](service后续能力清单.md) |

架构专题维护来源、执行与模块协作；数据库架构维护跨表流程、状态回写和上游认证装配，表说明维护字段、索引、JSONB 结构及协议写入差异；测试专题维护请求样例、断言与入口核对。通用验收判定归 [API 测试指南](API测试指南.md#能力与验收边界)，门禁和证据要求归[验收方法与排查](testing/验收方法与排查.md#标准入口与证据)。迁移说明维护启动顺序、账本和历史 SQL 用途；其他文档只保留必要摘要并链接正文。

## 阅读与验证边界

能力契约与已验收范围分别核对：查询历史证据仅适用于所列源码版本、身份、来源和环境，不代表当前 HEAD、完整模块门禁或其他组合已通过。取证判定、恢复清理和未覆盖项由上表对应测试专题维护。

启动迁移按上述说明分阶段执行，各阶段没有共同事务；后续失败不代表此前已落库变更已回滚。结构迁移、数据迁移与接口验收分别判定，未运行或未覆盖不计通过。

固定协议和能力以当前路由、模型及实现为据。字段/来源不完整、修订撤回、依赖漂移或版本冲突按 owner 契约拒绝；未接通的栅格渲染、TMS 路由、缓存 TTL 判定和注册代理的外部应用授权不计为已实现或已验收。

管理 API 使用当前 Tenant AuthContext 与精确 Permission；公开消费、源数据和数据保护仍各自核验，不从服务状态、目录可见或配置保存推导已获授权。实现验证沿上述门禁与证据入口，指标选择及编译预览的独有约束见[指标来源与版本](architecture/指标来源与版本.md)。
