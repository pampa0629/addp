# Monitor 实例与服务发现历史证据

[返回 Monitor 历史证据](Monitor历史证据.md) · [返回验收证据索引](../验收证据索引.md)

本页只保留实例绑定、服务发现、cgroup、启动观察器和后续待办的长期结论。身份、权限、采样、启停规则以[平台运行观测规范](../../addp平台运行观测规范.md)和[开发生命周期规范](../../addp开发服务生命周期与构建身份规范.md)为准。

## 清单接入与实例绑定

- `fb13955d8f3cc48b254f2c840e55b8f8f638d2cc` 的 Linux Hosted 证据证明单台 VM 只创建一次主机，System 与 Monitor 分别读取和刷新清单，采集 API 删除 404、停用版本递增以及部署/Infra 清理通过。[Job39127927703](https://github.com/pampa0629/addp/actions/runs/39127927703)。这不证明产品已提供主机 DELETE。
- `fee7cb91d8ef674d2beb41036a288519bc1d6be7` 证明新 Monitor 进程绑定当前主机、旧实例变为 not_active、停用后同进程绑定拒绝、启用后恢复，受控 Console 导航、标量和主机版本通过。[Job39169909912](https://github.com/pampa0629/addp/actions/runs/39169909912)。

证据只覆盖一次性 Linux VM 和受控页面，不外推 macOS、多主机、Business 或 T5。端点、进程实例、主机绑定是独立事实，不能按地址或数据库所在 VM 猜测。

## 多 Worker 与副本隔离

固定 `6d42e4621f2bed671814c11eb365fcde4064f301` 的 T2 以一个 Backend 和两个同模块 Worker 验证独立实例、端点、启动时刻、CPU/RSS、趋势、告警恢复和项目清理。停止 Backend 或单个 Worker 只清除其来源，另一个继续有效。该证据不证明真实 System 多 Worker 登记、主机绑定或跨主机 HA。

Meta、Quality 可选 1/2 个 Worker，Transfer bounded/continuous 可选 1/2 个副本，副本使用具体单元名，禁止活动缩容、外来 PID 和连续 Worker 共用固定 Owner。入口和本地门禁已有通过，但 `platform-node-metrics` 的 `meta-workers`、`transfer-workers`、`quality-workers` 尚无正式 Hosted 登记/绑定、停止补回和页面闭环。任务竞争、租约接管和跨主机 HA未覆盖。

## 服务筛选与分页恢复证据导航

受控验证确认登记端点、承载 IP、环境名称、时间和离线原因按各自口径匹配。筛选在计数与分页前生效，已提交条件随分页、刷新、重载和 Console iframe 导航恢复，未提交草稿不影响自动刷新。`lease_expired` 只表示失联，不证明进程退出。

自动筛选、IME、防抖、回第一页、清理旧趋势和迟到请求取消已在本地 Monitor 浏览器门禁验证，公共交互归[自动筛选与已提交范围](../../../../common-frontend/docs/components/页面状态与导航.md#自动筛选与已提交范围)。受控页面不计正式身份 Hosted。

趋势比较保留独立视口和上下文，CPU 用核、RSS 用原容量。缺样、陈旧、启动裁剪不计算差值，不用百分比替代原单位比较。个人 Safari 只证明布局、曲线和提示可见，正式身份长窗和同比未覆盖。

## 服务实例 cgroup 证据导航

固定 `1f9b44df83d48a78b96fbe4b3d91e447624b8518` 的 `cgroup-source` 通过 [Job120853412269](https://github.com/pampa0629/addp/actions/runs/40085914201/job/120853412269)，验证三个 SDK、受限组、boot/inode/PID namespace、完整分钟 CPU、memory.current 和错身份拒绝。无样本不补零，异常点号、超量和非规范输入拒绝。

配额视图已覆盖部署只读证明、System 租约、当前用户授权和查询重核，但共享组 T2 不证明独立容器、完整 Linux 限制层级或正式身份配额页面 T4。当前 `954220f1688f1737dc8ffc0984aecfc98019ea4a` 只修正 240 号迁移约束并完成隔离 PG 复核，不能当作容器链路验收。[240 定向恢复](../../../guide/troubleshooting/数据库迁移.md#240-号进程内核身份声明迁移的定向恢复)

## 服务组部署预期与运行确认

部署入口按模块、角色、用途发布预期，System 只读汇总有效租约。计划停用须在首个停止动作前成功发布，局部启停不改其他组，发布失败不伪装成功。严格递增 UTC 微秒标记用于区分同秒实质变化。真实 PostgreSQL、发布/停止屏障和本地生命周期门禁通过，真实租约故障、恢复、签名通知 Hosted 未覆盖。

部署意图不等于实际运行，历史登记数不等于首次在线确认。现行正文见[规范4.8](../../observability/主机与采集发现.md#48-服务部署预期与分组租约观测)和[规范7.1.1](../../平台告警与通知.md#711-服务组失联规则)。

## 部署观察器生命周期

合作式取消、唤醒和检查点已修复 SIGTERM 退出竞态，固定 `1fb051a50e7c46975411542a0e9340f7fcb97929` 的 Platform 门禁通过。[Job121248639865](https://github.com/pampa0629/addp/actions/runs/40219785488/job/121248639865)。旧间歇失败缺 Python 栈，后继未复现不等于根因已证实。

ready 交接竞态由 `029e14776064a9a033ae2dd859f44951a0903b33` 修复，旧 ready 在新写入者启动后退役，严格单链接检查保留；危险私有文件在创建 child 前拒绝。[Job132526100819](https://github.com/pampa0629/addp/actions/runs/43620893019/job/132526100819) 通过 56 项发现、6 项证明和 Platform 门禁。该结果不外推其他私有文件或长期认证。

## Backend 启动失败与就绪屏障

固定 `51b5b26c7c5e88fc8d7e301c29c0dd01b540df56` 的真实 PostgreSQL 场景验证失败可见、重试清除、迟到旧尝试拒绝、登记后清除和注销不复活。`26aa994ec405585e9306a76c6d9ca6083d25553a` 的一次性 Linux VM 验证 Standard 编译失败重试、Catalog 登记前退出和持续未就绪超时。结果仅属本机隔离，非 Hosted 或生产 Compose。

旧 Lima 尝试因 EROFS/宿主空间中止，未注入真实故障，根因未确认。Standard 新 Hosted 启动失败/重试仍待独立验收。[Standard 正式场景](../scenarios/平台观测与语义生命周期.md#standard-开发-backend-启动失败与重试恢复)

## 本机真实采集与预算

11 月 8 日唯一 UP、mTLS、Worker CPU/RSS 和 Safari 刷新已核，完整趋势、缩放比较和原生主机绑定未覆盖。独占预算场景验证 24→34→35 超限→34 恢复，约 25,816 活跃时序，设施清零。该结果不证明产品吞吐、50 万样本压力、七天留存或 Hosted。

## 后续待办

1. 补 Standard 新版启动失败/重试 Hosted，核失败提示、新实例身份、Ready、控制进程和清理。
2. 补 Meta、Transfer、Quality 的真实多 Worker 登记/绑定、停止补回和页面闭环，另验独立容器限制层级。
3. 按所属专题补原生 Mac 绑定、长窗比较和正式身份配额，不重复已有有效采样。

服务组失联真实故障与通知见[告警专题](Monitor告警与规则历史证据.md#alert-evidence-availability)。
