# Knowledge 统一 document_generation 生命周期实施计划

## 目的

Knowledge 当前公开接口、数据库表和搜索索引以 PDF 为中心。TXT 与 Markdown 已具备 Meta 事实校验、来源读取和行号分块的内部边界，但还没有进入公开关联链路。

本计划把现有 PDF 生命周期逐步抽取为统一的 `document_generation` 内部能力，保持 PDF 客户端和现有权限语义不变，再按确认后的公共契约开放 TXT 与 Markdown。计划不新增第二套版本、撤权、清理或索引发布逻辑。

## 当前事实

| 层次 | 当前实现 | 需要收口的边界 |
| --- | --- | --- |
| 来源身份 | `Document` 使用租户、知识库、引擎和 DataItem 编号 | 统一使用 Meta 已确认的 `FormatFacts` 和来源版本事实 |
| 版本表 | PostgreSQL `pdf_generation` 保存状态、摘要、分块和模型事实 | 让表的内部语义覆盖文档格式，不改变现有 PDF 路由 |
| 解析 | PDF 使用固定 WeKnora/DocReader，TXT 与 Markdown 使用内部合成解析边界 | 由格式适配器选择 Common/Meta 已声明的 reader，生命周期不关心具体格式 |
| 分块 | `parts` 为 JSON，PDF 定位使用页码和边框，文本定位使用行号 | 统一保存带格式标识的定位对象，拒绝伪造 PDF 定位 |
| 搜索 | `knowledge_pdf` 索引固定，候选只返回分块编号 | 先保持物理索引不变，增加格式和 generation 约束，待迁移窗口再评估重命名 |
| 权限 | 每个读写边界复核当前普通用户、库成员和来源摘要 | 继续复用 System、Meta、Security 和现有 `Access`，不由服务身份代读 |

## 目标边界

1. Business 继续保存唯一业务原件，Knowledge 只保存关联、生效版本和派生索引。
2. System、Meta 是 Knowledge 的最低运行依赖。Manager、Inference 和 Security 仍是可选模块。
3. 格式事实和正文解析能力只来自 Common/Meta。Knowledge 不按扩展名、MIME 或文件名维护格式表。
4. PDF 的公开路由、响应结构、页码和 `bbox` 继续可用。
5. TXT、Markdown 使用真实行号定位，不把文本伪装成一页 PDF。
6. Security 公共 owner、动作名称和文本快照版本确认前，不开放受保护文本交付路径。

## 实施阶段

### 阶段一　冻结当前 PDF 事实

先以当前主线的合成测试和数据库结构作为迁移基线，记录以下内容。

- `pdf_generation` 的状态集合、唯一 active/building 约束和失败记录。
- 关联、刷新、检索、引用回看、解绑和清理的事务边界。
- `knowledge_pdf` 的主键、过滤字段和向量配置。
- PDF API 的 OpenAPI 响应和前端调用路径。
- 现有 WeKnora 版本、overlay 修订和 DocReader 版本。

该阶段只补测试或台账，不改变表名、索引名和公开 API。

### 阶段二　抽取内部通用目标和适配器

在现有 `document_target` 基础上建立内部格式适配器接口。适配器只负责格式事实、解析、定位校验和可选保护结果，生命周期服务负责版本和发布。

适配器至少提供以下能力。

- 校验 Meta `format`、`data_type`、`layout` 和来源版本。
- 从受控 `SourceReader` 取得当前用户获准的完整字节或正文结果。
- 生成带 `source_format`、摘要和真实定位的 `ParsedPart`。
- 在分块前报告完整正文、截断状态和保护投影事实。
- 对 PDF 强制要求页码和四元 `bbox`，对 TXT/Markdown 强制要求 `line_start` 和 `line_end`。

适配器不能持有 Business 存储凭据，也不能改变库成员和来源权限判断。PDF 适配器先保持原有调用链，文本适配器先只用于合成测试。

### 阶段三　统一内部 generation 服务

把当前 `Knowledge.link`、`refresh`、`search`、`open`、`unlink` 和 `collect` 中与格式无关的部分抽出为统一服务。

统一服务负责以下事项。

- 创建、替换、发布和撤出 generation。
- 对 building、active、failed、retired 状态做一致处理。
- 在读源、解析、向量化、索引写入、发布、检索交付和引用回看前后重核授权和来源摘要。
- 拒绝旧 generation、旧摘要和迟到 writer 的发布。
- 记录索引投递和清理状态，未知远端状态保持隔离。
- 调用格式适配器生成 parts，并把格式特有定位交给响应适配器。

这一阶段不增加公开文本路由。PDF 路由先改为调用统一服务，再用现有响应模型输出，确保客户端行为保持不变。

### 阶段四　数据库迁移

数据库迁移必须一次完成并可验证回滚，禁止长期双写或保留两套生命周期。

推荐迁移顺序如下。

1. 在干净安装的 schema 中直接使用 `document_generation` 作为内部表名。
2. 既有安装在维护窗口内把 `pdf_generation` 原子重命名为 `document_generation`，同时重命名唯一索引和授权对象。
3. 将旧记录的格式设为 `pdf`，把已有 `digest` 迁移为 `source_digest`，补齐 WeKnora parser 身份和已知版本。无法证明 parser 或来源版本的记录保持不可发布，不能猜测填充。
4. 增加 `format`、`parser_id`、`parser_version`、`normalization_profile` 和可选 `text_snapshot_hash` 字段。新记录必须满足格式适配器的约束。
5. 将所有后端查询、安装脚本、清理脚本、测试夹具和权限授予改为统一表名后，再删除旧名称的兼容入口。

