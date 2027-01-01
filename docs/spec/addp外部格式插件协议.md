# ADDP 外部格式插件协议

首期面向第三方独立发布的单文件表格读取器。第一个实现读取地质测井 LAS 2.0。本文规定接入目标，实施与验收进度见[第三方插件专题](../plan/ADDP第三方插件扩展与能力发现.md)。

## 管理对象与生命周期

| 归属 | 唯一事实 | 操作 |
|---|---|---|
| Common Format | 格式 ID、默认数据类型、布局和识别规则的契约 | 给出候选，统一读取协议及类型映射 |
| System 平台管理 | 经核准的插件 ID、发布版本、可执行制品摘要、协议、声明以及经核验的承载实例 | 平台管理员登记、核准、撤回版本 |
| System 租户管理 | 本租户为一种格式启用的插件及宿主实例 | 租户管理员选择、启用、停用 |
| System 引擎管理 | 实例的身份、租户范围、端点、生命周期、连通状态与能力 | 复用 Engine 注册、探测与发现 |
| Meta | 数据项身份、组成、源版本、读取到的字段与格式事实 | 对源执行扫描，保存事实及解析版本 |

## 内置格式与外部格式插件的边界

Common Format 中的「格式插件」是 ADDP 进程内注册的 provider。它随模块构建和启动加载，可以提供格式描述、内容识别、元数据、表格读写、媒体、点云或三维模型等能力。它属于平台代码的一部分，不会因为完成注册就出现在 System 的「格式插件」管理页面。

System 管理的「外部格式插件」是独立 Runtime 中的发布版本。当前 `addp.format.table/v1` 只允许单文件、单表、只读的 `probe`、`inspect` 和 `read`，依靠 Engine 能力声明、平台核准和租户启用参与调用。它不注册 Common Format provider，不决定数据项边界，也不能替换同一进程中的内置读写器。

用户当前关注的格式按实际注册能力和现有协议归类如下。

| 格式 | 当前内置能力 | 现有格式插件管理结论 | 依据与边界 |
|---|---|---|---|
| CSV | 表格描述、样本读取、连续读取和写入 | 继续由内置格式负责 | 已有通用读写链路，外部发布会造成重复实现 |
| XLSX、XLS、XLSM | 容器信息、表格描述和样本读取 | 继续由内置格式负责，复杂方言可作为后续专项 | 当前协议没有容器和工作簿语义，不能直接替代内置容器处理 |
| GeoTIFF、TIFF | 内置媒体和栅格信息 | 继续由内置格式负责 | 依赖栅格、COG、页和空间参考链路，当前表格协议不适用 |
| Images、JPG、JPEG、PNG | 内置媒体信息 | 继续由内置格式负责 | 依赖媒体解码和图像元数据链路，当前表格协议不适用 |
| 3DS | 三维模型信息和组成关系 | 继续由内置格式负责 | 已有三维模型 provider |
| FBX | 内容识别、三维模型信息和组成关系 | 继续由内置格式负责 | 已有三维模型 provider |
| DAE | 三维模型信息和组成关系 | 继续由内置格式负责 | 已有三维模型 provider |
| OBJ | 三维模型信息和组成关系 | 继续由内置格式负责 | 已有三维模型 provider |
| MAX | 只有格式身份描述 | 暂不能纳入当前管理，适合未来三维协议扩展 | 当前协议只接受单文件表格，缺少三维模型操作契约 |
| SKP | 只有格式身份描述 | 暂不能纳入当前管理，适合未来三维协议扩展 | 当前协议只接受单文件表格，缺少三维模型操作契约 |
| SGM | 只有格式身份描述 | 暂不能纳入当前管理，适合未来三维协议扩展 | 当前协议只接受单文件表格，缺少三维模型操作契约 |
| GeoJSON | 表格描述、样本读取、连续读取和写入 | 继续由内置格式负责 | 已有通用表格和空间字段链路 |
| JSON | 表格描述、样本读取、连续读取、写入以及文档信息和文本读取 | 继续由内置格式负责 | 已有通用表格和文档链路 |
| 测井 LAS 等领域表格 | 由独立 Runtime 提供单文件表格读取 | 可以纳入现有格式插件管理 | 这是当前 `addp.format.table/v1` 的适用对象，格式 ID 应使用领域身份，例如 `well_log_las` |

