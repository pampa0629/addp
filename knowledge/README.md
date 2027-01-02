# Knowledge 知识库

公开入库首版处理已由 Meta 扫描的 RustFS/MinIO 对象、NFS 文件和 Git 文件中的 PDF、TXT、Markdown。在线关联每次处理一份文档，另可按部署能力提交后台批次。原件留在 Business，Knowledge 保存关联、生效版本和分块，Meilisearch 保存派生文本，启用 Inference 后还可保存向量。**分块可能覆盖全文**，数据库、搜索索引、备份和模型输入都需要按来源敏感度管理。Knowledge 复用 Common/Meta 的 canonical format 事实，不从文件名或 MIME 值推断格式。

本目录提供独立 FastAPI 应用、[OpenAPI](backend/openapi.json)、[WeKnora 版本与定制记录](weknora/README.md)和[隔离验证](pilot/README.md)。[前端](frontend/)已登记到 Console、开发启动及 Compose 静态镜像。本机开发可按需启动后端并通过 System 注册到 Gateway。支持按关键词检索单份文档和知识库内全部有效文档，不需要模型。TXT 与 Markdown 已开放基于 Meta DataItem 的关联、行号检索和文本引用回看，Knowledge 仍不上传或复制 Business 原件。

## 工作区

## 公开来源支持矩阵

| 来源适配器 | Meta 数据项类型 | PDF、TXT、Markdown | 读取边界 |
| --- | --- | --- | --- |
| RustFS/MinIO 对象存储 | `object` | 支持 | 通过 Manager 或 System `source-stream`，由现有对象 Provider、当前用户权限和 Security 投影共同复核 |
| NFS 文件存储（受控本地文件路径） | `file` | 支持 | 通过 Manager 或 System `source-stream`，由现有 NFS Provider 和当前用户权限复核；Knowledge 不接触挂载凭据 |
| 其他声明文档读取能力的 `file`/`object` 插件 | `file` 或 `object` | 按 Common 能力和当前来源授权决定 | 选择器只列出同时声明 catalog、`stream_read` 和实时目录能力的实例；每个数据项仍须通过 System/Manager 的当前来源授权，不能由插件注册自动推导内容可读性 |

Git 文件的单项详情与批量列表使用 Meta 已核验的 `attributes.storage.catalog_path` 构造定位符。定位符保留分支、标签或固定提交的类型和原名，`storage_ref` 使用目录段原名拼接的显示路径。索引状态“已生效”只说明文档已有生效版本。预览仍按当前账号核验原件，来源身份冲突（409）时刷新文档列表，原件读取被拒绝（403）时才提供申请入口。

Git 文件在关联和刷新时绑定实际读取内容对应的 Git blob ID。Knowledge 通过 `HEAD /api/v1/system/knowledge/source-stream` 携带 `X-ADDP-Git-Blob: check` 请求当前文件版本。System 在查询 Git 目录树前后核验同一文件的读取授权，成功时仅在 204 响应的同名头返回文件对象 ID。查询失败、版本缺失或格式无效时停止交付。未请求版本的 HEAD 保持原有授权检查行为。

库内和跨库检索在加载片段前和交付前按文件核验版本，不下载原件。同一分支上其他文件变化不会使本文件过期。原件已变化、文件已消失或旧索引没有绑定 Git 版本时，隐藏对应命中，保留其他合格结果，分页响应以 `page.stale_index=true` 提示。打开引用仍按当前授权读取并比对原件摘要。具备读取权限且内容变化、文件已删除或已有替代版本时返回 `409 source_version_changed`。Git 内容流读取失败时，通过 System 复核当前授权和文件版本，不重复下载。撤权后返回 `403`，无法确认版本的服务故障返回 `503`。维护者刷新索引后须重新检索获取新引用。

维护者在库内文档列表选中 Git 文件后，可以确认开启“跟随 Git 更新”。开启时及每次发起新的库内检索前，页面会用当前账号检查选中文件。版本未变则保留索引和引用，不下载原件。版本变化或未绑定时，只替换指定生效版本。检查后文件再次变化，或文件已被删除时，停止本次刷新并提示版本变化。手动刷新仍可强制重建。

对于已有 Git 关联标识的文件，新版本构建期间文档列表保留原关联。检索和引用仍核验原件版本与当前读权，已过期的片段不会返回。新版写入完成后，在同一事务中核对原代次和关联、撤下旧版并发布新版。解析、写入或最终权限检查失败时，维护者可对原代次再次刷新。解绑、重新关联或另一刷新已成功时，迟到的构建不能替换当前文档。没有关联标识的历史索引首次重建仍先撤下旧版，失败后需要重新关联。

