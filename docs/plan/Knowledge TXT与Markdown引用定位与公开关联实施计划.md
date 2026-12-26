# Knowledge TXT 与 Markdown 引用定位与公开关联实施计划

## 1. 目的和边界

本文为下一阶段 TXT、Markdown 正式关联能力的实施计划。它只收口事实、公共契约和实施顺序，不修改公开 API、数据库 schema、权限或运行环境。

当前代码基线为 `origin/main=7016212b71720070557e0f39dd8fdf98df47f7bd`。计划以已有的 `common/format`、Meta DataItem、System 受控来源读取和 Knowledge 现有 PDF 生命周期为基础，避免在 Knowledge 内复制格式注册、解析器、存储读取或权限体系。

首批目标是让已经由 Meta 识别、且当前用户有来源读取权的单对象 TXT 或 Markdown 文档能够进入与 PDF 一致的关联、索引、检索、撤权和引用失效流程。原件仍保存在 Business，Knowledge 只保存关联和派生结果，Infra 保存生命周期记录和搜索派生数据。

本阶段不包含以下内容。

- TXT 或 Markdown 上传入口
- 文件名、扩展名、MIME 或文件头的 Knowledge 侧格式识别
- Office、HTML、音视频和图片解析
- 在线协同编辑、文件夹批量上传和跨库搜索
- AI 问答、摘要、OCR 或转写
- Security 公共 owner、action 和快照版本契约的擅自变更

## 2. 当前事实

### 2.1 已有可复用能力

| 能力 | 已有事实 | 复用方式 |
| --- | --- | --- |
| 格式身份 | `common/format` 提供 descriptor、canonical format 和 DocumentTextReader 能力发现 | Knowledge 只消费 Meta 投影的 `format`、`data_type` 和 `layout` |
| 来源目录 | Meta 返回 DataItem 结构、定位和格式事实 | 关联前先核对租户、引擎、数据项、对象类型和单对象布局 |
| 来源读取 | Manager `storage-stream` 可选，System `knowledge/source-stream` 可独立使用 | 通过 `SourceReader`，每次使用当前用户令牌和当前授权复核 |
| 文本解析 | Knowledge 已有 UTF-8、Markdown 清理、行号分块的纯函数 | 只作为受控读取和保护校验之后的格式适配，不作为格式事实源 |
| 检索 | Infra Meilisearch 已支持 Knowledge 关键词检索 | 候选命中后继续复核当前来源权限和 generation |
| 向量 | Inference 是可选模块 | 缺少 Inference 时保持关键词检索，不改变关联和权限路径 |
| 成员权限 | Knowledge 库成员、加入申请和 System 租户权限已存在 | TXT、Markdown 复用当前库成员和来源权限，不复制组织模型 |

### 2.2 不能直接复用的部分

当前公开入库仍是 PDF 专用链路。

- `RequestAccess._source` 使用 `pdf_target`，没有把文本目标送入读取边界。
- `Knowledge.link` 通过 PDF reader 生成页码和坐标，并要求每个片段包含 `page` 与四元 `bbox`。
- `Passage` 和 `LibraryPassage` 将页码和坐标作为必填字段。
- `open_citation` 固定返回 `application/pdf` 和完整 PDF 原件。
- 数据库表名为 `pdf_generation`，当前索引名为 `knowledge_pdf`。
- TXT、Markdown 解析器返回行号定位，不能把它们伪装成 `page=1` 或全页坐标。

因此，单独放宽 `pdf_target`、单独调用文本解析器或仅修改前端选择器，都会形成半接入状态。必须先收口引用契约，再接入统一生命周期。

## 3. 推荐的引用响应契约

### 3.1 响应字段

在保持现有 `generation`、`part`、`text` 和身份字段的基础上，增加格式和可选定位字段。

```json
{
  "generation": "uuid",
  "part": 0,
  "text": "受保护的片段",
  "source_format": "pdf",
  "page": 3,
  "bbox": [0.1, 0.2, 0.8, 0.4],
  "line_start": null,
  "line_end": null
}
```

字段规则如下。

| 字段 | PDF | TXT、Markdown |
| --- | --- | --- |
| `source_format` | `pdf` | `text` 或 `markdown` |
| `page` | 正整数 | `null` |
| `bbox` | 四个 0 到 1 之间的数值 | `null` |
| `line_start` | `null` | 正整数 |
| `line_end` | `null` | 不小于 `line_start` 的正整数 |

服务端必须校验字段组合。客户端不能通过同时提交两种定位来绕过格式约束。`source_digest`、保护修订和内部来源版本只用于服务端绑定和审计，不直接作为用户授权票据返回。

### 3.2 PDF 兼容策略