纳入现有格式插件管理需要同时满足以下条件。

1. 外部实现能够按单文件表格协议提供内容探测、结构检查和只读行读取。
2. 插件需要独立于 ADDP 主进程交付，具备独立制品摘要、版本和 Runtime 能力声明。
3. 格式的租户启用、撤回或 Runtime 切换需要独立治理。
4. 外部声明的 `descriptor.format` 默认不得复用已注册的内置格式 ID。对于已标记为 Runtime-bound、单文件、单表的内置格式，平台核准可以允许同一规范格式 ID 的外部 Runtime 实现。租户明确启用后，Meta 将同一规范格式的内置识别和外部 probe 视为一个身份并选择外部读取器。其他格式仍按多方匹配保留为未知格式。

如果未来需要把 MAX、SKP、SGM 或其他模型、点云、栅格、媒体、容器和文档格式交给独立 Runtime，应先定义对应的协议和数据访问边界，再扩展 System 管理对象。仅增加扩展名注册或复用表格协议无法形成可用的业务格式能力。

当前 93 个内置格式的完整分组、能力层级和纳管判断见[格式内置与外部插件纳管矩阵](../plan/格式内置与外部插件纳管矩阵.md)。该矩阵以统一内置注册入口和能力快照为证据，避免把扩展名清单当作可执行能力清单。

本节的实现证据来自 `common/format/builtin/init.go` 的内置注册入口、`common/format/provider.go` 的 provider 能力接口、`common/format/discovery.go` 的 Runtime-bound 能力判定、`common/format/external_table_release.go` 的外部协议校验、`system/backend/internal/repository/format_plugin_repository.go` 的核准边界，以及 `meta/backend/internal/scanprocessor/external_format.go` 的内置与外部识别合并逻辑。

平台操作员将插件部署到受控 Runtime。现有 EngineDeployment Inventory 记录容器标识、启动时间和端口，制品摘要需要从实际受管部署取得。平台核准时将制品 SHA-256 与受管部署、实际实例和协议探测结果核对。Runtime 返回的摘要用于比对，单凭自报身份不能取得业务文件。同一插件 ID 和版本只对应一个制品摘要。更换代码或解析依赖须发布新版本。插件声明由 System 导入并校验，安装后的初始状态为租户未启用。

租户按格式选择插件和可见宿主，保存稳定的插件 ID 和 Engine Instance ID。平台把已核准的发布部署到同一实例后，下一次读取采用该实例当前发布。升级或回退不改租户选择，已停用的租户继续停用。首次启用仍需当前发布核准且实例可用。停用本租户的格式宿主会解除该租户在此实例上的全部格式选择。一个宿主可以承载多种插件，启用一种格式只作用于本次选定的插件。平台发布核准、宿主当前部署和租户选择是三个事实。调用时联合核对，并沿所选引擎的 System Runtime Descriptor 取得端点。一次连续读取固定源版本、插件发布与实例，遇到版本变化结束该次读取，防止拼接两个版本的结果。

租户停用只作用于本租户。平台撤回对所有使用该发布的租户生效。每次新读取和交付下一批数据时检查当前启用及数据授权；撤回、停用、授权过期或源版本改变时结束读取。已有 Meta 数据仍可由有权用户查看，保留原解析版本。卸载前解除生效绑定并结束使用该发布的会话，保留数据项与审计记录。Runtime 离线时目录保留既有格式身份，预览显示执行能力暂不可用。

## 控制台管理

System 的「格式插件」页面按当前授权上下文显示管理能力。平台管理侧列出已登记的发布版本和制品摘要，使用原有核准、撤回接口。核准表单提交实际承载的引擎 ID、操作员从实际部署核对的 SHA-256 制品摘要和插件声明。

