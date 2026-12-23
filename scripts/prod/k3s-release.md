# 混合架构 K3s 镜像交付

## 制作发布包

1. 在原生 ARM64 和 AMD64 Linux 构建环境检出同一完整 Git 提交。使用现有 Compose 发布的镜像准备阶段生成两份冻结清单。构建端使用环境模板解析 Compose 输入，站点密钥在部署阶段独立提供。除 SuperMap 外，所有发布选项一致。

   ```bash
   # 102 ARM64 在原生 SDK 和基础镜像已经就绪时使用 true。
   # 138 AMD64 和不选 SuperMap 的发布使用 false。
   export ADDP_SUPERMAP_WORKFLOW_ENABLED=false
   COMPOSE_ENV_FILES="$PWD/.env.example" python3 scripts/prod/release-images.py prepare \
     --tag "$(git rev-parse HEAD)" --registry localhost:5001
   ```
2. 在操作端收齐两个 `dist/compose-release/manifest.json`，生成发布清单。将同一份 `release.json` 送回两端，在各自原生 Docker 环境生成离线包。两个构建端的 Docker 中均须保留冻结清单记录的镜像，并支持 `docker save --platform`。输出目录必须尚未存在，且其父目录在可写的数据盘上。导出期间需为未压缩和压缩归档预留空间。

   ```bash
   python3 scripts/prod/k3s-release.py pair \
     --arm64 arm64-manifest.json --amd64 amd64-manifest.json > release.json
   python3 scripts/prod/k3s-release.py export --release release.json --output /path/to/node-bundle
   ```

**102 与 138 站点**　数据库位于 102，两端导出时都用下面的命令替换上面的 export 示例。先核实节点的 `kubernetes.io/hostname` 标签值。

```bash
python3 scripts/prod/k3s-release.py export --release release.json --output /path/to/node-bundle \
  --worker-preferred-node addp-102
```

选项只影响随包交付的有界 Worker 补丁。首次创建 Deployment 时省略 `spec.replicas`，Kubernetes 默认启动一个副本。启用 HPA 后由它管理副本数，发布补丁不回写副本数。既有站点若曾显式管理副本数，先按站点流程移交字段所有权，避免升级时意外缩容。

## 现场导入与调度

1. 每个 K3s Linux 节点收到对应架构的发布包。先按可信交付清单核对 `SHA256SUMS`，再运行以下命令。导入后核对每个镜像的配置摘要，成功才打印此发布的节点标签。由集群操作员用 `kubectl label node <节点名> <打印的标签>` 登记已验证的节点。扩容节点执行同样步骤。保留离线包用于缓存清理后的重新导入。

   ```bash
   cd /path/to/node-bundle
   sha256sum -c SHA256SUMS
   sudo python3 k3s-release.py load-node --bundle .
   ```

2. 站点 Kubernetes 工作负载模板的容器 `image` 使用 `addp-release.invalid/<项目>/<服务>`，项目取冻结清单中的 `infra`、`platform` 或 `runtimes`。指标来源使用 `sources/<源镜像名称>`。把站点工作负载以 Kubernetes JSON List 交给渲染入口，核对输出，再按站点安装顺序应用。站点配置、密钥、存储和入口策略独立交付。

   ```bash
   python3 k3s-release.py render --release release.json --workloads site-workloads.json > workloads.json
   ```

同一发布和服务在所有支持的架构使用同一个离线镜像引用。`release.json` 记录各架构的 Registry 摘要及 Docker 镜像 ID，`config-digests.json` 记录从对应 Docker 归档取得的原生镜像配置摘要，供 K3s 导入后核对。工作负载只调度到已导入该发布的节点，镜像从本机缓存获取。双架构镜像不添加架构或节点名选择器。单架构组件自动加架构约束。现有 PVC 及其存储拓扑继续决定有状态 Pod 的可用节点。跨节点扩副本前按组件确认并发执行语义。

## System 跨节点服务发现

空库先启动一个 System 并完成引导和模块声明发布。两个可调度节点须已经导入并校验同一发布的各自原生镜像。System 使用共享 PostgreSQL、相同的服务身份密钥、发现绑定和集群内可达的 Service 地址。现场部署清单负责提供这些配置。Gateway 的 `SYSTEM_URL` 指向 System Service，以便切换副本后仍可重新连接。

站点模板中为 System Pod 设置标签 `app.kubernetes.io/name=system-backend`。完成单副本引导后，在同一 Deployment 的 `spec` 中写入以下配置，保留发布节点标签、现场准入和资源约束，并确保两个节点都符合调度条件。用原有 `render` 入口生成清单后部署。

```yaml
replicas: 2
template:
  spec:
    topologySpreadConstraints:
      - topologyKey: kubernetes.io/hostname
        maxSkew: 1
        minDomains: 2
        whenUnsatisfiable: DoNotSchedule
        matchLabelKeys: [pod-template-hash]
        labelSelector:
          matchLabels:
            app.kubernetes.io/name: system-backend
```

```bash
kubectl -n "$SITE_NAMESPACE" rollout status deployment/system-backend
kubectl -n "$SITE_NAMESPACE" get pods -l app.kubernetes.io/name=system-backend -o wide
kubectl -n "$SITE_NAMESPACE" get endpointslices -l kubernetes.io/service-name=system-backend
```

