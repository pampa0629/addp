# TXT 与 Markdown 公共接口契约评估

本文承接以下已有设计，不重复维护解析器和引用定位的详细规则。

- [TXT 与 Markdown 公开关联接口设计](TXT与Markdown公开关联接口设计.md)
- [TXT 与 Markdown 引用定位契约待确认设计](文本与Markdown引用定位契约待确认设计.md)
- [格式识别与解析复用契约](格式识别与解析复用契约.md)

本文用于冻结首批公共接口的实施边界，记录迁移影响和验收入口。它不直接开放接口，也不改变数据库、权限或 Security 公共契约。

## 1. 首批能力范围

首批文本能力限定为关联已经存在于 Business、并且已经由 Meta 识别的单文档 DataItem。来源可以是公开支持矩阵中的对象或文件适配器。Knowledge 复用以下既有事实和能力。

| 事项 | 首批契约 |
| --- | --- |
| 原件归属 | Business 保存唯一原件，Knowledge 不上传和复制原件 |
| 格式事实 | 使用 Meta canonical `format=text` 或 `format=markdown`、`data_type=document`、`layout=single` |
| 原件读取 | 通过 System `knowledge/source-stream` 和现有 SourceReader，按当前用户 Bearer、`object`/`file` locator 读取 |
| 解析能力 | 使用 Common/Meta reader 和 Knowledge 已有 `parse_document_version` 内部适配 |
| 索引 | 复用现有 Meilisearch、generation、撤权和清理流程 |
| 推理 | Inference 存在时按既有能力发现接入，缺席时继续使用关键词检索 |
| 预览 | Manager 作为可选入口，Knowledge 不依赖 Manager 存在 |

文件名、MIME、`storage_ref` 后缀和上传目录不能成为 Knowledge 自己的格式判断来源。Meta facts 不完整、来源版本不明、结构不满足单文档要求时，关联操作拒绝。

## 2. 推荐的路由适配

首批保留现有 PDF 路由和响应结构，新增文本专用适配路由。适配路由只负责格式校验、调用统一内部 generation 和组织文本响应。解析、索引、撤权、权限复核和失败清理保持一个实现。

| 方法 | 路径 | 权限 | 结果 |
| --- | --- | --- | --- |
| POST | `/{library}/engines/{engine}/items/{item}/text-link` | `knowledge.library.update` | 返回文本 generation |
| POST | `/{library}/engines/{engine}/items/{item}/text-generations/{generation}/refresh` | `knowledge.library.update` | 返回新的文本 generation |
| POST | `/{library}/engines/{engine}/items/{item}/text-search` | `knowledge.library.read` | 返回文本片段和行号引用 |
| GET | `/{library}/engines/{engine}/items/{item}/text-generations/{generation}/citations/{part}` | `knowledge.library.read` | 返回当前授权范围内的受保护文本片段 |
| DELETE | `/{library}/engines/{engine}/items/{item}/text-generations/{generation}` | `knowledge.library.update` | 撤出 generation 并清理索引 |

文本写操作仍需在实际读取、解析、索引写入和发布位置复核来源权限、库成员、generation 和 Security 状态。Meta 目录可见权和来源内容可读权继续分别核验。

## 3. 文本响应和错误契约

PDF 的 `page` 与 `bbox` 结构保持现状。文本响应使用文本定位字段，不能把文本分块伪装成 PDF 页码和坐标。

```json
{
  "generation": "uuid",
  "part": 0,
  "text": "第二段内容",
  "source_format": "text",
  "location": {
    "type": "text",
    "line_start": 3,
    "line_end": 3,
    "source_digest": "sha256"
  }
}
```

Markdown 使用相同的 `line_start` 和 `line_end`。行号从一开始，引用绑定原始来源行。Markdown 安全清洗可以移除内容，剩余行的来源行号保持稳定。

首批错误分类沿用 ADDP API 响应规范，建议固定以下业务类别，具体错误码在 API 契约冻结时登记。

