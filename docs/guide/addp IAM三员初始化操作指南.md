# ADDP IAM 三员初始化操作指南

更新日期：2026-07-30

## 一、适用范围

`ADDP_PLATFORM_ADMIN_MODE` 同时用于部署配置和离线 CLI，默认 `standard`。`simple` 仅适用于全新站点，Manifest 只填一个 `platform.simple_administrator`。正规模式用于 migration 完成、尚无 User Principal 且没有 Bootstrap 状态的 IAM 数据库，一次性创建系统、安全、审计三类平台管理员。

初始化成功后 Bootstrap 永久关闭，不能用默认密码、网络注册接口或开发模式绕过。migration 预置的 Service Principal、OAuth Client 和机器 Role Assignment 是正常基线，不计入三员 User 初始化数量。

## 二、Secret、认证器与 Manifest

| 内容 | 用途 | 输入位置 |
| --- | --- | --- |
| Bootstrap Secret (`addp_bs_...`) | 一次性授权初始化 | CLI `Bootstrap Secret:` |
| TOTP Secret | 手动登记认证器 | 认证器的手动设置密钥入口 |
| TOTP 验证码 | 证明当前持有认证器 | CLI 的 6 位验证码提示 |

Secret、密码和验证码不得进入 Manifest、命令行参数、日志、截图、聊天或仓库。验证码始终是认证器当前显示的 6 位数字，不能把 Secret 当验证码。设备时间必须自动同步。

Manifest 只包含三名不同自然人的非 Secret 资料：

```json
{
  "administrators": [
    {"role_key":"platform.system_administrator","username":"system-admin","display_name":"系统管理员","primary_email":"system-admin@example.com","locale":"zh-cn"},
    {"role_key":"platform.security_administrator","username":"security-admin","display_name":"安全管理员","primary_email":"security-admin@example.com","locale":"zh-cn"},
    {"role_key":"platform.audit_administrator","username":"audit-admin","display_name":"审计管理员","primary_email":"audit-admin@example.com","locale":"zh-cn"}
  ]
}
```

本地示例路径为 `/tmp/addp-iam-bootstrap.json`。三个密码互不相同且至少 14 个字符。

## 三、初始化步骤

### 3.1 构建 CLI

```bash
cd /Users/pampa/code/addp
make build-iam-bootstrap
```

### 3.2 生成并应用 Bootstrap Secret

```bash
dist/release-$(go env GOOS)-$(go env GOARCH)/addp-iam-bootstrap prepare
dist/release-$(go env GOOS)-$(go env GOARCH)/addp-iam-bootstrap apply \
  --manifest /tmp/addp-iam-bootstrap.json
```

`prepare` 只显示一次 Secret，最长有效一小时。`apply` 依次为每名管理员收集独立密码、二维码/TOTP Secret 和两个连续时间窗口的 6 位验证码。只有认证器明确提供手动登记入口时才输入 TOTP Secret，不能使用短信/邮件激活入口。任一管理员失败，事务不写入半套结果。

### 3.3 OceanBase（MySQL 模式）

由 DBA 在同版本 IAM 结构安装后创建仅限初始化来源主机的临时账号。CLI 从密钥管理读取 `ADDP_DATABASE_BOOTSTRAP_USER/PASSWORD` 和 `IAM_MFA_ENCRYPTION_KEY`，连接使用 `verify-full`。账号只允许读取 schema/roles，读写 bootstrap state，插入 principals/users/local_accounts/mfa_credentials/role_assignments/audit_logs 的必要字段。完成后 DBA 核对结果、收回账号并确认新连接拒绝，不能把该账号当作三员登录身份。在线边界见 [IAM 数据模型与迁移规范](../../system/docs/IAM数据模型与迁移规范.md#71-首批平台管理员-bootstrap)。

## 四、成功判定

三个管理员必须在一个事务中写入身份、MFA、角色和审计事实。数据库核对至少确认：`iam_bootstrap_state.status=completed`、`secret_hash is null`、三名 User、三条 active MFA，以及按 User + Platform scope + 三类 role 精确过滤的三条 active Role Assignment。`system.principals` 和 `system.role_assignments` 还包含机器身份，不能按总数等于 3 判定。

## 五、首次登录与三权分立

启动 System 和 Console 后访问 `http://localhost:5170/login`，使用用户名、密码、当前 6 位验证码，选择 Platform Context。确认 AuthContext 为 `context.type=platform` 和 `authentication.assurance_level=aal2`，再从“系统管理 → 身份与访问管理”进入职责页面。MFA 在 `/system/account?tab=security` 检查。

| 身份 | 允许的管理范围 | 禁止的直接写范围 |
| --- | --- | --- |
| 系统管理员 | 租户生命周期、管理员变更治理 | 普通账号生命周期、平台审计 |
| 安全管理员 | 普通用户生命周期、管理员变更治理 | 租户生命周期、平台审计、直接审批管理员变更 |
| 审计管理员 | 平台审计和导出、有限复核 | 普通账号、角色、安全策略和运维写操作 |

页面权限必须来自 AuthContext 的 Permission，不得按账号名或 Role Key 硬编码。标签正确但 API 返回 403 时检查 AuthContext、Token Family 和 Platform Context。

## 六、Secret 暴露、失败和恢复

### 6.1 Bootstrap 未完成

Secret 被截图、发送或泄露时立即停止 `apply`，废弃该 Secret。开发环境确认无须保留数据后重建 `system` schema，重新 migration、`prepare`、`apply`。生产环境不得自行 `DROP SCHEMA`，应走受控 IAM 初始化恢复流程。禁止修改 Hash、复用旧 Secret 或跳过 TOTP。

### 6.2 Bootstrap 已完成

已完成后不得再次运行 Bootstrap，也不得直接改 `iam_bootstrap_state` 或密码 Hash。优先由符合岗位矩阵的其他管理员发起凭据恢复。无合格治理组合时使用：

```bash
make build-iam-recovery
dist/release-$(go env GOOS)-$(go env GOARCH)/addp-iam-recovery prepare
dist/release-$(go env GOOS)-$(go env GOARCH)/addp-iam-recovery apply
```

Recovery Secret (`addp_ir_...`) 只显示一次，`apply` 按当前 Principal ID 和岗位逐一收集互不相同的新密码、认证器登记和连续验证码，在单事务中替换凭据并撤销旧会话。任一步失败都不提交部分恢复。MySQL/OceanBase 只使用短期离线恢复账号，完成后收回，权限见 [IAM 数据模型](../../system/docs/IAM数据模型与迁移规范.md#75-三员离线凭据恢复)。

恢复后分别验证可用管理员的 Browser `platform + AAL2` 登录。凭据恢复不要求重启模块，原本暂停的身份恢复后仍保持暂停。岗位缺失、主体兼任互斥岗位、身份停用或本地账号禁用时不得 SQL 临时修补，先走身份治理流程。

正式 CLI 发布验收见 [CLI 安装](../../common-python/README.md#cli-安装)和[认证与发布验收](../../common-python/README.md#认证方式)。Tenant E2E 不能替代三员 Platform Context 的 AAL2 人工验收。

## 七、常见问题

- **验证码无效**：确认输入的是认证器当前 6 位数字，并检查设备自动校时。
- **为什么需要两个连续验证码**：确认 Secret 已正确登记并跨过相邻时间窗口。
- **为什么不能只建一个超级管理员**：平台采用系统、安全、审计三权分立，不保留全能 SuperAdmin。
- **为什么最后一起写入**：Bootstrap 使用单事务，任一账号失败都不留下部分管理员或授权事实。
