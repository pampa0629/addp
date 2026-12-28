# Build Scripts 使用指南

本文是构建、镜像、推送和发布包脚本的入口说明。脚本只使用固定源码、锁定依赖和标准生命周期，构建成功不代表产品部署或 Hosted 业务验收通过。

## 目录

- `compile.sh`：编译所选架构和服务
- `build-images.sh`：构建/验证镜像
- `push-images.sh`：预演和推送镜像
- `package.sh`：生成部署包
- `build-supermap-workflow-base.sh`：构建 SuperMap 基础镜像

## DeepForest 模型包复现

模型包按固定版本、来源、校验和许可复现。下载失败保留首个 URL/状态和未完成范围，不用缓存或未核验包冒充成功。

### 复核与发布

发布前核对源码、依赖、镜像 digest、架构、产物和 SBOM。复核只读，推送由发布入口执行。

## compile.sh

### 使用方法

```bash
bash scripts/build/compile.sh --service gateway --arch linux/amd64
bash scripts/build/compile.sh --native
```

### 参数说明

服务、架构、输出目录和版本由脚本解析；不得手工拼接临时二进制或覆盖其他工作区输出。

### 环境变量

环境变量只来自受控配置。凭据不写入命令历史、日志或产物。实际 Go/Python/Node 版本由构建身份和锁文件决定。

### 输出目录结构

输出包含服务名、架构、版本、构建身份和校验摘要。失败保留日志和已生成文件，下一次使用新的构建目录。

### 智能缓存机制

缓存只有在源码、依赖锁、工具链、架构和构建参数完全一致时复用。命中缓存不等于重新编译或业务验证。

## 单体首次安装和同版本回切

单体包使用固定镜像、配置、数据库迁移和卷。首次安装先准备数据库与 Secret，再启动服务；同版本回切核对 schema、镜像 digest、数据卷和配置，不跳过迁移或健康检查。

### 管理员初始化与浏览器验证

初始化管理员后，使用实际 Console/Gateway 登录验证认证、租户和权限。浏览器成功不替代后端 API、数据库和公开 HTTPS 验收。

### 形态切换

原生开发、Compose 和 K3s 是不同运行模式。切换前停止受影响服务，确认进程/项目归属、端口、卷和版本，切换后重新走对应健康与业务验收。

## 单体运行包

运行包必须包含固定版本的镜像/二进制、配置模板、迁移、脚本、校验和和恢复说明。不得包含个人凭据或未登记临时文件。

## build-images.sh

### 使用方法

```bash
bash scripts/build/build-images.sh --services gateway,manager --platform linux/amd64
bash scripts/build/build-images.sh --check --services gateway
```

### 参数说明

服务选择、平台、推送开关和缓存策略由脚本校验。未知服务、架构不匹配、缺少依赖和未签名配置直接失败。

### 参数与服务选择时序

先解析服务和影响范围，再核对依赖与构建身份，最后执行构建。`--check` 只读，不推送、不修改生产或本地服务。

### 环境变量

Registry、镜像命名和凭据来自受控环境。日志只显示服务、digest 和有界错误，不输出 token。

### 构建的服务列表

列表以脚本登记和当前 Compose/Release manifest 为准，不在 README 维护第二份固定清单。

### 前置条件

Docker Buildx、目标架构、磁盘、网络/离线缓存和源码状态必须可核对。资源不足时失败并保留现场。

### 镜像复用与缓存边界

镜像只在源码、Dockerfile、锁文件、基础镜像 digest、架构和参数一致时复用。部分成功镜像不能代表整批成功。

### Docker daemon 配置边界

脚本核对 daemon/buildx；不得把开发 daemon、宿主 PATH 或未登记 registry 当作产品配置。

### 多架构构建器边界

每个架构独立记录构建器、源码和 digest。跨架构复用层须经过 BuildKit 和镜像清单核对。

### 构建结果与摘要

结果至少包括镜像引用、digest、架构、源码版本、依赖指纹和扫描状态。扫描失败、跳过和未执行分开记录。

### 构建与 CI 边界

