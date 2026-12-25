# ADDP Core 模块 HTTP Client 弱依赖关系

这份图用于核对 ADDP Core 后端模块之间的 HTTP 弱依赖关系。图中的方向统一表示 HTTP 调用方指向被调用方，虚线表示运行时 HTTP Client 或 HTTP Reader 调用。

## Mermaid 关系图

```mermaid
flowchart LR
    subgraph core["ADDP Core 后端模块"]
        sys["System<br/>系统核心"]
        manager["Manager<br/>数据管理"]
        meta["Meta<br/>元数据"]
        catalog["Catalog<br/>资源目录"]
        workbench["Workbench<br/>服务消费"]
        security["Security<br/>数据安全"]
        ontology["Ontology<br/>领域语义"]
        transfer["Transfer<br/>数据传输"]
        orchestrator["Orchestrator<br/>任务编排"]
        develop["Develop<br/>数据开发"]
        service["Service<br/>数据服务"]
        monitor["Monitor<br/>运行监控"]
        quality["Quality<br/>数据质量"]
        inference["Inference<br/>AI 推理"]
        standard["Standard<br/>数据标准"]
        model["Model<br/>数据建模"]
        asset["Asset<br/>数据资产"]
        portal["Portal<br/>资产门户"]
        gph["Graph<br/>知识图谱"]
    end

    %% System 控制面调用
    asset -. "SystemServiceClient<br/>注册、清理" .-> sys
    catalog -. "SystemServiceClient<br/>SystemFulfillmentClient" .-> sys
    develop -. "SystemServiceClient<br/>执行授权、运行时发现" .-> sys
    gph -. "SystemServiceClient<br/>保护投影、清理" .-> sys
    manager -. "SystemServiceClient<br/>SystemClient、执行授权" .-> sys
    meta -. "SystemServiceClient<br/>引擎和授权" .-> sys
    model -. "SystemServiceClient<br/>注册和运行时查询" .-> sys
    monitor -. "SystemServiceClient<br/>任务和运行状态" .-> sys
    ontology -. "SystemServiceClient<br/>投影和发布授权" .-> sys
    orchestrator -. "SystemServiceClient<br/>任务提供者、执行授权" .-> sys
    portal -. "SystemServiceClient<br/>注册和心跳" .-> sys
    quality -. "SystemServiceClient<br/>执行授权" .-> sys
    security -. "SystemServiceClient<br/>注册和心跳" .-> sys
    service -. "SystemServiceClient<br/>访问控制、查询保护" .-> sys
    standard -. "SystemServiceClient<br/>注册和运行时查询" .-> sys
    transfer -. "SystemServiceClient<br/>执行授权、CDC、引擎" .-> sys
    workbench -. "SystemServiceClient<br/>注册和运行时查询" .-> sys
    inference -. "SystemServiceClient<br/>注册和运行时发现" .-> sys

    %% Asset 和 Portal
    asset -. "CatalogClient<br/>目录引用解析" .-> catalog
    asset -. "WorkbenchResourceGrantClient<br/>资源授权" .-> workbench
    portal -. "AssetClient<br/>资产查询、申请、评价" .-> asset

    %% Catalog 的专业资源解析
    catalog -. "MetaClient<br/>元数据变化、字段事实" .-> meta
    catalog -. "ModelClient<br/>模型资源引用" .-> model
    catalog -. "StandardClient<br/>标准引用、候选项" .-> standard
    catalog -. "ServiceClient<br/>服务资源引用" .-> service
    catalog -. "DevelopClient<br/>开发资源引用" .-> develop
    catalog -. "WorkbenchClient<br/>消费资源引用" .-> workbench
    catalog -. "QualityClient<br/>质量摘要" .-> quality

    %% Meta
    meta -. "ManagerContentClient<br/>内容索引" .-> manager
    meta -. "ManagerUploadClient<br/>上传回执" .-> manager
    meta -. "TransferClient<br/>生产执行来源" .-> transfer
    meta -. "DevelopClient<br/>生产执行来源" .-> develop

    %% Manager
    manager -. "SecurityClient<br/>保护投影" .-> security
    manager -. "MetaClient / MetaScanUserClient<br/>元数据与扫描" .-> meta
    manager -. "TransferClient<br/>导入、导出" .-> transfer
    manager -. "InferenceClient<br/>向量检索、Embedding、图像分割" .-> inference

    %% Develop
    develop -. "SecurityClient<br/>保护投影" .-> security
    develop -. "MetaClient<br/>联邦查询、扫描事实" .-> meta
    develop -. "TransferClient<br/>执行和生产来源" .-> transfer
    develop -. "InferenceClient<br/>System 发现推理运行时后调用" .-> inference

    %% Transfer
    transfer -. "SecurityClient<br/>保护投影" .-> security
    transfer -. "MetaClient<br/>任务配置和元数据事实" .-> meta
    transfer -. "ManagerImportSourceClient<br/>导入源校验" .-> manager

    %% Model、Standard、Quality
    model -. "StandardClient<br/>标准引用" .-> standard
    model -. "MetaClient<br/>指标实现相关元数据" .-> meta
    standard -. "ModelClient<br/>模型引用保护" .-> model
    standard -. "QualityClient<br/>质量引用保护" .-> quality
    quality -. "StandardClient<br/>标准域和元素校验" .-> standard

    %% Service
    service -. "MetaClient<br/>元数据和服务事实" .-> meta
    service -. "SecurityClient<br/>保护投影" .-> security
    service -. "ModelClient<br/>模型指标和专业资源" .-> model

    %% Workbench 和 Ontology
    workbench -. "HTTPDescriptorReader<br/>服务消费者描述信息" .-> service
    ontology -. "ServiceFactReader<br/>服务规则事实" .-> service

    %% Graph
    gph -. "SecurityClient<br/>保护投影" .-> security
    gph -. "ModelClient<br/>实体和关系导入" .-> model

    %% Monitor
    monitor -. "TransferClient<br/>经 Gateway 路由读取 CDC 风险" .-> transfer

    %% Inference
    inference -. "DevelopClient<br/>语义执行配置和开发运行时" .-> develop

    classDef core fill:#f5f7fb,stroke:#64748b,color:#111827
    classDef control fill:#fff7ed,stroke:#ea580c,color:#111827
    class sys control
    class manager,meta,catalog,workbench,security,ontology,transfer,orchestrator,develop,service,monitor,quality,inference,standard,model,asset,portal,gph core
```

