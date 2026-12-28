# WeKnora 版本与定制记录

此目录维护 [Knowledge 后端](../README.md) 的私有解析命令与可重建源码。尚未接入平台启动和镜像。模块职责和验收缺口见 [Knowledge 接入计划](../../docs/plan/Knowledge知识库接入.md)。

## 版本基线

[upstream.json](upstream.json) 锁定仓库、标签、完整提交、官方 tar.gz 的 SHA-256、ADDP 修订号及每个新增文件的 SHA-256。上游源码、二进制和虚拟环境均留在仓库外。归档保留上游 LICENSE，WeKnora 主体为 MIT，分发时须一并核对其中列明的第三方条款。

| 日期 | 使用范围 | 精确版本 | 结论 |
| --- | --- | --- | --- |
| 2026-12-22 | Server 源码与 DocReader | [v0.9.1](https://github.com/Tencent/WeKnora/releases/tag/v0.9.1) · [71c32af9273482e0dad013d0e3bea2f4d719516c](https://github.com/Tencent/WeKnora/tree/71c32af9273482e0dad013d0e3bea2f4d719516c) · ADDP 修订 3 | 同一归档，沿用上游 go.mod、go.sum 和 docreader/uv.lock。仅编译相关包，未构建完整 Server。 |
| 2026-12-28 | PDF 文本层与内嵌图片 | 同一版本 · ADDP 修订 4 | 允许带文本层的 PDF 去除图片占位后继续索引，仍拒绝未解析内联图片载荷、音频和含图片 DOCX。 |
| 2026-12-22 | 官方 Go SDK 对照测试 | `github.com/Tencent/WeKnora/client` · `v0.0.0-20261124065734-71c32af92734` | 同标签版本的 HybridSearchDetailed 丢失 source_locators。 |
| 2026-12-22 | 官方 Go SDK 候选测试 | [291ca9f57b02317636063ce4cb7bcaf701b6af20](https://github.com/Tencent/WeKnora/commit/291ca9f57b02317636063ce4cb7bcaf701b6af20) · `v0.0.0-20261222033810-291ca9f57b02` | 包含[定位修复](https://github.com/Tencent/WeKnora/pull/5763)，模拟 HTTP 响应保留页码和坐标。未引入 ADDP 运行依赖。 |

两个 SDK 的空 KnowledgeIDs 均会省略请求字段。正式接入前由 Knowledge 拦截空授权集合，不能把它发成整库查询。候选 SDK 与服务端分别核对和锁定，不能按服务端标签推断 SDK 行为。

## 修订 1 的全部源码差异

上游上传会保存原件，按 URL 导入也可能写入新对象。上游清理会删除非空 FilePath 指向的文件。直接填入业务原件路径存在误删风险。本修订只新增下列文件，不改动任何上游已有文件。

| 新增文件 | 作用 | 升级时核对 |
| --- | --- | --- |
| [internal/addpsource/parse.go](overlay/internal/addpsource/parse.go) | 通过绑定主体和数据项版本的只读 Source 取件，用可信 SHA-256 核对字节。读前、送解析前、返回前复核。以合成文件名调用 DocReader，复用上游分块与定位逻辑，返回带来源摘要的 ParsedChunk。 | 对照 internal/application/service 下的 knowledge_create.go、knowledge_process.go、knowledge_source_locators.go、knowledge_delete.go，以及 docparser、chunker、sourceloc、types 和 DocReader 协议。 |
| [internal/addpsource/parse_test.go](overlay/internal/addpsource/parse_test.go) | 测试拒绝边界、中文字符偏移和引用，使用本机临时 DocReader 检查真实格式。 | 确认授权失败不会返回分块，来源版本和位置保持对应。 |

这个入口没有对象写入、删除、URL 抓取或索引发布接口。只验证小型文本 PDF、DOCX，整份原件会进入内存。拒绝解析器返回的图片附件、未解析的内联图片载荷和音频。未覆盖扫描件、复杂版式、任意大文件或解析器内部临时文件管理。样本能定位不代表所有分块都有坐标。

如果上游提供等效的只读来源接口，可保留独立回归样本、移除本地实现。替换前需验证无原件写入、解绑不删原件、授权与版本检查、分块及引用定位均满足接入计划。

## 修订 2 的增量

2026-12-22 仍使用相同的 v0.9.1 归档。重新比对 6,441 个上游普通文件，内容均未修改。修订 1 的两个文件及摘要保持不变。该版总计新增 3 个文件。

| 位置 | 改动与用途 | 升级复验与移除条件 |
| --- | --- | --- |
| [internal/addpsource/pilot_test.go](https://github.com/pampa0629/addp/blob/9b4d1a2ae6799037c02d3694116d44d2747d1bec/knowledge/weknora/overlay/internal/addpsource/pilot_test.go) | 唯一新增的上游侧文件。通过私有 Unix socket 向测试进程要求复核、读取合成 PDF，调用原 Parse，并传回带定位的分块。仅在 go test 中编译。 | 检查来源回调、摘要拒绝、分块的 JSON 字段和定位。正式内部解析接口可提供同等能力时，移除此适配并让双用户测试直连该接口。 |
| [verify_reader.py](verify_reader.py) | ADDP 侧复用同一临时 DocReader 及 PDF 生成器。增加仅供原型使用的启动方式。 | 单独验证 PDF 和 DOCX，再跑[双用户场景](../pilot/README.md)。 |
| [Knowledge 原型](../pilot/) | 在 ADDP 侧保存关联和索引生效状态，调用共享 Inference 客户端、查询与清理 Meilisearch。 | 不向 WeKnora 注入数据库、对象存储凭据或用户授权。升级依赖与复验条件见原型记录。 |

修订 2 未修改上游 Go SDK、Server 路由、DocReader 服务实现、依赖或迁移。临时测试通道不用于产品通信。

## 修订 3 的增量

2026-12-22，保持 v0.9.1、上游依赖锁和修订 1 两个文件不变。删除修订 2 的 internal/addpsource/pilot_test.go，累计新增四个文件。重建后逐一比较 6,441 个上游普通文件，内容均未修改。

| 新增文件 | 用途与升级检查 |
| --- | --- |
| [cmd/addp-reader/main.go](overlay/cmd/addp-reader/main.go) | 一次处理一份 PDF。通过私有 Unix socket 请求重核与读取，核对 SHA-256，经本机 DocReader 返回带位置的分块。核对 JSON 字段、拒绝分支、超时和 gRPC 配置。正式入口不使用 go test。 |
| [cmd/addp-reader/main_test.go](overlay/cmd/addp-reader/main_test.go) | 在[隔离场景](../pilot/README.md)调用同一 run 函数，单独运行缺少测试通道时跳过。若将来上游支持等价只读协议，须连同 [Python 调用方](../backend/reader.py)和双用户验证一起替换。 |

未引入 Server、SDK、上游数据库或对象存储配置。离线重建 5 项、四个 Go 包、真实 DocReader 的 PDF 和 DOCX 以及双用户八组场景通过。回退至修订 2 只能恢复原型验证，不能给首版后端提供可执行入口。回退前须停用关联与刷新，保留受控数据恢复点。

## 修订 4 的增量

2026-12-28，仍使用相同的 v0.9.1 上游版本。PDF 解析结果中存在封面或内嵌图时，`addp-reader` 现在仅移除 Markdown 图片占位并继续索引可用文本。未解析的内联图片载荷、音频和含图片的 DOCX 仍拒绝，纯图片 PDF 在去除占位后为空时也会拒绝。这样保留原件和权限边界，同时允许带文本层的常见 PDF 完成关联和检索。

新增回归测试覆盖带图片引用的 PDF 文本保留、图片占位不进入分块，以及 DOCX 图片仍被拒绝。重建后需用真实 DocReader 复验一份含内嵌图片但带文本层的 PDF，并核对引用仍带 PDF 页码和坐标。

## 重建与复验

从 ADDP 仓库根目录执行。准备工具使用 Python 3.12 或更高。首次下载需要网络，可复用同一份已核验的归档。以下步骤只在新临时目录运行上游代码，不需要平台服务和业务凭据。

```bash
set -eu
kit="$PWD/knowledge/weknora"
work=$(mktemp -d)
python3 -B "$kit/prepare_test.py"
url=$(python3 -c 'import json,sys; x=json.load(open(sys.argv[1])); print("https://codeload.github.com/{repository}/tar.gz/refs/tags/{tag}".format(**x))' "$kit/upstream.json")
curl --fail --location "$url" --output "$work/source.tar.gz"
python3 "$kit/prepare.py" "$work/source.tar.gz" "$work/source"
cd "$work/source"
export GOWORK=off GOTOOLCHAIN=go1.26.11
(cd docreader && uv sync --python 3.12 --frozen --no-dev)
docreader/.venv/bin/python "$kit/verify_reader.py"
go test -mod=readonly -count=1 ./cmd/addp-reader ./internal/addpsource ./internal/sourceloc ./internal/infrastructure/chunker
```

修订 1 的原始记录（2026-12-22 macOS arm64，Go 1.26.11、Python 3.12.7）。离线 5 项通过，覆盖重建与已有目录、上游同名冲突、提交不符、损坏归档、未登记差异。按上述 URL 二次下载的归档逐字节一致。比对重建目录与归档，6,441 个上游普通文件内容不变，新增 2 个登记文件。定制包及上述两个上游包通过。真实 gRPC ReadStream 在随机回环端口解析合成 PDF 和中文 DOCX，分别验证第 1 页边框、结构对齐后的第 1 段。单跑定制包会跳过 DocReader，用 verify_reader.py 复验时须看到两个格式均 PASS。原件与授权为替身。平台通用测试不执行这组需上游源码的专项。

## 后续升级

1. 新分支保留旧版重建结果，核对正式发布、标签实际指向、源码归档提交、SHA-256、依赖锁和许可。归档摘要变化时先核对上游内容与原因，拒绝自动接受新摘要。
2. 比较上表列出的调用链、SDK 请求与响应、数据库迁移、检索驱动和存储清理行为。逐项记录保留、修改或移除的原因。出现同名文件先审阅上游实现，准备工具会拒绝覆盖。
3. 每次变更同步更新锁文件和本页。上游版本变化从修订 1 开始，同一上游内递增修订号。记录日期、版本、文件、行为差异、验证结果及未覆盖项。以 `git log -p -- knowledge/weknora` 追溯旧版和精确差异。
4. 用独立目录复验两版，检查[接入计划](../../docs/plan/Knowledge知识库接入.md)中的权限、存储、迁移及检索场景。真实服务投用前，另记镜像摘要、数据库版本、索引版本、备份和恢复验证结果。
5. 从对应 ADDP 提交重建匹配的后端和解析命令。涉及持久数据的部署须先验证旧服务与新结构是否兼容。若不兼容，按同一恢复点还原数据库与服务，并按原件版本重建索引，重新核验权限后再开放查询。
