# Common 与 Meta 文档解析能力接入设计

## 结论

Knowledge 不应在 Python 服务中复制 TXT、Markdown、DOCX 或 PPTX 的格式识别和正文解析。
ADDP 已在 `common/format` 提供 canonical format descriptor、`GetDocumentTextReader` 和
能力快照，Meta 扫描链已经按 DataItem 的规范格式调用这些 reader。Knowledge 应复用同一
事实和 reader 结果，再执行自己的权限复核、版本绑定、分块、索引和引用发布。

## 现有能力盘点

- `common/format.DetectFormat` 统一处理文件名、MIME、内容签名和已注册插件识别。
- `common/format.GetFormatDescriptor` 提供 format、data type、layout 和识别事实。
- `common/format.GetDocumentTextReader` 提供文档正文读取。当前已有 `text`、`markdown`、
  `json`、`docx`、`pptx` 和 XML 等 reader。PDF 目前只有文档信息 provider，没有
  `DocumentTextReader`，继续使用现有 PDF reader 链路。
- Meta `scanprocessor.extractCatalogDocumentText` 和 `ItemRefreshRuntime` 已按 DataItem 的
  canonical format 调用 `DocumentTextReader`，并记录 reader 是否可用、是否截断和提取状态。
  这证明 Meta/Common 是格式能力的唯一实现入口。
- Knowledge 当前已通过 Meta facts 和受控 SourceReader 提供 TXT/Markdown 的公开
  `text-link`、`text-search` 以及文本引用回看，仍复用统一 generation 生命周期。
  Python `text_parser.py` 目前承担这两个格式的安全规范化和分块，不能继续扩展为第二套
  格式注册表。后续接入 Common/Meta 的 Go reader 结果时，应替换这段解析实现，保持同一
  公开接口、行号定位和权限屏障。`reader.py` 的 PDF 适配保持现有受控链路。

## 推荐的调用边界

当前已补充 `knowledge/backend/document_reader_contract.py` 作为合成契约边界。它只接收
Common/Meta 适配器已经返回的 canonical `format`、完整正文摘要、`truncated` 标志和格式原生
定位，不包含格式注册表或解析器。TXT/Markdown 已有公开关联，但当前生产路径仍使用安全的
Python 文本规范化；正式 Go 适配器接入后，应先把 JSON 结果转换为该契约，再执行 Meta 事实、
摘要和截断校验。DOCX、PPTX 等其他格式仍未开放正式入库。

### 第一阶段：先消费 Meta 事实

Knowledge 从 Meta 获取 DataItem 的 `format`、`data_type`、`layout` 和原件摘要，并在进入
任务时校验它们。格式不明、不是 `document` 或不是支持的布局时拒绝。Knowledge 不从
`storage_ref` 的扩展名重新推断格式。

### 第二阶段：解析能力走 Go 适配边界

Python Knowledge 继续承担索引生命周期和 WeKnora 编排。Common 现在提供
`ReadDocumentTextResult` 这一层薄适配，它接收已经由 System/Meta 授权的完整字节和
canonical format，调用 `GetDocumentTextReader`，并返回 canonical format、完整源字节
`source_digest`、受限正文和 `truncated`。该适配只负责复用 Common reader 和绑定摘要，
不访问引擎、不保存业务存储凭据，也不代替当前用户做授权。

格式原生定位仍由上层适配边界负责。只有当定位能够稳定映射到正文时，才把结果转换为
`document_reader_contract.py` 要求的 `parts`。在定位适配完成前，Knowledge 不得因为只有
正文和摘要就发布可回看的索引。

适配边界可以先作为 Knowledge 内部进程组件，再根据部署成本决定是否并入现有 Meta 进程。
不建议新增独立格式服务。若 Python 与 Go 的进程边界尚未具备稳定生命周期入口，先完成
合成契约和接口定义。TXT、Markdown 的公开接口可以继续使用当前受控实现，待 Go reader
适配完成后无破坏地替换内部解析步骤；DOCX、PPTX 仍暂不开放正式入库。

### 第三阶段：保护后再分块和发布

1. 受控读取端点按当前用户复核源权限、Security 投影和版本摘要。
2. Go reader 读取完整正文，输出格式原生定位，并返回是否截断。
3. Security 对同一完整正文完成保护检查。检查失败、正文截断或摘要不一致时拒绝。
4. Knowledge 从保护通过的正文生成分块、引用和索引，发布前再次复核。
5. 撤权或版本变化时按现有 generation 生命周期撤下索引和引用。

## 各格式的首批范围

| 格式 | Common reader | Knowledge 首批策略 | 引用定位 |
| --- | --- | --- | --- |
| `text` | 已有 | 已开放 `text-link`、`text-search`，统一 generation；待真实 DataItem 和权限回归 | `line_start`、`line_end` |
| `markdown` | 已有 | 已开放 `text-link`、`text-search`，统一 generation；待真实 DataItem 和权限回归 | `line_start`、`line_end`，不伪造页码 |
| `docx` | 已有 | 复用 reader，先验证正文和相关部件边界 | reader 提供的结构定位，无法稳定定位则拒绝引用 |
| `pptx` | 已有 | 复用 reader，先验证页、备注和批注边界 | 仅使用真实页或结构定位 |
| `pdf` | 暂无 Common `DocumentTextReader` | 保持现有 PDF reader | `page`、`bbox` |
| `rtf`、`wps` | 当前无 reader | 暂不纳入 Knowledge 正式入库 | 继续使用现有预览或原始内容通道 |

## 禁止的实现方式

- 在 Knowledge 中维护后缀、MIME、magic bytes 或格式插件的复制表。
- 让 Python parser 按文件名自行决定格式。
- 让 Manager 是否部署来决定格式能力。
- 直接复用 Meta 的提取标志作为正文副本。Meta 当前只投影提取状态和摘要，不替代受保护正文读取。
- 在没有稳定定位或正文被截断时生成可回看的引用。

## 下一步

1. 先让 PR #1102 固化 Meta format facts 的消费边界。
2. 在独立合成测试中定义 Go 适配边界的输入、输出、摘要和截断契约，并将其接入现有
   TXT/Markdown generation 流程。
3. 由 PR 合并会话完成换载后，对 TXT/Markdown 执行真实 DataItem 和权限回归；当前已有
   合成测试不能替代真实来源、撤权和 Security 验证。
4. 只有权限、保护和引用定位契约全部闭合后，才实现 DOCX、PPTX 等后续格式入库任务。
