# ADDP 数据服务体系图

[返回文档总入口](../README.md) · [返回 Service 核心架构](../service/docs/README.md) · [返回数据服务消费规范](../spec/addp数据服务消费与数据应用规范.md)

本文给出控制面、发布快照和公开协议入口的稳定分工。API 路径、认证、缓存、瓦片和 Features 的详细契约只在 Service 正式规范维护。

## 1. 控制面与数据面

System/IAM 提供身份、Tenant、Permission、实例和公开入口。Service 负责注册服务、查询服务、瓦片服务、代理、健康和元数据刷新。Meta 提供来源/图层事实，Manager/Workbench 消费已发布快照。Gateway/Nginx 只负责统一路由和 HTTPS 反向代理，不自行推断服务能力。

管理面使用 User Access Token，公开协议入口必须在服务状态、图层启用、服务权限和代理转发均满足后才能消费。生成地址、持久端点字段和实际可达 HTTPS 地址是不同事实，Host、origin、认证和 CORS 需分别验收。

## 2. 查询服务

查询服务由发布者冻结来源、字段投影、参数计划、依赖快照和消费契约版本。来源可为表、SQL 或 analytical 计划，来源互斥，执行绑定必须显式。管理版本、消费契约版本和依赖摘要分开维护，显式更新才产生新发布。

统一查询内核使用稳定排序键、cursor/keyset 分页、ReadSet/OutputLineage 和安全 DTO。`OGC API Features` 集合发现与 REST Query 端点沿 Service 协议测试专题，集合发现成功不等于外部链接、根 Nginx 或浏览器入口已可达。WFS/WMS 等未挂载路由保持未实现状态。

## 3. 注册服务

注册服务保存原始端点、服务类型、认证配置、图层快照、CRS/BBox/TileMatrixSet 解析值、健康结果和状态。创建、异步刷新、健康检查和自动恢复均为分阶段操作，元数据刷新允许部分失败但必须保留失败项和旧快照。解析值不等于已验证地图能力。

Basic、Bearer、API Key 凭据只做请求装配，实际保护、上游认证、CORS 和公开代理授权需独立验收。凭据不得出现在 DTO、日志或链接。

## 4. 瓦片服务

瓦片来源分业务 PMTiles 发布快照与平台动态缓存。PMTiles 的范围、层级、协议声明和实际数据覆盖分别取证。动态缓存未按 TTL 判定过期时不声称完整新鲜度，静态 PMTiles 的 HIT 只证明读取入口。

WMTS/OGC Tiles 元数据、MVT、公开 HTTPS、origin、Host 和代理路径是分层事实。根 Nginx 尚未转发的协议路径不能写成统一入口已接通，直连 Service、Console/开发代理和公开入口分别验收。

## 5. 权限、运行与验收

管理 API、公开协议、浏览器预览、上游代理和 Service 前端使用共享 AuthSession/身份边界。健康成功、服务 active、图层 enabled、集合发现和页面预览不能互相补推。请求体完整转发、响应流式完整性、中断失败、SSRF/白名单和审计范围沿专题验证。

最低证据包括固定版本、真实服务/图层、端点来源、身份认证、代理路径、公开 HTTPS、代表性协议响应、清理和未覆盖项。未执行的 Hosted、证书链、根 Nginx 协议转发、WFS 路由和复杂上游认证保持未覆盖。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="ogc-api-features-端点"></a>
<a id="ogc-tiles-api-端点"></a>
<a id="rest-query-api-请求"></a>
<a id="三大服务系统对比"></a>
<a id="安全边界"></a>
<a id="平台控制面与已发布服务数据面"></a>
<a id="支持注册的服务类型"></a>
<a id="支持的协议"></a>
<a id="支持的协议与端点"></a>
<a id="数据服务概述"></a>
<a id="服务消费入口"></a>
<a id="服务目录"></a>
<a id="权限控制"></a>
<a id="查询服务"></a>
<a id="查询服务依赖快照"></a>
<a id="查询服务发布契约"></a>
<a id="查询服务管理-api"></a>
<a id="注册服务"></a>
<a id="注册服务架构"></a>
<a id="注册服务管理-api"></a>
<a id="瓦片服务"></a>
<a id="瓦片服务架构"></a>
<a id="瓦片服务管理-api"></a>
<a id="目录"></a>
<a id="相关文档"></a>
<a id="管理端需-user-access-token"></a>
<a id="自动化任务"></a>
<a id="认证配置"></a>
<a id="配置模式"></a>