| 类别 | 触发条件 | 处理结果 |
| --- | --- | --- |
| `source_format_rejected` | Meta format、data_type 或 layout 不符合首批条件 | 拒绝关联 |
| `source_version_changed` | 读取前后 source digest 或 Meta snapshot 变化 | 放弃本次 generation |
| `source_access_denied` | 当前用户或库成员失去来源权限 | 拒绝读取、检索和引用 |
| `text_location_invalid` | 分块缺少有效行号或行号无法映射 | 拒绝发布 |
| `generation_stale` | 迟到 writer、旧 generation 或旧索引候选 | 隔离并拒绝交付 |
| `protection_unavailable` | Security 已纳管但保护投影缺失、过期或不一致 | fail-closed |

## 4. Generation 演进和迁移建议

当前表名为 `pdf_generation`，内部状态已经可以承载 generation 生命周期。建议分两阶段演进。

### 阶段一

先完成文本内部适配和合成回归，保持 PDF 表、PDF 路由和现有 JSON parts 结构。文本解析结果继续通过内部 `ParsedDocument` 和 `as_index_parts()` 进入统一 writer 边界。这个阶段不开放正式文本路由，也不执行数据库迁移。

### 阶段二

在公共契约冻结后，将内部记录抽象为 `document_generation`。迁移需要在受控事务内完成以下检查。

1. 为现有 PDF generation 建立唯一 active generation 映射。
2. 保留 generation、digest、状态、parts、失败原因和外部索引清理事实。
3. 为文本记录绑定 canonical format、parser identity、source snapshot 和定位类型。
4. 迁移过程中拒绝旧 writer 迟到发布，完成旧索引清理后再确认新记录。
5. 回读现有 PDF 检索、引用和撤权结果，确保 PDF 客户端不感知内部表名变化。

表名迁移属于公共契约和数据库迁移事项。它与 Security owner/action、text snapshot v2 一起单独评审，不能随文本路由实现顺带完成。

## 5. Security 边界

Security 启用时，Knowledge 只消费 Security 明确提供的 Knowledge owner/action 投影。Manager 的 search_index 规则和预览回执不作为 Knowledge 的保护证明。

正文保护必须发生在完整 canonical text 上，随后再生成分块、上下文、搜索文档和模型输入。保护改变长度时，引用保存来源行号和受保护文本范围的独立映射。保护状态缺失、快照不一致、版本过期或撤权在途时，关联、刷新、检索和引用全部拒绝。

Security 未启用时，Knowledge 仍然执行来源授权、库成员和 generation 复核。Knowledge 不从空投影、断连或 Manager 缺席推断保护状态。

## 6. Swagger 和客户端影响

正式路由冻结后，按 ADDP Swagger 指南同步以下内容。

- FastAPI 真实路由和请求、响应模型
- Knowledge `backend/openapi.json`
- 中英文 operation summary 和 description
- `knowledge.library.read`、`knowledge.library.update` 既有权限声明
- Console 文本关联、搜索和引用组件的调用方
- 路由覆盖和授权声明检查

设计阶段不修改 OpenAPI 产物。路由实现合入时必须通过标准 `scripts/swagger/gen-swagger.sh knowledge` 和覆盖检查，生成结果随代码提交。

## 7. 最小验收门槛

公共路由进入实现前，内部合成测试应覆盖以下场景。

- TXT、Markdown 的 Meta facts 和 SourceReader 响应校验
- BOM、CRLF、空文档、危险 Markdown 和超长文档
- digest 漂移和来源版本变化
- 文本行号引用缺失或逆序时拒绝发布
- 无 Manager、无 Inference 时仍可建立关键词索引
- 读源、解析、索引写入、发布和交付前撤权均 fail-closed
- 旧 generation、旧 digest、旧 protection revision 的候选和引用均拒绝
- 现有 PDF 路由、页码坐标和撤权测试保持通过

通过合成门槛后，再安排受控 PostgreSQL、普通 Chrome 和真实合成文档验收。浏览器成功不能代替权限、迁移和 Security 直接门禁。

## 8. 待冻结的公共决定

开始公开文本路由前需要冻结以下决定。

1. 首批是否只允许关联已有 Meta DataItem，上传能力另行规划。
2. 是否采用文本专用路由，并保持 PDF 路由不变。
3. 是否按阶段二将 `pdf_generation` 迁移为 `document_generation`。
4. Security 是否采用带 parser 和 normalization 身份的 text snapshot v2。
5. 文本引用的受保护范围映射如何进入正式响应。

在决定冻结前，继续推进内部 parser、SourceReader、generation 和合成测试，保持现有 PDF 上线路径稳定。
