# ADDP IAM 三员初始化操作指南

更新日期：2026-07-30

## 一、适用范围

在部署配置和离线初始化终端使用同一个 `ADDP_PLATFORM_ADMIN_MODE`。默认 `standard`。只有全新站点可选 `simple`，准备初始化时会在平台库中记下模式，后续启动核对配置。

简化模式使用相同的 `prepare` 和 `apply --manifest` 入口。Manifest 的 `administrators` 只填写一项，`role_key` 为 `platform.simple_administrator`，终端仅收集一次性 Bootstrap Secret 和确认后的密码。初始化完成后使用密码登录，进入平台管理页创建租户和用户。

正规模式用于已经完成当前 migration、但尚未建立任何 User Principal 的 ADDP IAM 数据库，通过离线 CLI 一次性创建：

- 平台系统管理员；
- 平台安全管理员；
- 平台审计管理员。

初始化只允许执行一次。成功后 Bootstrap 永久关闭，不能通过默认密码、网络注册接口或开发模式绕过。

当前 migration 会预置平台内置 Service Principal、对应 OAuth Client 和机器 Role Assignment。这些机器身份是全新数据库的正常基线，不使用 User 密码、MFA 或平台三员 Role，也不阻断三员 Bootstrap。这里的“尚未初始化”只表示不存在任何 User Principal 且不存在 Bootstrap 状态，不表示 `system.principals` 或 `system.role_assignments` 物理空表。

## 二、先区分三种内容

| 名称 | 外观 | 用途 | 应该输入到哪里 |
| --- | --- | --- | --- |
| Bootstrap Secret | 以 `addp_bs_` 开头 | 授权本次一次性初始化 | CLI 的 `Bootstrap Secret:` 提示 |
| TOTP Secret | 较长的 Base32 字母数字串 | 在不支持扫码时手动建立 TOTP 账号 | 认证器 App 明确标注的“手动输入设置密钥/TOTP”页面，不能填入短信/邮件激活入口 |
| TOTP 验证码 | 6 位数字，每 30 秒变化 | 证明当前持有认证器 | CLI 的“TOTP 验证码”提示 |

最容易发生的错误是把 TOTP Secret 粘贴到“TOTP 验证码”提示。这里必须输入认证器当前显示的 **6 位数字**，不能输入 Secret。

Bootstrap Secret、TOTP Secret、密码和验证码都不得：

- 写进 Manifest；
- 放进命令行参数；
- 发送到聊天、工单或日志；
- 截图或录屏；
- 保存到仓库。

一旦 Bootstrap Secret 或任一 TOTP Secret 被截图、发送或泄露，应立即停止操作并按第八节处理。

## 三、准备三员资料

Manifest 只包含非 Secret 资料。开发环境可以使用仓库文档中的示例账号；生产环境必须替换为三个不同自然人的实名资料。

```json
{
  "administrators": [
    {
      "role_key": "platform.system_administrator",
      "username": "system-admin",
      "display_name": "系统管理员",
      "primary_email": "system-admin@example.com",
      "locale": "zh-cn"
    },
    {
      "role_key": "platform.security_administrator",
      "username": "security-admin",
      "display_name": "安全管理员",
      "primary_email": "security-admin@example.com",
      "locale": "zh-cn"
    },
    {
      "role_key": "platform.audit_administrator",
      "username": "audit-admin",
      "display_name": "审计管理员",
      "primary_email": "audit-admin@example.com",
      "locale": "zh-cn"
    }
  ]
}
```

本地开发使用的示例文件路径为：

```text
/tmp/addp-iam-bootstrap.json
```

三个账号必须使用不同密码，且每个密码至少 14 个字符。

## 四、准备认证器

手机或桌面端需要安装支持标准 TOTP 的认证器，例如：

- 2FAS；
- Google Authenticator；
- Microsoft Authenticator；
- 1Password；
- Bitwarden Authenticator。

确保设备时间使用网络自动同步。设备时间偏差会导致正确的 6 位验证码仍被判定无效。