本地构建只证明本地输入。CI 选路、Runner、Hosted、浏览器和产品部署按[CI 与交付规范](../../docs/spec/testing/CI与交付规范.md)分别验收。

## build-supermap-workflow-base.sh

SuperMap 基础镜像只在目标平台、SDK、许可和 NFS 权限均核对后构建。SDK 不写入仓库，镜像 digest 和许可证据随发布包保存。

### 使用方法

使用脚本登记的参数和固定基础镜像，不手工替换 SDK 或平台路径。失败保留下载和校验日志。

## push-images.sh

### 使用方法

```bash
bash scripts/build/push-images.sh --registry registry.example --version <version> --services gateway,manager
bash scripts/build/push-images.sh --dry-run --registry registry.example --version <version>
```

### 参数说明

`--dry-run` 只解析、核对源镜像和目标命名，不登录、不推送。正式推送要求已验证的 registry、版本和服务清单。

### 镜像命名规则

命名由 registry、项目、服务和版本组成，版本必须可回溯源码和构建摘要。禁止使用 `latest` 作为发布身份。

### 推送的镜像列表

列表由实际 `--services` 和发布 manifest 生成，预演输出即正式推送范围。

### 前置条件

源镜像存在、digest 已核验、目标 registry 可达且凭据有效。推送失败保留已推送项和未推送项，不重写已存在 tag。

### 服务选择与预演范围

先 `--dry-run` 再推送。服务选择只影响本次操作，不修改 Compose 或部署配置。

### 工作原理

脚本逐镜像核对源 digest、目标 tag 和 registry 回执，逐项记录成功/失败。HTTP 成功不代表仓库已完成全部层上传，必须回读 manifest。

### 推送退出与验收边界

非零退出表示至少一项未完成。推送完成只证明 Registry 产物存在，不代表容器启动、健康、公开入口或业务验收。

### 故障排查

核对 registry 身份、网络、源 digest、目标权限和已完成清单。不要因部分成功而重复推送或覆盖 tag。

## package.sh

### 使用方法

```bash
bash scripts/build/package.sh --version <version> --output dist
```

### 参数说明

版本、输出目录、架构和服务范围显式传入，包内只放固定构建产物、配置样例、迁移和脚本。

### 两种部署模式

开发模式可使用原生依赖和工作区脚本；产品包使用容器/Compose/K3s 方式。两种模式的验收入口不同。

### 生成的包结构

包包含镜像引用/digest、配置模板、迁移版本、启动/停止/健康脚本、校验文件和恢复说明，不包含真实 Secret。

## 完整的构建流程

1. 固定源码、依赖和构建身份。
2. 运行 `compile.sh` 或 `build-images.sh`。
3. 读取摘要并执行镜像扫描。
4. 预演 `push-images.sh --dry-run`，再按发布权限推送。
5. 运行 `package.sh`，核对包结构和校验。
6. 在目标环境分别验证启动、健康、公开入口和业务场景。

## 故障排查

优先保留首败、实际输入、已生成产物和清理状态。区分工具下载失败、编译失败、镜像失败、推送失败、部署失败和业务验收缺口。

## 相关文档

- [CI 与交付规范](../../docs/spec/testing/CI与交付规范.md)
- [部署和开发步骤](../../docs/guide/addp部署和开发步骤.md)
- [开发服务生命周期](../../docs/spec/addp开发服务生命周期与构建身份规范.md)
- [端口规范](../../docs/spec/addp端口分配.md)


<!-- 兼容旧导航锚点，现行正文已按领域规范归档。 -->
<a id="dockeriomyorgharbor-项目和其他-namespace-均按同一参数传入"></a>
<a id="仅查看拟推送项仍检查-docker-与本机源镜像"></a>
<a id="从当前发布清单生成部署包"></a>
<a id="先在固定源码中准备完整发布"></a>
<a id="只验证所选镜像不推送产品镜像"></a>
<a id="常规构建并推送"></a>
<a id="查看-ci-基线及当前改动影响的服务"></a>
<a id="登录目标-registry-后推送指定服务与版本"></a>
<a id="编译所选服务的两种架构"></a>
<a id="编译本机-os-产物"></a>
<a id="默认编译当前架构的-linux-产物"></a>
