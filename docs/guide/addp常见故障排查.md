# ADDP 常见故障排查指南

按现象进入对应专题。每条记录保留现象、根因、排查顺序、处理边界与验证入口；修复过程和逐次执行流水由 Git、CI 与验收报告保存。

## 按现象查找

| 范围 | 排查入口 |
| --- | --- |
| 开发服务 | [托管命令退出后服务立刻不可用](troubleshooting/开发服务与构建.md#codex-等托管命令环境中-restartsh-退出后服务立刻不可用)、[端口被浏览器占用的误报](troubleshooting/开发服务与构建.md#restartsh-误报端口被浏览器占用)、[旧进程被反复拉起](troubleshooting/开发服务与构建.md#restartsh-报告-addp-旧进程未清理)、[部署发现停止未退出](troubleshooting/开发服务与构建.md#部署发现停止提示进程尚未退出不删除运行记录) |
| Docker 文件共享 | [原子替换后容器仍见旧文件或不可读](troubleshooting/开发服务与构建.md#docker-desktop-共享目录原子替换后容器读不到文件) |
| 采集来源 | [PostgreSQL 采集来源配对异常](../../scripts/infra/docs/指标中心与来源.md#postgresql-source-pair-troubleshooting)、[Business Redis 健康但采集安装被拒](../../scripts/infra/docs/指标中心与来源.md#business-redis-source-deployment-check)、[启动阶段报错但监控摘要显示失败 0 项](../../scripts/infra/docs/指标中心与来源.md#startup-observation-stage-failures)、[主机来源恢复报 `node-installation-changed`](../../scripts/infra/docs/指标中心与来源.md#node-installation-changed) |
| 本地容器启动与状态 | [启动阶段与失败边界](../../scripts/local/README.md#1-startsh---启动服务)、[状态展示范围](../../scripts/local/README.md#3-statussh---查看状态)、[超时与已退出容器](../../scripts/local/README.md#5-健康检查超时) |
| 生产容器与入口 | [容器状态及回环 HTTP 检查](../../scripts/prod/README.md#health-checksh)、[失败与覆盖范围排查](../../scripts/prod/README.md#问题-3-健康检查失败) |
| 依赖与镜像 | [GeoPython 依赖安装失败](troubleshooting/开发服务与构建.md#geopython-workflow-依赖安装失败)、[Document 下载 Debian 依赖失败](troubleshooting/开发服务与构建.md#document-镜像下载-debian-依赖失败阻断全量启动)、[Python 镜像冷构建过慢](troubleshooting/开发服务与构建.md#python-镜像首次构建耗时过长) |
| 镜像推送 | [代理分层验证](../../scripts/docs/Docker镜像推送代理配置指南.md#验证范围与实际操作)、[服务选择与预演](../../scripts/build/README.md#服务选择与预演范围)、[推送退出与验收边界](../../scripts/build/README.md#推送退出与验收边界) |
| 前端显示 | [Manager 预览没有数据](troubleshooting/前端与数据预览.md#manager-数据预览显示暂无数据)、[Orchestrator 搜索被异步选中清空](troubleshooting/前端与数据预览.md#orchestrator-任务库搜索被异步选中清空)、[Vite 依赖分块缺失与首次导航中断](troubleshooting/前端与数据预览.md#前端页面重启后白屏vite-提示依赖分块不存在)、[血缘图自动适配异常](troubleshooting/前端与数据预览.md#血缘图自动适配后节点过小或偏离中心) |
| 条目与目录 | [条目刷新未更新属性](troubleshooting/元数据扫描与检索.md#manager-刷新-item-成功但属性未更新item-刷新误走-catalog-scan)、[上传后目录不可见或数量不一致](troubleshooting/元数据扫描与检索.md#manager-上传成功但文件只有扫描目录后才显示)、[目录扫描状态与时间异常](troubleshooting/元数据扫描与检索.md#目录仍显示扫描失败或失败子目录反而显示已扫描) |
| 扫描与检索 | [NFS 深度扫描进度与计数](troubleshooting/元数据扫描与检索.md#nfs-深度扫描长时间无新进展或完成数大于最终数据项数)、[SQLite / Excel 容器误识别](troubleshooting/元数据扫描与检索.md#sqlite-扫描要求-table-option或-excel-父文件被识别为-table)、[Meta 已登记但 Manager 搜不到](troubleshooting/元数据扫描与检索.md#meta-已登记-dataitem但-manager-搜索不到) |
| Transfer 同步与恢复 | [定时调度暂停／恢复](../../transfer/docs/快速开始.md#暂停与恢复定时调度)、[snapshot 失败重跑](../../transfer/docs/快速开始.md#四checkpoint-和重试)、[watermark 增量续读](../../transfer/docs/transfer-基本概念及配置说明.md#七watermark-bounded-incremental)、[continuous 运行控制与自动恢复](../../transfer/docs/transfer-任务语义与同步模式.md#64-生命周期)、[捕获健康与源日志窗口](../../transfer/docs/transfer-任务语义与同步模式.md#65-诊断与恢复窗口)；各动作的身份、权限及结果分别核对，见[执行、恢复与验收边界](../../transfer/docs/tables/tasks表.md#执行恢复与验收边界)。 |
| 空间成果 | [Shapefile 缺少 .prj](troubleshooting/空间数据与快显.md#transfer-写出-shapefile-后资源树看不到-prj)、[MVT 物化视图报错](troubleshooting/空间数据与快显.md#mvt-物化视图准备失败---column-id-does-not-exist)、[PostgreSQL 字段大小写](troubleshooting/空间数据与快显.md#postgresql-混合大小写字段报-column-does-not-exist)、[COPC 快显失败](troubleshooting/空间数据与快显.md#点云-copc-快显生成失败) |
| CLI 与服务认证 | [macOS 钥匙串许可](troubleshooting/认证与引擎注册.md#macos-询问-python-访问-addp-cli-钥匙串密码)、[服务令牌有效期越界](troubleshooting/认证与引擎注册.md#服务令牌有效期越界导致模块退出)、[资源搜索提示授权服务不可用](troubleshooting/认证与引擎注册.md#资源搜索提示授权服务暂时不可用) |
| 模块注册与心跳 | [失败诊断、重试分类与敏感信息边界](troubleshooting/认证与引擎注册.md#模块注册与心跳失败) |
| Runtime 注册 | [502 与代理](troubleshooting/认证与引擎注册.md#workflow-引擎注册失败-502)、[401 / 403 与身份归属](troubleshooting/认证与引擎注册.md#工作流-runtime-注册失败-401403) |
| 数据库迁移 | [版本超前、checksum 不一致和 dirty 状态](troubleshooting/数据库迁移.md#system-backend-因数据库迁移版本超前而启动超时)、[75](troubleshooting/数据库迁移.md#75-号迁移的定向恢复)、[113](troubleshooting/数据库迁移.md#113-号迁移的定向恢复)、[130](troubleshooting/数据库迁移.md#130-号迁移的定向恢复)、[240](troubleshooting/数据库迁移.md#240-号进程内核身份声明迁移的定向恢复) 号迁移定向恢复；[操作、授权与验收边界](troubleshooting/数据库迁移.md#定向恢复的共同操作) |
| 测试隔离 | [System 后台任务与 SQLite](troubleshooting/测试夹具与隔离.md#system-后台任务测试出现-sqlite-锁竞争或提前关库)、[Infra 单测受宿主监听影响](troubleshooting/测试夹具与隔离.md#infra-生命周期单测受真实宿主机监听影响)、[Online 包装超时](troubleshooting/测试夹具与隔离.md#online-宿主机包装测试报五秒超时)、[Python 引擎包名冲突](troubleshooting/测试夹具与隔离.md#workflow-engine-python-测试包名冲突) |

## 操作与验证边界

- 先关联 request / execution、日志和元数据事实，再选择受影响范围；不把“提交成功”“租约正常”“服务健康”当成业务执行完成。
- Local 状态展示、Prod 回环 HTTP 探测与公开 HTTPS、认证和业务结果须分别核对；具体范围和失败边界见上表正文，未执行、失败或未覆盖项不能计为通过。
- 实际端口以标准脚本输出与 `.dev-state/ports.env` 为准。Infra 连接前运行 `bash scripts/infra/status.sh`；本地共享 PostgreSQL 测试仅用 `addp_test` / `addp_iam_test`，由标准入口管理。
- 合并后的本机全量保活重启由合并会话按[仓库工作规则](../../AGENTS.md)协调，其他保活操作需本次明确许可；即使只托管单模块，退出仍停止当前工作区整套开发服务。托管期间持续持锁及使用边界见[开发服务专题](troubleshooting/开发服务与构建.md#codex-等托管命令环境中-restartsh-退出后服务立刻不可用)。
- 改动后的验收遵循[测试与验收规范](../spec/addp测试与验收规范.md)，使用根 `Makefile` 标准入口；文档示例不是本次已运行的证据。

## 相关入口

- [部署和开发步骤](addp部署和开发步骤.md)
- [开发服务生命周期与构建身份规范](../spec/addp开发服务生命周期与构建身份规范.md)
- [运行日志规范](../spec/addp模块服务运行日志规范.md)
- [Infra 指南](../../scripts/infra/README.md)
