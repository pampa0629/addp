# TXT 与 Markdown 引用定位契约待确认设计

## 1. 结论

Knowledge 当前已经有 TXT、Markdown 的安全解析器，但公开入库链路仍按 PDF 设计。直接把文本解析器接到现有 API 会遇到引用定位契约不一致，因此本轮不做半接入，也不使用固定的 `page=1` 或全页 `bbox` 伪造文本定位。

推荐先扩展统一引用响应，使 PDF 保持现有页码和坐标，TXT、Markdown 使用来源格式和行号定位。设计确认后再实现读取、解析、索引和引用回看的一致链路。

## 2. 当前链路事实

当前代码的职责边界如下。

1. `SourceReader` 已能校验 PDF、TXT、Markdown 的响应长度和编码；允许的格式由 Meta canonical format 显式传入，`storage_ref` 后缀不承担格式识别职责。
2. `RequestAccess.pdf_target` 仍要求 Meta 数据项是单文档 PDF，并生成与 `item_type=object` 或 `item_type=file` 对应的来源目标。
3. `Knowledge.link` 使用 PDF reader 回调，入库前要求每个分块包含 `page`。Reader 提供文字矩形时校验四元 `bbox`，只返回页码时保留 page-only 定位。
4. `Hit`、`Passage` 和 `LibraryPassage` 都要求 `page`，`bbox` 可为空以表达 Reader 没有文字矩形的原生结果。
5. `text_parser.parse_text` 生成的是 `line_start` 和 `line_end`，并没有 PDF 页码和坐标。
6. 索引与撤权流程已经可以复用文本分块，但引用回看和响应模型尚未表达文本行号。

因此，单独放宽 `pdf_target` 或单独调用 `parse_text` 都不能形成完整可用功能。

## 3. 推荐的统一引用模型

在保持 PDF 客户端兼容的前提下，引用响应增加以下可选字段。

```json
{
  "source_format": "pdf | text | markdown",
  "page": 3,
  "bbox": [0.1, 0.2, 0.8, 0.4],
  "line_start": null,
  "line_end": null
}
```

字段约束如下。

- `source_format=pdf` 时，`page` 必须存在，`bbox` 在 Reader 提供文字矩形时存在，否则为空，`line_start` 和 `line_end` 为空。
- `source_format=text` 或 `source_format=markdown` 时，`line_start` 和 `line_end` 必须存在，`page` 和 `bbox` 为空。
- `line_start`、`line_end` 使用从 1 开始的原始 UTF-8 文本行号。
- `line_end` 不得小于 `line_start`。
- 文本分块经过 Markdown 安全清洗后，行号仍绑定清洗前的来源行，清洗操作只移除内容，不重排剩余行。
- 所有格式都继续绑定 `source_digest`。来源摘要变化时引用立即失效。

推荐把 `source_format` 和定位字段放在现有 `Passage`、`LibraryPassage` 响应中，并让 `page`、`bbox` 改为可空字段。PDF 客户端仍收到原来的值，文本客户端可以根据格式选择行号展示。

## 4. 完整实现链路

### 4.1 读取目标

复用 Meta 的当前 DataItem 和 System 受控来源读取。`RequestAccess` 应把数据项格式转换为明确的内部 `SourceTarget`，至少包含来源定位、存储引用和 `source_format`。

允许的首批格式只有 PDF、TXT 和 Markdown。路径、对象类型、布局、租户和当前用户权限仍按现有规则核验。Manager 继续是可选适配器，不能成为必选依赖。

### 4.2 解析选择

- PDF 使用现有 WeKnora reader，并生成页码和坐标。
- Meta 的 TXT canonical format 使用 `text`。当前纯函数解析器内部仍以 `txt` 表示该格式，但这个内部拼写不能泄漏到来源、索引或公开引用契约。
- Markdown 使用 `parse_text(..., "markdown")`。
- 文本解析前后各执行一次当前来源授权和摘要复核。
- Inference 存在时，文本分块可复用同一向量化流程。Inference 缺席时保持关键词检索。

### 4.3 索引和撤权

索引文档继续绑定租户、知识库、引擎、DataItem、generation 和来源摘要。检索候选返回前继续核验当前 active generation 和当前来源授权。撤权时清理文本和 PDF 的同一 generation，不保留绕过权限的历史文本。

### 4.4 引用回看

引用回看继续返回受保护的原件片段或来源定位。文本引用只能返回当前授权范围内的行号和片段，不能因为索引中已有文本就绕过原件读取和 Security 保护状态核验。

## 5. 为什么不能伪造 page 和 bbox

把每个文本分块映射到 `page=1` 和全页 `bbox` 会造成三个问题。

- 前端无法区分真实 PDF 坐标和文本行号，引用回看会定位到错误位置。
- 审计和撤权无法证明引用对应的原始行范围。
- 后续合并 PDF、TXT、Markdown、HTML 时会形成不可维护的假定位兼容分支。

因此，文本必须使用明确的行号定位字段。

## 6. 数据库影响

现有 `pdf_generation.parts` JSON 已能保存扩展后的 `location` 对象，首版可以不做数据库迁移，只扩展 JSON 结构和响应模型。后续支持 Office、HTML、音视频时，应把表名从 `pdf_generation` 迁移到统一的 `document_generation`，这属于独立迁移任务，不能在本切片中顺带完成。

## 7. 验证范围

实现前应补充以下合成测试。

- TXT、Markdown 来源目标校验。
- 非 UTF-8、危险 Markdown HTML、非法链接和摘要变化拒绝。
- PDF 引用仍要求页码和坐标。
- TXT、Markdown 引用要求行号并拒绝缺失定位。
- 无 Manager 时使用 System SourceReader。
- 撤权后 PDF、TXT、Markdown 的检索和引用均 fail-closed。
- Inference 缺席时文本仍可用关键词检索。

本设计不改变权限名称，不新增服务身份，不改变 Business 原件和 Infra 派生数据的存储边界。
