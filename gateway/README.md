# ADDP Gateway

Gateway 提供统一入口、System 注册表驱动的模块代理，以及 API Consumer 数据面认证、限流和访问日志。业务资源的最终授权由目标 owner 模块完成。

## 路由

| 路由 | 用途 | 认证 |
| --- | --- | --- |
| `/api/v1/:module/*` | 控制面与 owner 管理 API | Bearer；拒绝 `X-API-Key` |
| `/api/query/:serviceName/query` | Query Service 数据面 | 公开、Bearer 或 API Consumer Credential |
| `/api/gquery/:serviceName` | 已发布图查询 | 由 Service 判断 |
| `/ogc/features/*` | OGC API Features | 由 Service 判断 |
| `/wms/{serviceName}` | 已发布地图 WMS | 发布人的第一方会话及当前来源读权 |
| `/ogc/tiles/*`、`/wmts/*`、`/tiles/*` | 已发布瓦片 | 发布人的第一方会话 |
| `/api/service/registered/proxy/:id/*path` | 注册服务代理 | 登记人的第一方会话 |

查询、图查询、OGC Features、瓦片和注册服务代理统一走独立服务调用入口（默认 8046）。平台入口仅提供模块 API 与平台路由。详见[路由平面](docs/gateway架构说明.md#2-路由平面)。

API Consumer Credential 使用 `X-API-Key: addp_api_*`。它不是 User、Service Principal、Tenant Service Account 或 OAuth Client，不能访问 `/api/v1/*`。

## 开发

从仓库根目录执行 `make test-module MODULE=gateway`；验证分层及边界见[运维手册](docs/gateway运维手册.md#回归验证)。

仓库内启动和重启必须遵循根 `AGENTS.md`：

```bash
bash scripts/dev/start.sh
./scripts/dev/restart.sh -gateway
```

详细设计见 [Gateway 架构说明](docs/gateway架构说明.md)，排障见 [Gateway 运维手册](docs/gateway运维手册.md)。
