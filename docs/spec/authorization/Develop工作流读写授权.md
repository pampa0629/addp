# Develop工作流读写授权

本规范定义 Develop Workflow/GeoPackage 的精确读写、Intent、封存、领取和成果回执。通用授权上下文见[授权上下文规范](../addp授权上下文规范.md)，执行租约见[执行记录与租约](../tasks/执行记录与租约.md)。

## 数据动作与写入模式

每个 DAG 的输入、输出、读/写模式、目标 ResourceLocator 和目标版本在提交时冻结。`read` 只消费已授权源，`write` 只能使用明确的目标 parent、name、`write_mode=overwrite|append` 和输出 schema。用户提交不能传宿主路径、凭据、任意 SQL 或 owner 私有配置。写入不继承父 prefix、兄弟资源或未确认片的权限。

同一执行的源读取、成果写入、Meta scan、lineage 和运行状态使用同一执行身份，但读取权和写入权分别核验。共享物理目标不产生数据隔离，overwrite/append 的实际影响必须在预检中显示。未知或缺失能力拒绝，不自动改选引擎或模式。

## 用户与编排身份

手动执行以当前 User AuthContext 为主体，编排执行沿 running 父 execution 的身份血缘派生子授权。Service Principal 只认证固定协议，不替代用户数据权限。父/子触发方式不匹配、父 lease 失效、授权版本过期或租户不一致均拒绝。Worker 不保存 Bearer/Service Token，执行期凭据由受控入口短时装配。

## Intent、封存与领取

提交先生成不可变 Intent，包含租户、调用方、输入/目标身份、配置摘要、权限效果、版本和过期时间。Intent 不能被客户端改写或复用到其他目标。入队后冻结 execution config，Worker 只能读取冻结快照。真正 claim 时再次核对 execution、attempt、lease、资源身份和当前权限；未 claim 不得读取源、写目标或发起 Meta scan。

### 逐目标新建授权与单次保存批准

GeoPackage 等整项写入必须先对精确 DataItem/whole scope 取得目标授权，单次保存批准绑定目标身份、版本、写入模式、摘要和有效期。批准不授予读取其他成员、不扩展父目录、不自动重试。目标存在、版本变化、已被删除、同名替换或绑定不一致时返回稳定冲突，保留现场并要求重新确认。

新建成果使用 produced target 回执写入 `locator/type/write_mode`、来源 execution、版本和 lineage。Runtime 不自报资源身份，Meta 只接受已确认 locator 的扫描，扫描事务核同租户父执行、主体和调用方。部分成功只能保留已确认成果，不能把父目录或未确认输出纳入血缘。

## 期限、失败与恢复

授权截止、execution lease 和运行策略取最早者。明确拒绝立即停止后续读取/写入和续租；依赖暂不可用不延长既有资格。已进入数据库/对象提交阶段的事务按实际结果认定，不能把取消意图写成已取消。安全恢复必须新 attempt 清空旧 lease/started_at/授权字段并重新签发，不得借用旧主体或旧目标。失败清理应删除本次私有工作区、缓存和未确认成果，清理失败保留失败事实和待清理边界，不能删除源或既有发布。

## 验收边界

最小证据包括固定源码、User/Service 身份、精确目标授权、Intent/冻结快照、真实写入物理回读、Meta/lineage、拒绝/冲突、租约恢复和清理。T1、CI、浏览器、Hosted 与产品发布分开认定；本机成功不能代替真实 GeoPackage、NFS、对象存储或跨模块 T4。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="524-develop-geopackage-工作流的精确读写"></a>
<a id="发布恢复与成果回执"></a>
<a id="执行期限与源读取"></a>
<a id="数据动作与工作流写入模式"></a>
