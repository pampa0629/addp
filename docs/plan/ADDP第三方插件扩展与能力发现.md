# ADDP 第三方插件扩展与能力发现

外部格式插件的管理边界、版本生命周期和首期单文件表格协议已经确定，见[外部格式插件协议](../spec/addp外部格式插件协议.md)。首个验收对象为地质测井 LAS 2.0。Go 客户端与独立 Python 实现已按 v1 复验六份 USGS 原件，连续读取 78 个 Arrow RecordBatch、19,249 行，142,326 个单元格逐值相符，含 806 个缺失和 7,180 个真实零。36 个分页窗口覆盖首尾及越界，另有三份二进制点云 LAS 被测井插件排除。测试在本机回环地址执行。System 的制品绑定、Meta 实际扫描、Manager 页面、Transfer 目标回读和撤权仍待产品验收。以下属性扩展、第三方预览组件和跨 Registry 汇总属于另外三个候选范围。现有 descriptor 注册按[格式扩展指南](../spec/addp数据类型与文件格式扩展指南.md)，动态读取和预览继续走各自当前入口。示例只描述候选配置，当前不可安装。

- [属性扩展声明](#addp-第三方插件扩展声明构想)
- [Manager 内容预览扩展](#addp-manager-内容预览插件扩展构想)
- [跨 Registry 能力发现](#addp-跨-registry-能力发现构想)

## ADDP 第三方插件扩展声明构想

本节讨论额外的 attributes 写入声明。标准字段与 normalizer 边界以[元数据 attributes 规范](../spec/addp元数据attributes规范.md)为准。

### 目标

第三方插件可以扩展 detector、format plugin、info provider、content reader 和 preview 能力，但不能直接污染平台核心 attributes。插件输出应显式声明自己写入的 `format_info` 私有命名空间和 `capabilities` 横切能力命名空间。

### 基本原则

- 平台核心字段只由 meta normalizer 裁决。
- 插件不得覆盖 `storage`、`item` 和标准 `type_info` 字段。
- 格式私有信息进入 `format_info.<namespace>`。
- 横切能力进入 `capabilities.<capability>`，新增非标准 capability 需要声明。
- 私有字段默认只用于展示、诊断或插件自身处理；平台稳定消费前必须先晋升为标准字段。

### manifest 构想

```json
{
  "id": "vendor-format-x",
  "version": "0.1.0",
  "attributes": {
    "format_info_namespaces": [
      {
        "name": "com.vendor.format_x",
        "owner": "vendor-format-x",
        "version": 1,
        "fields": [
          {
            "name": "sensor_model",
            "type": "string",
            "display": true,
            "index": false,
            "diagnostic": false
          }
        ]
      }
    ],
    "capabilities": [
      {
        "name": "spatial",
        "writes_standard_fields": ["geometry_columns", "extent"]
      }
    ]
  }
}
```

### 待讨论

1. 私有命名空间是否强制反向域名。
2. 字段类型是否只使用平台基础类型，还是允许 JSON Schema 子集。
3. 插件字段是否允许被 search 默认索引。
4. 字段冲突是否进入扫描日志，还是进入 normalizer 诊断表。
5. 私有字段晋升为标准字段时，是否要求补迁移脚本；当前阶段倾向不迁移旧数据，重新扫描生成。

## ADDP Manager 内容预览插件扩展构想

现行职责与接口见[Manager 预览实现规范](../../manager/docs/数据预览与资源树实现规范.md)、[数据预览语义协议](../../manager/docs/数据预览语义协议.md)、[类型与格式能力规范](../spec/addp数据类型与格式能力规范.md)及[元数据扫描规范](../spec/addp元数据扫描机制规范.md)。表格 single/multi/whole、refs、deep 补齐、当前 kind/material/renderer、刷新与错误语义由这些正式文档维护，不在此复制 DTO 或已完成阶段。

### 未确认的扩展范围

目标是在有第三方扩展需求时，声明如何将已识别 data item 组合为 Manager 预览材料。它不替代 Meta 识别、Common Format Provider、ContentIO 或现有 PreviewRegistry。

以下只是候选描述，当前未实现，不是可直接安装的 manifest：

```json
{
  "id": "vendor-table-preview",
  "version": "0.1.0",
  "preview": {
    "match": {"data_type": ["table"], "layout": ["single", "multi", "whole"]},
    "priority": 100,
    "input": {"requires_resource_reader": true},
    "output": {"mode": "table", "stream": false, "paging": true}
  }
}
```

### 预览扩展实施前决策

1. 是否确有第三方动态加载需求；代码注册已能满足时不新增 manifest 或插件管理实体。
2. 声明如何映射现有预览材料/renderer 和 command 输入 Schema，不引入平行 kind/分页协议。
3. 同一标准匹配结果的冲突、优先级、启停和失败诊断由谁裁决；不能按扩展名或优先级覆盖 Meta 事实。
4. 大文件 stream/paging/tile 的声明如何与实际内容读取能力、预算及授权校验一致。

## ADDP 跨 Registry 能力发现构想

现有 FormatDescriptor、接口实现状态及冲突诊断见[能力诊断快照](../spec/addp数据类型与格式能力规范.md#能力诊断快照)。诊断快照仅用于观察。

### 候选范围

engine、dataitem、format 和 preview registry 各自维护唯一职责，扩展 Transfer 继续走 planner/executor 与 Common Provider，不恢复旧 ConnectorRegistry。仅在确有跨层诊断需求时，讨论一个只读汇总视图；它不替代或合并原 registry，也不单独声明执行授权。

候选输出尚未定稿：

```json
{
  "plugin_id": "builtin-shapefile",
  "detects": [{"layout": "multi", "data_type": "table", "format": "shapefile"}],
  "parses": ["type_info.table", "format_info.shapefile", "capabilities.spatial"],
  "previews": ["table", "table.spatial"],
  "transfers": ["read", "export"]
}
```

上述成员不证明当前进程加载了对应 reader/writer，也不证明某个 Engine Instance 可用；执行仍查询具体 Provider。

### 能力发现实施前决策

1. 是否需要超出现有格式诊断的汇总、管理 UI 或持久化；不先建中心能力数据库。
2. 加载顺序、冲突与来源版本如何追溯；每个事实继续引用其原 registry。
3. 一个扩展同时注册 detector/format/preview 时是否需要原子启停及失败回滚。
4. Meta 是否需要冻结“扫描使用的能力版本”，其来源、存储、成本及查询用途是什么。

## 后续：多文件与目录格式的识别

首期测井 LAS 使用 `single`。后续接入声明为 `multi` 或 `whole` 的外部格式时，插件在注册清单中说明可识别的布局和候选特征。Meta 继续负责枚举存储资源、筛选候选和确定 DataItem 组成。插件根据 Meta 提供的候选信息判断是否匹配，返回判断所依据的成员。存储引擎凭据及扫描范围由 Meta 管理。

| 注册布局 | Meta 需要提供的识别信息 | 建议验证样例 |
| --- | --- | --- |
| `multi` 多文件 | 候选主文件、可配对成员的相对名称，以及识别所需的头部或内容片段。插件应能判断必需成员是否齐全。 | ENVI 数据文件与同名头文件；同时放入另一组同名规则的文件，验证配对和缺头场景。 |
| `whole` 目录或对象前缀 | 候选根、相对于该根的成员层级，以及格式约定的标志文件或清单内容。 | 目录型 FileGDB 与一个普通目录并列，验证整库识别及成员归属。 |

实施时用真实样例确定最少需要哪些成员与字节，并在 Meta 重扫中核对成员归属及重复落库。此项留待单文件链路验收后设计接口与验证。

## 实施前共同条件

先确认实际扩展需求、现有 descriptor 与插件注册的关系，以及各 Owner 的职责。确定后修订正式概念及规范，并接入现有 Manager／Common 等实际 Owner 的门禁和 CI。完成条目回写规范。