租户管理侧显示平台已核准的可选部署和本租户保存的选项。宿主离线、版本撤回或实际报告与核准不一致时，已保存的选项仍可见且允许停用。仅能对当前可用的部署提交启用。选择同格式的另一部署会替换本租户的选项。宿主升级沿原稳定绑定显示其当前版本。

格式插件页面同时显示格式绑定的 Runtime 信息和可用性。平台发布列表显示每个发布所绑定的宿主引擎、宿主生命周期、连接状态以及是否报告了与核准版本和 manifest digest 一致的插件。没有部署、宿主离线、宿主停用或宿主未报告插件时，发布记录仍然保留，但状态显示为“Runtime 暂不可用”，不能把“已核准”解释为“当前可执行”。租户列表沿用相同的 Runtime 可用性判断，保留已选择但暂不可用的记录，也列出已核准但当前不可用的候选，便于定位和恢复。

租户侧的“启动”和“暂停”是本租户的格式使用选择。启动会绑定当前可用的宿主和发布，暂停会删除本租户的格式激活，不会撤回平台发布，也不会停止共享 Runtime。平台侧的“撤回”仍然是发布生命周期操作，撤回会阻止所有租户继续使用该发布，恢复需要重新核准一个一致的部署声明。

- 平台宿主候选 `GET /api/v1/system/platform/format-releases/hosts` 与发布列表 `GET /api/v1/system/platform/format-releases` 均复用 Platform User 和 `system.format_release.update`。宿主候选返回活动 GeoPython 与独立格式引擎的 ID、类型、名称、连接状态和经过校验的发布。独立引擎还显示公开 HTTPS 地址和完整格式清单，原始连接配置和其他能力不返回。发布列表和租户候选列表从已保存的声明投影 `extensions`，用于直接核对候选扩展名。核准页面优先从候选中选择宿主，服务端仍按实际能力声明、协议、版本和摘要再次核验。
- 租户列表 `GET /api/v1/system/tenant/format-activations` 复用 Tenant User 和 `system.format_activation.update`。租户取自当前授权上下文，列表仅返回平台已核准的候选和本租户的选项，省略宿主连接配置与凭据。
- 两个列表沿标准管理分页，默认 20 条，并支持 `search` 按格式 ID、插件 ID、版本号搜索，租户列表还匹配宿主名称。页面读取与办理复用上述授权，执行端继续走独立的 Runtime 格式绑定契约。

### 五项格式能力

平台和租户的发布、选项及其 `/capabilities` 接口均返回 `operations`。每项通过 `method` 描述已登记的处理方式，通过 `runtime_required` 表示该操作是否依赖 Runtime。系统目录取自格式注册快照，外部发布取自已校验的协议声明。已有选项缺失部署声明时，`operations` 为 `null`，页面显示未知。

| 操作 | 依据与边界 |
| --- | --- |
| 识别 `identify` | `candidate` 表示可按已登记的规则匹配候选。`probe` 需要 Runtime 探测内容。扩展名相同不会自动获得内容读取能力。 |
| 元数据提取 `metadata` | `inspect` 表示能够描述格式、数据类型或容器结构。 |
| 读取 `read` | `rows` 为连续行，`sample` 仅样本窗口，`text` 为正文，`bytes` 为有界字节，`slice` 为网格切片。`child_rows` 和 `child_sample` 针对子表或图层，`rows_text` 同时提供表格和正文。 |
| 预览 `preview` | 格式接口能为预览提供样本、正文、字节或切片，`sample_text` 同时提供样本和正文。浏览器直接展示、独立渲染器及派生产物不在这个清单中。 |
| 写入 `write` | 由独立写入接口决定。`rows` 为表格写入，`child_rows` 为子表或图层写入。例如 KML 依赖 Runtime 读取图层，写出使用核心实现。 |

`undeclared` 表示当前格式接口未声明该能力。`unsupported` 表示协议明确不支持，如 `addp.format.table/v1` 不支持写入。能力声明不随宿主离线或租户暂停而消失，执行仍受算子、来源、布局、租户启用及数据授权约束。宿主在线只表明连接状态。