## 五、执行初始化

### 5.1 构建 CLI

在 ADDP 仓库根目录执行：

```bash
cd /Users/pampa/code/addp
make build-iam-bootstrap
```

### OceanBase（MySQL 模式）的临时 CLI 账号

安装器和 DBA 已完成同版本 IAM 结构安装后，由 DBA 创建仅限初始化来源主机登录的临时数据库账号。离线终端配置 `ADDP_INFRA_DATABASE_PROVIDER=mysql`、`ADDP_MYSQL_HOST`、`ADDP_MYSQL_PORT`、`ADDP_MYSQL_SSLMODE`，从密钥管理注入 `ADDP_DATABASE_BOOTSTRAP_USER`、`ADDP_DATABASE_BOOTSTRAP_PASSWORD` 和本部署的 `IAM_MFA_ENCRYPTION_KEY`。远程连接使用 `verify-full`。临时账号的数据库权限范围如下。只向离线 CLI 注入这两项数据库凭据。

| `system` 数据表 | 临时权限 |
| --- | --- |
| `startup_schema_revision`、`roles` | SELECT |
| `iam_bootstrap_state` | SELECT、INSERT、UPDATE |
| `principals` | SELECT、INSERT |
| `users`、`local_accounts`、`mfa_credentials`、`role_assignments`、`audit_logs` | INSERT |