- 现有 PDF 响应继续提供 `page` 和 `bbox`，值和含义保持不变。
- 新增的 `source_format` 对 PDF 固定为 `pdf`。
- `line_start` 和 `line_end` 对 PDF 返回 `null`。
- 现有客户端只读取原有字段时仍能正常工作。
- PDF 引用回看仍返回 PDF 专用媒体类型，文本引用回看必须使用独立的文本响应语义，不能让客户端根据文件名猜测媒体类型。

### 3.3 文本行号语义

TXT、Markdown 的行号从完整 UTF-8 来源正文的第一行开始计算。Markdown 安全清理可以删除脚本、样式、危险链接和不允许的 HTML，但不能把剩余内容重新编号而失去来源定位。若清理变换改变了文本长度，必须保存受保护文本与来源行号之间的映射，不能用脱敏后字符串偏移冒充原文偏移。

引用交付前仍需重新核验当前用户来源权限、库成员、来源摘要、generation 和 Security 保护状态。索引中的文本不能替代当前原件读取权限。

## 4. 首批 DataItem 范围

首批只开放满足全部条件的已有 DataItem。

1. Meta 已返回完整的 canonical `format`、`data_type` 和 `layout`。
2. `data_type=document` 且 `layout=single`。
3. `format=text` 或 `format=markdown`。
4. DataItem 是已扫描的单对象来源，路径、对象类型、租户和引擎身份均可由 Meta 事实绑定。
5. System 受控来源读取或用户主动选择的 Manager 适配器可在实际打开时复核当前权限和来源版本。
6. Common 已声明可调用的 DocumentTextReader，或 Knowledge 已有经过契约验证的文本适配器。
7. Security 纳管时，完整正文保护结果、来源摘要和保护修订均可证明有效。

以下情况继续拒绝关联或刷新。

- 只有文件名后缀或 MIME，没有 Meta canonical format。
- `data_type`、`layout` 缺失或与单对象文档不符。
- 来源版本漂移、摘要不匹配、保护状态未知或正文被截断。
- DataItem 需要多文件归并、目录 scope 或 Office 内部结构解析。
- Manager 和 System 受控读取都不可用。

首批不开放用户上传。上传、Business 原件发布和 Meta 扫描完成后，用户再从已纳管 DataItem 中主动选择文档。

## 5. 内部适配拆分

公开路由确定后，按下面的内部职责拆分实现。每个阶段都复用已有接口，不建立第二套格式注册或权限判断。

### 5.1 SourceTarget

`RequestAccess.document_target` 负责把 Meta DataItem 转换为受控的 `SourceTarget`，至少包含以下字段。

- tenant、library、engine 和 item
- locator 和 storage reference
- canonical `source_format`
- `data_type` 和 `layout`

它只绑定 Meta 已确认的事实，不根据路径后缀补全格式。SourceReader 接收 SourceTarget 的格式事实，在响应边界拒绝未知格式、编码错误和格式伪装。

### 5.2 解析适配

Knowledge 只负责解析选择和生命周期编排。

- `pdf` 进入现有 WeKnora PDF reader，并生成页码和坐标。
- `text` 和 `markdown` 进入 Common/Meta 适配的 DocumentTextReader，或暂时使用已经验证的纯函数文本适配器。
- 所有格式在分块前完成完整正文保护和摘要核验。
- 解析结果统一转换为带有格式原生定位的内部片段，不能丢失行号、页码或其他格式定位事实。
- Inference 存在时，片段可以进入同一向量化流程。Inference 缺席时直接写关键词索引。

### 5.3 访问与发布边界

读取、解析、向量化、写索引、发布 active、检索交付和引用回看都要重新核验当前用户权限、库成员、来源摘要、generation 和保护修订。普通用户令牌不能替换为服务身份。

旧 generation、旧来源摘要、旧保护修订和迟到写入一律拒绝。撤权先撤下可见性，再清理 Meilisearch 和派生片段。清理未知时保持隔离，不能恢复旧版本或用旧引用交付内容。

## 6. Generation 和 Meilisearch 迁移顺序

### 6.1 需要先决定的公共事项

当前表名 `pdf_generation` 和索引名 `knowledge_pdf` 都带有 PDF 语义。直接新增 `text_generation` 或 `knowledge_text` 会形成第二套生命周期，长期会造成撤权、清理和检索规则分叉。

推荐把统一生命周期命名为 `document_generation`，并为逻辑搜索索引使用统一的 Knowledge 索引标识。具体表名、索引别名和迁移窗口属于公共契约，需要在实现前确认。

### 6.2 建议迁移顺序

