# ADDP 开发服务生命周期与构建身份规范

[返回开发原则](addp开发原则.md) · [返回启动脚本指南](../../scripts/docs/启动脚本使用指南.md)

本文统一开发服务的互斥启动、依赖构建、构建身份、健康检查和 Worker 归属。部署指南只引用这里的时序，模块 README 只保留自身独有约束。

## 1. 生命周期互斥

同一工作区只能有一套受生命周期锁保护的 ADDP 服务。`start.sh`、`stop.sh`、`restart.sh` 和 `keepalive.sh` 必须通过标准脚本获取锁、核实际进程归属和监听端口。已有 `keepalive.sh` 持锁时，外部 `start.sh`、`restart.sh` 或 `stop.sh` 的请求必须写入受锁保护的请求队列，由 keepalive 所有者串行执行并把结果返回调用方，不能绕过锁直接并行操作。只有显式 `stop.sh` 请求可以清理受管服务。keepalive 捕获 Ctrl+C、TERM 或正常执行退出处理时，保留服务并释放锁，将退出原因、退出码、PID 和托管范围追加记录到 `.dev-state/keepalive-exit.log`。锁记录不完整或持有 PID 存活但身份不符时，拒绝接管并保留现场。已确认持有进程退出的失效锁先原子隔离到 `.dev-state/lifecycle-stale/`，确认无活动持有者后才允许接管。`stop.sh --help` 只显示帮助，不入队。局部停止保留 keepalive，巡检不自动拉起明确停用的前端，直到显式重启该前端或重新启动完整前端清单。只有无参数或 `-all` 的全量停止成功才结束保活，退出前不执行补起，也不向下一任保活进程转交积压请求。

需要跨命令会话保活时，由获准操作者在没有活动持有者时使用 `bash scripts/dev/keepalive.sh --detach restart -all`。保活进程在独立会话和进程组内运行，沿用同一把锁和请求队列，标准输入关闭，输出写入本次私有日志。调用方退出不释放持有者的锁。初始启动失败仍返回非零，不自动重试。独立会话仅隔离调用方进程组的回收，不保证抵抗针对持有者或全部后代的强制终止。SIGKILL 无法执行退出处理，可能缺少退出记录并留下失效锁。

纯前端换载使用 `bash scripts/dev/restart.sh --frontend manager`，参数为 `module-manifest.json` 中的单个 `key`。沿用生命周期锁和 keepalive 请求队列，按 `.dev-state/ports.env` 的实际端口核对 PID 文件、进程关系、前端目录与唯一 Vite 监听者。仅向目标 Vite 发送 TERM，归属不明或退出超时即失败。目标已缺失时只补起该前端。换载后核对新监听者与 Console 入口页面。该入口不执行模块停启、后端构建、Runtime 或基础设施操作，不用于后端或跨模块换载。

开发前端的动态端口只能解决端口占用。标准入口启动的同一目录 Vite 实例共享依赖与缓存。模块换载前核对所选目录的 Vite 进程和 PID 归属，已有未受管实例时保留现场并报告 PID。启动和补起不得通过更换端口重复启动同一目录，停止后目录仍有 Vite 进程时保留缓存。

已通过原启动记录确认旧进程归属后，可由生命周期负责人逐项执行 `bash scripts/dev/restart.sh --retire-frontend <模块> <旧端口> <旧PID> <旧PGID>`。仅用于已有另一套健康受管监听的模块前端。锁内复核受管 PID、动态端口和 Console 入口，核对旧进程用户、独立进程组、工作目录、命令、启动时间和唯一空闲回环监听。仅向指定旧 PID 发送 TERM，保留缓存和 PID 文件，不按进程组清理。连接检查是瞬时快照，应避开在途验收。