### 操作可用性

系统插件的 `operations.*.required_operators` 来自已登记的格式工厂。目录每次刷新时，对平台管理的活动、在线 GeoPython 实例各查询一次算子清单。每个操作必须在同一宿主上找到全部所需算子，并且每个算子都支持 `direct`。例如 NetCDF 的元数据提取和切片分别需要 `netcdf.inspect` 和 `netcdf.read_slice`。Feather 与 ORC 的元数据和读取使用各自同一组表提供者算子。KML 的核心写入不受读取宿主状态影响。

- `operations.*.hosts` 按 `engine_id` 关联本行 `runtime_hosts`，逐宿主给出 `status`。缺少的算子列在 `missing_operators`，仅允许工作流执行的列在 `workflow_only`。停用、离线、无法核验分别标记 `disabled`、`offline`、`discovery_failed`，不返回连接参数或原始错误。
- 任一宿主满足某操作时，该操作的 `status` 为 `available`。没有宿主时为 `missing`，各宿主失败原因不同时为 `unavailable`。系统插件按需要 Runtime 的操作汇总为全部可用、部分可用或不可用，`runtime_available` 仅在这些操作全部有可用宿主时为真。核心操作不附加宿主状态。
- 用户插件依据 `addp.format.table/v1` 发布与绑定核验，无需同名工作流算子。平台操作状态 `approved` 只表示已核准且有匹配的部署。租户操作状态 `enabled` 表示当前绑定有效。暂停删除选择后与从未启用一样显示 `not_enabled`，不改变其他租户。撤回发布后不可调用。业务 Owner 在每次调用前和交付每批数据前复核当前绑定。受管 GeoPython 还会在转发前复核。

目录是当前可用性的观察结果。业务执行仍按租户、数据授权和实际来源重新选择并检查 Runtime，目录不会预先锁定执行实例。


## 外部交付与发现

第三方交付独立运行的实现及 UTF-8 JSON 清单。清单沿用 FormatDescriptor 的身份字段。descriptor.id 和 descriptor.version 分别标识插件及发布，descriptor.format 是稳定格式 ID。协议版本定义操作签名和传输格式。插件 ID 使用小写字母和数字，可用点或连字符分段。格式 ID 使用小写字母开头，可含数字和下划线，保留 unknown。版本为无首尾空白的非空发布标识。候选扩展名使用小写字母或数字组成的点分段，至少一项且唯一。此版本由内容探测决定是否匹配，声明中仅使用 extensions 作为候选依据，priority 为零。平台保存经核准制品的实际摘要，服务端点来自 System。任意主流语言均可实现。首期协议为单文件、单表、只读，要求同时具备 probe、inspect、read；分页和连续读取共用 read。

```json
{
  "protocol": "addp.format.table/v1",
  "descriptor": {
    "id": "geology.well-log-las",
    "version": "1.0.0",
    "format": "well_log_las",
    "data_type": "table",
    "layouts": ["single"],
    "identification": {"extensions": [".las"]}
  }
}
```

首期沿用内置 GeoPython 工作流实例及其平台服务身份 `addp-geopython` 承载协议。格式实现可以复用该工作流引擎中已经登记的算子和受控源访问计划，也可以由宿主转发到独立的 HTTP endpoint。独立 OCI 容器是 endpoint 承载方式的一个部署选项，不是格式插件成立的必要条件。平台核对的是所选 Runtime 承载实例和发布身份，格式实现是否与宿主同一个制品由部署方式决定。

### 执行承载方式

格式插件的管理对象是稳定的格式身份、识别声明和读取契约。格式实现的执行位置可以按以下方式选择。