跟随设置仅在当前选择期间生效。停止跟随、重新选择文档、离开当前库或核验失败后停止。普通检索、跨库检索、加载更多和列出文档都不会自行发起索引写入。续查发现过期结果时，响应没有标明具体过期文档，页面只保留本次核验通过的片段，之前的结果需重新检索。没有后台轮询或持久化凭据。

### Git 单文件同步配置与来源许可

[知识库来源许可](../docs/spec/addp授权上下文规范.md#527-知识库来源许可)由来源管理者批准。配置人离职后，其他编辑者可以检查或停用配置。后台同步默认关闭，启用条件见[独立运行账号和部署步骤](../docs/spec/configuration/部署环境与密钥.md#postgresql-的-knowledge-执行隔离)。

在知识库文档列表选择已关联、已有生效版本的 Git 文件，关闭预览后点击“Git 后台同步”。所有者或编辑者可发布配置、刷新状态和停用配置。发布和停用都需要确认。仅打开面板不会签发许可或启动任务。“跟随 Git 更新”只在当前页面生效，可以独立使用。

面板分别显示配置版本、来源许可预检和当前实例的后台同步开关。预检未通过时请核对来源许可及访问权限，不能单凭预检判断撤销或到期。开关只反映处理请求的实例，不表示集群健康。通过文档路径下的 `GET /git-publication/{revision}/executions` 查看当前配置最近 20 次执行。未安装查询函数时 `items` 为 `null`，已安装但尚无记录时为 `[]`。配置已停用或关联已替换时，旧版本查询返回 409。

1. 编辑者以自己的原件读权核验当前索引，向库内文档路径 `/{library}/engines/{engine}/items/{item}/generations/{generation}/git-publication` 发起 POST。只允许已关联、版本一致的 Git 文档。再次发布前需停用原配置。
2. 来源管理者核对库、引擎、引用和文件，用返回的发布范围向 System 办理。引擎 ID 放在路径中，其余字段连同引擎当前 `connection_version`、`expiry_mode`、按需提供的 `expires_at` 和 `reason` 放入请求体。按版本查询或撤销时使用同一引擎。System 核验来源，Knowledge 在预检时核对当前关联。两者各自保存审计事实。
3. 编辑者在文档路径下通过 `GET /git-publication` 读取当前发布范围，向 `/git-publication/{revision}/check` 发起 POST。Knowledge 使用租户服务身份向 System 预检。204 表示许可与当前发布匹配，不能用于直接读取文件。无许可、已撤销或到期时拒绝。原件读取、引用和检索仍分别核验访问者。
4. 编辑者通过 `DELETE /git-publication/{revision}` 停用配置。刷新保留关联身份，解除后重新关联会产生新身份，旧发布不能复用。

启用后，即使页面已关闭，Knowledge 仍在 Meta 成功扫描后核对该租户和引擎的已发布 Git 文件，并定期补查。文件内容未变时保留引用。变化时按[单次执行与租约](../docs/spec/tasks/执行记录与租约.md#知识库-git-同步)读取并重建。配置人退出、个人权限失效不影响已批准的任务。来源许可撤销或到期会停止对应库的同步，其他库独立核验。原件不可用时不自动删除关联。检索、引用仍按读者本人的当前权限和原件版本决定是否交付。

部署需先完成 System 000380 和 Knowledge 000010、000011 标准迁移，并加载支持 Git 单文件文档事实的 Meta。已有版本不自动创建发布或许可。

本地专项验收用 `make test-knowledge-git-sync-chain`。请预留 60 秒租约和 5 分钟补查周期，另加构建及扫描时间。需要 Docker、Go、Git、OpenSSL、curl 和已安装依赖的 `knowledge/backend/venv`。脚本用随机回环端口创建一次性 PostgreSQL 和 Meilisearch，退出时清理本次容器及其匿名卷。它不读取开发库连接或开启共享调度。

测试在临时 Git 仓库提交 Markdown 改动，以本地接口模拟 GitHub 和服务身份解析，预置两个库对同一文件的关联及发布配置。从 System 办理来源许可、Meta 领取并执行扫描开始，核对 PostgreSQL 通知、Knowledge 后台任务与实际关键词检索。覆盖配置人退出租户、连续改版清除旧词、分别批准和撤销两库许可，以及撤权后事件和补查均不新增任务。该入口不覆盖浏览器登录、外部 GitHub、向量检索或共享环境部署。

故障验收在搜索引擎写入后、发布前暂停任务，分别触发多 Worker 竞争、连续提交及来源撤权。撤权时保留原有活动版本，只尝试清理本次已结束写入的失败候选，写入状态未知时仍须先核对回执。另用独立子进程模拟写入后崩溃，等待租约自然到期后核对旧任务超时、新任务接管及索引去重。最后丢弃一条实际扫描通知，等下一次定期补查核对最新版本。

升级时先加载支持版本核验的 System，再按下方增量迁移入口执行 Knowledge 迁移 `000009_git_blob.sql` 并加载新版 Knowledge。旧索引仅有原件 SHA-256，无法据此推断当时的 Git 文件对象 ID。迁移保留原记录，不自动重建。请由维护者逐份刷新需继续检索的历史 Git 文档。

本地文件不作为 Knowledge 自己注册的引擎。只有部署侧将其纳入现有受控 file 读取适配器，并由 Meta 生成 `item_type=file` 的正式事实时，才能按上表处理。Knowledge 不复制存储引擎注册表、连接信息或业务凭据。当前已验证的公开组合是 RustFS/MinIO object 与 NFS file，其他插件仍以其现有来源授权和格式事实为准。

Console 入口为 `/knowledge/libraries`，独立页面为 `/module-ui/knowledge/libraries`。开发入口 `-knowledge` 准备公共依赖并启动前端，首选端口 5193，以本次端口分配为准。界面通过同源 `/api/v1` 请求，未部署后端时会提示不可用，不切换到演示数据。

完整 Compose 发布包含 `knowledge-frontend`。按模块发布时，在 `system-meta-gateway` 范围的 `ADDP_DEPLOYMENT_MODULES` 中选择 `knowledge` 只增加这个静态前端，不启动 Knowledge 后端或初始化其数据库。

- 租户内具有使用或创建权限的账号可进入。仅有创建权限时不请求库列表。有使用权限时可分页查看本人创建或已经加入的库。
- 选库后，先显示已经关联且当前仍通过 Meta 目录可见性核验的文档和索引状态。列表只返回安全定位信息，不读取原件、索引分块、Meilisearch 或 Inference。使用 Meta 目录选择公开来源矩阵中的 `object` 或 `file` 单文档 PDF、TXT、Markdown。知道文档已有索引时可直接检索，命中后按页回看。页面按当前库的所有者或编辑者角色及更新权限显示维护操作。角色无法核实时隐藏维护操作，后端仍对每次请求核权。
- “从文件夹关联”用于已扫描的业务目录。选择一个目录并点击“核对文件夹文档”后，才递归检查当前账号可见的子目录与文档。最多遍历 100 个目录并选择 100 份支持的文档。超过限制或可见数量无法核对时，整份清单不提交。生成清单不打开原件，预览和确认关联分别检查来源权限。此操作不上传本地文件，也不会在库内自动创建同名目录。
- 在线批量关联按清单逐份提交。页面已知的已关联、处理中和重复文档会跳过。点击停止后，当前请求仍可能完成，可在当前页继续尚未提交的文档。只有明确缺少单份原件读取权限时，才可申请读取并在授权后重试该文档。结果不明时先刷新列表核对，关闭页面不会自动续跑。详见[批次规划与执行边界](docs/文件夹批量导入内部规划.md)。
- “提交后台索引”只在执行环境预检通过且待关联清单受支持时显示。核对清单和目标库后，点击“确认提交后台索引”才会读取原件并申请一次执行授权。收到批次号后可以关闭页面，从“导入批次”查看处理结果。提交成功或结果不明时，点击“查看本批次”可直接查询本次提交的进度。结果不明时不要重复提交。
- “导入批次”按需查询最近 20 个已保存批次中当前可见的记录，点击明细查看逐份状态。也可输入完整批次号查询当前库内的单个批次，不受最近 20 条的限制。两种方式都要求当前有权查看批次中的全部数据项。具备更新权限的库维护者或编辑者可以二次确认取消。取消只影响未开始的项，正在处理和写入结果未核实的项会分别提示。当前页面逐份提交的关联不会出现在该列表中。
- 刷新或解除关联使用所选文档的版本。版本来自已关联文档列表、关联或刷新结果，仅从目录新选且未在当前列表中的文档可用同库、同引擎、同数据项的检索命中补齐。列表未返回维护版本时，不显示重复关联、刷新、解绑或设置目录入口，引用版本也不会打开这些入口。整库检索不改变当前选择。预览中的读取申请针对预览文档，关联操作被拒后的申请针对所选文档，切换目标后不会沿用其他文件的申请编号。
- 运行 `make test-knowledge-frontend` 验证页面、权限和构建。浏览器测试使用隔离端口和模拟接口，不读取业务存储，也不验证真实 PDF 的渲染。

## 调用

每次传递当前普通用户的第一方租户访问令牌，拒绝服务令牌及请求体指定租户。遵循[来源授权](../docs/spec/authorization/数据项与组成授权.md)。以 `/api/v1/knowledge/libraries` 为前缀。下表中的 D 代表 `/{library}/engines/{engine}/items/{item}`，G 代表 `D/generations/{generation}`。

页面通过 `POST /{library}/search/page` 检索当前库，通过 `POST /search/page` 检索当前租户可读的知识库。首次传 `query`，可附 `limit`（1～20）、`format`、`status`，库内还支持 `directory`。响应包含 `data`、`page.has_more` 和 `page.next_cursor`。续查时保留原查询与筛选，将 `page.next_cursor` 作为 `cursor` 传回。服务在 Infra PostgreSQL 保存[续查状态](backend/search_cursor_store.py)，每页复核当前权限。权限拒绝、范围变化或游标过期时，页面清除旧片段及游标。

| 方法与相对路径 | 输入和结果 |
| --- | --- |
| GET 前缀本身 | 按编号降序返回本人创建和已加入的库。传 `page` 和 `page_size`，默认第 1 页、20 条，上限 100 条。返回 `data`、`total`、`page`、`page_size` 和 `total_pages`，每个库仅含字符串 id 和名称 name。 |
| POST 前缀本身 | `{"name":"水利资料"}`，返回库编号和名称。记录返回的 id。 |
| PATCH `/{library}` | `{"name":"水利资料新版"}`，重命名当前知识库。需要库维护权限，不改变成员、目录和文档关联。 |
| GET `/{library}/background-indexing` | 返回 `enabled` 和 `pdf`，不读原件。需要库维护资格、`knowledge.library.update`、`meta.catalog.read` 和 `manager.data_item.read`。 |
| POST `/{library}/background-indexing` | 权限同上，另逐项核对来源。请求含小写 UUIDv4 `batch` 和 1～100 份 `entries`，每份只传 `engine_id`、`item` 和原始文件名 `relative_path`。202 返回 `batch` 和 `execution_id`。查 `GET /{library}/batches/{batch}` 确认最终结果。 |
| GET `/{library}/documents` | 列出当前库中已关联、非 retired 且同时通过当前 Meta 目录可见性核验的单文档 PDF、TXT 或 Markdown。来源可以是 `object`（RustFS/MinIO）或 `file`（NFS、受控本地文件路径或 Git）。传 `limit`，默认 20、上限 100；可传不透明 `cursor` 续查。返回文档名称、来源定位、引擎与数据项编号、canonical format、索引状态和分页信息。字段 `git_source` 根据 Meta 已核验的目录路径标识 Git 文件。列表只向同时具备更新权限的库所有者或编辑者返回 generation。查看者即使有模块更新权限也不返回该字段的值。此接口不读取原件、索引分块、Meilisearch 或 Inference。 |
| PATCH `/{library}/directories/{directory}` | 仅重命名当前知识库内的目录，保留父目录和文档归属。请求体为 `{"name":"新名称"}`，名称沿用目录创建的长度和空白约束。 |
| PUT、DELETE `/{library}/readers/{membership}` | 加入、移除使用者。使用 System 当前租户成员关系编号。 |
| POST D | 关联并构建 PDF，返回 generation UUID。保存该值用于刷新和解绑。 |
| POST `/{library}/engines/{engine}/items/{item}/text-link` | 关联 Meta 已识别的 TXT 或 Markdown 数据项，返回 generation UUID。 |
| POST G/refresh | 默认替换指定生效版本，返回新 generation。可传 `if_git_changed=true` 对 Git 文件按版本刷新，文件未变时返回原 generation。 |
| POST `/{library}/engines/{engine}/items/{item}/text-generations/{generation}/refresh` | 使用当前 TXT 或 Markdown 来源替换指定版本。同样支持 `if_git_changed=true`。 |
| POST D/search | `{"query":"汛期起始时间"}`，最多返回五个片段及 generation、part、页码和 Reader 提供的归一化边框。Reader 只能定位到页面时 `bbox` 为 `null`，不伪造全页边框。 |
| POST `/{library}/engines/{engine}/items/{item}/text-search` | `{"query":"关键字"}`，返回文本片段及 `line_start`、`line_end`。 |
| POST `/{library}/search` | `{"query":"汛期起始时间"}`，在库内所有有效版本中检索，返回最多 20 个片段及 engine_id、item_id、generation、part、页码和可选归一化边框。每个候选都会重新核验当前来源权限。 |
| GET G/citations/{part} | 重新核验并返回完整 PDF，使用检索返回的页码和位置定位。 |
| GET `/{library}/engines/{engine}/items/{item}/text-generations/{generation}/citations/{part}` | 重新核验并返回受保护文本片段和行号定位。 |
| DELETE G | 仅撤出该关联的指定版本。清理失败可对同一版本重试。 |
| DELETE `/{library}/engines/{engine}/items/{item}/text-generations/{generation}` | 撤出 TXT 或 Markdown 版本并清理索引。 |

建库、使用和维护分别需要 `knowledge.library.create`、`knowledge.library.read`、`knowledge.library.update`。建库者为库所有者。库所有者和编辑者都可凭本人的更新权限维护文档索引，读取原件时各自核权。使用者必须是建库者或显式加入的成员。添加成员还要有 `iam.tenant_membership.read`，且 System 返回同租户有效普通用户。列库需要使用权限，成员移除后不再列出该库。目前不支持库所有权转移。未给既有角色默认授予三项权限。

[RequestAccess](backend/access.py) 通过 System 核验用户及当前权限。目录可见性取决于 `meta.catalog.read` 和各数据项的元数据权限。可见但无原件读取权限时，可以从文档预览申请读取该项。后台索引按 System 的执行授权契约核对 `manager.data_item.read`，可通过 System 取件，无需部署 Manager 服务。Meta 提供结构、`item_type` 与定位，Manager 的 storage-stream 或 System 的 source-stream 核实当前 System 授权、Security 保护投影和确切主对象或文件。Knowledge 不持有业务存储密钥，不直接读取 Security 内部表。缺少依据或受保护时停止。

索引版本生效前，Knowledge 在同一数据库事务内重新核对库维护资格，并锁定库及当前成员记录。启用 Security 时还要锁定本地保护投影，核对来源指纹、规则版本、正文快照、状态及有效期。核对失败将回滚版本和保护绑定，按失败版本清理索引。该事务只约束已同步到 Knowledge 的本地状态，不能替代 System 的来源授权或 Security 的同步。

[Security 变化流](../docs/spec/Security投影同步与出口执行.md#九投影变化流与-owner-确认)按租户逐页拉取。每页规则与游标在同一事务提交，读取到末页才返回。中断时本次操作失败，下次从最后提交页继续。旧响应不能覆盖并发推进的游标。在线索引写入后、版本生效前再同步变化并复核原件。租户仍有打开的文档写入时延后回执，关闭后由下一次同步确认。这个检查只覆盖本地写入状态，无法证明其他副本的读取已经排空。

Meilisearch 写入和按版本删除都通过 `customMetadata` 携带已落库的 generation UUID。核对任务编号、索引、操作类型、完整入队时间和版本标识后，才接受任务终态。未建立提交连接，或已核实任务失败、取消时，允许按失败版本清理。提交后断连、超时、回执缺失或错配时，保留 `writer_open=true`，记录 `index_write_unknown`。该版本不能生效、交付或提前清理，同租户的 Security 同步暂不确认。

迁移 8 后，在线写入前先登记端点摘要和版本。下次对同一租户、库、引擎和数据项执行已授权的关联、刷新或撤回时，在 3 秒内尝试核对未决回执。已知任务编号时直接查该任务。编号丢失时，仅从同端点、同索引、同操作的完整历史中匹配唯一版本标识（最多 10000 条），再查单条任务。确认写入终态后只向该版本提交一次清理，清理回执丢失时同样追溯。确认清理成功后关闭写入标记，保留失败或撤回状态及审计记录。不会重发原文、自动恢复可见性或启动后台调度。迁移前无登记、端点变化、历史不全、回执冲突或无法确认清理成功时，继续隔离。

启用 Security 时，文档列表、检索命中和引用在交付前核对当前文档的生效版本、保护投影及正文快照。即使投影编号和修订号相同，正文快照不一致也会隐藏列表条目和整库命中，拒绝交付单文档片段。列表与整库检索使用已绑定的快照摘要，不重新打开原件。

## 独立安装条件

仅在获准的环境准备以下资源。服务不自行建库、开通身份、配置模型或修改搜索设置。本机首次安装见[本机资源准备](#本机资源准备)。

1. 在 Infra PostgreSQL 实例预置专用 Schema 或独立逻辑库，使用独立角色。安装角色在空 Schema 中用一个事务执行 [schema.sql](backend/schema.sql)，例如使用 `psql -1 -v ON_ERROR_STOP=1` 配合 `-f`。运行角色只需要相应 schema 的 USAGE、知识库业务表和可选保护投影表的读写与自增序列使用权。连接串由 `KNOWLEDGE_DSN` 注入，限定私有搜索路径。
2. 在 Infra Meilisearch 预建专用 `knowledge_pdf` 索引，主键 id，搜索字段 text，过滤字段 tenant、library、engine、item、generation。只有启用混合检索时才配置向量器 pdf，使用 userProvided，维度与模型一致。按[索引配置](backend/provision.py)只授予该索引的 search、documents.add、documents.delete、tasks.get。设置 `MEILISEARCH_URL` 和 `KNOWLEDGE_SEARCH_KEY`，不传主密钥。
3. 设置 `SYSTEM_URL`、`META_URL`。默认不配置 `KNOWLEDGE_MODEL_PROFILE`、`KNOWLEDGE_DIMENSIONS` 和 `KNOWLEDGE_SERVICE_CLIENT_SECRET`，此时不会申请推理服务令牌、发现模型或提交向量。需要纳入 Security 时同时设置 `KNOWLEDGE_SECURITY_ENABLED=true`、`KNOWLEDGE_SECURITY_URL`，并在 Security 部署设置 `ADDP_SECURITY_PROTECTION_OWNERS=knowledge`。未显式启用时保持现有保护行为。
4. 原件读取通过可替换的 `SourceReader` 适配器完成。配置 `MANAGER_URL` 时使用现有 Manager `storage-stream`，其行为保持不变。无 Manager 的部署可配置已实现的 System 内部端点 `KNOWLEDGE_SOURCE_URL`，Knowledge 会以当前普通用户 Bearer 调用 `GET /api/v1/system/knowledge/source-stream`，并只传递 Meta 生成的 `locator` 与 `storage_ref`。System 端点在实际打开前复核当前源权限和保护状态，并在打开前再次复核，拒绝不支持的资源类型和路径不一致请求。Knowledge 公开链路接受完整 PDF、TXT 和 Markdown，均不持有 Business 存储密钥，也不缓存源响应。缺少受控读取适配器时内容操作继续返回 503。
5. 未配置 `MANAGER_URL` 或 `KNOWLEDGE_SOURCE_URL` 时可建库、列库、管理成员及解绑，已有索引也不能绕过核验。启用任一受控读取适配器后，PDF 解析仍需配置 `KNOWLEDGE_READER` 和 `KNOWLEDGE_DOCREADER_PORT`，并依[修订记录](weknora/README.md#重建与复验)使用固定版本的 DocReader。仅在受控本机回环地址运行同版本 DocReader，启用 gRPC 认证时配置匹配的 `GRPC_AUTH_TOKEN`。本机调用未启用 TLS。解析子进程仅通过私有 Unix socket 取得本次授权的字节与摘要。
5. 在 backend 下为 Python 3.12 准备 venv，使用该环境从本目录安装 requirements.txt。ASGI 入口为 `main:app`，须启用 lifespan。接口只供受控内网联调。

### 可选的后台索引

默认关闭。先按[执行隔离要求](../docs/spec/configuration/部署环境与密钥.md#postgresql-的-knowledge-执行隔离)完成同库受限登录部署和验证，并按下文标准迁移入口升级 Knowledge。使用支持批次授权的 System、Meta 和同版 Knowledge，配置受控取件通道、专用服务凭据、索引、保护及 Reader。从与 Knowledge 后端同一提交的干净工作树构建两个命令。

```bash
out="dist/knowledge-$(git rev-parse HEAD)"
make build-knowledge-executor OUT_DIR="$out"
```

原生构建产物在 `$out/release-$(go env GOOS)-$(go env GOARCH)/`。只在构建完整成功并核实版本、架构和两份文件摘要后，将 `knowledge-admit` 和 `knowledge-run-once` 一起部署到新的受信目录。运行账号需要执行权限，不能写入该目录。不要直接覆盖在用命令。仅给 Knowledge 设置该目录的绝对路径 `KNOWLEDGE_BATCH_EXECUTOR_DIR`。构建不会安装角色、连接数据库或启动执行器。不要把密钥或用户令牌写入命令行。

部署检查和精确任务领取见[单次执行命令](docs/文件夹批量导入内部规划.md#单次执行命令)。未配置目录或预检失败时仍可在线关联。移除配置并换载可关闭新提交，已有批次仍需核对状态。此功能不打开常驻调度、Git 同步或模型推理。

### 本机开发启动

默认仅启动前端。已获准的本地开发环境可在根 `.env` 设置 `ADDP_DEV_KNOWLEDGE_ENABLED=true`，并提供预置的 `KNOWLEDGE_DSN`、`KNOWLEDGE_SEARCH_KEY` 和独立的 `KNOWLEDGE_SERVICE_CLIENT_SECRET`（32 至 72 字节）。先按上文准备私有库和专用索引。脚本不初始化这两项资源。运行凭据与发布凭据分离，首次启用或轮换运行凭据需由负责联调的会话安排 System 重新加载。

- `scripts/dev/start.sh -knowledge` 和全量启动按开关选择后端，复用开发环境声明发布流程。局部 `restart.sh -knowledge` 在停服前检查必要配置，停止后准备独立 Python 环境、同步 OpenAPI。后端仅监听本机回环，首选 8196，实际值见 `.dev-state/ports.env`。前后端均归 `stop.sh -knowledge` 管理。
- 单独启动 Knowledge 不会启动 Manager 或 Inference。默认不开取件通道，仍可建库、列库及管理成员。配置 `KNOWLEDGE_READER` 和 `KNOWLEDGE_DOCREADER_PORT` 后，默认使用开发环境的 Manager 地址。若显式设置 `KNOWLEDGE_SOURCE_URL`，本机入口只传入该 System 取件地址，此时同样需要配置 Reader。
- Security 保护独立于取件通道。按上文配置双方部署后，启动脚本将 `KNOWLEDGE_SECURITY_ENABLED` 和 `KNOWLEDGE_SECURITY_URL` 传给 Knowledge。保护开关值无效、启用保护却缺少地址或指定取件地址却缺少 Reader 时，局部重启在停服前拒绝执行。
- 该开关仅用于本机开发。停用进程不等于撤销身份或删除索引。

### 通过 System 注册

在开发脚本之外，未设置 `KNOWLEDGE_BACKEND_PORT` 的独立 ASGI 联调不登记实例，`/health/live` 返回构建身份，`/health/ready` 返回 503。仅在线使用且不启用模型、后台执行或保护时无需服务身份。

在有明确部署授权的环境连接 Gateway 时，先完成 System 的 [Knowledge 身份迁移](../system/docs/IAM数据模型与迁移规范.md#具体迁移约束)，再由部署端使用 `addp-knowledge-publisher` 发布 [knowledge/module-declaration.json](module-declaration.json)。运行进程仅使用 `KNOWLEDGE_SERVICE_CLIENT_SECRET`，不接收发布密钥。将 `SERVICE_HOST` 设为 Gateway 可达的服务主机，`KNOWLEDGE_BACKEND_PORT` 与本进程实际监听端口一致。监听须包含本机回环。注册使用平台令牌，后台执行等租户操作单独申请租户令牌。

启动注册前用零行查询检查库成员、文档版本、目录绑定、检索分页游标、Git 同步配置和索引投递所需的表与列是否可读。若缺少 `knowledge_index_delivery` 等表，进程会在注册前报错。按下文的 `provision.py --migrate` 升级后再启动，运行进程不会自行建表。HTTP 开始监听后才登记，运行中由公共客户端续租并在退出时注销。就绪响应中的本地状态与 `registration_state` 分开，只有注册成功且 System 存在有效租约、模块已启用时，Gateway 才能发现后端。就绪不证明来源、检索或模型可用。

### 启用混合检索

System PostgreSQL 迁移 361/367 或 MySQL IAM 版本 50/54 登记默认禁用的 addp-knowledge。按既有凭据流程为 System 和 Knowledge 安全注入同一 `KNOWLEDGE_SERVICE_CLIENT_SECRET`。启用 Security 时，租户运行角色还需要 security.protection_projection.read 和 security.protection_projection.update。inference.runtime.execute 覆盖通用推理执行，当前只调用 embeddings。确认部署允许处理样本文本，设置 `KNOWLEDGE_MODEL_PROFILE` 和正整数 `KNOWLEDGE_DIMENSIONS`。

纯文本版本使用空档案名，模型版本和部署为空。索引中的 `_vectors.pdf` 明确写 null，使得启用 userProvided 向量器前后的纯文本版本都可用。启用 Inference 后原有纯文本版本仍走关键词检索，手动刷新后才生成向量。关闭推理配置后已有混合版本可按关键词检索，不自动删除向量。已配置模型但推理失败、模型不匹配时仍然报错。

## 本机资源准备

本机使用 [Infra 规定的应用库](../scripts/infra/docs/PostgreSQL与测试库.md) `addp`。仅首次安装时，在共享开发仓根目录核对 `bash scripts/infra/status.sh` 和容器归属。准备好后端虚拟环境，并仅为安装进程注入 `POSTGRES_USER`、`POSTGRES_PASSWORD` 和 `MEILISEARCH_MASTER_KEY`。不要将凭据放入命令行。以下命令使用核实后的映射端口。

```bash
(
  set -e
  source scripts/infra/ports.sh
  addp_infra_verify_container postgres addp-postgres
  addp_infra_verify_container meilisearch addp-meilisearch
  knowledge/backend/venv/bin/python knowledge/backend/provision.py \
    --postgres-port "$(addp_infra_mapped_port addp-postgres 5432)" \
    --meili-port "$(addp_infra_mapped_port addp-meilisearch 7700)" \
    --output .dev-state/knowledge-runtime.env
)
```

- 安装在一个 PostgreSQL 事务中创建 `knowledge` Schema、初始私有表和专用登录角色 `addp_knowledge`。角色只获当前操作需要的表和序列权限。对 `library` 表，仅 `name` 列可更新，供重命名及成员申请、审批、撤销时的 `SELECT … FOR UPDATE` 行锁使用。已有环境需运行下方增量迁移以同步运行角色权限。若继承了数据库或 Schema 的创建权，安装会停止，不改公共权限。
- 已有 Knowledge 库升级必须使用同一安装入口的增量迁移，不能直接手工改表。先按实际 Infra 端口核对容器归属，再仅注入 `POSTGRES_USER` 和 `POSTGRES_PASSWORD` 执行：

  ```bash
  (
    set -e
    source scripts/infra/ports.sh
    addp_infra_verify_container postgres addp-postgres
    knowledge/backend/venv/bin/python knowledge/backend/provision.py \
      --postgres-port "$(addp_infra_mapped_port addp-postgres 5432)" --migrate
  )
  ```

  迁移 8 增加私有表 `knowledge_index_delivery`，按文档版本和操作记录 Meilisearch 端点摘要、任务编号与完整入队时间。表内不保存正文、路径和凭据。旧版本没有投递记录时不推测远端任务身份。

  迁移 11 增加候选索引的预期原代次字段 `git_predecessor` 并重建 `one_current` 唯一索引。只有未发布的 Git 候选可在原关联之外构建。切换成功时清空该字段，原有文档无须重写。应在无在途写入的窗口执行迁移并换载 Knowledge。

  迁移在一个 PostgreSQL 事务中取得 Knowledge 专用 advisory lock，补齐成员角色、加入申请、目录、失败版本状态、保护投影表、检索分页游标表、索引投递表、Git 文件版本字段、Git 同步配置和运行角色权限，并在私有 Schema 的 `schema_migrations` 中记录文件名与 SHA-256。重复执行只核对历史并跳过已完成版本，发现历史缺失或被修改会拒绝继续。
- 安装创建空的关键词索引和限权密钥。新文件权限为 0600，只含运行 DSN、搜索密钥和新生成的运行身份密钥。文件不会自动加载。联调负责人核对版本后按开发启动约定注入这三项配置，另行启用开关。不要将安装凭据传入后端。
- 同名角色、Schema、索引、固定标识的密钥或目标文件已存在时停止。PostgreSQL 事务无法同时回滚 Meilisearch 和本地文件。遇错先查安装结果和索引任务，核清残留归属后处理，切勿覆盖凭据、直接重装或删除既有数据。

## 验证与恢复边界

- 根目录执行 `make test-knowledge`，需要 Python 环境及 [Go 工具链](backend/executor/go.mod)。该入口同时验证批次事务和 Python 后端。提供独占测试 PostgreSQL 的 `KNOWLEDGE_POSTGRES_TEST_DSN` 时，常规用例建独立临时 Schema，结束后清理。离线批次用例还使用 Common 标准执行表，与 Common PostgreSQL 门禁互斥，按测试批次精确清理执行记录。安装用例要求独占 PostgreSQL 15 实例与建角色能力，在事务内验证专用角色与对象后整体回滚。共享本地 `addp_test` 只运行 Schema 和行为用例，安装用例会明确跳过，因为 `addp_knowledge` 是集群级角色，不能在共享库中重复创建。无 DSN 时只执行纯函数检查。[离线批次测试](docs/文件夹批量导入内部规划.md)在隔离 Schema 中用 Go 父进程和 Python 子进程验证多文档领取、读取后续租、目录绑定、关键词索引发布、部分失败、取消及中断恢复。System 和 Meilisearch 使用模拟 HTTP 响应，多文档用例使用合成文本，未验证实际部署身份和 PDF 解析服务。实际存储、解析、向量和检索另跑[隔离验证](pilot/README.md)。生成与检查接口用 `bash scripts/swagger/gen-swagger.sh knowledge` 和 `bash scripts/swagger/check-route-coverage.sh knowledge`。
- 公开关联接口接受有明确长度、不超过 8 MiB 的 PDF、TXT 和 Markdown。当前在关键操作前反复读取原件并核对 SHA-256，成本随原件大小增加。PDF 片段返回页码和可选 `bbox`，文本片段返回 `line_start` 和 `line_end`。Reader 能提供页码但没有文字矩形时保留 page-only 引用，`bbox` 返回 `null`，不把全页矩形当作真实坐标。多页跨段、复杂版式和大文件尚未验收。文本接口只关联 Meta 已识别的 Business DataItem，不提供 Knowledge 原件上传。
- [索引流程](backend/flow.py)只交付当前有效且来源匹配的版本。Meilisearch 只返回候选编号。模型档案、版本或部署变化需手动刷新。来源变更即使尚未清理也不能返回旧文。解绑或刷新在 PostgreSQL 撤出旧版并清空分块后，按版本删除搜索文档。失败保留待清理记录，后续维护同一关联时重试。
- 尚无来源全局失效通知、失联写入者回收和远端写入结果未知时的自动恢复。进程中断可能阻塞后续关联。上线前要验证停写、核对未完成任务、清理、重建及同一恢复点回退。不得以切回旧解析器代替数据恢复。真实平台验收范围见[接入计划](../docs/plan/Knowledge知识库接入.md)。
