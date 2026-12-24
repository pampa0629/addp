# Build Scripts 使用指南

本目录维护编译、镜像构建、推送与部署包生成。命令在仓库根目录执行；正式编译和镜像构建分别使用 `make build` 与 `make build-images`，参数通过 `BUILD_ARGS` 与 `IMAGE_BUILD_ARGS` 传入。完整流程见[构建打包与推送](../docs/构建打包与推送.md)，部署操作见[部署指南](../../docs/guide/addp部署和开发步骤.md)。

## 目录

- [单体运行包](#单体运行包)
- [compile.sh](#compilesh) - Go 二进制编译
- [build-images.sh](#build-imagessh) - 产品镜像构建
- [build-supermap-workflow-base.sh](#build-supermap-workflow-basesh) - SuperMap 私有基础镜像
- [push-images.sh](#push-imagessh) - 跨 Registry 推送
- [package.sh](#packagesh) - 部署包生成

## DeepForest 模型包复现

[内部模型复现工作流](../../.github/workflows/deepforest-rebuild.yml)只允许手动从受保护的 main 执行。它在 macOS 15 arm64 使用固定版本的 CPython 3.12.6 和 [wheel 摘要清单](deepforest/requirements-macos-arm64.txt)，从固定提交获取 [原始权重及模型卡](https://huggingface.co/weecology/deepforest-tree/tree/cc21436bc5d572dde8ff5f93c1e71a32f563cace) 和 [项目许可](https://github.com/weecology/DeepForest/blob/5d4e72dc5214eb8d7a8eba9ff1385ee6a7e72b59/LICENSE)。构建机只需读取权限，不接触 Infra。日常平台预检只运行离线单测，不获取权重。

内网可先将上述三份原件按原名 model.safetensors、README.md、LICENSE 放在单独目录，按清单准备可信 wheel 目录。示例中 WORK 是仓外私有工作目录，out 必须尚不存在。要从公开来源重建，可将 --source 及其参数整体换成 --fetch。

```sh
python3.12 -m venv "$WORK/tools"
"$WORK/tools/bin/python" -m pip install --no-index --find-links "$WORK/wheels" --require-hashes --only-binary=:all: -r scripts/build/deepforest/requirements-macos-arm64.txt
"$WORK/tools/bin/python" -m pip check
make rebuild-deepforest DEEPFOREST_PYTHON="$WORK/tools/bin/python" DEEPFOREST_ARGS="'$WORK/out' --source '$WORK/originals'"
```

[制包入口](deepforest/rebuild.py)先核对三个源文件，严格加载权重，在独立进程中串行生成合成样本、转换 ONNX、比对 PyTorch 与 CPU 输出，再核对候选 ZIP 的整包摘要并调用 Inference 探测。只有全部通过才保留 deepforest-tree.zip 和 report.json。任何差异须先定位原件、依赖、数值或压缩环境的变化，禁止直接用新值覆盖比对基线。

### 复核与发布

1. 更新配方时走代码评审，核实固定上游、来源和再分发许可、依赖摘要、转换与探测。不要提交权重、ZIP 或业务影像。
2. 受信发布方在主线上运行上述手工工作流。只归档待审报告，名称含提交、run 和 attempt。核实仓库、主线保护、执行提交、实际成功步骤和报告中的 upstream、来源版本、配方摘要、整包摘要。跳过、未完成或来自本机的报告不能替代这一步。无外网时可由独立发布方在受控干净检出，用独立取得的原件离线复现并保留等价证据。
3. 独立复核通过后，由发布方在已有受保护的发布记录中列明审核人、适用范围、源码提交、证据链接及核准的整包 SHA-256。部署人员从该记录取值，按 [Inference 预置规范](../../inference/CLAUDE.md#平台离线模型包预置) 验证同一介质。脚本常量、待审报告和 ZIP 自算摘要都不能直接用作核准值。构建不写入 Infra，不创建部署或租户权限。

## compile.sh

编译正式 Go 服务、Worker 与共享启动工具。服务范围以 [compile.sh](compile.sh) 的 `SERVICES` 为准，不在文档维护第二份清单。

### 使用方法

```bash
# 默认编译当前架构的 Linux 产物
make build

# 编译本机 OS 产物
make build BUILD_ARGS=--local

# 编译所选服务的两种架构
make build BUILD_ARGS="--arch both --services system-backend,gateway"
```

如需单独编译单进程原型，执行 `make build BUILD_ARGS="--services monolith"`。产物为 `dist/release-linux-<arch>/monolith`。它不参与默认编译、产品镜像构建和发布。18 个 Go 入口共用进程，沿用各自端口。部署前仍由独立命令准备数据库和发布模块声明，Worker 和计算引擎独立运行。详见[启动与退出边界](../../docs/concepts/modules/Worker与启动恢复.md)。

### 参数说明

| 参数 | 值 | 说明 |
| --- | --- | --- |
| `--arch` | `amd64` / `arm64` / `both` | 默认当前主机架构；`both` 编译两种架构 |
| `--local` | 无 | 使用 `go env GOOS` 指定的本机目标系统 |
| `--services` | 逗号分隔的服务名 | 默认 `all`；名称必须在脚本登记，空清单、未知项和重复项均失败 |
| `--force` | 无 | 忽略产物指纹的复用判断，重新编译 |

### 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `BUILD_TYPE` | `release` | 产物目录标识，如 `release` 或 `debug`；不等同于自动启用调试编译选项 |
| `GOOS` | `linux` | 目标系统；`--local` 改用 `go env GOOS` |
| `ADDP_BUILD_GOMODCACHE` | 仓库 `.gomodcache` | Go 模块缓存 |
| `ADDP_BUILD_GOPATH` | 仓库 `.gopath` | Go 工作目录 |
| `ADDP_BUILD_GOCACHE` | 仓库 `.cache/go-build` | Go 编译缓存 |

### 输出目录结构

产物位于 `dist/{BUILD_TYPE}-{GOOS}-{arch}/`；例如 `dist/release-linux-amd64/system`、`meta-worker`、`transfer-bounded-worker`、`transfer-continuous-worker` 和 `runtime-log`。Backend 名称去掉 `-backend` 后缀，Worker 保留 `-worker`。`--local` 的产物供本机使用，不能代替 Linux 产品镜像所需二进制。

### 智能缓存机制

缓存比较真实 Go 依赖图、共享代码、构建配置及工具链输入的指纹，不按文件修改时间判断。已有产物缺少指纹也须重编译。构建前后输入必须一致，成功后才替换正式二进制并记录指纹；失败清理本次临时产物。原子构建与身份规则见[生命周期规范](../../docs/spec/addp开发服务生命周期与构建身份规范.md#二原子构建)。

保留 Go 模块和编译缓存；需要复验产物时使用 `make build BUILD_ARGS=--force`，不以定期删除缓存作为日常构建步骤。

## 单体首次安装和同版本回切

仅用于独占 Linux Docker 主机上的单体站点验证。Console、Portal 和模块静态资源由一个 Nginx 容器提供。浏览器始终使用同一回环地址，API 经过 Gateway，切换后端形态时前端容器保持运行。准备 Docker Compose v2、Python 3.11+、Bash 和 OpenSSL。构建机和安装机分别显式导出本机专用 Docker 的 `DOCKER_HOST=unix:///绝对路径/docker.sock`，取消 `DOCKER_CONTEXT`。不使用共享引擎。安装机起初应没有容器和卷，解包目录留足离线包、展开文件和 Docker 镜像的空间。

同一台 Mac 上使用多台虚拟机时，检查虚拟机自动转发到宿主机的回环端口。不同虚拟机可能分配相同端口。安装前应核对转发归属，尤其是镜像仓库和测试库，发现冲突时仅处理自建临时环境。

在同架构构建机上用同一提交准备微服务、单体、IAM 工具、前端镜像和以下服务的本地镜像。依照原有镜像构建要求准备 Node.js、Docker BuildKit、`localhost:5001/nginx:alpine` 和下节列出的单体基础镜像。Infra 镜像取自 `docker-compose.infra.yml`，需要 PostgreSQL、Redis、Manager 搜索 Redis、MinIO、Meilisearch 和 FalkorDB。微服务镜像来自指定的 `REGISTRY` 和 `IMAGE_TAG`。示例中的仓库应已在构建机上准备好。

```bash
export REGISTRY=127.0.0.1:5001 IMAGE_TAG=site
make build
make build BUILD_ARGS="--services monolith"
make build-iam-bootstrap GOOS=linux
services=system-backend,gateway,meta-backend,manager-backend,asset-backend,catalog-backend,develop-backend,graph-backend,model-backend,monitor-backend,ontology-backend,orchestrator-backend,portal-backend,quality-backend,service-backend,standard-backend,transfer-backend,workbench-backend,security-backend,security-worker,meta-worker,quality-worker,transfer-bounded-worker,transfer-continuous-worker
make build-images IMAGE_BUILD_ARGS="--verify --registry $REGISTRY --tag $IMAGE_TAG --services $services"
frontends=$(sed -n 's/^  \([a-z0-9-]*-frontend\):$/\1/p' docker-compose.yml | paste -sd, -)
make build-images IMAGE_BUILD_ARGS="--verify --registry $REGISTRY --tag $IMAGE_TAG --services console,$frontends"
make package-monolith-site
```

将 `dist/addp-monolith-site-linux-<arch>.tar` 放到安装机，在空目录解包。以下为 ARM64 示例。选择空闲的回环端口，切换前后沿用同一地址。操作期间有短暂停机。首次安装导入离线镜像，生成独立凭据并初始化平台数据库、对象存储及搜索。各模块镜像执行自身迁移，临时 System 发布模块声明后退出，随后启动单体、Security、独立 Worker 和前端入口。

```bash
tar xf /path/to/addp-monolith-site-linux-arm64.tar
python3 monolith/deployment.py install --port 28000
python3 monolith/deployment.py status
```

### 管理员初始化与浏览器验证

上例默认平台正规模式 `standard`，使用三个不同的管理员和各自的 TOTP。仅在全新内部验证站点需要单管理员时，将上面的安装命令改为以下命令。两种安装命令只执行一种。选定的模式同时用于单体、独立 System 和离线 CLI，初始化后不能更改。

```bash
python3 monolith/deployment.py install --port 28000 --platform-admin-mode simple
```

按包内 [IAM 初始化指南](../../docs/guide/addp%20IAM三员初始化操作指南.md) 准备仅含非敏感资料的 JSON 清单。简化模式只填写一项，角色为 `platform.simple_administrator`。在站点目录的交互终端执行以下命令，确保 Docker 能挂载清单文件。站点不预置密码。不要将一次性口令、密码、二维码、TOTP 设置密钥或验证码写入文件、聊天、截图或日志。

```bash
python3 monolith/deployment.py iam-prepare
python3 monolith/deployment.py iam-apply --manifest /absolute/admin.json
```

打开 `http://127.0.0.1:28000/login`，按所选模式完成密码或密码加 TOTP 登录。使用具有相应权限的平台管理员在系统管理中创建一名独立普通用户，再创建租户并将此用户指定为首位管理员。租户沿用 `tenant.administrator`，无需第二个部署开关。用该用户在独立浏览器会话中以密码登录，在组织管理中验证创建和读取部门。平台身份、租户身份和业务授权各自独立。

Console 位于 `/`，Portal 位于 `/portal/`，模块入口位于 `/module-ui/<模块>/`，Workbench 发布应用位于 `/data-apps/<应用 ID>`。前端静态文件可访问不代表相应业务依赖已安装或账号已经获权。

### 形态切换

从同一解包目录切换形态或停站。两种形态共用站点数据和凭据，切换保留 Infra、Security 和 Worker。不要在同一站点手工执行全量 Compose up。登录后复核 Meta 条目、扫描、预览和 SQL，再确认服务就绪与数据一致。

```bash
python3 monolith/deployment.py microservices
python3 monolith/deployment.py monolith
python3 monolith/deployment.py stop
```

`stop` 停止整套站点并保留数据，使用所需形态的命令恢复。保护整个 `state/` 目录，其中包含明文运行配置、迁移账号及声明发布凭据。不要将其复制进离线包或提交到仓库。安装中断后保留现场，先核对失败步骤与数据状态，不能对已有站点重新执行安装。此入口只做同版本形态切换，不执行跨版本升级、数据回滚或正式生产发布。计算引擎、Python 后端、Inference 后端、Kafka 和 Kafka Connect 不在本包内，依赖它们的功能需另行部署及验收。

## 单体运行包

用于已经完成安装、需要合并 18 个 Go 入口的独占验证环境。构建机在仓库根目录执行以下命令。第二条命令使用第一条生成的本机架构 Linux 文件，需准备 `golang:1.24`、`localhost:5001/ubuntu:24.04`、Docker BuildKit 和 Compose。

```bash
make build BUILD_ARGS="--services monolith"
make package-monolith
```

输出 `dist/addp-monolith-linux-<arch>.tgz`。包含离线镜像、Compose JSON 和校验清单。镜像以非 root 用户运行。模板取自根 Compose 的未插值配置，打包时不会写入现场环境变量。模块共用的配置如果发生未处理的冲突，打包失败。构建不会推送镜像，也不会启动平台。

使用前需要独立虚拟机或独占宿主机，单独的数据库、缓存、搜索、对象存储及应用身份。按原安装入口准备数据库并发布模块声明，保留 Security 和所需 Worker，停止将由单体承接的 18 个服务。不要连接仍在工作的微服务网络或共享 Infra。使用与安装时一致的专用运行配置文件，包含数据库运行账号、服务凭据、搜索密钥等，额外设置 `ADDP_MONOLITH_NETWORK` 指向该环境中已存在的专用网络。不要传入数据库部署账号。外部计算引擎按原方式部署。

以下示例在目标机的空目录解压 ARM64 运行包，使用独立项目名和绝对路径的配置文件。镜像只从本地加载，Gateway 绑定回环随机端口，其他 API 仅在容器网络中可达。

```bash
tar -xzf /path/to/addp-monolith-linux-arm64.tgz
shasum -a 256 -c SHA256SUMS && docker image load -i image.tar
docker compose -p addp-monolith --env-file /path/to/site.env -f compose.json up -d --wait --wait-timeout 120
docker compose -p addp-monolith --env-file /path/to/site.env -f compose.json port monolith 8000
```

使用同一组参数执行 `stop monolith` 停止，执行 `up -d --wait` 重新启动，执行 `down` 移除该项目的容器和独立入口网络。外部网络与基础设施由原部署维护。切回同版本的微服务之前先确认单体已退出。运行包不含前端、数据库安装程序、迁移回退、独立 Worker 和计算引擎。

该运行包仅用于隔离验证。重启验收须保留 Redis 计数，在一分钟内连续启动同一单体容器，核对 18 个就绪入口，再登录并读取 Meta 数据条目、执行 Manager 预览和 Develop SQL，最后回切微服务复核同一数据。服务令牌按[OAuth 端点限流规则](../../docs/spec/addp%20OAuth授权规范.md#73-oauth-端点限流)区分同一 IP 下的不同模块。

## build-images.sh

构建 `{REGISTRY}/addp-{SERVICE}:{IMAGE_TAG}` 产品镜像。默认构建当前主机架构的 Linux 镜像，并推送到所选 Registry；`--verify` 只在本机验证产品镜像。

操作边界导航：[参数与服务选择](#参数与服务选择时序) · [镜像复用与缓存](#镜像复用与缓存边界) · [daemon 配置](#docker-daemon-配置边界) · [多架构构建器](#多架构构建器边界) · [构建结果与摘要](#构建结果与摘要)。

### 使用方法

```bash
# 常规构建并推送
make build-images

# 只验证所选镜像，不推送产品镜像
make build-images IMAGE_BUILD_ARGS="--services system-backend,agent-backend,console,nginx --verify --jobs 1"

# 查看 CI 基线及当前改动影响的服务
make select-image-services
```

Platform CI 的产品构建 Job 在 GitHub 独占 Ubuntu runner 上先移除未用于 ADDP 构建的预装 Android SDK，为基线及受影响镜像预留磁盘空间，并记录准备前后及构建结束时的磁盘用量。镜像选择、实际构建和并发数沿用标准入口；本地构建不执行这项 runner 准备，也不清理 Go 缓存或 Docker 资源。

### 参数说明

| 参数 | 值 | 说明 |
| --- | --- | --- |
| `--registry` | Registry 地址 | 默认 `localhost:5001` |
| `--tag` | 标签 | 覆盖 `IMAGE_TAG`，默认 `latest` |
| `--services` | 逗号分隔的服务名 | 默认 `all`；非 `all` 清单按登记名称匹配与数量比对，失败时机见[检查时序](#参数与服务选择时序) |
| `--multi-arch` | 无 | 请求 `linux/amd64,linux/arm64` 构建并推送；仍受各 Runtime 平台约束限制 |
| `--force` | 无 | 跳过整镜像复用判断；与 Docker 层缓存的区别见[缓存边界](#镜像复用与缓存边界) |
| `--skip-cache` | 无 | 通用构建不附加 `--cache-from`；不强制重建整镜像，见[缓存边界](#镜像复用与缓存边界) |
| `--verify` | 无 | 非交互强制构建，不推送产品镜像、不修改 Docker daemon 配置；只支持单一本机平台，不能与 `--multi-arch` 同用 |
| `--jobs` | `1` / `2` | 默认 `2`；两种取值使用同一调度路径 |

### 参数与服务选择时序

[build-images.sh](build-images.sh) 的检查分散在不同阶段，当前执行顺序如下：

| 阶段 | 实际检查与失败时机 |
| --- | --- |
| 工具链 | 先执行共享 Node 校验，再进入参数循环；工具链不符时不会继续解析选项。规则见 [Node 工具说明](../utils/README.md#node-runtimesh)。 |
| 参数解析与组合 | 未知选项、非 `1`／`2` 的 `--jobs`，以及 `--verify` 与 `--multi-arch` 同用，在进入 `main` 前非零退出。`--registry`、`--tag`、`--services` 直接取下一实参，没有统一的空值和格式预检；不能把解析通过视为参数全部有效。 |
| 环境准备 | 普通模式先走 [daemon 配置](#docker-daemon-配置边界)，再检查 [Buildx](#多架构构建器边界) 和 Registry；`--verify` 只跳过 daemon 配置阶段。此时尚未核对服务清单。 |
| 服务选择 | 从 `main` 的登记清单匹配非 `all` 输入，再比较匹配数量与解析数量，发现未知或重复服务时返回失败。该检查早于基础镜像预热和产品任务调度，但晚于上述环境准备。 |
| 后续准备与构建 | 通过选择后才预热基础镜像、判断整镜像复用并调度任务；预编译产物、专用 Runtime 平台等约束还可能在缓存或实际构建分支中发现，并非全部集中在前置检查。 |

因此，服务名错误返回失败时，先前的 daemon 配置、Docker 重启或同名构建器处理可能已经发生；失败不自动回滚这些准备操作。执行前按登记清单选择服务，不以无效 `--services` 试探环境；阶段退出与报告缺失按[构建结果与摘要](#构建结果与摘要)分别核对。本文说明既有实现的检查范围，不将分散检查描述为一次无副作用的完整预检。

### 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `REGISTRY` | `localhost:5001` | 镜像目标 Registry |
| `IMAGE_TAG` | `latest` | 镜像标签，可由 `--tag` 覆盖 |
| `BUILD_TYPE` | `release` | 读取对应类型的预编译 Go 产物，须与编译时一致 |
| `SPARK_PIP_INDEX_URL` | Spark Dockerfile 中的清华 PyPI 镜像 | 只指定 Spark Workflow 镜像构建时使用的 Python 包索引。显式设置时执行构建，依赖层按索引参与缓存。GitHub 产品镜像门禁和 Hosted Spark 联验显式使用 `https://pypi.org/simple` |

### 构建的服务列表

服务与构建上下文以 [build-images.sh](build-images.sh) 的 `main` 登记为准；`make select-image-services` 输出 CI 的构建选择，不代替正式服务登记。Infra 自有镜像 `infra-minio`、`infra-postgres` 和 `runtime-log` 也由该入口登记构建；新增正式服务、Worker、前端或 Compose 镜像时，须同时补齐构建登记；检查入口为 `make test-build-registration`。

### 前置条件

所选 Go 镜像使用预编译二进制，须先用 `make build` 生成对应 `BUILD_TYPE` 和 Linux 架构的产物。前端与独立 Runtime 按各自 Dockerfile 准备依赖，不要求无关 Go 二进制。

多架构构建需要 Docker Buildx 和可写 Registry。Model3D 当前每次只构建一个原生 Linux 平台；SuperMap 依赖私有 Linux ARM64 基础镜像，不能把全量 `--multi-arch` 当作所有 Runtime 已支持双架构的承诺。

### 镜像复用与缓存边界

镜像准备使用 [build-images.sh](build-images.sh) 的实际判定，需区分以下层次：

| 层次 | 当前依据 | 证明范围 |
| --- | --- | --- |
| Go 二进制复用 | `compile.sh` 的构建输入内容指纹，见[编译缓存](#智能缓存机制)。 | 只证明该编译产物的输入判定，不等于镜像已按同一输入重建。 |
| 整个产品镜像跳过构建 | `check_service_changed` 文本匹配远端 `/tags/list` 中的目标 tag，再把所选输入的修改时间与 `.build-cache/<service>-<tag>.timestamp` 比较。 | 这是 tag 与时间戳判定，不核验镜像 digest、完整构建上下文或各目标平台内容；日志中的“up-to-date”不能作为源码一致性证据。 |
| Docker 层缓存 | 通用单平台构建在本机镜像可 inspect 时附加 `--cache-from`；多平台构建在远端 manifest 可 inspect 时引用 Registry 层缓存。 | 只提供构建可用的缓存来源，不能替代本次构建、推送或运行结果。 |

整镜像时间戳文件不包含 Registry、目标架构或 `BUILD_TYPE`，缺失时按 0 读取。Go Backend／Worker／Gateway 分支主要比较请求中首个架构的预编译二进制及 `runtime-log` 时间，Manager 另比较随镜像打包的插件和 Dockerfile；前端、Python 与各 Runtime 只枚举脚本分支指定的文件和共享依赖。具体输入范围以源码为准，不能把部分文件枚举、未变的时间戳或读取异常解释为完整上下文已核验，也不能把一次复用外推到另一个 Registry 或全部平台。

`--force` 和 `--verify` 都跳过整镜像复用判断。`--skip-cache` 只移除通用构建的显式 `cache-from`，不会跳过上层复用判断，也不追加 `--no-cache` 或 `--pull`，更不会清理共享 Docker 缓存；`--force` 同样不保证 Docker 层重新执行。SuperMap 的专用分支显式使用 `--no-cache`，Model3D 委托自己的构建脚本，各自限制仍按[前置条件](#前置条件)和对应 Runtime 说明核对。

基础镜像预热发生在整镜像复用筛选之前，所选产品镜像全部跳过也不表示整个流程没有 Registry 访问或基础镜像推送。当前代码在普通构建／推送的成功分支记录完成时刻，`--verify` 不写产品构建成功时间戳。新建、跳过和失败项的判定见[构建结果与摘要](#构建结果与摘要)；跨 Registry 推送还有独立的[本地推送记录](#工作原理)，不能与这里的构建时间戳混用。

### Docker daemon 配置边界

普通构建在镜像操作前执行 [build-images.sh](build-images.sh) 的 `check_docker_config`：任一 `~/.docker/daemon.json` 或 `/etc/docker/daemon.json` 存在即继续，不解析其内容，也不证明当前 daemon 已使用这些配置。两者均不存在时进入交互选择：

- 选择自动配置：macOS 写入 `~/.docker/daemon.json` 并尝试退出、重开 Docker Desktop；Linux 要求当前进程为 root，写入 `/etc/docker/daemon.json`，再执行 daemon-reload 和 Docker 重启。函数按固定模板整体写文件，已有目标会先生成时间戳备份，不做字段合并或失败后的自动恢复。
- 选择继续：不配置镜像源，直接进入后续构建准备。
- 选择手工配置并退出，或输入非法选项：当前入口非零结束。自动配置函数失败却会被调用方打印后继续，不能把构建流程继续执行视为配置成功。

自动配置会影响主机 Docker，须由操作者确认其运行范围；它与[独立 Registry 信任配置脚本](../registry/README.md#外部-registry-信任配置)的参数、文件分支和确认方式不同。`--verify` 跳过此 daemon 配置阶段，但仍执行 Registry 检查及基础镜像预热／推送；它只禁止产品镜像推送，不代表整个入口只读或不访问 Registry。

### 多架构构建器边界

`check_buildx` 在本机单平台模式直接返回，不创建构建器；`--verify` 与 `--multi-arch` 的组合在进入构建准备前即被拒绝。选择多架构时，脚本检查 Buildx 可用性，并按固定名称处理 `addp-builder`：

- 同名构建器可 inspect 时先尝试删除，删除失败被忽略，再执行创建；不按工作区核验归属，也不复用用户预先选择的其他 builder。执行前须确认该同名资源允许被替换。
- 把固定镜像源模板写入 `/tmp/buildkitd.toml`，用 `docker-container` 驱动、host 网络、该配置和 `--bootstrap` 创建构建器，`--use` 会将其设为当前选择。
- 创建成功后删除临时配置；创建失败时可能未到删除步骤。现有退出清理只回收构建调度进程与日志目录，不删除该构建器、不恢复之前的选择，也不清理这份独立配置文件。

构建器启动成功只证明准备步骤完成；目标架构的基础镜像、各 Runtime 支持范围、产品镜像与推送结果仍分别核对。平台限制见[前置条件](#前置条件)，Registry 与主机配置见[daemon 配置边界](#docker-daemon-配置边界)。

### 构建结果与摘要

基础镜像预热完成后才调度产品镜像；各任务写入独立临时日志：单并发持续输出新增内容，多并发在任务完成时输出，再汇总退出码、耗时与失败项。调度报告的任何非零任务结果均使整个构建失败；调度阶段中断时终止并回收本次构建进程，清理临时日志，不停止开发服务或删除已有镜像和数据卷；构建器和独立 BuildKit 配置的保留范围见[多架构构建器边界](#多架构构建器边界)。

终端的跳过项只记录外层整镜像复用，已调度任务另按退出码归并。`build_service` 在服务目录不存在时只打印警告并返回 0，该项不会进入外层跳过列表，仍可能被计入成功构建数量；因此汇总数量和零退出不能证明每个所选服务都新建了镜像或完成推送，须核对原始任务日志与实际镜像。

设置 `ADDP_CI_SUMMARY_FILE` 且执行到摘要写入分支时，额外记录所选服务、失败项和任务退出码／耗时；未设置或在工具链、参数、环境、服务筛选／基础镜像准备阶段提前失败时，可能不生成本次摘要。脚本不在入口清除该路径的旧文件，已有文件须确认属于本次运行，不能把旧报告作为当前失败回执。

摘要不记录最终镜像 digest、平台清单或源码绑定，也不是发布制品清单；新建、复用、缺失跳过和未执行项按实际证据分别认定。

### 构建与 CI 边界

前端基础镜像版本统一读取根 `.node-version`，通过 `NODE_VERSION` 构建参数传入。所有前端使用 `npm ci`，包含 Linux musl 平台包的锁文件是不可变构建输入。

前端只复制依赖清单、构建配置、源码和静态资源，不把宿主机的 `node_modules` 或 `dist` 覆盖到镜像构建阶段。

基础镜像预热只处理所选服务实际引用的镜像：优先复用本机同架构镜像，否则最多尝试拉取三次；拉取或推送到临时 Registry 失败仍会使构建失败。
前端通过 `npm ci` 消费锁文件中的 Linux arm64-musl 与 x64-musl 可选包；Dockerfile 不追加架构专用安装命令。构建登记检查核对两类锁定包并拒绝写死架构包名，入口为 `make test-build-registration`，同时纳入 `make test-platform`。共享依赖布局、源码复制与 Nginx 路径要求见[前端镜像构建规范](../docs/前端镜像构建规范.md)。

Platform CI 通过 `make select-image-services` 保留 System Backend、Agent Backend、Console 和 Nginx 四类构建基线，再自动追加本次改动影响的模块镜像。`common/`、`common-frontend/`、`common-python/` 按实际消费者扩散，`.dockerignore` 变更扩散到全部 Hosted Runner 可构建镜像。Model3D 统一 Linux 构建支持 amd64/arm64，Model3D 或其 common-python 依赖变化会进入 Hosted amd64 镜像验证。只有 SuperMap 私有 arm64 基础镜像不在 GitHub amd64 Runner 范围内。

配置文件存在、daemon 重启或 Docker API 就绪均不能证明所选镜像实际构建与推送成功；镜像构建通过也不代替真实服务、分布式 Worker 或产品发布验收。

## build-supermap-workflow-base.sh

**用途**: 使用完整 SuperMap iObjects C++ SDK 母版构建稳定基础镜像。基础镜像包含完整 SDK、许可、C++ 构建工具和系统依赖，不包含 ADDP Runtime 源码；完整 SDK 用于日常编译和未来扩展算子，最终运行镜像会另行裁剪。

完整 SDK 母版保存在仓库外，并通过 `SUPERMAP_CPP_SDK_PATH` 显式传入；许可固定放在 Git 忽略的 `engines/supermap-workflow/vendor/license`。日常代码镜像构建通过 `.dockerignore` 排除整个 `vendor/`，不会把许可或完整 SDK 放入普通构建上下文。

### 使用方法

```bash
SUPERMAP_CPP_SDK_PATH=/path/to/supermap-iobjectscpp-12.1.0-linux-arm64-all \
  bash scripts/build/build-supermap-workflow-base.sh
```

基础镜像只在首次安装、SuperMap C++ SDK 或许可升级时重建。日常 C++ 开发统一执行：

```bash
bash scripts/dev/restart.sh -supermap-workflow
```

局部重启和 `restart.sh -all` 会根据 C++ 源码、CMake、Dockerfile、基础镜像 ID 和目标平台计算构建指纹。输入变化时在多阶段镜像中重新编译并测试 C++ Runtime，然后替换运行容器；输入未变化时复用现有代码镜像。

## push-images.sh

将本机源镜像重新标记并推送到目标 Registry，适用于构建 Registry 与发布 Registry 不同的情况。普通 `make build-images` 已向所选 Registry 推送产品镜像，无需为同一目标重复推送。

操作与结果导航：[服务选择及预演](#服务选择与预演范围) · [推送与缓存](#工作原理) · [退出和验收](#推送退出与验收边界)。

### 使用方法

```bash
# 登录目标 Registry 后，推送指定服务与版本
# docker.io/myorg、Harbor 项目和其他 namespace 均按同一参数传入
docker login harbor.example.com:5001
bash scripts/build/push-images.sh --registry harbor.example.com:5001/addp --tag v1.0.0 --services system-backend,manager-backend,gateway

# 仅查看拟推送项；仍检查 Docker 与本机源镜像
bash scripts/build/push-images.sh --registry harbor.example.com:5001/addp --tag v1.0.0 --services system-backend,gateway --dry-run
```

### 参数说明

| 参数 | 值 | 说明 |
| --- | --- | --- |
| `--registry` | 目标地址 | 必填，包含所需 namespace / project |
| `--tag` | 标签 | 默认读取 `IMAGE_TAG`，缺省为 `latest` |
| `--services` | 逗号分隔的服务名 | 默认 `all`；显式列表的遍历与校验范围见[服务选择](#服务选择与预演范围) |
| `--source-registry` | 源地址 | 默认读取 `SOURCE_REGISTRY`，缺省为 `localhost:5001` |
| `--dry-run` | 无 | 预演当前 Docker 中的源引用；操作与未覆盖项见[预演范围](#服务选择与预演范围) |
| `--force` | 无 | 普通推送跳过本地推送缓存；不构建或拉取源镜像 |

### 镜像命名规则

普通服务使用 `{SOURCE_REGISTRY}/addp-{service}:{tag}` 作为源，目标为 `{TARGET_REGISTRY}/addp-{service}:{tag}`。每个服务对应独立 repository，版本用 tag 表达；生产发布使用明确版本，并在构建、推送、打包和部署时保持一致。

| Registry 类型 | 目标地址示例 |
| --- | --- |
| Docker Hub | `docker.io/USERNAME` |
| Harbor | `harbor.example.com:5001/PROJECT` |
| 私有 Registry | `registry.company.com:5000` |
| GitHub Container Registry | `ghcr.io/USERNAME` |
| 阿里云 ACR | `crpi-xxx.cn-region.personal.cr.aliyuncs.com/NAMESPACE` |

### 推送的镜像列表

默认 `all` 展开的清单以 [push-images.sh](push-images.sh) 的 `ALL_SERVICES` 为准，不在文档固定镜像数量；显式列表按[服务选择规则](#服务选择与预演范围)处理。当前默认清单还包含 `postgres`：它使用本机 `pampa0629/addp-postgres:15-arm64`，不读取 `SOURCE_REGISTRY` 或普通服务的标签；不能据此推断它支持其他架构。

### 前置条件

源镜像须先准备到当前 Docker daemon；`SOURCE_REGISTRY` 只参与引用命名，脚本不会自动拉取或构建。真实推送的目标账号须具有推送权限并完成 `docker login`；登录使用 Registry 主机，目标参数可额外包含 namespace / project。脚本对本地凭据的尽力检查不证明远端授权，普通与预演的差异见[操作范围](#服务选择与预演范围)。

### 服务选择与预演范围

只有值为 `all` 时才展开默认清单。显式 `--services` 直接按逗号拆分并依输入顺序遍历，不按 `ALL_SERVICES` 校验，也不去重；未登记名称仍会拼成源／目标引用后尝试检查，重复项可能重复处理和计数。参数解析只明确拒绝未知选项和缺少目标 Registry 等条件，没有完整的列表、tag 或地址格式预检；传参成功不代表这些引用有效。

| 操作 | 普通推送 | `--dry-run` |
| --- | --- | --- |
| Docker 与源镜像 | 先执行 `docker info`，逐项 inspect 当前 daemon 中的源引用。 | 同样执行；不额外检查目标镜像，也不从源 Registry 自动拉取。 |
| 凭据检查 | 尝试发现本地凭据；未发现时询问是否继续，拒绝则退出。 | 跳过凭据检查和该询问，不验证目标认证、权限或 TLS。 |
| 本地推送记录 | 非 `--force` 时比较 `.push-cache`；实际推送成功分支更新记录。 | 不以该记录跳过条目，也不更新记录，不能据此预测普通推送的缓存命中数。 |
| tag／push | 源、目标 Registry 字符串不同时执行 `docker tag`，随后尝试推送。 | 可打印“Tagging”和拟推送引用，但不执行 tag、push 或推送重试。 |

预演不向目标 Registry 验证镜像、tag、digest 或平台，也不证明后续 pull／部署可用；它只覆盖当前 daemon 和本轮输入的读取检查。已有源镜像的预演项仍计入 `pushed_count`，摘要中的“Successfully pushed”及末尾成功提示在该模式下均不表示实际送达，须与下文[退出语义](#推送退出与验收边界)一起判定。

### 工作原理

实际推送每项最多尝试 5 次，重试间隔 15 秒。`.push-cache` 保存目标引用与源 image ID，命中只表示本地记录未变，不查询远端内容。真实操作可能改变本地目标标签和远端镜像，后续失败不会自动回滚已处理项；`--force` 只绕过这份记录，`--dry-run` 的实际读取与写入范围统一见[预演说明](#服务选择与预演范围)。

### 推送退出与验收边界

源镜像 inspect 失败被归为 `not_found` 跳过，不进入失败列表；权限或查询异常也可能进入该分类，不能仅凭提示认定源确实不存在。正常完成逐项处理后，按以下汇总条件退出：

| 汇总条件 | 退出与实际含义 |
| --- | --- |
| 存在失败项 | 非零；实际 tag 失败或推送重试耗尽会进入此类，先前成功或已改写的标签仍须单独核对。 |
| 无失败项，但 `pushed_count` 与缓存命中数均为 0 | 非零；包括全部源缺失／检查失败或没有可处理项，不能计为通过。 |
| 无失败项，且任一上述计数大于 0 | 可零退出；其他 `not_found` 项不会因此变为已送达。普通模式可能全部命中本地缓存，预演模式则可能只有模拟成功，两者都不等于本次实际推送完成。 |

参数、Docker 检查或拒绝继续等早期失败还可能在汇总前退出。交付时分别核对实际推送、本地缓存复用、缺失跳过和预演项，并检查所需镜像的远端版本、平台及可消费性；部分成功、零退出和预演结果均不能代替完整发布或业务验收。

### 故障排查

| 问题 | 核对与处理 |
| --- | --- |
| 源镜像不存在 | 核对源 Registry、标签和本机镜像；按上文先编译所需 Go 产物，再构建镜像 |
| `denied` | 核对目标 namespace、账号权限及 `docker login` 主机 |
| 推送超时 | 按[代理指南的分层验证](../docs/Docker镜像推送代理配置指南.md#验证范围与实际操作)区分宿主机、daemon、拉取与上传；可用 `--services` 缩小本次范围，不能以 pull 成功代替 push 验收 |
| `insufficient_storage` | 由目标 Registry 管理员核对配额和保留策略 |

## package.sh

生成包含现有镜像或 Registry 配置的部署包。打包时从清单对应的源码构建目标 Linux 平台的 IAM Bootstrap CLI，并随包交付。目标服务器无需源码或编译工具。

### 使用方法

```bash
# 先在固定源码中准备完整发布
bash scripts/prod/deploy.sh v1.0.0 --registry harbor.example.com:5001/addp --skip-deploy

# 从当前发布清单生成部署包
bash scripts/build/package.sh --mode images
bash scripts/build/package.sh --mode registry
```

### 参数说明

| 参数 | 值 | 说明 |
| --- | --- | --- |
| `--mode` | `images` / `registry` | 默认 `images`；不接受 `offline` |
| `--server` | `user@host` | 生成后传输到远端 `~/addp-deploy/`，优先 rsync，缺少时使用 scp |

版本、Registry 和镜像集合由已准备的 `dist/compose-release/manifest.json` 确定。部署文件从清单所指向的 Git 提交导出，并核对清单中的输入摘要。包只包含环境模板；目标站点配置、`.env`、发布身份凭据、TLS 私钥、备份和业务数据单独保管与交付。构建机工作区的未跟踪文件不参与打包。

两种模式均包含生产生命周期、部署发现及指标来源所需的脚本、发布清单和镜像覆盖文件。生产机不编译日志清理器或指标来源镜像；选中的制品均由准备阶段生成。`make test-release-runner` 覆盖部署包配置准备和缺少固定镜像时的拒绝行为；完整运行仍需隔离验收。

### 两种部署模式

| 模式 | 前提与内容 | 服务器操作 | 产物 |
| --- | --- | --- | --- |
| `images` | 本机已构建的 ADDP 镜像，通过 `docker save` 导出；附配置和加载脚本 | 使用 `load-images.sh` 加载，再按生产入口部署 | 目录及 tarball |
| `registry` | 目标 Registry 已有所需版本镜像；只生成部署配置，不导出镜像 | 核对 Registry 访问与凭据，拉取所需镜像后部署 | 配置目录，不生成 tarball |

images 模式按发布清单去重导出全部所选平台、Runtime、Infra 及指标来源镜像；缺失或导出失败即终止打包。未选能力、独立 Business 数据引擎及业务外部依赖不在该清单中，须按各自部署规则准备。生产启动重新核对清单、架构与实际镜像，包生成成功不代替完整部署验收。

### 生成的包结构

两种模式均生成 `dist/package-{mode}-{timestamp}/`，包含三份根 Compose 定义、环境模板、Infra/Prod 脚本、Business 目录、Nginx 配置、`README.md`、`DEPLOY_INFO.txt` 和文件校验清单 `SHA256SUMS`。现场解包后先执行 `sha256sum -c SHA256SUMS`，再按包内说明使用站点独立配置启动。两种模式保持 Compose 源文件不变，使用发布覆盖文件固定镜像 digest。

images 模式额外包含 `images/release.tar` 与 `load-images.sh`，生成 `dist/addp-deploy-images-{timestamp}.tar.gz`；registry 模式保留配置目录，可用 `--server` 传输。实际复制范围和成功项以脚本及打包输出为准，不把清单存在当作完整部署验收。

## 完整的构建流程

编译、镜像构建、跨 Registry 推送、打包和部署的顺序统一见[构建打包与推送](../docs/构建打包与推送.md)。本地容器与生产环境分别使用 [Local 指南](../local/README.md)和 [Prod 指南](../prod/README.md)的标准生命周期入口，不复制直接 Compose 启停或临时服务器命令。

CI 编排与标准验证见[测试与发布入口](../docs/测试与发布入口.md#ci-登记与隔离检查)及[测试与验收规范](../../docs/spec/addp测试与验收规范.md)，以仓库实际 Workflow 为准，不维护示例 release YAML。

## 故障排查

| 问题 | 核对与处理 |
| --- | --- |
| Go 镜像缺少二进制 | 核对 `dist/{BUILD_TYPE}-linux-{arch}/`，按所选平台执行 `make build BUILD_ARGS="--arch <架构> --services <服务列表>"` |
| Buildx 不支持多平台 | 检查 `docker buildx ls` 与 bootstrap 原始错误，按[构建器边界](#多架构构建器边界)核对固定同名资源及 Registry；单平台验证使用 `--verify` |
| Registry 不可达 | 按 [Registry 指南](../registry/README.md)核对实际部署；不直接创建第二个同名 Registry 容器 |
| 产物复用不符合预期 | Go 编译的 `BUILD_ARGS=--force` 见[编译缓存](#智能缓存机制)；镜像的 `IMAGE_BUILD_ARGS=--force`、tag／时间戳和层缓存分别按[镜像复用边界](#镜像复用与缓存边界)核对 |

## 相关文档

- [脚本总导航](../README.md)
- [部署和开发步骤](../../docs/guide/addp部署和开发步骤.md)
- [前端镜像构建规范](../docs/前端镜像构建规范.md)
- [生产部署脚本](../prod/README.md)
- [开发环境脚本](../dev/README.md)
- [项目总体架构](../../CLAUDE.md)