| 承载方式 | 识别和读取实现 | 是否需要专门插件镜像 | 适用场景 |
|---|---|---:|---|
| Workflow Runtime 算子 | GeoPython 等受控工作流引擎中的 `inspect`、`read_batch` 或检测算子；Common Format 通过 `Runtime*ProviderFactory` 绑定已有 Runtime | 否 | 复用现有计算引擎，随宿主版本交付，适合 ADDP 已纳入的 runtime-bound 格式 |
| 宿主转发 endpoint | GeoPython Host 接收授权字节和窗口参数，再转发给独立 HTTP reader | 可选 | 解析依赖需要单独进程、单独依赖或独立发布时使用 |
| 第三方 Runtime | 第三方 Runtime 自己实现 `addp.format.table/v1`，由平台按 Engine 能力和租户绑定选择 | 否 | 用户没有 ADDP 源代码时，自行开发 Runtime 扩展格式能力 |

`GEOPYTHON_FORMAT_PLUGINS_FILE` 只配置第二种宿主转发方式。它不是所有格式插件的统一安装入口，也不限制第一种工作流算子方式。对于复用现有 GeoPython 的格式，格式提供者应优先使用 Common Format 的 `RuntimeTableProviderFactory`、`RuntimeFormatDetectorFactory` 或其他相应 Runtime provider，并通过已有 Engine Runtime Provider 调用算子。

对于已经存在 GeoPython 表格算子的 Runtime-bound 单文件格式，宿主配置可以使用同一文件中的 `runtime_table_format` 声明复用受控解码器，而不配置独立 HTTP `endpoint`。当前支持 `feather` 和 `orc`。该声明仍须提供平台核准所需的 `plugin_id`、`version`、`manifest_digest`、`protocol` 和格式 ID，宿主会把收到的授权字节交给现有 Feather / ORC 受控读取逻辑，再以 `addp.format.table/v1` 返回。示例：

```json
[
  {
    "plugin_id": "addp.geopython-feather",
    "version": "1.0.0",
    "manifest_digest": "sha256:<approved-manifest-digest>",
    "protocol": "addp.format.table/v1",
    "format": "feather",
    "runtime_table_format": "feather"
  }
]
```

这条路径复用 GeoPython 既有的 PyArrow / PyORC 版本、格式预算、字段校验和标量转换。它不创建专门的格式镜像，也不把工作流算子的 source-plan 访问权限扩展到宿主请求之外。未声明 `runtime_table_format` 的格式继续按 `endpoint` 转发路径处理。

Runtime 宿主负责 Engine 侧协议、发现、身份和健康检查，交付格式实现者只需实现上述格式协议。宿主通过现有 Engine 登记的 `capabilities.extensions.format_plugins` 数组报告实际加载的发布，每项提供 `plugin_id`、`version`、`manifest_digest` 和 `protocol`。同一宿主的插件 ID 唯一。平台核准时核对部署端取得的实际制品摘要与此声明，记录该宿主的已认证登记者。调用时选中唯一发布。直接读取能力和 Develop 工作流算子的发布分别沿各自契约登记。

### 登记独立 HTTPS Runtime

仅提供格式读取的第三方可以单独部署服务，无需 ADDP 源码、GeoPython 或工作流算子。见[独立 Python 读取器](../guide/format-runtime/reader.py)和[离线自检](../guide/format-runtime/check.py)。将两个文件放到同一目录，在装有 Flask、PyArrow 的环境执行 `python check.py`。示例 `.field` 以 `FIELD/1` 和换行开头，后续每行一个深度值，`NA` 表示缺失。该示例限制输入为 1 MiB。部署时把 WSGI 应用 `reader:app` 放在 HTTPS 服务后，设置 `FORMAT_ARTIFACT_DIGEST` 为实际部署制品的 SHA-256。自检使用的占位值仅供测试。