迁移前必须核对 active/building 记录数量、索引文档数量和未完成清理任务。迁移过程中不读取真实业务原件，不用旧索引命中证明迁移成功。

### 阶段五　搜索索引收口

首轮不因为表名统一而复制索引。继续使用现有 `knowledge_pdf` 物理索引，增加 `format` 字段并保证每个查询都按租户、库、DataItem、generation 和当前 active 状态过滤。这样可以避免重复保存派生文本。

只有在需要对外发布通用索引名称时，才另开维护窗口执行以下步骤。

1. 创建新的通用索引并锁定 schema。
2. 从当前 active generation 的受保护 parts 重建文档，不重新读取 Business 原件。
3. 对租户、库、generation、文档数量和删除回执做逐项校验。
4. 切换配置和服务后观察检索、撤权和清理结果。
5. 确认旧索引无在途写入后再删除旧索引。

在此之前不引入第二个长期索引，也不把 Meilisearch、PostgreSQL 或 pgvector 的职责混成新的存储层。

### 阶段六　开放 TXT 与 Markdown

以下公共决定确认后，才实现正式路由。

- 文本是否采用独立路由，同时保持 PDF 路由原样。
- 统一 generation 的公开命名和响应字段。
- 文本引用是否采用 `source_format`、`line_start`、`line_end` 和保护后的片段。
- `text_snapshot_hash` 是否采用包含 parser 与 normalization 身份的版本二格式。
- 首批是否只允许关联已有 Meta DataItem，不支持 Knowledge 上传。

实现时路由层只做参数和响应适配，调用阶段三的统一服务。不得复制 refresh、search、unlink、collect 或撤权检查。TXT/Markdown 仍须使用当前普通用户 Bearer 和受控 SourceReader。

## 迁移期间的兼容策略

- 保留 PDF 的 HTTP 路由和 JSON 字段，兼容只存在于路由适配层。
- 不保留 `pdf_generation` 与 `document_generation` 双写，不保留两套索引发布逻辑。
- 不为 TXT/Markdown 新建独立 generation 表。
- 不把旧 PDF 的 `page=1`、全页 `bbox` 作为文本定位。
- 旧 generation 如果缺少可验证的来源摘要、parser 身份或保护事实，直接撤出并要求重新关联。
- 旧引用在 generation、source digest 或保护修订不匹配时拒绝，不能回退到旧 parts。

## 最小测试矩阵

| 场景 | 预期结果 |
| --- | --- |
| 迁移前后 PDF active generation 数量一致 | 版本、状态和库归属不变 |
| building writer 在迁移或撤权期间迟到 | 不得发布 active，外部清理状态未知时保持隔离 |
| PDF 关联、刷新、检索、回看和解绑 | 现有响应和权限行为保持不变 |
| Meta format 不是单文档或事实缺失 | TXT/Markdown 目标拒绝，不读正文 |
| TXT/Markdown 的 digest、行号或 UTF-8 不合法 | 不产生 active generation 或可见索引 |
| 无 Inference | 关键词检索继续可用，不请求模型 |
| 无 Manager | 通过受控 System SourceReader 工作，Manager 缺席不改变格式结论 |
| 来源撤权发生在读源、解析、索引、发布或交付前 | 操作 fail-closed，旧 generation 不可见 |
| Security owner、projection 或保护快照缺失 | 受保护路径拒绝，不从空状态推断安全 |
| 跨格式候选命中 | 只返回当前 generation 和格式对应的真实定位 |
| 迁移失败或重复执行 | 事务回滚或幂等结束，不覆盖既有凭据和索引 |

本矩阵先用合成 HTTP、Meta、System、Search 和数据库夹具执行。共享开发服务、真实业务原件、Hosted 和产品验收要单独安排，不能用本矩阵替代。

## 仍需公共确认的事项

1. `document_generation` 是否作为内部统一表名，以及既有部署采用何种迁移窗口。
2. `knowledge_pdf` 是否继续作为内部物理索引名，还是由独立迁移切换为通用索引名。
3. Knowledge 在 Security 中的独立 owner、索引动作和内容交付动作名称。
4. `text_snapshot_hash` 的版本二组成和保护后引用映射。
5. TXT/Markdown 首批公开路由和仅关联已有 Meta DataItem 的范围。

这些事项确认前，继续推进适配器、纯合成测试、PDF 回归和文档盘点是安全的，不能直接开放受保护文本出口。

## 相关文档

- [TXT 与 Markdown 公开关联接口设计](../../knowledge/docs/TXT与Markdown公开关联接口设计.md)
- [文本与 Markdown 引用定位契约待确认设计](../../knowledge/docs/文本与Markdown引用定位契约待确认设计.md)
- [Knowledge 格式识别与解析复用契约](../../knowledge/docs/格式识别与解析复用契约.md)
- [Knowledge 知识库接入](Knowledge知识库接入.md)
