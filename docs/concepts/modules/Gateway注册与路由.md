# ADDP Gateway 注册与路由

本文只保留 Gateway、System 注册表和业务路由的稳定契约。部署与端口见[部署环境与密钥](../../spec/configuration/部署环境与密钥.md)和[端口分配](../../spec/addp端口分配.md)，完整 Gateway 架构见[gateway 架构说明](../../../gateway/docs/gateway架构说明.md)。

## 一、注册事实

部署先发布 `module_definitions`，模块实例再以 `module_name + instance_id` 注册到 `module_runtime_instances`，路由拓扑使用 `module_registry_state.revision`。定义保存稳定模块名、路由前缀、管理员 `enabled` 和配置入口声明。业务模块定义用正整数 `version` 做 CAS；System 与 Gateway 的 enabled 固定为 true，路由前缀和入口由模块发布身份维护，管理员不能手工改。

Backend、Worker、Scheduler、Gateway Ingress 使用不同 `role`。只有 Backend 具备业务路由端点。每个进程使用新的 instance_id，复用同一进程恢复原 ID；运行环境主机名与部署注入的宿主节点名分开保存，不能从 URL、DNS 或 ID 猜物理节点。

## 二、租约、健康与注册状态

模块完成必需 Infra 初始化并监听后才注册。心跳每 10 秒续租，成功续租只更新运行实例事实；租约过期标记 `down/lease_expired`，不删除持久定义或历史。正常注销记录 `graceful`，异常退出由租约收敛。注册、心跳、注销失败使用稳定错误码并保留受限结构化诊断，不记录 Token 或原始响应。

Alive、Ready、Registered、Routable 是四个独立状态：

| 状态 | 判断 |
| --- | --- |
| Alive | HTTP 进程已监听，可处理 `/health/live`。 |
| Ready | Backend 自身必需检查通过，可处理业务请求。 |
| Registered | System 为当前 module／instance 建立有效租约。 |
| Routable | System 快照中 enabled、backend、up 且租约有效，并已被 Gateway 应用。 |

`/health/live` 只检查本地进程，`/health/ready` 返回受限 checks 和构建身份。旧 `/health` 不保留别名；未 Ready 的直连业务请求返回 `503 module_not_ready`。Gateway 不逐请求探测 Ready，Worker/Scheduler 未注册或 recovering 时不能领取新任务。

## 三、Gateway 发现和路由

Gateway 使用独立 Platform Service Access Token 直连 `SYSTEM_URL`，启动以 revision=0 获取完整快照，之后用 revision 长轮询。默认 10 秒超时返回新鲜完整快照，Gateway 原子替换；watch 失败保留最近一次已应用快照。

- `/api/v1/system/*` 永远经 `SYSTEM_URL` 引导代理，不依赖 System 自注册租约，也不作为业务模块 fallback。
- 业务请求只从同一快照选择 `enabled + role=backend + status=up + lease valid` 的 Backend，按请求轮询。
- 没有有效 Backend 时返回 503，不转发到未受租约管理的地址。选中 Backend 后的请求失败不在 Gateway 隐式重放。
- Gateway 只维护路由事实，不代替 Owner 的认证、授权、Ready 或公开 HTTPS 验收。

典型入口为 `/api/v1/{manager,meta,catalog,workbench,security,transfer,orchestrator,develop,service,monitor}/*`，完整清单以 Gateway 架构和 System 注册表为准。

## 四、管理面与查询

`platform.module.read` 允许查看模块定义和实例投影，`platform.module.update` 仅可更新业务模块 enabled。模块页展示当前租约投影和离线观测，不携带全部历史实例。实例历史由 `GET /api/v1/system/platform/module-instances` 分页查询，按现行 canonical URL 规则筛选；UP/DOWN 是租约事实，不等于 Ready 实测或公开入口可达。

注册表不接受管理界面创建定义、删除实例、手改 status 或延长租约。运行事实由注册、心跳、注销和租约到期推进，审计事实由 `audit_logs` 保存。

## 五、端口、地址与验收

首选端口和容器内部端口见端口规范，本地实际端口以标准启动输出和 `.dev-state/ports.env` 为准。根 Compose 通过 Nginx 发布统一入口，单模块部署的映射由部署显式指定。`ADDP_PUBLIC_ORIGIN` 只声明公开 HTTPS／反向代理地址，生成地址不代表真实可达。

路由租约、后端直连、公开 HTTPS、协议转发、身份认证和业务就绪分别验收。注册成功不能证明公开入口可用，失败、取消、跳过和未执行必须分开记录。

## 兼容旧链接
历史章节已归并到现行主题，以下锚点用于旧链接定位。
<a id="addp-gateway注册与路由"></a><a id="gateway-路由机制"></a><a id="模块注册与路由发现流程"></a><a id="核心机制说明"></a><a id="存活就绪注册与可路由契约"></a><a id="路由请求流程"></a><a id="路由规则"></a><a id="配置环境变量"></a><a id="关键文件位置"></a>