1. 平台管理员在「格式插件」点击「登记 Runtime」。`POST /api/v1/system/platform/format-releases/hosts` 接受 `{"name":"测量数据","origin":"https://formats.example.org"}`。需要平台用户同时具有 `system.format_release.update` 和 `platform.engine_deployment.create`。主机必须有可信 TLS 证书和公网地址，可指定端口。不能含账号、路径、查询参数或片段。发现和业务请求不跟随重定向，不使用环境代理，连接时复核解析出的地址。服务方应限制允许的 ADDP 出口并自行保护部署环境。
2. System 调用 `GET /api/formats`。返回 `application/json`，上限 1 MiB，超时 10 秒。响应为 `{"format_plugins":[...]}`。数组每项含上述四个登记字段和必填的 `manifest`，结构同本节的单表清单。协议、插件 ID 和版本必须一致。同一实例重复报告插件 ID、清单非法或无发布时拒绝登记。服务端只提取格式声明，忽略自报的其他能力和地址。
3. 登记成功返回 204。System 按协议、主机和端口保存平台扩展引擎 `format_runtime`，相同地址再次登记返回 409。已有引擎巡检刷新发布并记录离线或恢复状态。平台从宿主选择已发现的发布，独立核对部署摘要并确认，再由租户选择启用。版本、制品或清单变化会阻止使用旧绑定。同一版本不能更换制品或声明。平台撤回或租户暂停后，后续读取被拒绝。
4. 有有效绑定的租户服务才能取得此引擎端点。Owner 对 `/api/formats/{format_id}/{manifest_digest}/{operation}` 发送 POST，其中 `operation` 为 `probe`、`inspect` 或 `read`。独立服务在读取请求体前核对路径中的格式和部署摘要。请求只含已授权的输入字节、协议头和读取窗口，不包含 ADDP 令牌、源路径或存储凭据。服务不能回调 System 自行申请数据。此模式仍为只读。

## 数据访问与传输

