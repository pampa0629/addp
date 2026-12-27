# Gateway 架构说明

## 1. 定位

Gateway 是统一入口和路由边界，不是业务资源授权 owner。它负责：

1. 通过 System 模块注册表动态发现 Backend 实例并透明代理；
2. 暴露正式的数据面协议入口；
3. 对 API Consumer Credential 做前置认证、限流和访问记录；
4. 显式隔离数据面机器凭据与 `/api/v1/*` 控制面 Bearer API。

## 2. 路由平面

| 平面 | 路由 | 认证 | 最终授权 owner |
| --- | --- | --- | --- |
| 控制面 | `/api/v1/:module/*` | 各 owner 声明的 Bearer Credential | 目标模块 |
| Query 数据面 | `/api/query/:serviceName/query` | 公开、User Bearer 或 `X-API-Key: addp_api_*` | Service |
| 图查询 | `/api/gquery/:serviceName` | 由 Service 判断 | Service |
| OGC Features | `/ogc/features/*` | 由 Service 判断 | Service |
| 地图 WMS | `/wms/{serviceName}` | 第一方 User Bearer 或 `X-API-Key: addp_api_*`，由 Service 检查调用权和原发布人当前来源读权 | Service |
| 瓦片 | `/wmts/*`、`/tiles/*`、`/ogc/tiles/*` | 发布人第一方会话 | Service |
| 注册服务代理 | `/api/service/registered/proxy/:id/*path` | 登记人第一方会话 | Service |

平台监听（默认 8000）承载模块管理 API。服务调用监听（默认 8046）承载以上五类消费协议。两个监听分别注册路由，跨入口请求返回 404。Compose 根 Nginx 按端口分别转发；部署可为两个入口指定不同 HTTPS 域名。Service 根据 `ADDP_PUBLISHED_SERVICE_ORIGIN` 生成消费地址，管理、目录和登录继续使用平台地址。注册服务保存的上游地址仅由代理访问，调用者的 ADDP 凭据不转发给上游。

API Consumer Credential 用于 Query 和地图 WMS 数据面。任何 `/api/v1/*` 请求只要携带 `X-API-Key` 就返回 `api_consumer_control_plane_denied`，不得把机器消费凭据解释为 Principal 或 AuthContext。

## 3. API Consumer 认证与授权

```text
External Consumer
  -> Gateway: X-API-Key
  -> System Runtime: credential hash validation
  -> Gateway: per-consumer rate limit and access log
  -> Service: repeat credential validation
  -> Service: tenant equality + exact (service_type, service_id) grant
  -> Query executor or WMS renderer
```

System 的验证投影包含 Consumer ID、Tenant ID、速率限制、状态和精确 Service Grants。Gateway 不根据名称或 URL 推导授权，也不把 Tenant Header 作为事实来源。

Service 的二次验证和精确 Grant 检查是最终授权点，因此绕过 Gateway 直连 Service 也不能越权。API Consumer 即使被授予公开服务，携带凭据时仍必须通过该 Grant。

## 4. 缓存与撤销