验收须在两个不同节点各看到一个 Ready System Pod，并确认 System Service 选中了这两个端点。使用已授权的业务账号通过 Gateway 访问 Catalog。先撤回一个 Catalog Pod，确认两个 System 返回相同的剩余端点，再退出当前的发现写入者。持续检查 Gateway 业务响应和存活副本的路由 revision、端点标识及截止时间，观测窗口应超过原端点截止时间。通过条件为业务请求持续成功、已撤回的端点未重新出现、存活副本重新核对后延长了剩余端点的截止时间。恢复两个副本后，可交换故障方向复验。这个演练覆盖 System 进程失效，数据库和 K3s 控制节点的容灾各自验收。可信 Service 绑定、Meta 后台资格及单模块查询权限见[健康与平台控制面规范](../../docs/spec/api/健康与平台控制面.md#第三阶段-catalog-服务发现契约)。

## Gateway 双副本与业务路由验收

Gateway 与 System 应使用相容的路由快照契约。升级前后均从原 HTTPS 入口登录，用同一个租户会话读取 `GET /api/v1/catalog/entries?page=1&page_size=1`，校验状态码和目录列表结构。登录成功、两个 Catalog Pod Ready 时，旧 Gateway 仍可能因无法读取 System 的端点快照而返回 503。

1. 冻结与 System 配套的 Gateway 源码版本，核对两节点上各自的原生镜像。备份 Gateway 的数据库 schema 和站点清单。使用发布镜像与短期部署凭据执行 `/app/server prepare-database`。运行容器只投影运行凭据。在 PostgreSQL 上验证运行角色能读结构版本、写访问日志并取得数据库返回的字段，检查其没有建表和改写结构版本的权限。
2. Gateway 使用与 System 相同的跨节点分布配置，将选择器换成 Gateway 的 Pod 标签。保持原入口指向同一个 Gateway Service。对使用节点日志的模块，从 Pod 的 `spec.nodeName` 取得调度节点，再映射到站点为该节点配置的日志名称；在 System 的有效登记中按 Pod 地址逐项核对。
3. 从客户端持续请求上述目录接口，每次记录起止时间、状态和响应结构校验结果。受控退出一个 Gateway Pod，等到它消失且 EndpointSlice 仅剩另一节点的就绪端点，维持单端点窗口并核对业务读取。恢复双副本，再交换节点复验。保留两次窗口内的端点和逐次请求结果；每个窗口均须有成功样本，切换期间的失败单独计数。此项覆盖 Gateway 进程退出；整机失联按下文的恢复演练验收。

## Manager 混合搜索双副本

Manager Backend 的所有副本从同一站点 Secret 读取 `MANAGER_TABLE_CURSOR_KEY`。用 `openssl rand -base64 32` 为该站点单独生成一次；滚动升级继续引用原值，轮换后从第一页重新浏览。Compose 的 `setup-env.sh` 会生成并验证此密钥。

Manager 搜索进度复用平台 Redis 或 Valkey 的 Service、端口和数据库。按[部署环境与密钥](../../docs/spec/configuration/部署环境与密钥.md)配置 `manager_search`，用站点 Secret 将 `MANAGER_SEARCH_REDIS_PASSWORD` 仅提供给共享缓存 ACL 初始化和 Manager Backend 各副本。网络策略允许 Manager 访问平台缓存。保留共享缓存的持久化策略，移除旧的独立搜索端点配置。升级时先更新 ACL，再切换 Manager，验证后按归属下线旧搜索缓存的 Deployment、Service 和专属启动配置。

现场验收先从 A 发起检索，将同一游标交给 B，再从 A 重放，核对每批身份、顺序和后继游标。关闭 A 后由 B 接手，同一输入并发提交只推进一次。缓存重建后旧游标失效，新查询正常。表浏览的排序键分页单独验收。本机和 CI 的集成测试使用不同 Manager 服务对象及同一真实缓存；跨 Pod、网络策略和经 Gateway 分流在站点验证。

## Monitor 双副本

升级单实例站点时先保留一份现场清单。确认数据库连接直达同一平台库、支持持续持有同一物理会话，两个节点均已导入支持周期评估选主的原生镜像。先用新版本替换唯一旧副本，确认旧进程已退出，再扩至两个；旧版会自行评估，不能与新选主机制混跑。

沿用 System 的跨节点分布约束并改为 Monitor 的 Pod 标签。单节点日志 PVC 与固定节点选择器须替换为已验收的逐节点日志目录和节点名映射；核对两端观察器身份、查询端点及 TLS 材料。使用 RollingUpdate，并按站点容量预留滚动更新所需的 Pod 名额。HTTP、周期评估和通知的副本职责见[Monitor Backend 多副本](../../docs/spec/平台告警与通知.md#monitor-backend-多副本)。

验收时从原 Gateway 访问同一授权查询，分别保留一个就绪 Monitor 端点。用一条测试规则和一个受控通知接收端记录哪个副本评估、事件及投递 ID；先退出待命副本核对连续窗口，再退出活跃副本核对接管、同一事件历史及过期投递租约。最后确认两个节点的新日志都能由 System 授权查询。记录每次退出所属角色、两个 HTTP 响应、接管耗时和最终副本分布。

## 节点日志观察器

System 与 Monitor 的所有副本使用相同的 `ADDP_LOG_OBSERVER_NODES`，列出允许部署日志观察器的节点名。按节点准备独立的 Secret。对每个节点使用同一版本的 System 部署二进制执行以下命令。凭据文件由站点配置单独交付，内容为仅含 `secret` 字段的 JSON，权限为 0600。同一命令传入空秘密可停用该节点凭据，撤销已有令牌。

```sh
/app/server provision-log-observer "$NODE" < "$CREDENTIAL_FILE"
```

节点观察器从所在节点取得 `ADDP_HOST_NODE_NAME`，仅将该节点 Secret 投影为 `LOG_OBSERVER_SERVICE_CLIENT_SECRET`。Loki 查询代理的读取密钥不注入观察器。站点的网络策略须保证观察器不能直连 Loki 的查询端口。通过两份相同配置的 System 副本确认同一轮标记，异节点已知标记返回 `delivered=false`。实际模块日志按进程实例通过 System 正文授权接口验收。交付配置及现场证据均不得含秘密或业务日志正文。

## 按模块启用 HTTP 双副本

发布包为实际交付的 Quality、Security、Model、Standard 和 Graph Backend 提供可选的战略合并补丁与 PDB。逐个模块启用，保留站点镜像、卷和节点约束。同节点的两个进程只能抵御进程故障。跨节点前先验证原生镜像、日志卷和采集身份。

确认 Deployment、业务容器与 Pod 标签 `app.kubernetes.io/name` 使用同名，标签仅匹配目标副本，已有 `/health/ready` HTTP 探针、至少 30 秒退出宽限期，且无冲突的 preStop、PDB 或副本控制器。核实目标版本的后台租约或事务互斥、各副本独立登记、数据库和额外一个滚动副本的容量。保存原清单，核实旧镜像可用。先在服务端预检，确认集群支持 sleep 钩子和补丁合并结果。

```bash
BACKEND=quality-backend
kubectl -n "$SITE_NAMESPACE" patch deployment "$BACKEND" --type strategic --patch-file "k3s-$BACKEND-deployment-patch.json" --dry-run=server -o yaml
kubectl -n "$SITE_NAMESPACE" apply --dry-run=server -f "k3s-$BACKEND-pdb.json"
```

从更新前开始经原入口持续发起已授权的只读请求，记录状态、内容和耗时。预检通过后在发布包目录执行。

```bash
kubectl -n "$SITE_NAMESPACE" apply -f "k3s-$BACKEND-pdb.json"
kubectl -n "$SITE_NAMESPACE" patch deployment "$BACKEND" --type strategic --patch-file "k3s-$BACKEND-deployment-patch.json"
kubectl -n "$SITE_NAMESPACE" rollout status "deployment/$BACKEND" --timeout=5m
kubectl -n "$SITE_NAMESPACE" get endpointslices -l "kubernetes.io/service-name=$BACKEND"
kubectl -n "$SITE_NAMESPACE" get "pdb/$BACKEND"
```

滚动时最多多起一个 Pod，新副本连续就绪 15 秒后计入可用，后续替换带钩子的 Pod 时预留 10 秒供路由摘除。首次启用时旧 Pod 仍沿用旧退出策略。确认两端均就绪、进程独立续租，按请求 ID 核对两端业务响应。出现回归时停止后续模块，按留存清单恢复原模板、副本数和策略，撤回本次新增的 PDB，复验入口。仅回退 ReplicaSet 无法恢复副本数与滚动策略。

## PostgreSQL 队列积压指标（可选）

适用于已启用资源伸缩的有界 Worker。默认清单仍只使用 CPU 和内存。以下操作在已校验 SHA256SUMS 的离线包目录执行，输出到新目录。先核实集群聚合层已开启、HPA 使用独立控制器身份，且 `kubectl get apiservice v1beta1.external.metrics.k8s.io --ignore-not-found` 成功并返回空。已有提供方时须由它提供同名指标，禁止覆盖注册。平台库非 PostgreSQL 时沿用资源清单。

```bash
WORKER=meta-worker
python3 k3s-release.py worker-backlog --bundle . --worker "$WORKER" \
  --pending-per-replica 8 --output "../queue-$WORKER"
python3 k3s-release.py worker-metrics --bundle . --namespace "$METRICS_NAMESPACE" \
  --ca "$SERVING_CA" --output ../queue-adapter
```

**计数与授权**　每种 Worker 分别生成一次。在对应站点平台库由部署身份创建 `worker_metrics` schema，执行各自的 `pending.sql`。为每条路由准备独立只读登录，只给该 schema 的 USAGE 和对应单行视图的 SELECT。复核不能直接查 `common.task_executions`。只统计站点内 bounded、pending 的候选执行，按模块、任务类型及各自领取条件区分。Meta 排除仍在等待基础扫描的任务，Transfer 排除持续同步，Security 只数本模块发现任务。运行中任务不计入积压。授权、锁和租约仍由 Worker 最终检查。同一队列仅分配给一个伸缩目标，避免重复计算。

**适配器**　每集群部署一次。使用冻结的 `infra/postgres` 镜像，先在各目标架构核实有 Python 3.9+、psql 和站点发布标签。仅运行 Python 计数服务。选择受信任的独立命名空间，限制 Secret、工作负载和网络访问，仅允许聚合代理入站、所需的 DNS 与指定数据库出站。不授予 Kubernetes 读写权限。按站点密钥流程预置同命名空间的 `addp-worker-metrics` Secret，包含以下文件，不写入发布包。

- `tls.crt`、`tls.key` 为服务证书链与私钥，DNS SAN 覆盖 `addp-worker-metrics.<指标命名空间>.svc`。参数 `SERVING_CA` 指向签发链的公开 PEM CA 文件。
- `proxy-ca.crt`、`proxy-name` 取自 kube-system 的 `extension-apiserver-authentication` 中的 requestheader 客户端 CA 和已核准代理证书 CN。核实用户名头为 `X-Remote-User`。指标值只接受经代理认证的 `system:serviceaccount:kube-system:horizontal-pod-autoscaler`。
- `routes.json` 例如 `{"site-a":{"meta-worker":"site-a-meta","security-worker":"site-a-security"}}`。键为 Worker 所在命名空间和精确服务名，值为 `pg_service.conf` 的独立服务段名。该文件逐段提供 host、port、dbname、user、password 和站点 TLS 设置。正式库使用 verify-full 和随 Secret 挂载的数据库 CA。更新 Secret 后滚动替换适配器并复核路由。

```bash
kubectl create -f ../queue-adapter/adapter.json
kubectl -n "$METRICS_NAMESPACE" rollout status deployment/addp-worker-metrics
kubectl create -f ../queue-adapter/registration.json
kubectl wait --for=condition=Available apiservice/v1beta1.external.metrics.k8s.io --timeout=60s
kubectl -n "$SITE_NAMESPACE" apply -f "../queue-$WORKER/autoscaling.json"
kubectl -n "$SITE_NAMESPACE" describe "hpa/$WORKER"
```

**验收和回退**　核实三项指标都有值。积压使用 `addp_worker_pending{worker="<服务名>"}`，返回队列总数，HPA 的 AverageValue 目标为每副本待领取数。示例 8 需按任务耗时和并行度校准。三项建议取最大值，沿用 1～6 副本和 300 秒缩容稳定窗口。观察积压触发的 SuccessfulRescale、两个实例分别领取、每笔仅一次完成、清空后回落。计数查询超时或异常返回 503，不填零。指标不可用时其他有效指标仍可触发扩容，缩容会受阻。长任务另验退出与接管。

回退时逐个重新应用包内 `k3s-$WORKER-autoscaling.json`，确认 HPA 已移除 External。确定无其他消费者且仍属本次部署后，先删除本次 registration，再删除 adapter，按站点流程收回专用凭据和视图。不要删除共享资源。

## 有界 Worker 资源伸缩

发布包根据冻结的 platform 镜像清单，为 `meta-worker`、`transfer-bounded-worker`、`quality-worker`、`security-worker` 中实际交付的服务生成各自的伸缩清单。每个服务分别选择启用。continuous Worker 的在途同步会话需要另行验证 checkpoint、退避和恢复；此有界任务配置只用于上述四种 Worker。

参与调度的节点须已加载本次发布的原生镜像，集群须提供资源指标 API。Deployment 名、容器名和 Pod 标签 `app.kubernetes.io/name` 均使用该 Worker 的服务名。先用 `kubectl top nodes` 和 `kubectl top pods` 核对指标与可调度容量。空库先完成 System 引导、模块声明发布和对应 Backend 初始化，再启动 Worker；Backend Ready 后确认 Worker 已登记并持续上报。各进程使用独立身份，按 System 登记资格和本模块执行租约领取任务。

伸缩补丁和本版 Worker 镜像一起部署。补丁设置 `ADDP_WORKER_READINESS=1`，使用容器内的 sh、stat 和 date 检查本进程的 `/tmp/addp-worker-claim-ready`。保持 /tmp 可写且仅属于当前容器，不能挂载共享卷或跨重启保留标记。旧镜像不会生成标记，回退时同时恢复旧 Pod 模板。Compose 和独立进程默认不开启。

**Worker 就绪**　须有 System 登记资格且至少一次成功领取查询（含空队列）。登记丢失、领取出错或停止即撤销。未满载超过 max(15 秒，3 倍轮询间隔) 无新成功查询也撤销。满载只查登记，不额外查库。每秒评估、5 秒刷新，探针每 3 秒查，标记满 15 秒失效。探针不授权领取或触发重启。新 Pod 连续 Ready 50 秒才可用，任务结果与租约接管另验。

**HPA**　先查选择器内旧 Pod。终态记录缺资源请求也可报 `FailedGetResourceMetric`。按事件核 Pod 名、UID、终态及资源请求，再依现场保留策略处理。两副本空闲用量之和持续高于单副本 CPU 或内存目标时会保留多副本。

**节点偏好**　指定 `--worker-preferred-node` 后，首次启动、扩容和换版均以权重 100 优先调度到指定主机。补丁删除按 hostname 分散的规则，保留其他拓扑维度、必需亲和性和镜像选择器。节点资源不足时仍可调度到其他符合条件的节点。同机副本不能抵御整机故障。未指定时沿用按主机分散的模板。两种策略都不改变 HTTP Backend 或持续同步 Worker。

先检查服务端预演。偏好列表会整体替换，若站点已有其他节点偏好、定制主机分布规则或固定节点约束，须先在站点模板中合并并核对。变更前保存原 Pod 模板，回退时恢复原模板，仅省略该参数无法清除已应用的偏好。

在发布包目录，以 Transfer 有界 Worker 为例，先检查预演结果。

```bash
WORKER=transfer-bounded-worker
kubectl -n "$SITE_NAMESPACE" patch deployment "$WORKER" --type strategic --patch-file "k3s-$WORKER-deployment-patch.json" --dry-run=server -o yaml
```

确认调度和资源约束后再应用。

```bash
WORKER=transfer-bounded-worker
kubectl -n "$SITE_NAMESPACE" patch deployment "$WORKER" --type strategic --patch-file "k3s-$WORKER-deployment-patch.json"
kubectl -n "$SITE_NAMESPACE" rollout status "deployment/$WORKER"
kubectl -n "$SITE_NAMESPACE" apply -f "k3s-$WORKER-autoscaling.json"
kubectl -n "$SITE_NAMESPACE" get "hpa/$WORKER" "pdb/$WORKER"
kubectl -n "$SITE_NAMESPACE" get pods -l "app.kubernetes.io/name=$WORKER" -o wide
```

示例配置在低负载时保留 1 个副本，可扩至 6 个。按 Worker 容器 CPU、内存相对资源请求的利用率伸缩，初始目标分别为 70% 和 80%。每个副本请求 250m CPU、256Mi 内存。现场按任务规模及容量调整副本上限。后续发布把相同资源请求、滚动升级和调度策略写入站点 Deployment 清单，副本数由 HPA 管理。未指定节点偏好且可调度节点容量允许时优先分散到不同主机，单节点符合条件时仍可在该主机上扩容。分散模式下滚动升级按 `pod-template-hash` 统计同版本副本，集群须支持拓扑分布的 `matchLabelKeys`。PDB 要求自愿驱逐时至少有一个 Pod 可用，只有一个副本时，计划驱逐前先增加可用副本。业务验收观察空闲时只有一个副本、负载触发扩容和回落，并核实多个进程均可领取任务、同一执行只有一个有效持有者，以及单 Pod 退出后的在途租约恢复。

Compose 可用 `docker compose up -d --scale meta-worker=2 meta-worker` 配置常驻副本；独立部署可由现场进程管理器运行多个 Worker 进程。两者的 CPU／内存自动伸缩需要现场编排器。单主机上的多个进程共享同一故障域。

## 迁移后复装独立业务引擎

`render-business` 在已迁移的同一站点离线重建业务 Deployment 清单。先停写、复制、验证源卷和目标卷的内容摘要，单独保留旧卷。通过原生查询和 ADDP 验收后，在仓库外保存本次迁移的可信记录并校验文件摘要。这个入口只渲染清单，不复制数据、不创建 PVC、不修改集群。平台镜像仍走原有 `render`。

- `business-state.json` 以 Deployment 名为键，记录验收时的 `node`、`image`、按卷顺序排列的 `claims`。每个有状态服务的 `<名称>.json` 记录原始 `image`、已预载本机架构的 `newimage`，以及 `volumes` 数组。每项的 `i` 是 Pod 卷的零起始索引，`orig`、`new` 是迁移前后 PVC 名，`dest` 是已校验的目标 PV 本地路径。复装前重新核对节点原生镜像及配置摘要，离线标签本身不能证明节点镜像内容。
- TiDB SQL、Spark Master 和两个 Worker 的 `<名称>-placement.json` 记录固定的原镜像和原始 `affinity`。只对这组无持久卷的业务服务设置目标节点。Spark Master 的 Pod hostname 和 Service 都使用 `spark-master`，避免向 Worker 通告通配地址。FalkorDB 要预先保留本站 `falkordb-native-acl` Secret 的 `users.acl`，包含原管理员和已登记的只读账号。脚本只恢复挂载与启动参数。
- 使用脱离运行状态的原始站点模板，输入为只含本次服务的 v1 List，单容器、单副本、Recreate，命名空间显式指定。核实 kubectl 上下文和业务命名空间，绑定快照须包含对应 PVC 和 PV。拒绝路径、卷身份、节点或镜像不符的输入。校验与实际发布之间若有变化须重新取证。回退前应隔离写入并处置迁移后的增量，尤其不能用过期 PD 卷直接接管 TiKV。

```bash
umask 077
kubectl -n "$SITE_NAMESPACE" get pvc,pv -o json > bindings.json
python3 scripts/prod/k3s-release.py render-business --namespace "$SITE_NAMESPACE" \
  --workloads business-list.json --verified "$VERIFIED_DIRECTORY" --bindings bindings.json > business-rendered.json
```

逐项审阅差异后按站点流程发布。复验 Spark 的在线 Worker 数和分布式作业、FalkorDB 的 ADDP 只读连接、TiDB 集群身份，以及 Meta 扫描和普通租户的 Manager 样例读取。

## 可选的 KingbaseES 试用业务库

内部验证站点可在原生 Linux AMD64 K3s 节点加载固定的 KingbaseES 官方 Docker 介质，并沿用镜像内置试用许可。站点自行保管下载介质，保留节点导入所需的原文件。既有 Compose 及正式许可验收入口见 [Business 部署配置](../../docs/spec/configuration/Business数据引擎部署.md)。

在目标 K3s 节点的检出目录执行：

```bash
sudo bash business/scripts/k3s-kingbase-trial.sh load-node /path/to/official-amd64-docker.tar
```

在已有专用业务命名空间的集群操作端执行。`AMD64_HOSTNAME_LABEL` 使用已导入镜像的节点的 `kubernetes.io/hostname` 标签值。预先限定业务库的网络可达范围，准备仓库外、仅部署者可读的环境文件。文件包含独立的 `DB_PASSWORD` 和 `ADDP_READER_PASSWORD`，只读账号密码使用 20–64 位字母数字组合。

```bash
kubectl -n "$SITE_NAMESPACE" create secret generic kingbase-trial-credentials \
  --from-env-file="$PRIVATE_KINGBASE_ENV"
bash business/scripts/k3s-kingbase-trial.sh render \
  "$SITE_NAMESPACE" "$AMD64_HOSTNAME_LABEL" kingbase-trial-credentials | kubectl apply -f -
bash business/scripts/k3s-kingbase-trial.sh initialize "$SITE_NAMESPACE"
```

工作负载使用 ClusterIP、`local-path` 持久卷和节点已校验的缓存镜像。数据库容器退出前通过原生命令正常停库。初始化复用 Business 的 SQL 样例，在一个事务中写入样例和探针。已有探针时直接保留样例。验证入口只读检查试用有效期及样例：

```bash
bash business/scripts/k3s-kingbase-trial.sh verify "$SITE_NAMESPACE"
```

System 以 `engine_type=kingbase` 登记。填写集群内 `kingbase.<namespace>.svc.cluster.local:54321`、数据库 `business` 和只读账号 `addp_reader`，在 NetworkPolicy 允许的范围内进行保存后的连接测试。重建验收使用同一 PVC，比较 Pod UID、试用有效期、样例记录数和连接结果。

### 瀚高口令到期预警

站点选择一套已就绪的瀚高 Deployment。先用 Monitor 的标准 `prepare-database` 发布入口准备新 schema，再启动同版 Monitor Backend 和前端。仅对已完成来源接线的站点设置 `MONITOR_HIGHGO_PASSWORD_EXPIRY_ENABLED=true`。该开关使用既有 Monitor 到 Prometheus 的私有查询配置。

升级前保留与当前后端镜像配套的 Monitor 数据库恢复点和工作负载清单。此变更将 Monitor 的 PostgreSQL schema 从 1 升到 2，MySQL 从 4 升到 5。后端启动要求数据库 revision 与自身版本一致。若迁移提交后需要回退，先暂停 Monitor 写入，核对恢复点之后新增的告警和投递记录，再按站点恢复流程恢复数据库与对应旧镜像。用 `make test-monitor-postgres` 验证 PostgreSQL 原位升级后旧事件、待投递记录及重试进度的保留。现场另行验证恢复点可用，并观察数据库迁移至新副本就绪期间，旧副本已有连接上的告警查询是否连续成功。

在瀚高 Deployment 的现有脚本挂载中同步 `business/highgo/entrypoint.sh` 和 `credential-expiry.sh`。为瀚高及节点指标导出器 sidecar 添加同一个 `emptyDir`，分别挂在 `/run/addp/highgo-password-expiry` 和只读的 `/textfile`。只在瀚高容器设置 `HIGHGO_PASSWORD_EXPIRY_METRICS_ENABLED=true`。原数据库 PVC、业务 Secret、探针、资源放置与口令策略继续由原交付配置管理。

导出器使用站点已有的固定 node_exporter 镜像，仅启用 `--collector.disable-defaults --collector.textfile --collector.textfile.directory=/textfile`。用独立 Secret 只读装入服务证书、私钥、客户端 CA 及 web 配置，启用 `RequireAndVerifyClientCert`。证书 SAN 使用此来源的专用内部 Service DNS。Secret 只挂给导出器，导出器不读取瀚高 Secret。Service 仅暴露专用指标端口。网络策略仅允许 Prometheus 工作负载访问该端口，沿现有业务策略叠加端口规则。

把下述作业接入现有 Prometheus 配置。将示例 Service 名称和 TLS 材料路径替换成站点受信配置。先用相同版本的 `promtool check config` 校验，再用站点配置发布方式加载。此作业提供样本，规则由 Monitor 评估。

```yaml
- job_name: addp_highgo_password_expiry
  scheme: https
  scrape_interval: 15s
  scrape_timeout: 5s
  follow_redirects: false
  honor_labels: false
  target_limit: 1
  sample_limit: 4
  body_size_limit: 64KB
  tls_config:
    ca_file: /etc/prometheus/deployment/source-ca.crt
    cert_file: /etc/prometheus/deployment/collector.crt
    key_file: /etc/prometheus/deployment/collector.key
    min_version: TLS12
  static_configs:
    - targets: [highgo-expiry.addp-business.svc.cluster.local:9443]
  metric_relabel_configs:
    - source_labels: [__name__, role]
      regex: 'addp_highgo_password_(valid_until|observed)_seconds;(business|syssso)'
      action: keep
```

验收先使用隔离的临近到期样本核对打开事件、恢复、缺样不恢复及所选通知的投递。站点切换后核对专用作业只含一个有效目标和四个样本，所读期限与瀚高原生 SQL 一致。通过现有平台告警页面按「凭据到期」筛选，通知目标按现有权限显式订阅该类别。当前期限超过 48 小时时应保持无活动到期事件。检查瀚高原业务 TLS SQL 和全部业务 Deployment 就绪。

### 达梦 ARM64 业务试用库

在有本地持久存储的 ARM64 节点预载本次站点冻结的 DM8 镜像。校验节点 CRI 中的配置摘要，再固定该镜像缓存。保管校验过的离线 OCI 包，供节点重装使用。站点在目标命名空间交付 `dameng-fixture-login` Secret，键 `SYSDBA` 对应当前镜像的引导管理员口令，`ADDP_BUSINESS` 对应站点的业务口令。以下两个密码文件由交付人员私下提供。

```bash
# 在目标 K3s 节点执行
DM_IMAGE=addp-k3s.local/site/dameng:00909555fe1309423229c78aaf1b64711ec82f25fe9734c8b9e8ebcaa46051cd
test "$(sudo k3s crictl inspecti "$DM_IMAGE" | python3 -c 'import json,sys; print(json.load(sys.stdin)["status"]["id"])')" = "sha256:${DM_IMAGE##*:}" &&
  sudo k3s ctr images label "$DM_IMAGE" io.cri-containerd.pinned=pinned

# 在持有业务命名空间部署权限的终端、仓库根目录执行
kubectl -n "$SITE_NAMESPACE" create secret generic dameng-fixture-login \
  --from-file=SYSDBA="$DM_ADMIN_PASSWORD_FILE" --from-file=ADDP_BUSINESS="$DM_BUSINESS_PASSWORD_FILE"
kubectl -n "$SITE_NAMESPACE" apply -k business/dameng
kubectl -n "$SITE_NAMESPACE" rollout status deploy/dameng --timeout=5m
kubectl -n "$SITE_NAMESPACE" exec deploy/dameng -- bash /etc/addp-dameng/k3s-sql.sh verify
```

首装预留至少 16 GiB 本地空间。空卷从镜像自带的离线数据库开始，启动后用站点业务口令创建账号和标准样本，通过业务 SQL 后在卷内记录完成状态。后续 Pod 复用同一 PVC，直接打开已有库。账号轮换须同步数据库与站点 Secret。由旧的无卷 Deployment 迁入时，须先导出需要保留的数据，或明确允许初始化历史数据。验收时通过 `dameng.<namespace>.svc:5236` 写入一条独立验证记录，重建 Pod，核对新 Pod UID、同一 PVC 与验证记录，再清理该记录。节点整机丢失后的恢复另需数据库备份。

## 唯一控制节点失联后的隔离恢复演练

主机仍可用时，将快照、站点配置、验证账号、原域名的 TLS 证书和原生镜像存到另一台机器。故障发生后，恢复入口仅使用备用机的 Docker Engine 和 Compose v2，无需原 K3s API、镜像仓库或源码。此入口恢复 Console、System 登录、Gateway、Catalog 前后端、平台 PostgreSQL、一个独立 Business PostgreSQL、Catalog 搜索和指定的业务 Bucket。Redis 从空缓存启动。其他业务引擎、Worker、监控、对象历史版本和对象访问策略有各自的恢复范围。

### 故障前准备

1. 两端准备 Python 3.11 或以上，备用 Linux 主机安装 OpenSSL 命令行。源端使用现场已有的 kubectl 上下文，先核对节点、命名空间和 Deployment。脚本沿用本节所列站点的工作负载名称与 Secret。选一张有实际业务行、可完整校验的小表。查明当前在用、已经成功导出的 Meilisearch dump 的任务 UID 和文件名。在源站点操作端运行下例，私有目标目录必须尚未存在。

   ```bash
   umask 077
   python3 scripts/prod/k3s_dr_capture.py \
     --namespace "$SITE_NAMESPACE" --out "$PRIVATE_BACKUP/snapshot" \
     --business-db business --business-table addp_flow_102.source_sales \
     --search-dump 20261118-083308933.dump --search-task 84 \
     --bucket develop --bucket graph --bucket manager --bucket meta --bucket orchestrator \
     --bucket service --bucket standard --bucket system --bucket transfer
   ```

   dump 名称、任务号、业务库、业务表和 Bucket 按站点替换。每个 PostgreSQL 库独立导出 MVCC 快照，在同一事务核对验证表行数和内容摘要，并另存角色与授权。Bucket 保存所选范围的当前对象内容。脚本核对既有搜索导出的任务回执，记录当前索引、主键、设置和文档摘要。故障后必须能从该 dump 重现这些事实。在线采集期间，各库、对象和搜索没有共同的事务时间点。

2. 在备用 Linux 主机准备权限为 0700 的 `KIT`。通过受控加密通道送入 `snapshot/`，复制本目录的 `k3s_dr_capture.py` 和 `k3s-dr-recover.py` 到 `KIT/`。单独交付下列私有文件，权限设为 0600。备份含真实数据库角色、服务凭据及账号数据，按生产数据的权限和加密保留要求存放。

   | 文件 | 内容 |
   |---|---|
   | `tls/leaf.pem`、`tls/leaf.key` | 原域名的服务端证书链和匹配的私钥 |
   | `tls/ca.pem` | 演练客户端已经信任的 CA 公共证书 |
   | `login.json` | 有权读取 Catalog 的验证租户账号，字段为 `username`、`password`；存在多个租户时另填 `tenant_membership_id` |

   本次验证使用已有的密码认证租户账号。保持备用机的叶证书按期续签，尤其是使用短期 Caddy 内部证书时。CA 签发私钥留在原有签发设施。密码、会话令牌、证书私钥以及生成的 `compose.json` 均留在受控目录。

3. 将同一现场发布版本的原生镜像预载到备用机的本地 Docker。将如下服务名映射到逐项核对过的本地镜像引用，保存为 `references.json`。服务名为 `edge`（带 curl 的 nginx）、`console`、`catalog-frontend`、`system-backend`、`gateway`、`catalog-backend`、`postgres`、`redis`、`minio`（含 mc 和 curl）、`meilisearch`。查询归属可用 `docker image inspect`。离线转运时，先用明确的服务标签导出目标平台归档并保存 SHA-256，再在备用机导入、核对发布方提供的服务配置和层身份，最后按导入后的标签冻结本地不可变 ID。Docker 将多架构镜像导出为单架构归档后，本地 ID 可能变化。恢复包中的 `images.json` 必须对应实际交付的归档。

   ```bash
   # 在保存离线镜像归档的目录执行；镜像已按同一归档导入时可跳过导入
   sha256sum -c SHA256SUMS
   gzip -dc images-linux-amd64.tar.gz | docker image load --platform linux/amd64
   cd "$KIT"
   python3 k3s-dr-recover.py lock-images --references references.json --out images.json
   (cd snapshot && sha256sum -c SHA256SUMS)
   python3 k3s-dr-recover.py check-tls --kit "$PWD" --hostname addp.macstudio.local
   openssl x509 -in tls/leaf.pem -checkend 3600 -noout -dates
   ```

   更新证书后，在备用机用同一条 `check-tls` 命令核对私钥、站点域名、服务端用途和当前证书链有效性。信任根取自恢复包原有的 `tls/ca.pem`。正式恢复也会在创建容器和卷前执行这项检查。

   PostgreSQL 镜像须支持源库全部扩展的相同版本，数据库主版本一致、修订版不低于源库。现场的 138 使用 PostgreSQL 15、PostGIS 3.4.3、pgvector 0.8.0；通用 AMD64 镜像的 PostGIS 3.7 缺少源库所需的 `postgis_tiger_geocoder`。这个站点可在已有带 pgvector 的 Debian bookworm PostgreSQL 镜像上安装签名归档中的两个匹配包。把以下内容保存为私有构建目录的 Dockerfile，将基镜像参数设置为已经核实的镜像摘要，再运行 `docker build --build-arg BASE="$BASE" -t addp-dr-postgres:15-postgis343 .`，将输出镜像列入上述清单。

   ```dockerfile
   ARG BASE
   FROM ${BASE}
   RUN set -eu; \
       printf '%s\n' 'deb [signed-by=/usr/share/postgresql-common/pgdg/apt.postgresql.org.gpg] https://apt-archive.postgresql.org/pub/repos/apt bookworm-pgdg-archive main' >/etc/apt/sources.list.d/dr.list; \
       apt-get update; \
       apt-get install -y --allow-downgrades --no-install-recommends \
         postgresql-15-postgis-3=3.4.3+dfsg-2.pgdg120+1 \
         postgresql-15-postgis-3-scripts=3.4.3+dfsg-2.pgdg120+1; \
       test -f /usr/share/postgresql/15/extension/postgis_tiger_geocoder.control; \
       rm -rf /var/lib/apt/lists/* /etc/apt/sources.list.d/dr.list
   ```

### 首次签发备用证书

现场采用独立备用叶证书时，备用机只把签名请求送到签发机。以下示例适用于已批准 `addp.macstudio.local` 最长 72 小时有效期的站点。先在备用机的私有临时目录生成私钥与请求，保留私钥，仅传输 `leaf.csr`：

```bash
umask 077
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out leaf.key
openssl req -new -key leaf.key -subj /CN=addp.macstudio.local -out leaf.csr
```

签发机使用现有中间 CA。在私有临时目录运行，将 `CA_DIR` 指向现场已有的 CA 目录。域名与用途由签发方固定。确认中间 CA 有效期覆盖计划窗口，核对 CSR 来源并验证签名，以下命令需要全部成功：

```bash
set -eu
umask 077
domain=addp.macstudio.local
openssl req -config /dev/null -in leaf.csr -verify -noout
test "$(openssl req -config /dev/null -in leaf.csr -noout -subject -nameopt RFC2253)" = "subject=CN=$domain"
openssl verify -trusted "$CA_DIR/root.crt" "$CA_DIR/intermediate.crt"
openssl x509 -in "$CA_DIR/intermediate.crt" -noout -checkend 259205
printf '%s\n' 'basicConstraints=critical,CA:FALSE' 'keyUsage=critical,digitalSignature' \
  'extendedKeyUsage=serverAuth' "subjectAltName=DNS:$domain" > leaf.ext
openssl x509 -req -in leaf.csr -CA "$CA_DIR/intermediate.crt" -CAkey "$CA_DIR/intermediate.key" \
  -set_serial "0x$(openssl rand -hex 16)" -days 3 -sha256 -extfile leaf.ext -out signed.crt
openssl verify -trusted "$CA_DIR/root.crt" -untrusted "$CA_DIR/intermediate.crt" \
  -purpose sslserver -verify_hostname "$domain" signed.crt
cat signed.crt "$CA_DIR/intermediate.crt" > leaf.pem
```

将公开的 `leaf.pem` 链送回备用机，与刚生成的私钥、原先已信任的 `ca.pem` 一起放在候选目录的 `tls/`。运行 `check-tls --kit <候选目录> --hostname addp.macstudio.local`。确认当前没有恢复任务正在启动，再将校验通过的整套材料安装到恢复包，重新运行 `check-tls` 并以新恢复项目验证登录与 Catalog。记录证书指纹和到期时间。72 小时从签发时起算，失联时剩余窗口取决于最近一次更新；后续使用下面的定时续签入口。

### 自动续签备用站 HTTPS 证书

以下是双 Mac 现场的交付方式。102 的中间 CA 只签发固定域名的服务端叶证书，最长 72 小时。138 复用首次签发时在恢复虚拟机中生成的站点私钥。另建一把宿主机 SSH 密钥，只允许提交 CSR。101 仅用于初次分发和验收，日常任务由 138 独立执行。

1. 将本目录的 `k3s-dr-tls.py` 安装在签发机的私有目录。将同一文件分别交付到 138 的 Linux `KIT/` 和 macOS 的私有运维目录 `OPS/`，后者同时放入 `install-dr-tls-launchagent.py`。Linux 包中的 `k3s-dr-recover.py`、`k3s_dr_capture.py` 使用同一发布版本。宿主机需有 Python 3.9 或以上、OpenSSH 和 Colima，签发机使用 OpenSSL 3 和 Python 3.9 或以上。先用 `check-tls` 确认首次交付的证书可用。
2. 在 138 的 macOS 上执行 `umask 077; ssh-keygen -t ed25519 -N '' -f "$OPS/id_ed25519" -C addp-dr-renew-138`。经已有运维通道，将**公钥**追加到 102 的签发账号 `authorized_keys`，单独一行，格式如下。替换签发机上的绝对路径、帐号与管理网地址，固定授权域名。核对来源与公钥归属，保留其他 SSH 条目。

   ```text
   from="192.168.88.138",restrict,command="/usr/bin/python3 /Users/pampa/addp-validation/tls/standby/k3s-dr-tls.py issue --hostname addp.macstudio.local --openssl /opt/homebrew/opt/openssl@3/bin/openssl --ca-dir /Users/pampa/addp-validation/tls/data/caddy/pki/authorities/local" ssh-ed25519 <138专用公钥> addp-dr-renew-138
   ```

3. 从已验证身份的 102 读取 SSH 主机公钥，写入 138 的 `$OPS/known_hosts`，内容为地址、算法和公钥三列。在 `$OPS/ssh_config` 设置专用别名。下面的路径对应 138 当前现场：

   ```sshconfig
   Host addp-dr-issuer
     HostName 192.168.88.102
     User pampa
     IdentityFile ~/addp-validation/recovery/renew-tls/id_ed25519
     UserKnownHostsFile ~/addp-validation/recovery/renew-tls/known_hosts
     GlobalKnownHostsFile /dev/null
     StrictHostKeyChecking yes
     BatchMode yes
     IdentitiesOnly yes
     IdentityAgent none
     ConnectTimeout 8
   ```

4. 以运行 Colima 的 138 登录用户安装定时任务。设置 `KIT` 为 Linux 虚拟机内的绝对路径，`OPS` 为上述 macOS 私有目录。首次立即执行，此后每 6 小时检查一次，依赖该用户的登录会话及 Colima 可用。

   ```bash
   cd "$OPS"
   python3 install-dr-tls-launchagent.py --colima-profile addp-validation --kit "$KIT" \
     --hostname addp.macstudio.local --issuer addp-dr-issuer --ssh-config "$OPS/ssh_config"
   launchctl print "gui/$(id -u)/com.addp.validation-dr-tls"
   tail "$OPS/renew.log"
   ```

5. 当前证书链在未来 48 小时后仍有效时跳过签发。到期窗口内，138 将 CSR 通过受限 SSH 发送到 102。签发端验证签名和固定主体，丢弃请求自带的扩展，限制域名、用途和有效期。中间 CA 剩余不足三天时按可覆盖的整天缩短。138 在临时目录校验证书链与现有私钥，再原子替换公开证书。恢复任务与换证共用锁。对挂载本恢复包的运行中演练入口逐一平滑加载，核对实际握手返回的新证书，失败则恢复原文件并重新加载。现场可用同一个入口主动轮换一次：

   ```bash
   python3 k3s-dr-tls.py renew --force --colima-profile addp-validation --kit "$KIT" \
     --hostname addp.macstudio.local --issuer addp-dr-issuer --ssh-config "$OPS/ssh_config" \
     --alert-file "$OPS/ALERT.json"
   ```

6. 故障在 `$OPS/ALERT.json` 和宿主机系统日志中留痕，同时向当前 macOS 桌面请求通知；通知可见性取决于系统设置。查看 `$OPS/renew.err` 定位 SSH、签发或加载失败。恢复后执行 `launchctl kickstart "gui/$(id -u)/com.addp.validation-dr-tls"`，成功检查会清除活动告警。102 失联时，已签发证书仍可使用到实际到期时刻。撤销自动签发权限时，先在 102 移除这把专用公钥的单行授权，再在 138 执行 `launchctl bootout "gui/$(id -u)/com.addp.validation-dr-tls"` 并移除对应 plist。

### 在备用机计时恢复

使用备用机的本地 Linux Docker。恢复入口创建独立 Compose 项目、内部网络和空卷，从故障计时开始即禁止拉取镜像。专用客户端先向原主机 IPv4 地址发起同域名 HTTPS 请求，确认路由不可达，随后在同一客户端解析原域名到恢复入口，验证受信任 TLS、Console、Catalog 前端、用户登录及经过 Gateway 的租户目录查询。

```bash
cd "$KIT"
RUN_DIR="$PWD/../dr-$(date -u +%Y%m%dT%H%M%SZ)"
python3 k3s-dr-recover.py restore --kit "$PWD" --run-dir "$RUN_DIR" \
  --hostname addp.macstudio.local --primary-ip 192.168.88.102
cat "$RUN_DIR/result.json"
```

通过条件为 `primary_unreachable`、两个数据库内容校验、所选 Bucket 回读、搜索内容与设置校验、`login_verified` 和 `catalog_verified` 全部完成。登录和 Catalog 使用同一轮恢复数据签发的新会话。RTO 从开始独立恢复至 `catalog_verified`，包含制品校验和空卷恢复；故障发现、人工决策及局域网名称切换另计。各库的 `lower` 至 `observed` 限定取得快照的时间，`age_at_fault_seconds` 以较早端保守计算本次备份年龄。记录的行数、摘要用来核验内容。实际丢失条数需要在源库有独立提交证据时另行核算。

在 macOS 上运行 Colima 的现场，可以额外从操作员电脑测试同一 TLS 入口。先在 138 的 Linux 恢复环境取出该项目的入口地址：

```bash
PROJECT=$(cat "$RUN_DIR/project")
EDGE=$(docker compose -p "$PROJECT" -f "$RUN_DIR/compose.json" ps -q edge)
docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$EDGE"
```

在 138 的 macOS 终端将输出赋给 `EDGE_IP`，用仅本机可见的转发端口连接到恢复入口。在 101 的另一个终端建立第二段 SSH 转发。端口占用时选择另一个空闲高端口。两段转发均可用 Ctrl-C 结束。

```bash
# 138，SSH 配置来自本机现有 Colima 实例
SSH_CONFIG=$(mktemp)
colima ssh-config --profile addp-validation > "$SSH_CONFIG"
ssh -F "$SSH_CONFIG" -S none -o ExitOnForwardFailure=yes -N \
  -L "127.0.0.1:18443:$EDGE_IP:443" colima-addp-validation

# 101
ssh -o ExitOnForwardFailure=yes -N -L 127.0.0.1:18443:127.0.0.1:18443 addp-builder-138

# 101，在另一个终端；原域名、SNI 和证书校验均使用正式站点配置
/usr/bin/curl --noproxy '*' --connect-to addp.macstudio.local:443:127.0.0.1:18443 \
  -fsS -o /dev/null -w 'HTTP %{http_code}, TLS %{ssl_verify_result}\n' https://addp.macstudio.local/
```

演练只在隔离网络内发布原域名。正式接管之前，应先隔离主站写入，确认恢复点，再将现有 HTTPS 入口或受管名称解析切到备用机。使用 `.local` 的站点还须处理原主机 mDNS 广播与客户端缓存。发生新业务写入后恢复主站，要先对账、回迁并完成流量交接。

失败时检查专属项目，不会自动销毁现场。依据下列命令查看容器状态；包含服务配置的日志按私有材料保存。若需复跑，使用新的 `RUN_DIR`。演练取证完成后，以下清理仅针对该次项目及其卷：

```bash
PROJECT=$(cat "$RUN_DIR/project")
docker compose -p "$PROJECT" -f "$RUN_DIR/compose.json" ps -a
docker compose -p "$PROJECT" -f "$RUN_DIR/compose.json" down -v
```

## macOS 上恢复 Lima 控制面虚拟机

适用于 Apple Silicon 宿主上由当前用户管理的 Lima VZ 实例 `addp-k3s`。使用系统 Python 3.9+ 和 `/opt/homebrew/bin/limactl`。将本目录的 `k3s-lima-watch.py` 单独复制到该用户的私有目录，在桌面会话内执行。站点已登录且控制面健康时安装一次。

```bash
cd ~/.addp-validation/k3s-lima-watch
/usr/bin/python3 k3s-lima-watch.py probe
/usr/bin/python3 k3s-lima-watch.py install
launchctl print "gui/$(id -u)/com.addp.k3s-lima-watch"
cat status.json
```

LaunchAgent 每 60 秒探测一次。只有同一个 Lima 宿主代理连续三轮报告运行中、来宾命令均失败且最近 45 秒内有 VZ 明确的 error 状态，才在复核后正常停启原实例。停机未确认时不再启动，禁止强停。尝试前持久化一小时冷却时间。下一轮检查来宾和 K3s 的 `/readyz`，状态写入 `status.json`，状态变化写入 macOS 系统日志。控制面未就绪、单纯连接超时、正常停机均不会触发重启。用户登出或宿主断电期间不提供恢复。

维护前在该目录执行 `touch maintenance`，等下一轮显示 `maintenance` 再开始停机。维护完成、确认虚拟机正常后移除该标记。卸载时先进入维护，再执行 `launchctl bootout "gui/$(id -u)/com.addp.k3s-lima-watch"` 并移走对应的 `~/Library/LaunchAgents/com.addp.k3s-lima-watch.plist`。保留状态文件和最近一次恢复记录。用 `make test-k3s-release` 验证判定逻辑，不对现场注入故障。

### WireGuard 转发恢复

仅在来宾 `addp0` 有一个持续保活的对端、Lima 为该端口配置了唯一的同端口 UDP 转发且绑定具体 IPv4 地址时启用。在上述私有目录执行 `touch watch-wireguard`，运行 `/usr/bin/python3 k3s-lima-watch.py probe` 核对转发地址和最近握手秒数。删除标记即可单独关闭此检查。启用后每轮结果见 `status.json`。

仅当控制面健康、握手从未成功或已超过 240 秒、当前宿主代理缺少监听且本机能绑定该地址和端口时，记录 `forward-missing`。同一代理和地址连续两轮满足条件并通过即时复核后，仅重启该来宾内的 `lima-guestagent.service` 来重新登记转发。来宾代理重连时该实例的其他转发可能短暂中断。尝试前单独记录一小时冷却时间，下一轮重新核实监听和握手。该路径不重启虚拟机或 K3s，遵守同一维护标记。

监听存在但握手过期时记录 `peer-stale`，检查对端和网络。地址未恢复或端口被占用时记录 `forward-unavailable`。无法确认规则、握手或监听时记录 `network-unknown`。这些状态只报告，均不触发恢复。恢复后另查两个节点的 Ready 状态、业务 Deployment 就绪数和原 HTTPS 入口。

### 扩容与时钟检查

仅在维护窗口为目标实例设置维护标记并确认守护程序暂停。保留原 `lima.yaml`，正常停止该实例后用 `limactl edit --cpus=12 addp-k3s` 调整核数，再正常启动并复核 K3s 节点可分配 CPU。数值按站点容量选择。不要改动宿主时钟或其他实例。

若现场已复现宿主对时导致来宾回拨，先在该来宾启用并确认 `systemd-timesyncd` 同步。维护期间为 `lima-guestagent.service` 单独配置以下 systemd drop-in，重载单元并重启该代理使其生效。保留原配置供回退。

```ini
[Service]
CapabilityBoundingSet=~CAP_SYS_TIME
```

在宿主执行 `/usr/bin/python3 k3s-lima-watch.py verify-guest --min-cpus 12`，只读核对 CPU、同步状态和服务能力。此预检不触发自动恢复。宿主可能继续记录拒绝改时警告，应另外对照来宾实时时钟和单调时钟、TiDB 回拨日志及节点心跳。确认恢复后再解除维护。