源内容由本次调用的业务 Owner 按 Meta 已确定的组成和操作授权打开。Meta 首次发现时以现有集中扫描授权委托解析。Worker 在发送文件头或完整原件前，重核本次 ScanScope、租户启用及平台核准，只向绑定宿主提交该范围内的候选文件。即使 DataItem 尚未建立也可提取元数据。普通用户预览、下载与 Transfer 按各自原有数据权限裁决。见[集中采集权限与两种范围语义](扫描选择与冻结计划.md#集中采集权限与两种范围语义)。调用方按租户、源版本和插件发布进行绑定，只向实际选定宿主提供本次单文件字节。Host 到插件的请求体仅含输入数据，插件无须获取 NFS 路径、对象存储密钥、用户 Token 或回调地址。会话与缓存的使用需要再次检查操作授权。Develop 执行私有文件的既有受众和用途见[工作流 HTTP 协议](workflow/HTTP协议.md#工作流执行私有文件)。

采用宿主转发方式时，部署侧用 `GEOPYTHON_FORMAT_PLUGINS_FILE` 向 GeoPython 提供只读 JSON 数组，每项包含上述四个登记字段，以及部署操作员指定的 `endpoint`。该 endpoint 可以指向独立容器，也可以指向受控 Runtime 中已经提供的兼容服务。Owner 向 GeoPython 的 `/api/formats/{format_id}/{manifest_digest}/{operation}` 提交请求。GeoPython 沿用调用服务的租户凭据向 System 解析当前绑定，核对本次启动登记的引擎 ID 与部署版本，再向 endpoint 发送字节。

GeoPython 内置的首个测井实现可通过 `GEOPYTHON_WELL_LOG_LAS_MANIFEST_DIGEST` 启用。该变量必须填写 System 已核准发布的实际 manifest digest，宿主随后在同一进程内调用 `geology.well-log-las` reader。设置 `GEOPYTHON_WELL_LOG_LAS_ENDPOINT` 后也可以把同一发布切换到兼容的 HTTP reader。它与 `GEOPYTHON_FORMAT_PLUGINS_FILE` 互斥，后者仍用于多个或独立部署的 reader。未填写 digest 时不报告插件，保持格式在 System 中可见但不可用。

同一宿主可代理多个插件，以下路径均相对于宿主为本次调用绑定的插件。在 GeoPython 转发模式下，宿主承担调用方鉴权。首期采用无状态读请求，每个操作接收经授权的输入字节；这使普通单文件样例可以独立部署验证。后续引入有状态缓存前需验证租户隔离、撤权与清理。

| 操作 | 请求 | 成功响应 |
|---|---|---|
| POST probe | application/octet-stream，文件开头至多 8192 字节 | JSON 对象 matched 为布尔值。证据不足返回 false |
| POST inspect | application/octet-stream，完整单文件 | JSON，采用 Common TableDescribeResult 的 table、format_info。首期必须提供精确 row_count 和有序 fields |
| POST read | application/octet-stream，完整单文件。offset 是从零起算的行号，limit 是可选的正整数，省略时读至文件尾 | application/vnd.apache.arrow.stream，单一标准 Arrow IPC stream，字段与 inspect 一致 |

Meta 将 `inspect` 返回的格式属性存入 `format_info.<格式 ID>`。例如 `field_sample` 的单位保存在 `format_info.field_sample.unit`。若 `format_info` 仅含以当前格式 ID 命名的对象，Meta 直接使用该对象中的属性。若同时返回其他属性，Meta 保留完整对象，避免丢失同级字段。再次深扫会更新当前格式的属性，其他格式的命名空间不受这次写入影响。

分页传入 offset 和 limit，末页允许不足 limit 行，越过文件尾返回相同 schema 的零行流。连续读取使用同一 read 请求和多个 RecordBatch。两种模式保留源字段顺序、逻辑类型与 null 位图。调用者以绑定源的精确总数核对窗口行数，遇到协议错误、类型漂移、短流或取消，关闭读取并按原 Transfer 写入契约处置目标。offset 和 limit 以十进制查询参数传入，字段名以表格原声明为准。数据段缺失位使用 Arrow null，零值按数值编码。输入格式或窗口非法返回 HTTP 400。源或发布绑定失效由宿主在传递数据前拒绝；插件内部故障与格式不匹配分别处理。

## 上层接入与验收

- **Meta** 在接入后的 basic 扫描中建立 DataItem，无需 Manager 打开或 Transfer 任务。basic 使用至多 8192 字节识别单文件；未匹配时仍可保留同一物理文件的待识别身份。插件启用后重新扫描同一路径时沿用 item_id；新内容证据纠正格式时，清除旧类型的派生属性，重新计算扫描深度。使用后缀选出候选，仅对同一受控前缀取得唯一内容匹配时确认有歧义的格式。点云 LAS 按 LASF 签名及既有文件头规则认领。测井 LAS 2.0 首期识别未折行的 ASCII 数值曲线，核对版本及段结构。多方匹配、缺乏证据或必需探测未完成时保留待识别状态。插件报告格式事实，数据项路径、组成和身份由 Meta 确定。已有插件识别记录遇到实例离线或租户停用时保留上次成功快照与解析版本。只有实际执行的探测才能形成新的识别结论。
- **Manager** 复用表格分页和属性页面。首期对 MinIO 已扫描的单对象表格使用现有精确单对象内容授权，按 Meta 保存的插件 ID 匹配租户当前发布。每页读取以深扫的内容 SHA-256 核对同一份原件，再调用宿主检查结构及读取窗口。源内容变化提示刷新元数据。仅有元数据读取权的用户可见已登记的信息。井名、深度单位、各曲线单位、声明的 NULL 和 STEP 放入 format_info.well_log_las，通用字段来自 table.fields。STEP 为零时仍按每行原始深度读取。单位为空照原保留。
- **Transfer** 逐批读取数据，目标仍由原 Writer 写入。用独立原件解析结果核对字段顺序、行数、缺失值、真实零及全部样本数值。Develop 对标准表格的消费和行业专业算子的执行沿用现有工作流入口。
- **产品验收** 固定平台构建，再在仓库外构建并部署测井插件。平台核准及租户启用后，用六份 USGS 测井原件、三份已有点云和反例验证识别。用普通用户实测元数据、页面跨页、Transfer 写入后独立回读。切换版本、断开实例、停用及撤销数据授权分别验证。第二租户无绑定或无源授权时不能读取。验收同时核对构建 SHA、版本与制品摘要，并清理临时授权和产物。