1. 先定义 `document_generation` 的字段、状态、唯一当前版本约束和清理回执，不同时开放 TXT、Markdown 和 Office。
2. 以一次性迁移把现有 PDF generation 转换为统一表中的 PDF 记录，保留 generation UUID、digest、parts、模型版本和部署信息。
3. 让 PDF 读写链路切换到统一生命周期，单写单读验证通过后，停止旧表写入，不进行双写。
4. 将 Meilisearch 的物理索引迁移到统一逻辑标识，候选文档继续绑定 generation 和租户、知识库、来源身份。迁移期间不能同时接受新旧索引的未绑定写入。
5. 在统一链路稳定后，加入 TXT 和 Markdown 的格式字段、原生定位和保护修订绑定。
6. 为 TXT、Markdown 做合成关联、刷新、检索、撤权和迟到写回归，再逐项开放实际 DataItem。

如果产品决定先以现有 `pdf_generation` 承载 TXT、Markdown，必须先补充明确的 `source_format` 和定位约束，并记录这是过渡方案。禁止另建 `text_generation` 表或独立索引作为长期实现。

## 7. Security 前置条件

Security 存在时，Knowledge 不能把 Manager 的预览结果或空投影当作保护完成。正式开放文本关联前至少需要确认以下公共契约。

- Knowledge 是否作为独立 Security owner 加入部署启用清单。
- `index` 和 `delivery/read` 是否使用区分的 action 名称。
- 完整正文的 `text_snapshot_hash` 是否升级为绑定 parser、normalization 和截断状态的版本二快照。
- 保护规则如何表示完整正文、受保护分块、引用定位和长度变化后的映射。
- Security feed 过期、空同步、enrolling、releasing、未初始化和未知外部清理状态的拒绝矩阵。

在这些事实不可证明时，关联、刷新、检索和引用交付必须 fail-closed。没有 Security 部署时也不能从 Manager 缺席、空表或断连推断“已保护”或“无命中”。

## 8. 合成测试矩阵

### 8.1 事实和目标绑定

- Meta 返回 `text` 或 `markdown`、`document`、`single` 时生成正确 SourceTarget。
- 缺失格式、错误 data type、错误 layout、未知格式或路径冲突时拒绝。
- 文件后缀与 Meta canonical format 不一致时，以 Meta 事实为准，SourceReader 拒绝内容伪装。
- 多租户、错误 engine、错误 item 和非 object DataItem 均拒绝。

### 8.2 解析和定位

- TXT 的 UTF-8、BOM、空文档、NUL、无效编码和控制字符矩阵。
- Markdown 的脚本、样式、危险链接和 HTML 清理矩阵。
- 分块跨空行和长度边界时，`line_start`、`line_end` 保持原始来源行号。
- PDF 仍要求合法 page 和 bbox，文本不得伪造 PDF 定位。
- 解析结果的 `source_format` 与 Meta 事实不一致时拒绝。

### 8.3 生命周期和权限

- 无 Manager 时通过 System source-stream 完成合成读取。
- 无 Inference 时关键词检索仍成功，向量路径不可调用。
- 读源、解析、写索引、发布 active、检索和引用交付各边界撤权，均不得留下 active 可见版本。
- 来源摘要变化、库成员撤销、Security 保护修订变化和 generation 变化时，旧引用和旧候选均拒绝。
- 旧 writer 迟到发布时拒绝，清理回执可重放且未知状态保持隔离。

### 8.4 公开响应

- PDF 客户端继续得到既有 page、bbox 和 PDF 媒体类型。
- TXT、Markdown 返回 source_format 与行号字段，page、bbox 为 null。
- 缺失或混合定位字段返回 400，不泄露正文。
- 文本引用回看只交付当前授权范围内的受保护片段或格式明确的文本响应。

## 9. 实施门槛和下一步

本计划完成后，仍需先确认三个公共决定。

1. 引用响应是否采用 `source_format`、可空 `page`、可空 `bbox`、`line_start` 和 `line_end`。
2. 首批是否只开放已经由 Meta 扫描的单对象 `text` 与 `markdown` DataItem。
3. 是否先完成 `document_generation` 统一迁移，再开放 TXT、Markdown，或者明确一个有期限的 PDF 表过渡方案。

确认后可以并行开展以下实现。

- Common/Meta 适配会话确认 DocumentTextReader 的真实消费入口和定位结果。
- Knowledge 会话实现 SourceTarget、解析选择和合成生命周期测试。
- Security 会话确认 owner、action、快照和 fail-closed 矩阵。
- PR 合并会话维护依赖顺序和独立门禁，不在未确认公共契约前换载文本真实链路。

在用户确认前，安全可交付范围只有纯函数解析、格式事实绑定、引用字段验证和合成测试。不得开放 TXT 或 Markdown 的真实关联、检索或原件回看路径。
