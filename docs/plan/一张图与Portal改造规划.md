# ADDP 一张图与 Portal 改造规划

## 1. 规划目的

本规划围绕 Portal 用户侧服务消费能力和独立的一张图模块展开。目标是让用户从 Portal 进入一张图，在一张图中发现可用服务和需要申请的服务，申请完成后将已授权的二维或三维服务加载到地图或场景中使用。

本规划把 Asset、Portal、Service、一张图、Workbench 和 Console 的职责分开，避免把一张图实现成 Portal 内部页面，也避免为一张图复制资产申请、审批或授权事实。

## 2. 已确认的产品边界

### Portal

Portal 是用户侧资产和服务消费入口，负责：

- 已上架资产和服务的发现
- 服务资产详情
- 服务申请
- 申请和授权状态
- 我的申请和授权
- 一张图等独立应用的入口导航

Portal 不负责地图渲染、三维场景、图层组合或空间分析执行。

### 一张图

一张图是独立的空间数据消费与分析模块，负责：

- 二维地图和三维场景
- 服务和图层加载
- 图层显隐、排序、透明度和定位
- 要素查询和属性展示
- 前端交互类地图工具
- 空间分析服务调用和结果展示
- 当前用户的一张图会话

第一期一张图是平台模块，不作为用户申请的 Asset。用户申请的是数据服务或三维场景服务。

### Asset

Asset 负责资产类型、资产目录、上下架、申请、审批、授权履约、撤销和评价。服务资产是用户申请服务的业务对象。

### Service

Service 负责服务发布、消费描述、协议入口、服务版本、调用授权、来源授权和数据保护。Query、Tile、Map 和三维场景服务应分别保留专业执行边界，通过面向消费者的描述统一接入一张图。

### Workbench

Workbench 负责将服务组合成正式数据应用，提供草稿、发布修订、资产衔接和应用运行。需要共享、版本管理或正式上架的专题地图，后续再进入 Workbench Data Application 资产链路。

### Console

Console 负责同源登录、模块导航、模块路由和统一 Browser AuthSession。一张图应作为独立模块接入 Console，不嵌入 Portal 页面。

## 3. 目标模块关系

```mermaid
flowchart TB
    C[Console 同源入口]
    P[Portal\n资产与服务发现、申请、授权状态]
    M[一张图\n二维、三维、图层与空间分析]
    W[Workbench\n数据应用创作与发布]
    A[Asset\n资产、申请、授权履约]
    S[Service\n数据服务、OGC 服务、场景服务]
    Y[System\n用户会话与模块注册]

    C --> P
    C --> M
    C --> W
    P --> A
    P --> Y
    M --> A
    M --> S
    M --> Y
    W --> S
    W --> A
```

一张图可以直接消费 Asset 和 Service 的公共消费者接口。申请动作跳转 Portal 的规范服务详情页，申请业务仍由 Asset/Portal 负责。一张图不依赖 Portal 的私有页面状态或内部组件。

## 4. 当前实现缺口

### Portal 服务目录缺口

Portal 当前路由主要聚合 Asset consumer，已有资产列表、详情、申请、申请状态和我的申请能力。Portal 后端当前没有接入 Service Consumer Catalog client，服务描述和协议能力尚未进入 Portal 的用户侧服务目录。

### Service Consumer Descriptor 缺口

Service 已有 `/api/v1/service/consumer/services` 及服务详情入口，但当前 `ConsumerDescriptor` 以 Query Service 为主，操作、输入和输出契约主要描述结构化查询。Tile、Map、OGC 和三维场景尚未形成一张图所需的统一地图/场景消费描述。

### Service 与 Asset 来源映射缺口

Asset 已有“数据服务”内置类型。Catalog 当前明确同步 Query Service 和 Workbench Data Application。Tile、Map、Registered Service 和三维场景服务到 Catalog/Asset 的来源映射、稳定身份和消费摘要需要补齐。

### 一张图模块缺口

当前仓库没有独立的一张图模块。Console 模块注册、前端入口、后端注册、权限清单、服务发现和地图运行壳均需新增。

### 三维场景契约缺口

Manager 已有 GLB、S3M、COPC 和 3D Tiles 相关预览能力，但这些能力主要服务 Manager 局部预览。Service 已明确三维瓦片不并入二维瓦片服务，需要独立的三维场景服务入口和消费描述。一张图不能直接复活 Manager 未注册的旧 Cesium renderer，需重新定义面向地球场景、多图层和当前用户授权的三维适配器。

## 5. 第一阶段目标

第一阶段只追求完整的二维消费闭环，同时保留三维模式和服务描述扩展点。

```text
Portal
  -> 服务资产发现
  -> 服务详情和申请
  -> 申请状态

一张图
  -> 独立模块入口
  -> 当前用户服务状态
  -> OpenLayers 二维地图
  -> 图层管理
  -> 服务加载
  -> 要素查询和基础量算
```

第一阶段优先接入 ADDP 自己发布的服务。建议先选择 WMS 或 WMTS 作为第一条地图加载链路，再接入 OGC API Features 和 OGC Tiles。WFS 暂不作为第一期依赖，因为当前 ADDP 自身 WFS 发布入口尚未接通。

