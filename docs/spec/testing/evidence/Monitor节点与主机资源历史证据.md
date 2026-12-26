# Monitor 节点与主机资源历史证据

[返回 Monitor 历史证据](Monitor历史证据.md) · [返回验收证据索引](../验收证据索引.md)

本文只保留采集/挂载、容量、刷新和 Safari 的长期结论。指标、授权、窗口和展示规则见[平台运行观测规范](../../addp平台运行观测规范.md)，页面状态归[共享页面状态](../../../../common-frontend/docs/components/页面状态与导航.md)。受控页面、实源 T2、个人 Safari 和 Hosted 分开认定。

[采集与挂载](#node-evidence-collection) · [容量状态](#node-evidence-capacity) · [前台刷新](#node-evidence-refresh) · [Safari 缩放](#node-evidence-safari) · [后续待办](#后续待办)

<a id="node-evidence-collection"></a>
## 采集与挂载

固定 `9a2b3d28691741397f171b94866c125722bbe388` 的 [Job119660741437](https://github.com/pampa0629/addp/actions/runs/39727468958/job/119660741437)通过八项固定窗口及查询、压力、总览、告警共 14 项，mTLS、停源恢复、预算、签名通知和容器/网络/卷清理通过。该证据只代表 Linux 来源 T2，不代表原生 Mac、72 小时留存、正式页面或生产 T5。

`3de409013` 压力探针 90 秒期限退出且未记录用例开始，后续将准备与执行预算拆分；`93f97aabf` 的本地压力场景因 exporter 报 `tls: bad record MAC` 失败，原因未明，资源已清零。不能把压力切片或旧版通过合并为完整 T2。

主机 TCP 只计宿主命名空间 ESTABLISHED/CLOSE_WAIT，受限 Desktop 缺样不补零。CPU 空闲率由同一有效忙碌率求补，热力只消费已授权 CPU/内存/挂载使用率，缺样保持中性，不形成综合健康分。固定 `e5391ca36843cd0d99233ea3f63949abb45d81d0` 的 [Job121674238730](https://github.com/pampa0629/addp/actions/runs/40351996188/job/121674238730)通过 127 单元、467 受控浏览器和构建，但新增实源摘要一轮在 mTLS 前置失败。

`platform-node-metrics` 已有原生 Linux、host 网络/PID、只读挂载和 filesystem collector 的入口与本地 runner 证据。正式登录、真实挂载/热力页面和 Hosted 清理仍未运行，不能用 Desktop 或 Textfile 替代原生 filesystem 证明。

<a id="node-evidence-capacity"></a>
## 容量状态

块设备容量默认关闭，只展示可核实的非分区 device/kind，排除 RAM、loop、分区和零容量，不计算集群总量、使用率、趋势或告警。Textfile 新抓取不等于源端新采样，关闭、失败、过期、空集合、不支持和真零分别显示。

固定 `efc577aa69fc0a190dddba2bc9bff4903fc99f88` 的 [Job123340144076](https://github.com/pampa0629/addp/actions/runs/40841858063/job/123340144076)通过采集器→Textfile/exporter→mTLS→Prometheus→Monitor 查询、逐设备核对和清理。整秒查询时点已修正，旧 no_sample 日志缺时点，不能倒推唯一根因。

页面受控场景已验证关闭、故障、过期、503、不完整响应、恢复、收起、离页、换主机和身份变化会清旧值并取消旧请求，合法零与缺样分开。末组定向 25 项和独立构建通过，但原生来源、真实 System 权限、容量开关/故障 Safari、正式 Linux 页面和 Hosted 清理未由本组完成。

<a id="node-evidence-refresh"></a>
## 前台刷新

共享筛选在计数和分页前生效，未知总数保持 null。防抖、Enter/IME、重置、分页、返回和 URL 恢复已有本地受控验证。主机/引擎 Monitor 503 项与 Console 263 项浏览器和构建通过，但同批共享前端有一项所有权失败，不记整套通过。

同身份、同对象和已提交范围可保留列表、DOM/canvas、趋势视口和比较。身份、主机 UUID、名称、版本或 enabled 改变时，等待新资源前必须清旧内容。固定 `4a6a7a4fa574ddda204b61d73acbdb5c397e1e52` 的 [Job124402993366](https://github.com/pampa0629/addp/actions/runs/41156059896/job/124402993366)通过 222 单元、272 浏览器和构建，仅代表该 Console Job。

<a id="node-evidence-safari"></a>
## Safari 缩放

受控图表验证双轴单位、缺样断线、缩放/图例/悬停不增加查询，固定 `2cd3e278fc00c19183f3508f45253d31e9eef9f8` 的 [Job120242877828](https://github.com/pampa0629/addp/actions/runs/39901181026/job/120242877828)通过 101 单元、339 浏览器和构建。固定 `74edeb978bd6a8c2874401b0df336bf050a2e0e5` 的 [Job125054853600](https://github.com/pampa0629/addp/actions/runs/41375543514/job/125054853600)产品步骤通过，但整 Job 在缓存阶段取消，不记完整 workflow 成功。

个人 Safari 只覆盖 Desktop VM 的 CPU/内存/vda 曲线、自然推进、手工刷新和视口保持。TCP、文件系统、网卡和块容量仍缺样，不能代表 Mac 物理盘、长期稳定或真实凭据续期。历史隐藏/无窗口恢复后的成功不证明已查明首因。

同身份续期修复只在新结果有效、权限和对象事实完全相同时恢复几何位置，失败、变化或离页立即丢弃，不保存凭据或旧资源。末版 735 个场景有分批通过，首轮 717/735 仍失败，定向 Console 不等于完整 Console 通过。

## 后续待办

1. 补原生 Linux 正式身份页面、挂载/inode/热力/块容量和退出清理的 Hosted 证据。
2. 补 Safari 真实凭据续期、filesystem/网卡/TCP 来源页面及长窗比较。
3. 压力失败和未知根因继续按固定源码分项登记，不用旧版通过覆盖；多主机、长期留存和生产 T5 另行认定。
