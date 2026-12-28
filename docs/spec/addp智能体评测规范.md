# ADDP 智能体评测规范

[场景清单](#三场景契约) · [统一门禁](#五统一门禁) · [发布基线](#八正式发布评测基线) · [验证](#十一验证) · [交互协议](addp智能体交互协议规范.md) · [Tool 开放](addp智能体Tool开放规范.md)

## 一、目标与分层

评测按协议事件和 Owner 副作用判定，不逐字匹配回答，不用模型自评、关键词命中或脚本模型替代真实回归。场景、在线证据、模型回归、门禁报告和比较报告分别使用 `addp.agent-scenario/v1`、`addp.agent-online-evidence/v1`、`addp.agent-model-regression/v2`、`addp.agent-evaluation-gate/v2`、`addp.agent-evaluation-comparison/v1`。

- **离线层**：真实 DeerFlow Harness、Inference Adapter 和 Manifest Tool Adapter，验证 Skill 路由、白名单、结果、暂停/取消、租户隔离、交互和持久化。不消费在线凭据。
- **定向在线层**：`online_runner.py` 通过生产 ToolExecutor、System 委托和真实 Owner API 采集黄金场景，不调用模型、不自动登录审批、不启停服务。User Token 只能由正式 OAuth 登录存储的 Refresh Token 刷新取得，禁止 `ADDP_TOKEN` 或命令行注入。
- **真实模型回归**：`model_runner.py` 调用生产 `stream_agent_response`、Skill、Harness 和真实 Inference，使用指定租户和既有服务身份。绑定、凭据、超时或服务不可用均失败，不回退脚本模型。

## 二、场景契约

场景按真实风险组织，不按环境复制 DSL。当前至少覆盖：

| 主题 | 必须验证 |
| --- | --- |
| 目录与 Schema | Manifest/Skill 路由、参数 Schema、资源事实、权限过滤和结构证据 |
| Tool 选择 | 必需/禁止调用、参数完整性、未登记调用、错参和模型纠正后的首败 |
| 任务与交互 | 方案确认、暂停/取消传播、租户隔离、状态恢复和副作用边界 |
| 结果与报告 | 完整交付、引用/正文分开、敏感字段脱敏和报告可比性 |

工具调用只保留生产 Schema 和白名单，写调用、未登记调用和错参均拦截并保留失败。在线评测不持久化 AgentRun、Interaction 或业务实体，合成输入由生产快照校验器生成。等待场景按正式问题判定非空，卡片提示不能代替正文。

## 三、证据与报告

每份报告记录实际源码 40 位 revision、`worktree_dirty`、场景/夹具摘要、Skill、工具名与状态、布尔断言、稳定错误码、耗时、首正文耗时和未覆盖项。模型正文字符、块数和首正文耗时由 LangChain 回调计量，Runtime 字符单列，不能把提示、路由决定或私有推理算入模型增量。

报告禁止写入 Token、授权头、Cookie、账号密码、完整工作流、引擎配置、样本行、Owner URL、Provider 配置、提示/回复全文、参数值和原始异常。输出在仓库外临时目录原子发布，拒绝未知字段和旧版结构，不建立共享 JSONL 历史目录。

## 四、统一门禁

唯一入口按前后端和运行层分组，复用相同输入、环境和命令的成功证据；基线或范围不明时重跑相应门禁。离线前端/后端门禁必须通过，在线和真实模型按场景显式选择。报告结果区分 `passed`、`failed`、`blocked`、`skipped`、`not_run`，不把准备失败或条件跳过计为通过。

比较报告只保留比较身份、模式、策略、两侧运行/源码、结构和状态变化、耗时差、回归列表、`release_readiness` 和最终状态，不复制证据摘要。存在回归判 `regressed`，无回归但不满足发布策略判 `blocked`，其余 `passed`。

## 五、正式发布评测基线

`make compare-agent-eval-release` 复用普通比较判据。只有两侧均 `online_required`、`passed` 且 `source.worktree_dirty=false`，才可 `release_readiness.eligible=true`。外部发布系统负责不可变归档、保留期和基线指针，Agent 不自动选择或更新基线。

## 六、变更与未覆盖范围

新增风险或用户路径才增加场景，先改对应规范，再同步契约和自动化。破坏性变更升级 Schema 并删除旧解析器/夹具/文档路径。模型夹具读取 [Transfer 创建定义](../../ontology/backend/internal/platform/transfer.json)，其变更须同步 Ontology 和 Agent。

评分、排行榜、趋势 UI、耗时阈值、综合分、外部归档产品、MCP Adapter、多智能体委派和隔离不属于当前发布基线，须先有真实需求和规范变更。

## 七、验证

最低入口为 `make test-agent-eval`。真实模型需显式 `make test-agent-model`，先以 `bash scripts/infra/status.sh` 核对实际端口，使用 `ADDP_AGENT_MODEL_TENANT_ID` 和仓库外的新 `ADDP_AGENT_EVAL_REPORT`，`ADDP_AGENT_MODEL_REPEATS=1..3` 控制次数。每轮失败保留报告并返回非零，不自动筛选或重跑。默认使用模块 venv，可用 `ADDP_AGENT_PYTHON` 指向独立 Python 3.12，不向运行环境安装依赖。

## 兼容旧链接

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="三场景契约"></a>
<a id="五统一门禁"></a>
<a id="八正式发布评测基线"></a>
<a id="十一验证"></a>
<a id="22-定向在线层"></a>
<a id="23-真实模型回归"></a>
<a id="32-当前场景"></a>
<a id="51-唯一入口"></a>
<a id="52-离线门禁"></a>
<a id="53-发布门禁"></a>