## 6. 并行工作包

### P0 规划与契约

负责范围：Portal、Asset、Service、一张图和 Console 的正式边界。

交付内容：

- 一张图模块职责
- Portal 服务目录职责
- Asset 服务资产身份
- Service 消费描述边界
- 一张图会话和图层状态
- 二维/三维模式及视角契约
- 撤权、过期、下线和契约变化状态

依赖：无。

### P1 Portal 服务消费改造

负责范围：Portal 面向服务资产的用户体验和聚合能力。

交付内容：

- 服务资产筛选和类型稳定标识
- 服务详情中的协议、图层、范围和能力摘要
- 服务申请和申请状态展示
- 一张图入口
- 从一张图返回 Portal 申请页的受控跳转
- 与 Asset consumer 接口的权限和租户边界核对

约束：Portal 不实现地图渲染，不复制 Service 管理 DTO，不保存凭据。

依赖：服务资产身份和 Service 消费描述。

### P2 Asset 服务资产与来源映射

负责范围：服务资产作为用户申请对象的事实链路。

交付内容：

- Query、Tile、Map、Scene 等服务来源的稳定 Catalog 身份
- Asset `service` 类型的来源校验
- Portal/一张图可用的服务类型过滤
- 服务资产详情中的 Service 引用和能力摘要
- 申请、授权履约和撤销后的服务状态投影

约束：Asset 不复制 Service 执行配置、物理路径或凭据。

依赖：Service 来源类型和 Catalog 变化记录。

### P3 二维一张图模块

负责范围：独立一张图模块和 OpenLayers 运行壳。

交付内容：

- Console 同源模块入口
- 一张图前端和必要的后端注册
- 当前用户服务列表
- 已授权/需申请/处理中/失效状态
- Portal 申请跳转
- OpenLayers 二维地图
- 图层添加、删除、显隐、排序、透明度和范围定位
- WMS/WMTS 或 OGC API Features 首条消费链路
- 要素点击、属性查看和基础量算

依赖：P1、P2，以及当前 common-frontend/map。

### P4 Service 地图消费描述

负责范围：面向地图和三维场景的 Consumer Descriptor 扩展。

交付内容：

- Map/Tile/Scene descriptor
- 协议、图层/集合、CRS、范围和操作能力
- `render_modes` 和图层状态
- 服务版本和契约指纹
- 子资源入口和身份传递规则
- 服务不可用、契约变化和授权失败的稳定错误分类

约束：保持现有 Query Consumer Descriptor 兼容，先扩展新类型，不把管理 DTO 投影成消费契约。

依赖：P2 的服务来源映射和 P3 的真实消费需求。

### P5 三维一张图模式

负责范围：一张图三维运行模式和三维场景服务。

交付内容：

- 二维/三维模式切换
- 独立三维视角和相机状态
- 3D Tiles 首条正式场景链路
- 二维图层在三维场景中的叠加
- 场景图层的授权、LOD 和子资源请求
- S3M、COPC、GLB 的后续适配评估

依赖：P4 的 Scene descriptor 和真实三维服务入口。

## 7. 技术路线

### 二维

复用 OpenLayers 10.7.0 和 `common-frontend/map`。不引入第二套二维地图运行时。

### 三维

一张图产品保持一个入口和两个模式。三维先定义独立场景服务契约，再决定 Cesium、Three.js、Giro3D 和专用适配器的组合。不能将 Manager 的局部预览实现直接等同于一张图三维运行时。

### 服务调用

一张图使用当前 User Bearer。服务最终授权由 Service 裁决。URL 不携带 Token、API Key、密码或服务凭据。

### 状态

第一期只保存浏览器会话中的图层引用和视角。撤权、到期、下线或契约变化时保留图层名称和状态，不继续发起受限请求。

## 8. 验收顺序

1. Portal 能发现已上架服务资产
2. Portal 能查看服务详情和当前申请状态
3. Portal 能提交服务申请
4. Asset 能完成审批和履约
5. 一张图能读取当前授权状态
6. 一张图能加载已授权的二维服务
7. 撤销或到期后，一张图停止加载并展示受限状态
8. Service 契约变化后，一张图停止自动加载并提示重新读取能力
9. 一张图能在同一用户会话下切换二维/三维模式
10. 三维场景服务完成独立协议和真实链路验收

## 9. 首期不纳入

- 一张图作为 Asset 申请对象
- 一张图独立维护申请审批数据库
- Portal iframe 嵌入一张图
- 外部 Registered Service 作为首期主要来源
- 多人协同编辑地图
- 多页面专题地图
- 一张图内部的业务流程编排
- 用前端按钮名称推断分析服务接口

## 10. 规划维护方式

本规划维护模块职责、阶段、依赖和未决契约。具体 API、数据库字段和前端页面实现应在对应模块的设计专题中落地，并同步 Swagger、权限清单、测试入口和验收证据。

完成 P0 后，再把 P1、P2、P3 拆为独立开发任务。P1/P2/P3 可以并行预研，合并前需要用同一服务资产、同一用户身份和同一申请履约场景完成联调。
