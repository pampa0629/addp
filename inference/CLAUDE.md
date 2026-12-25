# Inference 模块

Inference 是 ADDP 统一 AI 推理 owner。正式契约见 [AI 推理接口规范](<../docs/spec/addp AI推理接口规范.md>)。

- System 只登记 `inference_runtime` Engine Instance。
- 本模块拥有 Provider Connection、Model Deployment、Model Profile 和加密凭据。
- 本模块拥有只读 Provider Template 目录、服务端连接检测和模型发现；模板只用于创建正式资源，不形成第二套配置模型。
- Agent、Copilot、Manager 拥有各自 Scenario Binding，调用 `addp.inference/v1`。
- 不新增厂商环境变量、调用方直连或隐藏 fallback。
- API 变更必须同步 Swagger、双语注解和正式规范。

## 专题导航

| 阅读目的 | 正式契约 |
| --- | --- |
| 唯一技术路线、Runtime 发现与多实例前提 | [目标与唯一技术路线](<../docs/spec/addp AI推理接口规范.md#一目标与唯一技术路线>) |
| Provider、Deployment、Profile 与场景绑定的归属 | [资源模型与 owner](<../docs/spec/addp AI推理接口规范.md#二资源模型与-owner>) |
| 适配器、Chat 输出上限、温度与思考模式 | [模型适配与调用参数](<../docs/spec/addp AI推理接口规范.md#模型适配与调用参数>) |
| 只读模板、服务端检测与模型发现 | [Provider Template 与快速接入](<../docs/spec/addp AI推理接口规范.md#21-provider-template-与快速接入>) |
| 快速接入冲突拒绝、发现与网络检测边界 | [复用冲突](<../docs/spec/addp AI推理接口规范.md#复用部署与配置冲突>)、[模型发现](<../docs/spec/addp AI推理接口规范.md#服务端模型发现>)、[网络可达](<../docs/spec/addp AI推理接口规范.md#runtime-网络可达性>) |
| Platform／Tenant 范围、场景解析与数据面身份 | [范围和授权](<../docs/spec/addp AI推理接口规范.md#三范围和授权>) |
| 场景优先级、历史快照与窄模型标签权限 | [场景解析](<../docs/spec/addp AI推理接口规范.md#场景绑定解析与历史快照>)、[标签投影](<../docs/spec/addp AI推理接口规范.md#窄模型标签投影>) |
| 凭据设置、轮换、删除、加密与响应边界 | [凭据](<../docs/spec/addp AI推理接口规范.md#四凭据>) |
| 资源管理 API | [控制面 API](<../docs/spec/addp AI推理接口规范.md#五控制面-api>) |
| Provider／Deployment 删除、Profile 禁用与回收前提 | [资源删除与引用限制](<../docs/spec/addp AI推理接口规范.md#资源删除与引用限制>) |
| 统一推理协议、Profile 解析与请求校验 | [数据面 API](<../docs/spec/addp AI推理接口规范.md#六数据面-api>) |
| 数据面错误、重试、超时与响应完整性 | [错误与重试](<../docs/spec/addp AI推理接口规范.md#错误与重试边界>)、[超时分类](<../docs/spec/addp AI推理接口规范.md#超时与响应完整性>) |
| 上游诊断、敏感信息保护与受控提示 | [诊断日志与提示](<../docs/spec/addp AI推理接口规范.md#诊断日志与提示>) |
| Agent、Copilot、Manager 的场景职责与配置边界 | [Copilot](<../docs/spec/addp AI推理接口规范.md#copilot-场景与领域职责>)、[Agent](<../docs/spec/addp AI推理接口规范.md#agent-场景与工具编排>)、[Manager](<../docs/spec/addp AI推理接口规范.md#manager-场景与向量化约束>)、[共同约束](<../docs/spec/addp AI推理接口规范.md#调用方与-inference-的共同边界>) |
| Console／System 配置管理入口与强类型资源 | [配置管理入口](<../docs/spec/addp AI推理接口规范.md#八配置管理入口>) |
| 授权、凭据、能力、场景解析及上游错误的验证 | [验证要求](<../docs/spec/addp AI推理接口规范.md#九验证要求>) |

验证要求是检查清单，实际结果按[测试与验收规范](../docs/spec/addp测试与验收规范.md)分层记录。受控上游测试不代替新代码部署后的真实厂商调用；未运行、失败和未覆盖项分别说明，不计为通过。

## 平台离线模型包预置

平台部署人员可在隔离的部署主机上使用 Inference 的同一可执行文件。此入口不启动 HTTP 服务，不创建 Deployment 或 Profile，不接受来自租户的命令、解释器路径或目标位置。只处理已通过来源和再分发许可审查、从可信渠道独立取得整包摘要的介质。禁止把待验文件自行计算的摘要用作批准依据。自行转换的 DeepForest 可按[模型包复现与独立复核](../scripts/build/README.md#deepforest-模型包复现)准备发布材料。

```sh
"$INFERENCE_BINARY" model-package verify "$PACKAGE" "$APPROVED_SHA256" "$PYTHON"
"$INFERENCE_BINARY" model-package stage-platform "$PACKAGE" "$APPROVED_SHA256" "$PYTHON"
```

- `verify` 只检查本地包，支持 RGB 二分类、[显式声明实例标记的模型包](<../docs/spec/addp AI推理接口规范.md#语义分割执行核验>)和[离线旋转框检测包](<../docs/spec/addp AI推理接口规范.md#离线旋转框检测包>)，ZIP 上限 128 MiB。验证压缩包摘要、清单、成员摘要、来源及许可字段、ONNX 自包含性和图签名，使用合成样本核对各通道原始输出。绝对和相对容差均为 0.0001，试算和入库共用两分钟预算。失败时不启用任何模型。
- `PYTHON` 是运维预置的隔离解释器绝对路径。已测 Python 3.12、numpy 1.26.4、onnx 1.18.0、protobuf 7.37.0、onnxruntime 1.30.0。通用 Inference 镜像不带这些依赖。CPU 检查进程只接收包内容和固定校验程序，不继承存储凭据。进程隔离参数不提供系统级网络或内存限制，部署方应限制外网访问及资源用量。无模型任务的普通启动不依赖该环境。
- `stage-platform` 重新完成全部校验后才使用[平台对象存储配置](../docs/spec/configuration/部署环境与密钥.md)。要求显式提供 MINIO_ENDPOINT、MINIO_ROOT_USER、MINIO_ROOT_PASSWORD，凭据由部署系统注入并限制在所需管理范围。使用专用私有桶，首期只支持无桶策略、通过身份授权的配置。无法核实、存在自定义桶策略或条件创建冲突时均拒绝写入。确认部署后端支持条件创建。新包使用 `If-None-Match: *` 单次写入 `inference` 区域下的 `platform/models/<整包 SHA-256>.zip`。同版本只读校验。回读失败保留现场，核查后再试，禁止覆盖。
- 包根目录只允许 `manifest.json`、`model.onnx`、`smoke.rgb`、`smoke.json`、`LICENSE.txt`、`NOTICE.txt`、`MODEL_CARD.md`、`README.md`、`SHA256SUMS`。清单 files 列出除清单自身和摘要表外的文件，摘要表另含清单。字段与实际校验见[CPU 检查程序](backend/internal/modelpackage/probe.py)。不解压到文件系统，不执行包内代码。
- 本地复核可显式设置 ADDP_TEST_MODEL_ARCHIVE、ADDP_TEST_MODEL_SHA256、ADDP_TEST_MODEL_PYTHON 并运行 `make test-module MODULE=inference GO_ONLY=1`。旋转检测包另设 `ADDP_TEST_MODEL_OPERATION=oriented_detection`。测试仅使用内存存储，不执行真实预置。部署验收须另核真实对象存储、授权、冷启动和版本绑定。

## 启用本机 CPU 推理

- 部署方在 Inference 进程环境设置 `INFERENCE_CPU_PYTHON` 为上述解释器的绝对路径。默认留空，关闭本机推理。启用后按需加载，模型路径、解释器和依赖均不由 API 指定。进程使用同一平台对象存储配置，运行身份只需专桶的策略查询、必要的桶元信息读取和平台包读取权限。写入由预置身份承担。不要给服务增加存储管理员权限。
- PostgreSQL 和 MySQL 均由部署身份执行 `prepare-database`，将 Inference 结构从 v1 升到 v2。旧部署的 `verified_cpu` 初始为空。升级后由管理员逐个探测需要在 Develop 选用的本机部署，再刷新设计器模型列表。已有任务的执行核验规则保持不变。
- 平台管理员在模型服务的高级设置创建本机 ONNX Provider，按需授予租户访问权限，添加部署并选择批量分割或旋转目标检测，填写已核准的整包摘要。检测还需完成 System [服务权限迁移](<../docs/spec/addp AI推理接口规范.md#检测执行核验>)。在部署表格执行探测，确认合成样本、版本与标签后绑定 Profile。授权、版本与复用规则见[平台离线 CPU 部署](<../docs/spec/addp AI推理接口规范.md#平台离线-cpu-部署>)。禁用阻止后续计算和在途结果返回，进程会在换包或服务退出时回收。
- 探测返回 503 时检查解释器、离线依赖、私有区读取权限、桶策略和整包摘要。409 表示部署或服务当前不可用，504 表示超时。工作流窗口接口只接受同租户 AI Workflow，必须通过 Develop 回查当前执行。微服务用 `DEVELOP_URL` 指向可信 Develop 后端。复用 SAM 3 部署时按[批量地物分割](<../docs/spec/addp AI推理接口规范.md#批量地物分割>)隔离交互和批量调用。详见[语义分割执行核验](<../docs/spec/addp AI推理接口规范.md#语义分割执行核验>)。

## 接入本地 Strata 对话模型

在「AI 模型服务」选择「接入模型服务 → 本地部署 → Strata」。部署方负责运行 Strata 和保管权重。示例中服务仅监听回环地址，端点为 `http://localhost:18082/v1`。跨主机或容器按[网络可达性](<../docs/spec/addp AI推理接口规范.md#runtime-网络可达性>)调整。平台连接只授权目标租户。

1. 由 Inference 发现模型。核对 `qwen4-35b-a3b-balanced` 与服务实际返回的标识，按[发现规则](<../docs/spec/addp AI推理接口规范.md#服务端模型发现>)确认启用列表。
2. 建议模型使用 `chat/text`、`max_tokens`、可配置温度及上游默认思考模式。若要求关闭思考，先在 Strata 启动配置中设置 `effort=off` 并验证。32K 上下文和单并发也由上游控制。
3. 创建部署和档案后，在目标租户核对可见性并验证实际对话。模型发现与部署探测均不能证明结构化输出或工具调用可用。业务场景只绑定档案。对话档案不进入影像算子的候选列表，Orchestrator 通过任务提供者编排已保存任务。
