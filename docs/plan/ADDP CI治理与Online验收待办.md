# ADDP CI 治理与 Online 验收待办

现行测试分层、唯一入口、隔离和报告见[测试与验收规范](../spec/addp测试与验收规范.md)。[仓库外部设置核查](#addp-github-外部治理待办)需要相应权限，[专用 Runner 部署和验收](#addp-online-验收后续事项)以实际宿主、运行报告与清理证据为准。GitHub Hosted 场景按各自已登记的隔离 profile 执行。

## ADDP GitHub 外部治理待办

### 待核查事项

- 具备仓库管理员只读权限后，核对 Actions 默认权限、fork PR 审批、Action 来源限制及 Secret 隔离。
- 核对 main 的 Ruleset、required check、实际 Job 名称和 bypass 主体。任务分支 PR 与共享区续办分别遵循[仓库协作规则](../../AGENTS.md)。
- 核对 Artifact/日志保留、Actions 用量、Runner Group/标签/并发、Environment 保护及 Secret 元数据。
- 核对失败通知接收者及策略；没有明确价值不增加外部通知或历史统计系统。
- 仅对现行 workflow 仍分派给专用宿主的 suite 准备隔离 Runner；GitHub Hosted disposable suite 按其现有 profile 执行，不套用旧的“全部 T4 依赖 macOS”说法。

### GitHub 治理关闭条件

在明确权限与范围内完成外部审计，偏差已修正或形成用户接受的决定；稳定规则更新正式规范，可用入口更新 scripts 文档，该分组无剩余待办后移除。

## ADDP Online 验收后续事项

本文跟踪专用 macOS Runner 的首跑准备和待补报告。

### 一、部署与证据边界

[Online workflow](../../.github/workflows/online-t4-gates.yml)决定 Runner 分发，[脚本说明](../../scripts/README.md)、[Online registry](../../scripts/test/online-gate.py)和 [Host Gate](../../scripts/test/online-host-gate.sh)提供标准入口。Runner 在线状态须按实际核查。

### 二、专用部署准备

1. 按[专用环境准入](../spec/testing/T4-Online验收规范.md#专用环境)配置独立账号、干净 checkout、`self-hosted`／`macOS`／`addp-online` 三个标签和同名 Environment。环境文件及证据在仓库外，凭据文件仅 owner 可读。按 suite 通过正式 UI／API 准备最小权限身份和长期业务夹具，平台与业务环境隔离，永久 Engine Instance 禁止随 Run ID 建删。
2. 手工分发前用 `bash scripts/test/online-host-gate.sh --check-only` 核验准入。触发后按[报告规范](../spec/testing/T4-Online验收规范.md#报告)核对构建身份、AuthContext、业务断言及成功、失败和中断的清理证据，保留仓库外 `addp.online-gate/v1` 报告。准入失败须先解决原因。

OceanBase 已通过[首次 Hosted Linux 完整验收](https://github.com/pampa0629/addp/actions/runs/45977146653/job/140431621980)，产品提交 `53cf3f87b`。Manager 在授权前、已有表、新增表、跨库同名表、撤权后五次预览的源端业务 SELECT 分别为 0／1／1／0／0。Transfer 读写为 5／2／0，Manager、Develop、Service 最终 6 行校验和一致。三项授权均已撤销，临时资源清理通过。原始归档（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/45977146653)；原链接：`https://github.com/pampa0629/addp/actions/runs/45977146653/artifacts/15189455589`）。Develop 原生 SQL 逐表核权已在固定提交 `71bb16a03` 验收通过，五个独立执行的源端业务 SELECT 为 1／1／0／0／0。[Hosted 作业](https://github.com/pampa0629/addp/actions/runs/45985596821/job/140460286309) · 原始归档（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/45985596821)；原链接：`https://github.com/pampa0629/addp/actions/runs/45985596821/artifacts/15192446474`）。

### 三、待取得专用环境报告的范围

以下 suite 由当前 workflow 的默认专用 macOS 作业接收。

- [ ] `consumer-engine-recovery`，优先验首次页面访问、同一 iframe 离线后自动恢复及消费方 PID 不变。详见[消费方恢复场景](../spec/testing/scenarios/部署与执行恢复.md#consumer-engine-recovery)。
- [ ] `enterprise-catalog-publishing`。
- [ ] `manager-hybrid-search`。
- [ ] `security-transfer-protection`。
- [ ] `standard-model-reference-deletion`。
- [ ] `tidb-consumer-flow`。
- [ ] `transfer-insert-only-mysql`。
- [ ] `workbench-service-consumption`。

`module-registry-recovery` 的进程乱序与租约恢复已改由 Hosted 分发，按[模块注册恢复场景](../spec/testing/scenarios/部署与执行恢复.md#module-registry-recovery)单独核对真实报告。

### 四、关闭条件

取得真实报告且核对清理后关闭对应待办。迁到 Hosted 时，同步完成唯一 profile、隔离生命周期和 CI 登记。仅有实现、确定性测试或缺报告的运行均不计为通过。专用部署待办全部关闭后移除本节。
