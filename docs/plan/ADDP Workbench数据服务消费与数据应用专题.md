# ADDP Workbench 后续事项与验收

现行服务契约、创作与运行规则见[数据服务消费与数据应用规范](../spec/addp数据服务消费与数据应用规范.md)。本页维护延期能力、固定证据及待验范围。

## 一、延期能力

- 服务与数据：Graph、Tile、Registered Service 适配，多服务 JOIN，自由 SQL 和计算字段语言。
- 应用与后台：多页面、定时刷新、订阅、告警、邮件报表、多页拼接、异步文件生成与无界导出。基于 Workbench 原生 Data Application 的 AI 创建和外部 AI 工作区设计见[外部 AI 应用工作区与回流协议](Workbench外部AI应用工作区与回流协议.md)。任意代码运行时、缓存、物化和 OLAP 沿现有 Owner 路线另行设计。
- Map 按组件选底图仍待实现。计划中省略 `base_map_profile_id` 沿当前平台默认，显式值只能引用已批准 profile，失效显式报错，禁止自动改绑。配置只保存引用，不保存 URL、Key 或颜色。当前严格拒绝该字段。[Map 配置与拒绝边界](../spec/Workbench渲染与交互.md#84-map-renderer-config)

延期项不通过隐藏路由、占位表、禁用字段或前端硬编码预留。

## 二、验收与证据边界

### 2.1 标准入口

按实际 Owner 运行[正式验证门禁](../spec/addp数据服务消费与数据应用规范.md#十二验证入口与维护)。MySQL 服务消费使用已登记的 `make test-online ONLINE_SUITE=workbench-service-consumption`，按[专用场景](../spec/testing/scenarios/授权与共享.md#workbench-service-consumption)核准入、隔离与清理。

### 2.2 已留存的验收结论

下表归并截至 2026-09-18 的原证据，每项只覆盖原环境和路径。

| 证据 | 实际范围与限制 |
| --- | --- |
| 模块门禁 | Backend、Frontend、构建、Swagger、平台登记与 PostgreSQL T2 曾完整通过。 |
| 浏览器应用与展示 | 草稿、不可变发布、顶层运行、参数／选择、分页、有限导出、四类 renderer 与专题图均有证据。字段／值名称、状态、保存重载和发布首查已验，向导与预览无持久副作用，领域字段与样例值留在应用 Snapshot。 |
| Catalog／Asset／Portal | 真实浏览器核收录、发布、申请、审批、履约、打开和撤销。同一非所有者完成应用授权前后及撤销后的访问验证，证据为人工记录。 |
| Business MySQL | 本地真实 SQL JOIN、精确 ReadSet／直接列 OutputLineage、SDK、Table／Chart、CSV 与显式契约修订。专用 T4 待验。 |
| 受控下钻 | 真实浏览器核全期／非整月、汇总到去重明细、分页对账、零结果和不可变 Revision。Go、Service PostgreSQL、Swagger 分项通过。完整 Service 门禁因工具下载 DNS 失败中止。 |
| 异步与恢复 | 隔离夹具核参数、Descriptor、路由、编辑、删除、向导、导出的迟到响应以及同页恢复。浏览器复核正常主路，逐项停服尚未实演。 |
| 外部消费 | Python SDK 离线／发布门禁、普通表／空间表 cursor、指纹冻结和多服务真实只读消费已有证据。Power Query 宿主与外部 Client 生命周期另验。 |

独立的 `compose-public-origin` Hosted 证据已归档。固定源码 `9ba075bc639f4ea1b6846d196095dc8f78b1c17d` 的 Run `42364857027`／Job `128380666232` 覆盖密码／TOTP／显式租户、HttpOnly Refresh 轮换、Chromium 重启恢复、Workbench 已发布 Revision 1 的 `person-a` 过滤、Portal 实际卡片和退出清理。范围限隔离 Compose 与当轮已发布夹具，公开 HTTPS 证书／反代和 MySQL 服务消费另验。[目录与公开入口历史证据](../spec/testing/evidence/数据保护与执行血缘历史证据.md#目录与公开入口)

### 2.3 Online T4 与非所有者授权边界

- **MySQL 专项。** 已有 Makefile／workflow、Host Gate、隔离 MySQL 和 Chromium 登记。覆盖未发布草稿、Table／Chart、无空间时禁用 Map、参数筛选、CSV、契约漂移阻断与 API 消费方。值名称另核保存回显、维度名称、展示、CSV 原值和选择联动原值，缺断言则报告失败。不可变发布与指标名称分别沿已登记的 Workbench 和 Model 门禁。历史未取得本专项通过。复验使用专用部署，须有 readiness、summary、Online／浏览器报告、Service 执行审计、应用日志及 `cleanup=passed`／`residual_resources=0`，各资源按本轮 ID 清理。
- **非所有者。** 同一已发布应用、同一 Tenant User 必须完成「无 Grant 403 → Asset 履约后得到当前 Revision → 撤销后 403」。Workbench 判运行准入，Asset 负责申请到撤销，Catalog 负责目录解析，实际查询由 Service 重核。HTTP／PostgreSQL 验持久序列，Frontend 验受限页和回跳，真实跨账号 T4 另取证。
- **非所有者 T4 夹具。** 如纳入 T4，由统一 Online Fixture 在专用 Tenant 预置长期非业务 Owner、消费 User、已发布应用、CatalogEntry 和 application Asset。每轮先确认无 Grant，只新建可撤销申请／授权，结束撤销并再验 403。复用同一已发布夹具。清理禁止强删 Revision、CatalogEntry 或迁移记录，长期业务示例不作测试资源。

### 2.4 长期示例保留边界

下列身份长期保留，清理时不得删除或下线。历史 Revision、参数和行数只作原验收事实。

| 应用 | Data Application ID |
| --- | --- |
| `workbench-p4-demo` | `1714dcf7-f34e-4996-a8dc-3b88998ebe55` |
| `workbench-parameter-linkage-demo` | `d6c30859-15c8-4b88-964b-f2dd315fb923` |
| Outdoor 双服务分析应用 | `18c7223c-b5c0-4c25-ba28-648e85f44537` |
| Business MySQL 电商订单分析 | `c847d823-3314-42a2-b2a7-d5139fc68283` |
| `farmland-spatial-consumption` | `c4c0aa6e-70b1-49e8-8ade-8db92f5c6e33` |

## 三、后续推进边界

1. 补齐 MySQL `workbench-service-consumption` 专用 T4，并保持本机、人工跨账号和确定性 runner 的原证据等级。
2. 在 Windows／Power BI Desktop 验证下节 Connector。Service owner Resource Grant／Policy 仍为外部前置项，接入沿统一授权体系。
3. 实际数据超过有界 GeoJSON 后，先定义 Tile／OGC Features 消费契约。确认成功打开次数、独立访问用户及 Revision 分布的产品价值后，再设计 Owner 运行准入事实。跨模块统计、埋点、多页面、mobile、轮播、通用动作和后台任务暂缓。

契约变更先修订正式规范。执行、认证与数据访问继续沿既有唯一入口。

## 四、Power Query Connector 待实施设计

首版载体为 Windows Power BI Desktop Import。Service owner 在 `service/connectors/power-query/` 维护唯一适配器、测试、构建及安装，与 Service Backend 和 Workbench 分离。取得真实宿主证据前，OAuth、Service API 和正式接入指南维持现状。

### 4.1 用户入口与身份

拟定 `ADDPService.Contents(base_url, client_id)`，使用公开 Gateway 根地址和当前 Tenant 独立注册的 Public Client。生产使用 HTTPS，凭据作用域为 `base_url + client_id`，固定 `scope=addp.api`。Power Query 宿主的标准 HTTPS callback 须原样登记。凭据只来自当前 OAuth 登录，入口不接收 Client Secret、API Key、用户名密码或内置 Client ID。[外部 BI 契约](../spec/Workbench组件与应用模型.md#59-外部-bi-消费服务契约) · [外部 OAuth Client](../spec/addp%20OAuth授权规范.md#21-租户管理的外部-oauth-client)

| OAuth 回调 | Connector 待验证行为 |
| --- | --- |
| `StartLogin` | 用 Advanced Signature 支持 Refresh／Logout 获取 Data Source Path。沿既有 PKCE S256 请求，仅把 `request_id` 放入 Console URL。verifier、ID、一次性 secret、Client 和 callback 留在内存 Context。 |
| `FinishLogin` | 单一 callback `state` 须等于 System 的 `request_id`，以单一 code、原 callback 与 verifier 兑换。宿主传入 state 是否还有等值限制，须用真实 Power BI Desktop 核验。 |
| `Refresh`／`Logout` | 保存每次轮换后的 Refresh Token。Logout 走 `/api/v1/system/oauth/revoke`。宿主允许取消时用 `request_secret` 取消 pending 请求，否则等五分钟失效。 |
| 权限变化 | Client 停用、权限撤销或 Token Family 撤销时旧连接失败。Client 恢复后重新授权。 |

现行 System 请求、回调和单次兑换见 [Authorization Code + PKCE](../spec/addp%20OAuth授权规范.md#五authorization-code--pkce)。在宿主行为得到证实前，保留唯一 `request_id` state 契约。

### 4.2 服务发现、Schema 与刷新

1. 以 `page/page_size` 枚举 Consumer Catalog，读取各 Descriptor，以 `service_type + service_id + contract_fingerprint` 为 Navigation Key，标题取 Descriptor。权限失效、下线或指纹变化时旧 Key 显式失败，须重新选择。
2. 每次读前重取 Descriptor，核 `schema_version`、ServiceReference、指纹、method、相对 path 与输入输出类型。首版只用 `format=json`、`X-ADDP-Query-Intent: query`，每页按 `page.max_limit`，以不透明 `page.next_cursor` 续读至 `has_more=false`。不使用 offset。
3. `default_selection` 给默认列，`output_contract.fields` 锁定列序、nullable 和类型。普通标量按 Power Query 映射，无精度／标度证明的 decimal，以及 bytes／mixed／json／array／geometry 首版按文本。
4. Navigator 首版仅直接加载必填命名参数均有默认值或无必填命名参数的服务。保留显式 `parameters record` 查询适配，后续再设计稳定交互。仅 Import，DirectQuery／Query Folding 延期。折叠需单独定义可证明的下推子集。

### 4.3 验收门禁

| 核对项 | 真实完成判据 |
| --- | --- |
| 制品与接入 | GitHub 托管 Windows 构建唯一 `.mez`、通过 SDK query tests，Makefile／workflow／依赖固定／校验同批交付。Power BI Desktop 以独立 Tenant Client 实操登录、上下文、同意与 Navigator。 |
| 读取与刷新 | 至少一个普通表、一个空间表，并验证两个不同来源的 Query Service，核 Catalog、Descriptor、动态 Schema、多页 cursor、空结果和 nullable。空间列按文本。 |
| 认证与权限 | 核 Access Token 过期后的轮换、并发或旧 Refresh Token 拒绝、Logout、Client 停用。撤销 `service.data_read.execute` 后刷新报权限错误，恢复后由当前用户显式刷新。 |
| 契约变化与取证 | 改服务契约后旧指纹失败，重新选择才建立新查询。`.mez`、日志、快照与文档排除 Token、Code、verifier、request secret、筛选值和返回数据。 |

全部通过后发布正式接入指南。

## 五、维护方式

完成项回写正式规范并移出待办。本页按原场景更新最终证据与缺口。
