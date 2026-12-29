# 一张图 Tile 服务资产申请闭环实施方案

**状态：待评审实施方案。** 本文只收口二维 Tile 服务从 Portal 申请到一张图加载所需的最小跨模块契约。它沿用现有 Asset 申请、Service Consumer Descriptor 和 `service.data_read.execute` 语义，不把服务地址、凭据或管理 DTO 复制到 Portal 或一张图。

## 1. 当前事实

目前已经具备以下能力：

- Service 已提供 Tile Consumer Catalog 和 `addp.service_consumer/v1` Tile Descriptor。
- OneMap 已独立接入 Console，能读取当前用户已授权的 Tile 服务摘要和 Descriptor。
- Portal 已提供资产发现、详情、申请、我的申请和一张图入口。
- Asset 已具备服务 Query offering、申请、审批、期限、履约和撤销的首期 Provider 路径。
- Service 的 Asset grant endpoint 当前只支持 `query_service`。
- Tile Consumer Catalog 当前只投影 Service 已判定可消费的服务，不能表达 Portal 申请中的服务。
- OneMap 当前只展示消费摘要，不请求瓦片字节，也没有正式 renderer。

因此，直接把 Tile Descriptor 中的协议入口交给 OneMap 会绕过 Asset 申请和 Service 最终判权，当前不应这样接入。

## 2. 首期闭环范围

首期只接入 ADDP 自己发布的二维 Tile 服务，支持已经具备 `xyz` 或 `ogc_tiles` 消费描述的服务。首期不包含 WMTS 动态能力协商、OGC API Features、三维场景和空间分析服务。

目标链路如下：

```text
Portal 服务资产发现
  -> 查看 Tile 服务资产详情
  -> 提交 Asset 申请
  -> Asset 审批并创建 Service Tile grant
  -> Service runtime 按当前 User Bearer 和 grant 判权
  -> Service Consumer Catalog 返回 authorized Tile 摘要
  -> OneMap 读取 Descriptor
  -> OneMap 通过受控 renderer 加载图层
```

## 3. 模块职责

| 模块 | 负责内容 | 不负责内容 |
| --- | --- | --- |
| Portal | 服务资产发现、详情、申请、申请状态、进入一张图 | 不保存 Tile URL、凭据或审批事实 |
| Asset | 服务资产身份、申请、审批、期限、履约状态、撤销记录 | 不复制 Tile 配置，不直接写 Service 授权表 |
| Service | Tile Descriptor、Tile grant、运行时判权、协议端点 | 不办理 Asset 申请，不读取 Portal 页面状态 |
| OneMap | 图层会话、二维 renderer、加载和展示已授权服务 | 不复制 Asset 申请或审批，不自行推导授权 |

## 4. Asset 服务 offering 扩展

现有 `asset_offerings` 已保存 Provider、资源类型、资源身份、资源版本和契约指纹。首期扩展只新增一种合法 offering：

| 字段 | 值 |
| --- | --- |
| `offering_key` | `tile` |
| `provider_module` | `service` |
| `resource_type` | `tile_service` |
| `resource_identity` | Service Tile ID 的规范十进制字符串 |
| `resource_version` | Tile Consumer Descriptor 的服务版本 |
| `contract_fingerprint` | Tile Descriptor 的契约指纹 |
| `status` | `active` |

同一 Asset 首期只允许一个 Tile offering。Query offering 和 Tile offering 不混用，OGC Features 和三维场景以后分别定义独立 offering。

Asset 发布校验必须通过 Service Provider 适配器确认以下事实：

1. Tile 属于当前租户。
2. Tile 处于可消费状态。
3. 至少存在一个启用图层。
4. 协议属于当前支持的 `xyz` 或 `ogc_tiles`。
5. 保存的资源版本和契约指纹来自当前 Descriptor。

## 5. Service Tile grant

Service 新增与 Query grant 对齐的资源类型化接口：

```text
PUT    /api/v1/service/runtime/resource-grants/tile/{source_identity}
DELETE /api/v1/service/runtime/resource-grants/tile/{source_identity}
```

请求沿用 Query grant 的身份字段：

- `resource_type` 使用 `tile_service`
- `resource_id` 使用 Tile Service ID
- `subject_type` 使用 `tenant_membership`
- `subject_id` 使用租户成员 ID
- `subject_principal_id` 保存用户主体快照
- `permission` 使用 `service.data_read.execute`
- `contract_fingerprint` 必须匹配当前 Tile Descriptor
- `expires_at` 必须是有限未来时间

