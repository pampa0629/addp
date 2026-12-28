# Monitor HTTP 质量与采样历史证据

[返回 Monitor 历史证据](Monitor历史证据.md) · [返回验收证据索引](../验收证据索引.md)

本页仅保留 HTTP 来源、固定版本、代表性作业、正式产品窗口结论和未完成项。现行规则见[HTTP 接口质量规范](../../运行指标与资源查询.md#64-http-接口质量分阶段接入)及[运行观测规范](../../addp平台运行观测规范.md#正式-python-后端与接口质量页面的本机隔离验收)。SDK/Linux T2、受控页面、Hosted 和产品验收分开认定。

[来源与公共 mTLS](#http-history-sources) · [采样与编译协调](#http-history-sampling) · [Linux 关键证据](#http-history-ci-polls) · [正式产品与待办](#http-history-product-windows) · [停源历史趋势](#停源实例-http-历史趋势首期)

<a id="http-history-sources"></a>
## 本地一期、公共 mTLS 与 SDK 来源

| 主题 | 结论 | 边界 |
| --- | --- | --- |
| Go HTTP 本地一期 | Router、HTTP 配置/CAS、冻结恢复、租约、权限和受控页面分项已有通过证据。 | 固定源码 3ee46b77fd84fe1a915874a11e0e97b843cac8bd，未覆盖 Python、正式密码/MFA、Trace、拓扑、Hosted 和 T5。 |
| 公共 mTLS | tmpfs 换证后 localhost/IP 叶证书匹配、严格 TLS、窗口公式、自然采样和退出清理通过。 | HEAD 1c4ec8df446f427da372a296646967879c486d6a，换证实现 bd2ab54ef0662b09f64aa9bc7b4f59424f749100，只是公共前置。 |
| Python SDK | 两个 ASGI SDK 的统一生命周期、独立 HTTP 指标和原生扩展加载已在本机/Linux 实链验证。 | 实现 0eca81f9b41c26b4f40375fa661067def49d56f2，夹具不是完整 Agent/Copilot backend，不证明 CPU、RSS 或 cgroup 来源。 |

早期采样、来源导入和清理失败已由后续范围内证据覆盖，不重复列过程。TLS 旧失败的完整根因仍未证明，不能由后续换证通过倒推。

<a id="http-history-sampling"></a>
## 私有目录采样与 Go 编译协调

私有目录互斥、清理标记、Linux 资源检查、四阶段编译和暂停/恢复已有确定性或 Linux 证据。编译检查点固定提交 88b27a2d6a352a3868ae58bc39e7b4d435c77500，完成 48 次真实暂停/恢复、标准退出和零残留清理，只计编译专项。

预算四秒资源检查、原整体时间、硬配额和私有可写限制仍按正式规范。配额上界不等于实际 CPU/RSS，也不构成容量基线。历史目录消失的删除者、成员角色和阻塞根因未确定，成功轮未触发持续 D 的有界等待观察，不能宣布旧故障已根除。离线归属复核只能形成 unique_candidate，缺少同一请求的成对时间边界时不判定客户端、转发和 daemon 的分段耗时。

<a id="http-history-ci-polls"></a>
<a id="http-natural-four-stage-budget-passed-20261104"></a>
## 自然 Linux 结论与关键证据

| 固定源码 | 作业 | 结论 |
| --- | --- | --- |
| fa7ae6dc34af264fb14c31c48b048fc26514efb4 | Job 122070268771 | HTTP T2 通过，覆盖 Go、两 Python SDK、查询/趋势、告警签名重试、同一事件恢复、停源隔离和清理。 |
| fca35fa31adf1376e0415a040266400fb5affe0c | Job 126544907993 | 四阶段编译、采样、Go/Python 功能和清理通过，短查询阶段没有暂停样本，不补造覆盖。 |
| a21ee1f8b16304b073e730a51cac8c7e2d799dcd | Job 128625414275，归档 13603723953 | 最新独立 Linux HTTP T2 通过。Go、两 Python SDK、自然窗口、告警恢复、停源前历史读取、来源隔离、四阶段和零残留均有证据。 |

最新轮在原 1200 秒内完成，245 次请求未超阶段和总额，208 次资源检查均小于四秒。该结果不扩张到当前工作区、父 workflow 或 Platform。Trace 实链另见[MonitorTrace历史证据](MonitorTrace与日志历史证据.md#trace-linux-a21ee1f8-20261108)。同提交 Platform consistency 因 Node 前置失败而跳过，HTTP/Trace runner 仍按本地层级认定。

<a id="http-history-product-windows"></a>
## 正式产品窗口、准入与待办

正式 Agent/Copilot 到 Console/Monitor 的完整 HTTP 页面链仍未验收。历史 full 窗口止于投影、镜像/软件包下载、编译协调或资源检查，镜像完成、清理通过和 SDK T2 不能记作产品闭环。未启动正式入口的准备中止记录仅算未运行。

已有确定性或受控页面证据包括页面断言、两阶段注销计数、旧凭证 401、输入保护、APT 分类、命令超时、卷测量、等待回执和失败清理。未证明真实产品浏览器登录、注销、会话撤销、完整启动取证、暂停后并行性能和长期稳定性。

保留两条代表性缺口。2026-11-07 full 窗口私有快照 368e96296550c2b968d254776ea3207c9301e8cd，Run addp-http-local-b4adab26b1be431f9f977bf34c13b95b，编译资源截止、入口退出 2、清理零残留，未进入产品镜像和身份页面。并行测量专项私有快照 b40fca70f70ad0a4eed4a11ac161cef3c32089bd，Run addp-http-local-81ebc6b4f559403cb507be3886bfed9e，止于启动锁等待，未产生并行测量或完整暂停恢复样本。

后续待办如下。

1. 在独立产品窗口补 backend、密码/MFA、真实采集/API、Console/Monitor 页面、停源、两阶段注销 204 和旧会话 AuthContext 401，并分别核业务和清理。
2. 补启动交接回执与暂停后并行测量的真实证据。
3. 取得目录消失或停止超时的同次归属、等待角色和时钟边界，持续 D 未触发、历史删除者和唯一根因未明的限制继续保留。
4. Hosted、容量、长期留存和 T5 依独立范围验收。

## 停源实例 HTTP 历史趋势首期

支持按原实例和明确的离线前绝对区间读取历史，状态保持 not_active，历史可用性单列。当前用户权限、唯一采集序列和进程启动时刻分别核验，实时摘要、排行和告警仍沿实时口径。

固定源码 3de409013281be94adf19387189196d6c05df6f2 的 Job 127363429153 通过 Go 和首个 Python SDK 的 Prometheus 停源历史回读、实时空观测及另一来源隔离，业务、预算和零残留分别核验。后续 a21ee1f8b 的 Linux HTTP T2 再次通过相关停源断言。接口质量 T3 和构建通过，原全量 Monitor 浏览器被主动中止，不能记整套通过。正式产品真实身份页面仍属上节待办。

<!-- 保留稳定旧片段，定位至本页结论与待办。 -->
<a id="formal-python-http-local-20261028-cache-reclaim"></a><a id="formal-python-http-local-20261028-image-auth"></a><a id="formal-python-http-local-20261028-resource-list-deadline"></a><a id="go-cache-reclaim-deterministic-20261028"></a><a id="http-agent-apt-bounded-diagnostic-20261101"></a><a id="http-apt-transport-diagnostic-local-20261102"></a><a id="http-apt-transport-natural-linux-20261103"></a><a id="http-bounded-wait-evidence-20261101"></a><a id="http-bounded-wait-linux-success-086-20261101"></a><a id="http-browser-logout-contract-20261104"></a><a id="http-checkpoint-follow-clauses-20261103"></a><a id="http-compile-checkpoints-local-20261103"></a><a id="http-compile-parallel-admission-lock-20261107"></a><a id="http-compile-pause-reserve-checkpoints-passed-20261106"></a><a id="http-compile-pause-reserve-runtime-20261106"></a><a id="http-compile-pause-runtime-volume-list-deadline-20261106"></a><a id="http-compile-pause-sampler-admission-timeout-20261106"></a><a id="http-compile-start-handoff-deterministic-20261108"></a><a id="http-confirmation-followup-manual-20261030"></a><a id="http-confirmation-followup-manual-20261031"></a><a id="http-formal-admission-runner-linux-20261101"></a><a id="http-formal-page-oracles-20261031"></a><a id="http-formal-page-window-projection-failed-20261031"></a><a id="http-formal-product-window-agent-apt-failed-20261101"></a><a id="http-formal-product-window-copilot-apt-failed-20261102"></a><a id="http-formal-product-window-resource-timeout-20261103"></a><a id="http-full-agent-build-deadline-20261104"></a><a id="http-full-agent-timeout-over-budget-20261104"></a><a id="http-full-apt-candidates-private-measurement-deadline-20261107"></a><a id="http-full-compile-inspect-command-failed-20261106"></a><a id="http-full-compile-inspect-resume-deadline-20261106"></a><a id="http-full-compile-start-agent-apt-connect-20261107"></a><a id="http-full-frozen-compile-resume-deadline-20261106"></a><a id="http-full-logout-agent-volume-read-failed-20261105"></a><a id="http-full-monitor-apt-index-failed-20261103"></a><a id="http-full-resume-snapshot-agent-volume-deadline-20261107"></a><a id="http-full-stream-resource-deadline-20261104"></a><a id="http-full-system-list-inspect-deadline-20261105"></a><a id="http-full-volume-snapshot-compile-state-changed-20261107"></a><a id="http-incremental-build-progress-20261104"></a><a id="http-linux-a21ee1f8-20261108"></a><a id="http-linux-ci-20261028-private-directory-recurrence"></a><a id="http-linux-followup-manual-20261029"></a><a id="http-linux-followup-second-manual-20261029"></a><a id="http-linux-followup-third-manual-20261029"></a><a id="http-linux-gotmp-recurrence-20261030"></a><a id="http-linux-minimal-forensics-20261029"></a><a id="http-linux-resource-windows-managed-20261104"></a><a id="http-monitor-apt-signature-diagnostics-20261103"></a><a id="http-natural-linux-budget-passed-20261104"></a><a id="http-preparation-directory-categories-20261103"></a><a id="http-private-openssl-config-20261031"></a><a id="http-process-source-gotmp-recurrence-20261030"></a><a id="http-product-timeout-bounded-diagnostics-20261104"></a><a id="http-remaining-completed-20261031"></a><a id="http-resource-wait-poll-deterministic-20261104"></a><a id="http-stable-read-owned-go-20261030"></a><a id="http-stop-confirmation-real-dt-20261101"></a><a id="http-stop-confirmation-recurrence-20261030"></a><a id="http-three-compile-stages-20261030"></a><a id="http-three-stage-followup-manual-20261030"></a><a id="http-trace-apt-natural-linux-1d15-20261102"></a><a id="http-volume-checkpoints-local-20261103"></a><a id="http-volume-checkpoints-natural-linux-20261103"></a><a id="http-window-fixture-outer-receipt-20261104"></a><a id="正式产品窗口准入与失败诊断"></a><a id="自然-linux-轮询与归档复核"></a>
