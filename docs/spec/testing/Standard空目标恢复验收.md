# Standard 空目标恢复验收

[返回 T4-Online验收规范](T4-Online验收规范.md#standard-文档在空目标恢复)

## Standard 文档在空目标恢复

`standard-rustfs-restore` 在独占 Hosted Runner 或空的非 K3s Linux VM 顺序部署源和目标，固定同一产品提交和 MySQL、Valkey、RustFS、Elasticsearch、Apache Kafka 五项选型。普通租户用户在源端上传一次文档。正式停服后用 `make infra-backup` 保存 System、Standard 两库和文档所在 RustFS 桶，核对正式清单恰含该修订的原对象。备份与站点配置留在本轮私有临时目录。

销毁源的数据容器和卷后，用原不可变镜像启动带 `addp.restore-target=true` 的新 MySQL 和 RustFS。在再次正式启动平台前，用 `make infra-restore-drill` 的显式目标入口完成空库、空桶检查和恢复。启动后核导入卷与实际运行卷一致。原用户重新经 Gateway 登录和下载，复验主体、租户、文档、修订、MySQL 引用与 Gateway/S3 字节。仅归档脱敏事实与摘要。验收范围为一份文档及其授权身份。

独占 Linux 入口使用干净的编排检出和完整产品 SHA，要求原生 amd64 或 arm64 的本机 Docker Engine、Compose v2、非 root 操作员、无交互 sudo、Go 和 Node 构建工具、Python venv、空的 Docker 容器与数据卷。旧镜像与构建层可由当前 Docker 复用。工作目录来自本机 `TMPDIR`，证据目录必须尚未存在且在检出目录外。

```bash
ADDP_TEST_STANDARD_RESTORE_DISPOSABLE=1 \
  bash scripts/test/compose-mysql-platform-online.sh \
  --disposable-linux-standard-restore "$PRODUCT_SHA" /绝对路径/新证据目录
```

独占 Linux 可用 `--disposable-linux-standard-restore-scoped` 选择正式限定发布。该入口保留原用户和上述两条备份恢复命令，启动 MySQL、Valkey、RustFS，以及 System、Gateway、Meta 和 Standard 所需的限定平台服务。证据范围限于这组进程和一份文档；整套五选型的健康与业务结论沿全量作业取证。

跨机验收在源、目标的独占 Linux VM 使用同一产品和编排提交，需安装 `age`。目标生成并保管私钥，只把接收方公钥文件交给源。源输出 `standard-recovery.tar.age`，用已确认的独立渠道校对 `ciphertext.sha256`。目标解密到本轮私有目录，恢复原站点的认证密钥、正式备份与普通用户的验收凭据。传输中仅交付密文，原用户名与文档由备份恢复。

```bash
# 源，使用目标机器的公钥
ADDP_TEST_STANDARD_RESTORE_DISPOSABLE=1 bash scripts/test/compose-mysql-platform-online.sh \
  --export-linux-standard-backup "$PRODUCT_SHA" /绝对路径/源证据目录 /绝对路径/recipient.txt

# 目标，SHA-256 取自已核对的指纹，私钥只在本机使用
ADDP_TEST_STANDARD_RESTORE_DISPOSABLE=1 bash scripts/test/compose-mysql-platform-online.sh \
  --import-linux-standard-backup "$PRODUCT_SHA" /绝对路径/目标证据目录 \
  /绝对路径/standard-recovery.tar.age /绝对路径/identity.txt "$CIPHERTEXT_SHA256"
```

跨架构的源与目标使用相同的 MySQL 与 RustFS OCI 索引。正式恢复命令校验各自平台的实际成员。限定部署以实际导入卷和 Gateway 下载为验收依据。

### 正式离线包的全量恢复

两端固定同一产品和编排提交，源使用 `--export-linux-standard-backup-full` 生成密文。准备阶段用正式 `scripts/prod/deploy.sh <版本> --skip-deploy` 准备目标架构的全量清单，并用 `scripts/build/package.sh --mode images` 导出。外置 MySQL、Elasticsearch 制品和包含 `minio` 的 Python 环境随准备阶段完成。 若源目标架构相同，源入口也可使用下列两个环境变量加载同一正式包，复用包内 IAM 工具和固定源码自带的普通用户夹具。目标核对密文中记录的源包清单摘要。离线目标仍须满足正式恢复的 MySQL、RustFS 多架构发行索引校验。

核对归档的外部 SHA-256 后，在私有暂存目录解包。以解出来的包顶层目录作为 `ADDP_OFFLINE_COMPOSE_PACKAGE`。保留包内文件模式，使 Kafka 运行身份能够读取启动脚本，也使 Runtime 能够读取只读样本目录。

```bash
package_stage=$(mktemp -d)
tar -xpf "$PACKAGE_TAR" -C "$package_stage"
```

在目标独占 Linux VM 禁止宿主和 Docker 容器访问外网，保留本机 Docker 网络和本次管理连接，记录实际阻断。目标核对正式包校验和并执行包内 `load-images.sh`，断言冻结清单的每个镜像 ID 已可在本地读取，再执行正式恢复和 `start.sh --prepare-databases`。这一阶段复用包内部署脚本和已经准备好的 Python，平台与外置夹具仅使用本地制品。保留断网前后连通性探针、Docker 拉取事件、从正式恢复到 Gateway 下载确认的秒数，以及包含包导入的总耗时。

```bash
ADDP_TEST_STANDARD_RESTORE_DISPOSABLE=1 \
ADDP_OFFLINE_COMPOSE_PACKAGE=/绝对路径/package-images-时间戳 \
ADDP_OFFLINE_BACKUP_PYTHON=/绝对路径/venv/bin/python \
bash scripts/test/compose-mysql-platform-online.sh \
  --import-linux-standard-backup-offline "$PRODUCT_SHA" /绝对路径/目标证据目录 \
  /绝对路径/standard-recovery.tar.age /绝对路径/identity.txt "$CIPHERTEXT_SHA256"
```

**现场结果。** 固定产品 `57e05a83d8379b54010c7f202d9f3556147a27a9`、验收快照 `e91be30e7e22323d389548dbd2774a54c74ca5c9` 在独占 Linux AMD64 Compose 通过。目标 Docker 初始无镜像、容器与卷，宿主虚拟机和容器的外网探针均被阻断，验收期间镜像拉取与构建事件为零。由正式 `make infra-restore-drill` 检查空库空桶并导入 System、Standard 两库和 1 个 RustFS 对象。原租户用户经 Gateway 下载原文档第 1 修订并返回 200，42 字节和 SHA-256 与源文件及 RustFS 一致。正式导入到下载核验约 12 分 52 秒，含外置镜像加载、包导入和验收清理的目标断网窗口为 31 分 28 秒。应用、卷和隔离网络清理通过。这条恢复证据覆盖单份文档及其身份；Kafka／Connect 故障恢复、外置搜索和其他业务状态各有自己的恢复范围。
