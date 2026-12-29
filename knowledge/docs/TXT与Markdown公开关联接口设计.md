# TXT 与 Markdown 公开关联接口设计

## 设计目标

本设计只讨论把已经存在于 Business、并且已经由 Meta 识别的 TXT 或 Markdown 数据项关联到知识库。Knowledge 不负责上传原件，不保存第二份业务原件，也不维护自己的格式注册表。

首批能力需要满足以下条件。

- 复用 System 的当前用户身份、租户和来源授权
- 复用 Meta 的 `format`、`data_type`、`layout` 和数据项身份事实
- 复用现有 `SourceReader` 和 System `knowledge/source-stream`
- 没有 Manager 时仍可使用受控 System 读取
- 没有 Inference 时仍可使用关键词检索
- 保持现有 PDF 路由和 PDF 响应结构不变
- Security 纳管时遵守完整正文保护和引用交付契约

## 当前实现状态

Knowledge 保留既有 PDF 路由和 `pdf_generation` 表名，新增 `source_format` 事实并通过同一 generation 生命周期承载 TXT 与 Markdown。PostgreSQL 迁移 `000004_text_document_generation.sql` 为历史行补充 `pdf` 默认值，并约束为 Meta canonical format。

- `pdf_target` 只接受 Meta `format=pdf`
- `SourceReader` 已改为显式接收 Meta canonical format；响应只按 `pdf`、`text` 或 `markdown` 的内容契约校验，不把 `storage_ref` 后缀当作第二套格式事实
- `pdf_generation` 的分块验证要求 `page` 和 `bbox`
- `Passage` 响应要求 `page` 和 `bbox`
- `open_citation` 固定返回 `application/pdf` 和完整原件

TXT 和 Markdown 复用 `document_ingest.parse_document_text`、`DocumentVersion`、`ParsedPart` 和行号定位，已接入统一 generation 生命周期。它们不进入 PDF 路由，引用回看返回文本片段和行号，不伪造页码。

## 已实现的最小公共 API

为了保持现有 PDF 客户端不变，建议先增加文本专用的路由适配层。路由适配层调用统一的内部 generation 生命周期，不能复制一套索引、撤权和清理逻辑。

| 方法 | 路径 | 作用 |
| --- | --- | --- |
| POST | `/{library}/engines/{engine}/items/{item}/text-link` | 关联一个 Meta 已识别的 `text` 或 `markdown` 数据项 |
| POST | `/{library}/engines/{engine}/items/{item}/text-generations/{generation}/refresh` | 按当前来源版本重建文本版本 |
| POST | `/{library}/engines/{engine}/items/{item}/text-search` | 返回文本片段和行号引用 |
| GET | `/{library}/engines/{engine}/items/{item}/text-generations/{generation}/citations/{part}` | 返回当前仍有权访问的受保护文本片段 |
| DELETE | `/{library}/engines/{engine}/items/{item}/text-generations/{generation}` | 撤出文本版本并清理搜索索引 |

所有写操作继续使用 `knowledge.library.update`，读取和检索继续使用 `knowledge.library.read`。Meta 目录读取和当前来源内容权限仍在实际操作处复核，不新增 Knowledge 专用的原件读取权限。首批接口只接受 Meta 已识别的 Business DataItem，Knowledge 不提供原件上传。

## 来源和格式边界

### Meta 事实

文本关联只能接受以下 Meta canonical facts。

| 字段 | 要求 |
| --- | --- |
| `item_type` | `object` 或 `file`（分别对应对象存储和受控文件存储） |
| `data_type` | `document` |
| `layout` | `single` |
| `format` | `text` 或 `markdown` |

Knowledge 不从文件名、MIME 或 `storage_ref` 后缀重新推断格式。Meta facts 不完整、来源版本不明或结构不是单文档时直接拒绝。

### SourceReader

当前 `SourceReader.read` 显式接收已经由 Meta 确认的 canonical format，响应校验按该格式的内容契约处理。`storage_ref` 仅用于精确定位，不能作为格式事实或 Knowledge 自有格式注册表。