Service 需要保存独立的 Tile Asset grant 事实，不能覆盖人工维护的服务管理关系。每次 Tile 协议请求都要复核租户、成员、功能权限、grant 未撤销、期限未到、服务仍 active 以及契约指纹仍匹配。

履约响应至少返回：

- Provider grant ID
- Asset authorization source identity
- `effective` 或 `revoked` 状态
- 当前契约指纹
- 当前有效期

超时、服务下架、契约漂移和主体无效必须保持可区分的失败结果，不能把未知结果标记成已生效或已撤销。

## 6. Asset 履约路由

Asset 的 `GrantFulfillmentService` 根据 offering 的 `provider_module + resource_type` 路由：

| 目标 | 履约 Provider | 资源类型 |
| --- | --- | --- |
| Workbench 数据应用 | Workbench | `data_application` |
| Service 查询服务 | Service | `query_service` |
| Service Tile 服务 | Service | `tile_service` |

Tile 路径必须复用当前授权记录、主体快照、期限和履约尝试号。重复履约使用相同 Asset authorization ID 幂等，撤销沿原 grant ID 和原授权编号执行。

## 7. Portal 与 OneMap 投影

Portal 资产详情应展示以下消费摘要：

- 服务类型和协议
- 图层数量和名称
- CRS 和范围
- 当前申请状态
- 已生效授权的有效期
- 打开一张图的受控入口

Portal 不展示内部源定位、引擎、物理路径或凭据。

OneMap 首期继续只消费 Service Consumer Catalog。申请中的服务通过 Portal 申请页办理，OneMap 只显示稳定状态：

| 状态 | OneMap 行为 |
| --- | --- |
| `authorized` | 显示图层并允许 renderer 请求 |
| `request_required` | 显示申请入口并跳转 Portal |
| `request_pending` | 显示等待审批状态，不发起瓦片请求 |
| `expired` | 保留图层配置但停止请求，提示重新申请 |
| `revoked` | 停止请求并清理展示结果 |
| `unavailable` | 显示不可用原因的稳定分类，不泄露内部错误 |

## 8. 二维 renderer 接入顺序

在 Tile grant 和 runtime 判权完成后再接入 renderer。首期顺序建议如下：

1. 先支持 `xyz` 模板，由 Service Descriptor 返回受控的子资源引用和必要的请求头策略。
2. renderer 只接受 Descriptor 生成的结构化资源引用，不拼接内部 URL，不保存凭据。
3. Service 端点继续使用当前 User Bearer，在实际请求处复核 grant。
4. 增加图层显隐、顺序、透明度、范围定位和错误状态。
5. `ogc_tiles` 作为第二个二维协议适配器，不能复用 XYZ 的 URL 拼接逻辑。

WMTS 需要独立的矩阵集和能力描述，三维场景需要新的 `scene_service` offering，不在本切片中混入。

## 9. 验收顺序

### 代码和契约

- Asset 接受并拒绝合法、非法 Tile offering。
- Service Tile grant 校验租户、成员、期限、权限和契约漂移。
- 重复履约返回同一 grant，参数冲突返回冲突。
- 撤销使用原授权编号，网络未知结果保留待核状态。
- Catalog 仅返回当前可执行的 Tile 服务摘要。
- OneMap 对未授权、待审批、失效和撤销状态不发起瓦片请求。

### 运行时

- Portal 能看到服务资产并提交申请。
- 审批后 Asset authorization 进入有效状态。
- Service runtime 能看到当前成员的 Tile grant。
- OneMap 刷新后出现已授权服务。
- renderer 加载一层 XYZ 图层。
- 撤销或到期后刷新，图层停止请求并显示稳定状态。

### 隔离

- 跨租户 Tile ID 返回不可见或不可用。
- 同租户未授权成员不能从目录总数或详情推断服务存在。
- 平台上下文不显示租户 Tile 资产。
- 不返回 SQL、Engine、源路径、凭据或管理 DTO。

## 10. 实施拆分

建议按以下顺序拆分，每个切片保持独立可验证：

1. Service Tile grant 模型、迁移、Handler 和运行时判权。
2. Asset Tile offering 校验和履约路由。
3. Portal 服务资产详情与申请状态摘要。
4. OneMap request 状态投影和 Portal 受控跳转。
5. OneMap XYZ renderer 和图层会话操作。
6. OGC Tiles 适配器和二维协议验收。

第一步和第二步完成后，才能把 Tile 服务真正作为 Asset 申请对象。前端 renderer 需要放在它们之后，避免先形成绕过授权的演示链路。