- Gateway 仅缓存有效投影 30 秒；无效结果不缓存。
- 不使用 Redis 保存凭据验证正缓存。
- Redis 只保存按 `ratelimit:api-consumer:{consumer_id}` 计算的分钟限流状态。
- Service 当前逐请求向 System 验证，确保 owner 授权不依赖 Gateway 缓存。
- Credential 撤销或来源、到期策略更新后，Service 的逐请求复核立即按新状态裁决。Gateway 的短期正缓存只影响前置认证和限流，不构成最终授权旁路。
- 消费身份只记录 `api_consumer_id` 和不可用于认证的凭据短前缀；认证材料与请求体的日志边界见[认证规范](../../docs/spec/addp登录认证的统一要求.md#24-认证凭据日志边界)。

Query 和 WMS 的 API Consumer 请求共用 Consumer ID 分钟配额。计数原子递增，首次请求设置 60 秒过期；Redis 命令失败返回 503 和稳定 `rate_limit_unavailable`，不得转发下游或回退内存。超限返回 429 及 `error/limit/window`，并使用现有 `X-RateLimit-*` 响应头。

## 5. 模块发现

System 是模块注册表权威。Gateway 使用自身 Platform Service Access Token 读取快照和 revision watch，只代理满足 `enabled + backend + up + lease valid` 的业务模块实例。同一业务模块的多个有效 Backend 参与请求级轮询，失败请求不做隐式重放。System 是引导控制面，其自注册实例供观测和配置入口声明；Gateway 在监听建立后通过部署提供的 `SYSTEM_URL` 直连 System，以不可路由的 `ingress` 角色注册自身并续租。容器部署用 `SERVICE_HOST=gateway` 提供可定位的实例地址，本地开发使用监听所在主机的地址。Gateway Ingress 不进入业务路由池、动态入口或可路由模块计数，System 与 Gateway 的 `enabled` 固定为 true。

对无请求体、无协议升级的 `GET /api/v1/catalog/entries`，若同一模块还有其他有效地址，Gateway 在发送 HTTP 请求前为选中的端点新建 TCP 连接。每次建连最多 1 秒，并遵守客户端取消。首次 TCP 建连失败时，重新读取当前路由池，排除原地址，最多再选一个有效端点。建连成功后只向该端点发送一次请求。业务处理、响应读取、HTTP 错误和已经发送的写请求均不触发端点切换。单地址和其他接口沿用原代理连接池。这项保证覆盖节点在请求开始前失联的情形，已建立连接上的在途请求仍可能失败。

Gateway 使用公共 `/health/live` 与 `/health/ready`；就绪检查包含 `system_registry_snapshot` 与启动注入客户端的 `redis`，要求成功应用过完整快照且 Redis 有界 Ping 成功。后续 watch 失败不清除已有快照，代理仍逐请求检查 Backend 租约；Redis 运行中故障时 Ready 503、live 200，既有就绪中间件暂时拒绝全部业务，保留快照和进程；恢复同一端点连通后恢复 Ready，真实限流仍检查命令结果。因此 Ready 不等于所有模块可路由或所有依赖健康。

Gateway 为每次路由 watch 单独限定请求时间。已有端点时，服务端长轮询最多占用最近有效端点剩余租约的一半，另外预留 2 秒传输时间。失联后沿用原 watch 退避重新连接，使一个无响应的连接不会耗尽完整的 30 秒端点有效期。转发仍逐请求遵守原始绝对截止时间。

Gateway 在替换路由池之前比较快照 revision。早于本进程已应用 revision 的响应会被拒绝，并进入既有 watch 错误退避。同一 revision 可携带新的租约截止时间，重放原响应仍按其中的绝对截止时间选路。数据库从较早备份恢复时，需要随恢复流程重新引导 Gateway，或等权威 revision 追平；普通 System 进程重启沿用数据库中的 revision。

[第三阶段 Catalog 服务发现契约](../../docs/spec/api/健康与平台控制面.md#第三阶段-catalog-服务发现契约)适用于按部署配置启用的 Kubernetes 试点。Gateway 仍只读 System 快照，对 Catalog 逐请求检查其中的端点截止时间。已应用的摘除立即生效，链路中断则最迟在截止时刻停止选用。本地和 Compose 继续执行上述 System 实例租约规则。

## 6. 数据库

`gateway.api_access_logs` 保存 API Consumer 的消费访问记录，用于请求性能及限流排查；它与 [Nginx 请求记录](../../nginx/README.md#2-日志查看)、[模块服务正文日志](../../docs/spec/addp模块服务运行日志规范.md)使用不同来源，也不替代 System 操作审计。

当前在 `POST /api/query/:serviceName/query` 和 `GET /wms/:serviceName` 挂载访问日志中间件，顺序为消费凭据认证 → 访问日志 → 限流 → Service 代理。限流键为 API Consumer、服务类型和服务名称，两个服务不会共用窗口。仅当存在已验证的消费方上下文和可用数据库句柄时构建记录，因此 Gateway 限流拒绝或下游失败仍可形成记录；前置认证拒绝、匿名、User Bearer、控制面及其他协议请求不在该表覆盖范围内。

`gateway.api_access_logs` 在第一阶段同时作为外部应用使用事件的最小落点。`service_type`、`service_id`、`service_name`、`request_id`、`response_status`、`success`、`rate_limited` 和 `response_time_ms` 支持按具体服务统计调用次数和结果。Service 只在 API Key 请求解析到服务后通过内部响应头绑定 `service_id`，Gateway 返回响应前移除该头。请求正文不落库，敏感查询参数脱敏。该表仍不覆盖匿名、第一方、模块间调用，也不是收费账单或完整审计证明。

记录字段及解释边界：

- `api_consumer_id` 表达稳定消费方，`api_credential_prefix` 只保存不可认证的短前缀；不采集请求体、认证 Header 或 Cookie。`request_params` 只保存 Query 参数，按参数名匹配敏感字段后以 `[REDACTED]` 替换值，不能据此宣称任意参数内容已完成脱敏。
- `request_method`、`request_path` 记录方法和不含 Query 的路径。`service_name` 取 `/api` 后首段，Query 请求会记为 `query`；定位实际服务须核对 `request_path`，不能将该字段当作精确服务标识。
- `response_status` 记录中间件捕获的响应状态；`rate_limited` 仅由该状态是否为 429 推导，不能区分 Gateway 限流与下游 429。`cache_hit` 只读取请求上下文标记，不代表结果缓存已经接通。
- `response_time_ms` 从进入日志中间件计至下游处理返回，不含此前的消费凭据认证，也不代表客户端端到端耗时；`accessed_at` 为下游返回后构建记录的时刻。

部署时由根发布入口准备访问日志库。普通启动只读核验版本，数据库连接或版本核验失败时禁用该记录路径；下游处理返回后异步写入，单次写入超时为 5 秒，失败只记运行日志，不改变请求响应。HTTP 响应成功不代表已落库，缺少记录也不证明请求未发生；该表不能作为全入口访问计量或完整审计证据。

MySQL 8 接入保留同一访问记录内容、敏感参数处理和清理规则。Gateway 维护自身 `api_access_logs` 的 DDL，使用部署绑定的物理 database、InnoDB 和原生 JSON，迁移版本由 Common 协调。对应实库门禁覆盖重复初始化、HTTP 消费请求写入和旧记录清理。根发布命令通过平台部署账号运行 `gateway prepare-database`。PG 和 MySQL 使用同一入口。Gateway 使用平台运行连接核验版本，沿用本节的日志不可用处理。

## 7. 安全不变量

- 禁止在通用 `/api/v1` 注册 API Consumer 认证中间件；
- 禁止同时接受 Bearer 与 `X-API-Key`；
- 禁止仅凭 Gateway 投影跳过 owner 最终授权；
- 禁止把 API Consumer 建模为 User、Service Principal、Tenant Service Account 或 OAuth Client；
- 禁止恢复旧 Application + `allowed_services []string` 的粗粒度授权。

## 8. 验证

标准入口与验证范围统一见[运维手册](gateway运维手册.md#回归验证)，不在架构正文复制一组语言命令。

## 私有指标控制入口

Gateway 可在同一进程内启用独立 mTLS 监听，复用既有路由和 owner 授权。部署输入 `GATEWAY_METRICS_CONTROL_LISTEN` 为空时关闭；启用时必须显式提供 IP:端口、`GATEWAY_METRICS_CONTROL_SERVER_NAME` 和仓库外绝对目录 `GATEWAY_METRICS_CONTROL_TLS_DIR`。目录提供 `server.crt/server.key/client-ca.crt`，客户端 CA 仅签发 Prometheus 控制面身份。服务器证书必须覆盖配置的名称。平台不签发部署证书。

本机使用回环监听，Prometheus 使用证书覆盖的 Docker Desktop 宿主名称。Kubernetes 使用 Pod 可达监听、内部 Service DNS 和 Secret 目录挂载，并由部署配置 NetworkPolicy；目录读取支持 Secret 的符号链接投影。部署负责阻止公网访问，不根据运行环境猜测地址或自动寻找端口。

入口仅接受 Token POST 和指标发现 GET 两条规范路径，拒绝查询参数、编码路径和其他路由，保留 Authorization。请求体上限 8 KiB、头部读取与请求处理预算 5 秒，TLS 最低 1.2，必须验证客户端证书。复用现有控制面 API Consumer 拒绝规则和 System/Monitor 授权，不创建新业务 API。专用监听不提供健康路由，不记录认证材料。配置或监听失败报告封闭诊断码，业务 HTTP 生命周期继续；证书变更由标准进程重启生效。

专用 mTLS 限制此入口的调用方，现有 HTTP 路由继续遵循原 owner 认证。Prometheus 通过独立 `ADDP_METRICS_CONTROL_MTLS_ENABLED=true` 选择控制面客户端证书，部署目录增加 `control-client.crt/control-client.key`，原独立 metrics-control 代理部署与选择键已删除。T2 协议夹具运行同一 Gateway 监听实现，Online 与本地产品验收直接使用真实 Gateway。已有部署切换时先核验旧容器归属并停止，验收后删除残留容器。

验证由 `make test-module MODULE=gateway` 自动发现 Go 测试，配置由 `make test-monitor-metrics-config` 验证；这两个既有入口及平台 CI 路径发现覆盖本次变化。真实切换由用户操作并核对来源身份、实例轮换、新鲜采样和旧容器退出。