System source-stream 继续使用当前普通用户 Bearer、精确 locator 和 storage_ref。读取前后复核来源授权和保护状态。Knowledge 不持有 Business 存储凭据，也不缓存正文。

### 解析和保护顺序

1. 读取当前 Meta 数据项并核对 canonical facts
2. 通过 SourceReader 取得当前用户获准的完整正文和 source digest
3. 调用 Common/Meta reader 或当前已批准的内部适配边界
4. 在分块前验证完整正文、source digest、`truncated=false` 和格式原生定位
5. Security 启用时在完整 canonical text 上完成保护，再生成分块、搜索文档和模型输入
6. 发布前重新核对来源、库成员、generation、保护投影和索引写入状态

Security 关闭时仍需做来源权限和版本核验。不能从 Security 断连、空投影或 Manager 缺席推断未纳管。

## 统一内部生命周期

本轮不新增只服务 TXT/Markdown 的第二套 generation 表。当前 `pdf_generation` 表通过 `source_format` 字段承载通用 generation，保留现有表名和 PDF API 响应结构。后续如果需要消除历史命名，再单独安排可回滚迁移，不在本轮混入。

通用记录至少需要包含以下字段。

| 字段 | 作用 |
| --- | --- |
| `tenant`、`library`、`engine`、`item` | 来源和知识库身份 |
| `generation`、`state`、`writer_open` | 版本发布、撤出和迟到写控制 |
| `format` | Meta canonical format |
| `source_digest` | 原始字节摘要 |
| `text_snapshot_hash` | 绑定 parser 与 normalization 身份的完整规范化正文快照摘要（document text snapshot v2） |
| `parser_id`、`parser_version` | 解析器身份 |
| `parts` | 经过保护和定位校验的索引分块 |
| `profile`、`model_version`、`deployment` | 可选 Inference 版本事实 |
| `failure_code` | 可审计的失败类别 |

迁移时要在一个受控事务中转换现有 PDF 记录，核对唯一 active generation 和索引清理。这个迁移属于公共契约，开始实现前需要单独确认迁移策略。

## 文本引用响应

现有 PDF `Passage` 保持 `page` 和 `bbox` 结构不变。文本专用响应使用独立的 `TextPassage`。

```json
{
  "generation": "uuid",
  "part": 0,
  "text": "第二段内容",
  "location": {
    "type": "text",
    "line_start": 3,
    "line_end": 3,
    "source_digest": "sha256"
  }
}
```

Markdown 也使用 `line_start` 和 `line_end`，不伪造页码。Security 纳管后，`text` 必须是受保护片段，来源行号与受保护文本范围需要独立映射。完整 PDF 或完整原始文本不能通过旧 citation 路径回看。

## 最小合成验证

公开接口实现前，先用合成数据验证以下场景。

1. 无 Manager、无 Inference 时，System source-stream、Meta facts 和文本 parser 可以建立 TXT 与 Markdown 的内部 generation
2. digest 不一致、Meta `data_type` 不是 `document`、`layout` 不是 `single` 或 format 不是 `text`/`markdown` 时拒绝
3. 危险 Markdown 链接经过安全清理，跨块敏感内容不会因为切块而漏检
4. 撤权发生在读取、解析、索引写入和发布前任一边界时，不产生 active generation 或可见搜索文档
5. 旧 generation、旧 source digest 和旧保护版本的检索和引用全部拒绝
6. 现有 PDF 路由、PDF 响应和 PDF 合成测试保持不变

这些测试只能使用 HTTP、Meta、Search 和 Business Source 的替身，不能读取真实业务原件，也不能代替最终 PostgreSQL、浏览器或 Hosted 验收。

## 后续公共决定

首批文本关联已采用新增文本路由、复用现有 generation 表并只关联 Meta DataItem 的方案。后续仍需独立评审以下能力，不影响当前 TXT/Markdown 关键词检索交付。

- 是否将历史 `pdf_generation` 更名为 `document_generation`
- Security 纳管后的 `text_snapshot_hash v2` 和保护片段映射
- 文本批量导入、文件夹导入和在线协同文档