沿用下列 `prepare` 和 `apply` 步骤。CLI 退出后，由 DBA 核对第六节的完成事实，收回该账号，并确认新连接已被拒绝。数据库账号与三名管理员的平台登录身份分别管理。 OceanBase 的在线写入和运行账号边界见 [IAM 数据模型与迁移规范](../../system/docs/IAM数据模型与迁移规范.md#71-首批平台管理员-bootstrap)。

### 5.2 生成一次性 Bootstrap Secret

```bash
dist/release-$(go env GOOS)-$(go env GOARCH)/addp-iam-bootstrap prepare
```

终端会显示一次 Bootstrap Secret，有效期最多一小时。保持该终端打开，不要截图。

### 5.3 进入交互式初始化

```bash
dist/release-$(go env GOOS)-$(go env GOARCH)/addp-iam-bootstrap apply \
  --manifest /tmp/addp-iam-bootstrap.json
```

在 `Bootstrap Secret:` 提示处输入上一步生成的 `addp_bs_...`。输入不会回显，按 Enter 继续。

### 5.4 配置每个管理员

CLI 会依次处理系统管理员、安全管理员和审计管理员。每个管理员执行相同步骤：

1. 输入该账号的独立密码；
2. 再次输入相同密码；
3. CLI 在终端直接显示 TOTP 二维码，并同时显示手动设置密钥备用值；
4. 打开认证器，选择“添加账号”或“扫描二维码”；
5. 首选直接扫描终端二维码；
6. 只有认证器明确提供“手动输入设置密钥/TOTP”时，才填写 CLI 显示的 TOTP Secret，并选择“基于时间”或“TOTP”；
7. 不要把 TOTP Secret 填入短信/邮件激活入口，该入口需要认证器厂商发送的激活码，不是标准 TOTP 登记；
8. 保存后，认证器会显示 6 位数字验证码；
9. 在 CLI 的“输入当前 TOTP 验证码”处输入该 6 位数字；
10. 等待认证器数字变化后，立即输入新的 6 位数字。

第二次必须是紧邻的下一个 30 秒窗口。不要跳过多个验证码，也不要重复输入同一个验证码。

完成一个管理员后，CLI 会自动进入下一个管理员。

## 六、成功结果

三个管理员全部完成后，CLI 才会在单个数据库事务中写入身份、MFA、角色和审计事实。成功输出包含：

```text
IAM Bootstrap 已永久完成于 ...
platform.audit_administrator -> Principal ...
platform.security_administrator -> Principal ...
platform.system_administrator -> Principal ...
```

验证数据库状态：

```bash
docker exec addp-postgres psql -U addp -d addp -Atc "
select status, completed_at, secret_hash is null
from system.iam_bootstrap_state;

select count(*) from system.users;
select count(*) from system.mfa_credentials where status = 'active';
select count(*)
from system.role_assignments assignment
join system.roles role on role.id = assignment.role_id
join system.principals principal on principal.id = assignment.principal_id
where assignment.status = 'active'
  and assignment.scope_type = 'platform'
  and principal.principal_type = 'user'
  and role.role_key in (
    'platform.system_administrator',
    'platform.security_administrator',
    'platform.audit_administrator'
  );
"
```

预期结果：

- Bootstrap 状态为 `completed`；
- `secret_hash is null` 为 `true`；
- User 和有效 MFA Credential 均为 3；
- 上述按 User、Platform Scope 和三员 Role 精确过滤的有效 Role Assignment 为 3；
- `system.principals` 和全部 `system.role_assignments` 还包含 migration 预置的机器身份事实，总数不应按 3 验收。

## 七、初始化后的首次登录

启动 System 和 Console 后：

1. 打开 `http://localhost:5170/login`；
2. 输入其中一个管理员的用户名和密码；
3. 输入该账号认证器当前显示的 6 位验证码；
4. 选择 Platform Context；
5. 登录后确认 AuthContext 为 `context.type=platform` 且 `authentication.assurance_level=aal2`；
6. 从 Console 进入“系统管理 -> 身份与访问管理”；该入口按管理对象展示“组织管理”“账号管理”“角色管理”“应用接入”“审计管理”等分类页面。当前账号的 MFA 状态通过右上角“个人中心”进入 `/system/account?tab=security` 检查，不在租户账号管理页内操作。

三员权限互斥，登录成功不代表三个账号可以执行相同管理操作。

### 7.1 三类管理员的分类页面验收

分类页面及页内 Tab 只根据 AuthContext 中的 Permission 显示，不根据账号名或 Role Key 硬编码。依次退出并使用三个账号登录，预期如下：

| 登录身份 | 应显示 | 不应显示 |
| --- | --- | --- |
| 平台系统管理员 | 租户生命周期、管理员变更治理；申请安全管理员变更，复核审计管理员变更 | 普通用户生命周期、平台审计 |
| 平台安全管理员 | 普通用户生命周期、管理员变更治理；申请系统或审计管理员变更 | 租户生命周期、平台审计、审批管理员变更 |
| 平台审计管理员 | 平台审计及导出；有限复核系统或安全管理员变更 | 普通账号、角色、安全策略和运维的直接写操作 |

若某账号看到不属于其职责的写操作，不得把它当作前端显示问题跳过，应检查该会话 AuthContext 的 `authorization.role_assignments[].permissions` 和数据库 Role Assignment。若页面标签正确但 API 返回 `403`，应检查前端 AuthContext 是否陈旧、Token Family 是否已因授权变更撤销，以及当前是否确实为 Platform Context。

## 八、Secret 暴露或操作中断

### 8.1 尚未完成 Bootstrap

如果 Bootstrap Secret 或 TOTP Secret 已经截图、发送或泄露：

1. 按 `Ctrl+C` 终止 `apply`；
2. 不再使用已经显示的 Secret；
3. 开发环境在确认 IAM 没有需要保留的数据后，重建 `system` schema；
4. 重新执行 migration、`prepare` 和 `apply`，生成全新 Secret。

不要通过修改数据库 Hash、复用旧 Secret或跳过 TOTP 验证来恢复。

生产环境不得自行执行 `DROP SCHEMA`。应停止上线并按受控的 IAM 初始化恢复流程重新建立空 IAM 数据库。

### 8.2 已完成 Bootstrap

简化管理员遗失密码时，使用现有 `addp-iam-recovery prepare` 和 `addp-iam-recovery apply <Attempt ID>`。保留 `ADDP_PLATFORM_ADMIN_MODE=simple`。工具按唯一管理员收集新密码，撤销旧会话并保存审计回执，无需录入 TOTP。

MySQL 方言部署使用短期离线身份 `ADDP_DATABASE_RECOVERY_USER` / `ADDP_DATABASE_RECOVERY_PASSWORD`，完成后收回。该身份只访问 System 的恢复尝试、引导状态、管理员角色和凭据事实、会话及审计表。部署时按 [IAM 数据模型](../../system/docs/IAM数据模型与迁移规范.md#75-三员离线凭据恢复) 授权。

以下三员凭据恢复指南适用于正规部署的 PostgreSQL。

已完成后忘记密码、丢失 TOTP 或发现 TOTP Secret 泄露，不得重新运行 Bootstrap，也不要修改 `system.iam_bootstrap_state` 或数据库中的 Password Hash。能由符合目标岗位矩阵的另外两类管理员申请、复核时，先在“账号管理 → 管理员变更治理”发起凭据恢复。复核者通过可信渠道将仅显示一次、15 分钟有效的恢复凭据交给目标用户；目标从 Console `/administrator-recovery` 自行登记新密码和 TOTP。该页面不读取 URL 中的 Secret，不签发登录会话，也不解除暂停。无法形成合格治理组合时，使用离线凭据恢复：

```bash
make build-iam-recovery
dist/release-$(go env GOOS)-$(go env GOARCH)/addp-iam-recovery prepare
dist/release-$(go env GOOS)-$(go env GOARCH)/addp-iam-recovery apply
```

`prepare` 只显示一次以 `addp_ir_` 开头的 Recovery Secret。保持终端打开，不要截图、复制到聊天、写入文件或命令行历史。随后直接执行 `apply`，在隐藏提示中输入该 Secret。

`apply` 会从数据库确认三种平台角色的全部当前持有人，并依次要求：

1. 为每名持有人输入并确认互不相同、至少 14 字符的新密码；
2. 使用认证器的“扫描二维码”入口扫描 CLI 直接显示的二维码；仅当认证器明确支持“手动输入设置密钥/TOTP”时才输入 TOTP Secret，不使用短信/邮件激活入口；
3. 输入认证器当前显示的 6 位验证码；
4. 等验证码变化后输入紧邻的下一个 6 位验证码。

全部当前管理员身份验证成功后，才会在一个事务中替换凭据、撤销旧会话并完成恢复。CLI 按明确的 Principal ID、岗位和账号逐一收集材料，允许同岗位有多名持有人，不按岗位名覆盖身份。任一步失败都不会留下部分恢复结果。

恢复完成后，使用认证器新生成的验证码分别验证可用管理员的 Browser `platform + AAL2` 登录；凭据恢复本身不要求重启模块，处于暂停状态的身份须另行批准恢复。

正式 `addp` CLI 的 wheel 分发与发布验收统一见 [CLI 安装](../../common-python/README.md#cli-安装)和[认证与发布验收](../../common-python/README.md#认证方式)。三员 Platform Context 的在线人工验收仍要求 AAL2，不能用 CLI 的通用 Tenant E2E 替代。

离线恢复允许当前持有人处于暂停状态，但恢复后仍保持暂停；角色分配不变。若 `prepare` 报告岗位缺失、同一主体兼任互斥岗位、身份已停用或本地账号已禁用，不得使用 SQL 临时修补后继续；该状态超出凭据恢复边界，需先按身份与授权治理流程处理。

## 九、常见问题

### 验证码为什么一直无效？

确认输入的是认证器显示的 6 位数字，不是 TOTP Secret；然后确认设备时间已开启自动同步。

### 为什么需要连续两个验证码？

用于确认认证器已经正确保存 Secret，并验证连续时间窗口而非偶然获得一个验证码。

### 为什么不能只创建一个超级管理员？

ADDP 采用系统管理员、安全管理员和审计管理员三权分立，不保留拥有全部最高权限的 SuperAdmin。

### 为什么三个管理员最后才一起写入？

Bootstrap 使用单事务提交。任意一个账号的密码或 TOTP 验证失败时，不会留下半套管理员和不完整授权事实。
