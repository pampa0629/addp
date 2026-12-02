# ADDP 模块与引擎注册治理后续验收

稳定规则见[术语表](../concepts/addp术语表.md)、[模块架构图](../concepts/addp模块架构图.md)、[新模块开发指南](../spec/addp新模块开发指南.md)和[测试与验收规范](../spec/addp测试与验收规范.md)。

## 剩余证据

- [ ] [模块注册恢复](../spec/testing/scenarios/部署与执行恢复.md#module-registry-recovery)走 GitHub Hosted Ubuntu x86_64。用正式进程验证 Manager 和 Copilot 先于 System／Gateway 启动、System 中断后同一 `instance_id` 重注册、Gateway 路由收敛，核对注销和零残留。
- [ ] [消费方与引擎恢复](../spec/testing/scenarios/部署与执行恢复.md#consumer-engine-recovery)走专用 macOS Runner，准备见 [Online 后续事项](ADDP%20CI治理与Online验收待办.md#addp-online-验收后续事项)。核对三个页面首次访问、同一 Manager iframe 随业务引擎离线和恢复自动更新、消费方 PID 不变，以及夹具恢复和退出清理。

按[当前 workflow](../../.github/workflows/online-t4-gates.yml)分别分发。两项各需真实报告及清理证据，人工联调、确定性门禁和历史排队记录均不作为通过依据。两项证据齐备并回写验收结论后删除本文。
