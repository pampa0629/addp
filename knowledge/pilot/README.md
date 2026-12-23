# 双用户 PDF 隔离验证

这组测试验证从一份业务原件到可撤销引用的完整过程。只处理已知知识库中的单份文本 PDF，使用合成文件与临时进程。没有部署 Knowledge、改动共享服务或使用真实用户数据。

## 数据与权限边界

| 环节 | 本次运行 | 尚未验证 |
| --- | --- | --- |
| 主体和授权 | 用 ADDP `AuthorizationContext` 表示两个普通租户用户。测试替身独立提供当前内容读取、维护和保护结论。缺失或拒绝时停止。 | 正式 System 鉴权、Meta 身份、Security 裁决和 Knowledge 的调用权限。 |
| Business 原件 | 独立 RustFS 中的一个 PDF。只有来源适配器持有对象存储凭据。上传样本时记录 SHA-256 与对象 ETag，读取时核对。 | 已注册业务引擎、原件变化通知、多组成文件、扫描件及其他存储类型。 |
| 解析 | [WeKnora 修订 3](../weknora/README.md) 的 Go 只读入口、真实 DocReader gRPC、分块和页码坐标。用私有 Unix socket 传递测试指令、原件字节和分块，不把业务对象路径交给 WeKnora。 | 完整 Server、异步任务和正式 SDK 调用。Go 测试进程只包装正式命令的同一 run 函数。 |
| 向量 | 共享 `InferenceClient.embed` 发出正式请求。测试传输层模拟服务身份、System 发现和 Runtime 端点，调用真实本地多语言模型，通过注意力掩码平均池化和归一化生成 384 维向量。 | 真实 Inference 服务的档案、凭据、调度和重试期间的权限复核。模型效果和排名质量不在此样本的结论内。 |
| 检索与回看 | 临时 PostgreSQL 保存版本与分块，Meilisearch 用独立索引和限权密钥做混合查询。搜索只取分块 ID，交付内容与引用读取当前生效版本。 | 全库搜索、排序与续查，以及正式 Manager 预览联调。 |

[flow.py](../backend/flow.py) 用租户、知识库、引擎和数据项标识关联。索引写入前后核对源内容权、摘要和本次构建标识。更新时指定要替换的版本，过期的替换或删除请求不能影响新版。模型档案或部署不一致须重建。引用只携带数据项身份、版本和分块序号，不授予读取权。

PostgreSQL 中同一关联至多有一个构建中或已生效的版本。新版本构建期间暂不提供旧版，失败时保持不可读。解绑先撤出当前版本并清空正文，随后按版本清理索引。写入中的版本在写入者返回后才可回收。单次清理失败会保留待清理记录。此处未实现进程崩溃后识别失联写入者或处理远端写入结果未知的恢复流程。

## 本地复验