## Mermaid 数据流向关系图

下面这张图沿用上一张图已经核对过的模块边，只反转箭头方向。它用于表示数据或结果从被调用模块返回到调用模块的流向，因此不再显示 Client 名称和调用用途。

```mermaid
flowchart LR
    subgraph platform["平台控制与元数据核心"]
        direction LR
        sys["System<br/>系统核心"]
        meta["Meta<br/>元数据"]
    end

    manager["Manager<br/>数据管理"]
    catalog["Catalog<br/>资源目录"]
    workbench["Workbench<br/>服务消费"]
    security["Security<br/>数据安全"]
    ontology["Ontology<br/>领域语义"]
    transfer["Transfer<br/>数据传输"]
    orchestrator["Orchestrator<br/>任务编排"]
    develop["Develop<br/>数据开发"]
    service["Service<br/>数据服务"]
    monitor["Monitor<br/>运行监控"]
    quality["Quality<br/>数据质量"]
    inference["Inference<br/>AI 推理"]
    standard["Standard<br/>数据标准"]
    model["Model<br/>数据建模"]
    asset["Asset<br/>数据资产"]
    portal["Portal<br/>资产门户"]
    gph["Graph<br/>知识图谱"]

    %% System 产生的控制面和运行时数据
    sys -.-> asset
    sys -.-> catalog
    sys -.-> develop
    sys -.-> gph
    sys -.-> manager
    sys -.-> meta
    sys -.-> model
    sys -.-> monitor
    sys -.-> ontology
    sys -.-> orchestrator
    sys -.-> portal
    sys -.-> quality
    sys -.-> security
    sys -.-> service
    sys -.-> standard
    sys -.-> transfer
    sys -.-> workbench
    sys -.-> inference

    %% Asset 和 Portal
    catalog -.-> asset
    workbench -.-> asset
    asset -.-> portal

    %% Catalog 输出的目录和专业资源数据
    meta -.-> catalog
    model -.-> catalog
    standard -.-> catalog
    service -.-> catalog
    develop -.-> catalog
    workbench -.-> catalog
    quality -.-> catalog

    %% Meta 输出的元数据和扫描事实
    manager -.-> meta
    transfer -.-> meta
    develop -.-> meta

    %% Manager 输出的管理和执行数据
    security -.-> manager
    meta -.-> manager
    transfer -.-> manager
    inference -.-> manager

    %% Develop 输出的开发、执行和推理数据
    security -.-> develop
    meta -.-> develop
    transfer -.-> develop
    inference -.-> develop

    %% Transfer 输出的传输和导入数据
    security -.-> transfer
    meta -.-> transfer
    manager -.-> transfer

    %% Model、Standard、Quality 的专业数据
    standard -.-> model
    meta -.-> model
    model -.-> standard
    standard -.-> quality
    quality -.-> standard

    %% Service 输出的服务数据
    meta -.-> service
    security -.-> service
    model -.-> service

    %% Workbench 和 Ontology 接收 Service 数据
    service -.-> workbench
    service -.-> ontology

    %% Graph 接收安全和模型数据
    security -.-> gph
    model -.-> gph

    %% Monitor 接收 Transfer 的 CDC 数据
    transfer -.-> monitor

    %% Inference 和 Develop 之间的运行时数据
    develop -.-> inference
```