全量启动顺序为基础设施 → System/IAM → Gateway → 业务后端 → Worker/Runtime → 前端与可选观测。局部启动只能在依赖已健康且选择器明确时执行；Runtime 必须显式选择，Gateway 的选择器例外保持现行脚本规则。GeoPython、Spark、DuckDB、Document、Model3D、PointCloud、Jupyter、Math、SuperMap 和 AI Workflow 属于可选 Runtime。它们的准备或健康失败必须写入 `.dev-state/runtime-failures` 并在启动输出中明确报告，随后仍允许 Gateway 与前端启动。Copilot、Agent、Knowledge 等应用后端失败继续阻断后续启动。局部启动只更新本次选中的可选 Runtime，失败替换该项退出码，成功清除该项记录，未选项保留并标明未复验。最后一项记录清除后删除失败文件。存在失败记录时不能宣称对应 Runtime 就绪，必须按记录逐项修复或显式停用。停止时先停业务与 Worker，最后停 System 和基础设施。任一停止失败都要保留现场、报告进程归属和未停止项，不能强杀无归属进程。

重启不是简写的 `stop + start`：标准入口必须保留 Swagger 预检、停止失败边界、锁和进程复核。脚本只操作当前工作区及其登记的项目，不接管其他会话或生产容器。

本机单独重启运行中的 System 时，`restart.sh -system` 在停止前确认核心 Infra、端口、数据库配置与 Swagger。日志启动器和后端按启动入口的 Go 环境与指纹预构建，候选文件在停止成功后发布。启动仍复核指纹、按原流程准备数据库并等待 ready。

只换载运行中的 System 或 Asset 后端时，使用 `bash scripts/dev/restart.sh --backend system` 或 `--backend asset`。此入口要求现有端口表完整，资产模块另需 System 已就绪。在同一生命周期锁内，先核对 PostgreSQL 归属、映射和库名，再以候选程序的 `check-database` 和运行账号只读检查模块及 Common 版本。System 同时校验迁移历史。预检失败保留旧服务，版本不符须另行完成正式迁移。通过后只向已核实的后端 PID 发送 TERM，复用端口表，保留前端、Worker 和其他服务。该入口不执行安装、授权或基础设施更新。停止到新实例 ready 之间仍可能短暂不可用，不适用于首次部署、迁移、共享依赖或多模块变更。

### 模块迁移与 Worker 顺序

原生开发批量停止时，同一阶段的进程并行等待。共同停止 Meta 和 Manager 时，先卸载所选 Meta 扫描 Worker 的托管作业并等待 Worker 退出，保留 Manager 接收在途索引写入，再停止其余业务进程。单独停止 Manager 不扩大到 Meta。Meta、Quality、Security 和 Transfer Bounded Worker 收到 TERM 后停止领取，已领取任务最多有 20 秒排空时间，脚本按 Compose 的 30 秒窗口为排空和注销留出时间。Transfer Continuous Worker 等待 10 秒，其他常规进程等待 5 秒。已退出的进程无需等满时限。超时升级为 KILL 前须再次核验进程启动时间、命令和工作区归属，身份不符时保留 PID 文件并报告失败。System 最后停止。

依赖迁移、Swagger 生成、Go 编译和服务启动分阶段进行。迁移失败时停在已落库阶段并保留恢复入口，不能用代码版本掩盖 schema 状态。Meta、Transfer、Quality Worker 只有在后端和依赖版本确认后才启动；Worker 日志和进程身份必须可回溯。

## 2. 原子构建与依赖指纹

依赖更新前停止受影响服务，再同步锁文件、依赖目录和版本指纹，随后按模块构建并复核构建身份。Go 增量构建只能使用标准入口，不直接 `go run`、不自行创建 `bin`。增量结果必须核进程实际加载的模块路径、构建时间和 commit。

Python 依赖在模块隔离环境内同步，GeoPython、PointCloud、Document、Model3D 保留各自原生依赖与私有工具包边界；产品部署仍使用正式镜像。Node 依赖遵循根工作区锁文件和 overrides，不在共享前端保留独立 `node_modules`。