使用 [WeKnora 重建步骤](../weknora/README.md#重建与复验)准备源码与 DocReader 虚拟环境。在同一终端保留 `kit` 和 `work` 变量，另准备下表中的本地程序和模型快照。只向脚本传程序路径，不传现有服务地址、连接串或密钥。

| 组件 | 2026-12-22 在 macOS arm64 验证的输入 |
| --- | --- |
| PostgreSQL 15.20 | `io.zonky.test.postgres:embedded-postgres-binaries-darwin-arm64v8:15.20.0`，传含 initdb、pg_ctl 的 bin 目录 |
| [RustFS 1.0.5](https://github.com/rustfs/rustfs/releases/tag/1.0.5) | macOS aarch64 归档 SHA-256 `7c568946ab86df54bb3a7fffee66b4d05896219bec6629f0f7e6366aa69a26ac` |
| [Meilisearch 1.54.3](https://github.com/meilisearch/meilisearch/releases/tag/v1.54.3) | 社区版 macOS Apple Silicon 可执行文件 SHA-256 `2ce65b8f8e74eee14b8eef8a9d0fc125cdcc9a0227bbba89dca832a93505c714` |
| [多语言 MiniLM](https://huggingface.co/sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2/tree/e8f8c211226b894fcb81acc59f3b34ba3efd5f42) | `sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2` 快照 `e8f8c211226b894fcb81acc59f3b34ba3efd5f42`，离线 CPU 推理 |
| 运行环境 | Go 1.26.11、Python 3.12.7、ADDP common-python 和下列仅用于测试的依赖 |

```bash
set -eu
repo=$(cd "$kit/../.." && pwd)
uv venv --python 3.12 "$work/runner"
uv pip install --python "$work/runner/bin/python" -e "$repo/common-python" \
  'psycopg[binary]==3.2.10' minio==7.2.5 torch==2.7.0 transformers==5.3.0
export GOWORK=off GOTOOLCHAIN=go1.26.11 HF_HUB_OFFLINE=1
"$work/runner/bin/python" -Bu "$repo/knowledge/pilot/verify.py" \
  --source "$work/source" --pg-bin "${PG_BIN:?}" --rustfs "${RUSTFS_BIN:?}" \
  --meili "${MEILI_BIN:?}" --model "${MINILM_SNAPSHOT:?}"
```

[fixtures.py](fixtures.py) 为每次验证生成私有目录和临时凭据。PostgreSQL 仅监听私有 Unix socket，使用 initdb 自带的 postgres 库。RustFS、Meilisearch、DocReader 仅使用随机回环端口，结束时回收进程和目录。检索密钥只允许访问 `knowledge_pdf` 索引的搜索、文档增删与任务查询。模型首次加载提示 position_ids 是额外的缓冲区，本次实际向量维度及后续检索均验证通过。

## 无模型验证

把上面命令的 `--model "${MINILM_SNAPSHOT:?}"` 换成 `--keyword-only`，可省去 runner 的 torch、transformers 和模型快照。两种模式须明确选择其一。解析器仍使用同一份 DocReader 环境。

2026-12-23 在上述隔离环境分别复验。纯关键词模式未构造 Inference 客户端，首次建索引时未配置向量器。合成 PDF 实际解析后，未授权用户查不到正文，授权后 Friday 命中第 1 页、Monday 无命中，引用回看与原件逐字节一致。首次验证在已有纯文本的索引上启用 userProvided 向量器时收到 vector_embedding_error，漏写空向量标记也会导致后续纯文本写入失败。改为显式设置 `_vectors.pdf` 为 null 后复验，启用向量器前后的纯文本版本均可检索。撤权后旧引用拒绝，保护开启后检索与引用均不能交付。解绑清理后直接查 Meilisearch 无命中，原件不变。该流程使用测试来源适配器，未验证正式的跨模块授权与保护投影。

## 通过条件与结果

2026-12-22 在上述隔离环境执行 [verify.py](verify.py)，退出码 0，八组均通过。

1. 第一位用户关联、解析、向量化并检索，引用指向第 1 页，回读字节与原件相同。
2. 第二位用户只有元数据权限时无法触发取件、模型或检索。拒绝其他租户、机器主体、越界引用和错误索引候选。
3. 临时授权后第二位用户可查可读，无权维护。检索返回后撤权、打开过程中撤权、启用保护及模型版本改变均阻止交付。
4. 同路径替换原件后旧引用失效。新版正文从 Friday 变为 Monday，旧版延迟请求不能覆盖或解绑新版。
5. 同一原件加入第二个知识库。首库解绑后即使清理失败也无法查询或回看。另一个库仍可查询，存储中仅一个完好对象。
6. 在真实索引写入前插入解绑与清理，延迟写入完成后仍无法发布。
7. 解析结束后撤权不调用模型。写入完成后撤权不发布，重新授权也不恢复未发布内容。清理后直接查询索引，只剩另一库的分块。
8. 权限依赖故障、回看时原件不符、解析时摘要不符均停止。原件内容保持不变。

另在 `manager/backend` 执行以下命令，现有 RustFS PDF 预览和存储流检查通过。它们使用 Manager 自己的依赖替身，独立于上述原型。

```bash
GOWORK=off go test ./internal/api -count=1 -run '^TestRustFSStreamChecksExactCurrentObjectBeforeStorageIO$/pdf$|^TestObjectPreviewVisibilityAndFinalRecheck$/rustfs/pdf$'
```

[正式接入的下一步](../../docs/plan/Knowledge知识库接入.md#从隔离验证到正式接入)需要按原始数据权限复核每个使用环节，不能沿用这里的测试授权、临时库或测试启动方式。