## 关系判定边界

这版只纳入代码中能够找到 Client 初始化、服务注入和实际调用的关系。

- `common/client` 中的模块 Client 按目标模块 API 前缀归类，例如 `/api/v1/meta/**`、`/api/v1/catalog/**`、`/api/v1/model/**` 和 `/api/v1/system/**`。
- 所有运行模块使用 `SystemServiceClient` 进行注册、心跳、运行时发现或授权调用，因此图中保留了到 System 的边。
- `InferenceClient` 会先通过 System 发现推理运行时，再调用实际推理运行时地址。Develop 和 Manager 到 Inference 的边属于动态运行时依赖。
- Monitor 当前用 `TransferClient` 访问 Gateway 地址，图中把它标为经 Gateway 路由的间接关系。
- Workbench 的 `HTTPDescriptorReader` 读取 Service Consumer Descriptor。
- Ontology 的 `ServiceFactReader` 读取 Service 规则事实。

## 暂不纳入的关系

- `common`、PostgreSQL、Redis、MinIO、Kafka、Meilisearch 等共享库和基础设施。
- Copilot、Jupyter、Trino 以及具体推理引擎等外部或扩展运行时。
- 前端 iframe、Console 导航和 Gateway 的普通转发关系。
- 只有配置字段、没有实际 Client 调用的关系。

## 主要代码证据

- `catalog/backend/cmd/app/main.go` 中创建并注入 System、Meta、Model、Standard、Service、Develop、Workbench、Quality Client。
- `system/backend/internal/api/router.go` 中创建并注入 Develop、Catalog、Meta、Transfer、Manager Client。
- `manager/backend/cmd/app/main.go` 中创建并使用 System、Security、Meta、Inference、Transfer Client。
- `meta/backend/cmd/app/main.go` 中使用 System、Manager、Transfer、Develop Client。
- `develop/backend/cmd/app/main.go` 中使用 System、Security、Inference、Meta、Transfer Client。
- `workbench/backend/internal/service/consumer_client.go` 中通过 HTTP 读取 Service Consumer Descriptor。
- `ontology/backend/internal/service/service_facts.go` 中通过 HTTP 读取 Service 规则事实。
- `monitor/backend/cmd/app/main.go` 中通过 `TransferClient` 读取 CDC 风险。

这份文档是关系核对稿，页面中的模块层次和动态数据流应以后续确认后的关系为准。