包含本地 editable 包时，标准脚本先核对目标 venv 是否已经满足 `pyproject.toml` 的构建后端声明。构建后端满足时复用该 venv 并使用 `--no-build-isolation`，避免为已具备的 `setuptools` 再访问外部包源；缺少后端或无法判断时保留 pip 默认构建隔离，继续遵守配置的索引、证书和 TLS 策略，不使用 `--trusted-host` 绕过验证。构建后端不足的诊断必须随安装失败保留，不能把网络或证书故障改写成依赖已同步。

依赖指纹只证明本次构建输入，不证明运行服务已经换载。换载前停受影响服务，换载后核监听、健康和构建 ID。失败保留旧服务状态和日志，不自动回滚未授权的卷或配置。

## 3. 构建身份

构建身份至少包含 commit、模块、依赖锁摘要、编译器／Runtime 版本和镜像标签。Python Backend、Go Backend、Worker、GeoPython/Model3D 原生 Runtime 分别记录实际进程身份。产品容器验收与 macOS 原生开发验收分开，不能以本地工具存在替代 Linux 镜像。

## 4. 健康响应

`/health/live` 只说明进程存活，`/health/ready` 说明模块依赖和版本已就绪。容器状态、回环 HTTP、公开 HTTPS 和业务验收分层记录。Swagger 预检、健康检查或日志投递探针失败时，只说明对应层失败，不把核心设施健康写成业务完成。

## 5. 验证要求

启动、停止、局部重启、全量重启和 keepalive 均核生命周期锁、进程归属、端口、构建身份和失败边界。依赖更新至少核一条受影响服务的真实加载身份。公共契约、迁移、权限或容器边界变化必须跑对应标准门禁。没有真实 Hosted、浏览器或产品镜像条件时，保留未覆盖项。

### 5.1 换载验收的提交血缘判断

换载验收读取目标源码提交和模块 `/health/ready` 返回的 `git_commit`，使用
`git merge-base --is-ancestor` 判断两者在同一提交图中的关系。不能用 SHA 字符串
大小或就绪状态代替这项判断。标准入口可调用
`scripts/dev/runtime-lineage-acceptance.py`，其结果分为四类。

* `same` 表示运行提交就是目标提交，可继续验收。
* `newer` 表示目标提交是运行提交的祖先，运行版本是同一主线的后代，可继续验收。
* `older` 表示运行提交是目标提交的祖先，必须交回统一生命周期入口按标准参数换载，不能用旧版本做产品验收。
* `diverged` 或 `unknown` 表示提交不在可判定的同一主线，必须阻断验收并保留原因。

旧版本可通过 `--auto-reload --restart-command ... --health-url ...` 交给标准换载命令，
换载后脚本会重新读取 `ready/registered` 和 `git_commit`。脚本本身不绕过生命周期锁，
不直接停止或接管其他会话的服务。

<a id="一、生命周期互斥"></a><a id="模块迁移与-worker-启动顺序"></a><a id="本机启动后的后台工作检查"></a><a id="二、原子构建"></a><a id="三、运行时依赖构建输入"></a><a id="python-依赖同步"></a><a id="runtime-补充约束"></a><a id="node-依赖安装"></a><a id="四、构建身份"></a><a id="python-backend-身份"></a><a id="五、健康响应"></a><a id="六、验证要求"></a><a id="meta、transfer-与-quality-worker-启动单元"></a><a id="进程身份与运行日志"></a>


<!-- 兼容旧链接：主题已归并到现行规则，保留旧锚点。 -->
<a id="metatransfer-与-quality-worker-启动单元"></a>
<a id="一生命周期互斥"></a>
<a id="三运行时依赖构建输入"></a>
<a id="二原子构建"></a>
<a id="五健康响应"></a>
<a id="六验证要求"></a>
<a id="四构建身份"></a>
