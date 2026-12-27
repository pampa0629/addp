# Iceberg 逻辑表读取与撤权

[返回 Iceberg接入验收清单](Iceberg接入验收清单.md#hosted-身份与交付)

## Hosted 身份与交付

### 完整部署浏览器联验

`iceberg-table-read` 独占 Polaris、MinIO warehouse 和租户。Meta 扫描 `science.observations`，管理员按表 UUID 授权和撤权。同一普通用户经 Console、Gateway 保持原会话。区分授权拒绝、游标失效、会话过期与运行错误。

[Hosted 47026169348](https://github.com/pampa0629/addp/actions/runs/47026169348/job/143979540392) `a5e58a4cf` 通过页面、回执和清理核验，Infra 零残留。

| 页面与操作 | 有 Grant 时 | 撤销同一 Grant 后 |
| --- | --- | --- |
| Manager 预览 | 首屏显示 20 行，返回下一页游标 | 用原游标翻到第二页返回 HTTP 403，无数据行 |
| Develop DuckDB／Spark | 各读回 41 个预期站点，Spark 应用完成 | 新执行均无行，结果接口虽为 HTTP 200，状态为 `failed`、`authorization/permission_denied` |

末次核实用户和租户未变。[独占协议与双引擎门禁](https://github.com/pampa0629/addp/actions/runs/47020141089/job/143967198787)通过。

#### Iceberg 追加与仅元数据授权

[MinIO Hosted](https://github.com/pampa0629/addp/actions/runs/48991814643/job/150687906568) `7bd95e81a` 通过。Meta 深扫后分别签发 `metadata_read` 和 `read`。Manager 取首屏游标后，隔离 Spark 夹具把 41 行追加至 61 行。Polaris 保留父快照。未重扫或重新授权，表 UUID、DataItem ID、指纹和扫描时间不变。

- 旧游标各页 20、20、1 行，新预览 20、20、20、1 行。Develop DuckDB 和 Spark 分别在追加前后独立执行，各核对 41、61 个站点。
- 仅撤 `read` 后，树和 Meta 详情仍显示表及 `station`。System 读权、Manager 原游标和新预览均 403，双引擎按上表拒绝。Catalog 代理未见本表临时凭据请求。
- 官方回执（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/48991814643)；原链接：`https://github.com/pampa0629/addp/actions/runs/48991814643/artifacts/16626263808`）摘要和 ZIP 核验通过，清理通过、Infra 零残留。未验 Develop 执行中追加或后续结构展示组件。

#### MinIO 精确表授权与快照复验

[GitHub Hosted 作业](https://github.com/pampa0629/addp/actions/runs/49207836701/job/151380308946) `bba7642dbe14f2a1054b6311d4d37db8f2cc7e2f` 在独占 Polaris 和 MinIO `lake-fixture/warehouse` 通过。沿用上节追加、仅撤读权及以下快照与换表断言。

| 操作 | 结果 |
| --- | --- |
| 登记或改绑到已有 Grant 的前缀 | 均 409，原绑定不变，原表首屏 20 行。目标 Grant 核验 200，目标文件预览 1 行。 |
| 追加后仅撤读权 | 旧游标 41 行，新预览及双引擎 61 行。撤权后元数据仍可见，内容拒读，临时凭据请求为零。 |
| DuckDB 第二次请求时原快照过期 | Manager 旧游标 409、`preview_source_refresh_required`，同次执行 `execution/query_failed`，零行。 |
| 同名换表并重扫 | 旧 Grant 未撤即拒读，System、Manager 均 403，DuckDB 不交付。撤旧签新后读 1 行。 |

官方工件（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/49207836701)；原链接：`https://github.com/pampa0629/addp/actions/runs/49207836701/artifacts/16717600773`）摘要和三份文件 CRC 通过，清理通过、Infra 零残留。命名空间、整引擎另验。同 UUID 更换原生字段 ID 见[字段身份与保护复核](Iceberg来源与字段保护.md#iceberg-字段身份与保护复核)。

#### MinIO 命名空间与整引擎授权

[Hosted 首轮](https://github.com/pampa0629/addp/actions/runs/49456014305/job/152241108900) `97d33732cc29ad2d16517043c7b6ad3b10cb5665` 通过。撤销精确表 Grant 后沿用同一普通用户。新增表均经 Meta 扫描，核对 Polaris 表 UUID 和 System 完整分段身份。

| System 授权 | 授权期间 | 撤销或到期后 |
| --- | --- | --- |
| `science` 直属 | 原表和新增的 `science/later` 可读。下级 `science/nested/observations` 和旁支 `outside/observations` 均拒绝 | 撤销后新增表拒读 |
| `science` 递归 | 下级表在 Manager、DuckDB 和 Spark 均读到 1 行，Spark 应用为 `app-20261215040241-0002`。旁支仍拒绝 | 撤销后下级表三个入口均拒绝 |
| 整引擎递归 | `outside/observations` 和新增的 `outside/later` 均可读。底层分片预览返回 404，另有独立授权的相邻文件仍可读 1 行 | 到期后先核实 System 拒绝，再尝试撤销，返回 409、`engine_access_grant_expired`。已有和新增表均拒读 |

Manager、DuckDB 各 12 组，Spark 4 组。拒绝时 Manager 403、执行入口 `permission_denied`，Catalog 临时凭据请求零增量。三种范围失效后 System 均 403，元数据不可见。官方工件（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/49456014305)；原链接：`https://github.com/pampa0629/addp/actions/runs/49456014305/artifacts/16841328110`）摘要和 CRC 通过，清理通过、Infra 零残留。嵌套表仅 1 行，原游标撤权只验精确表。

[Hosted 作业](https://github.com/pampa0629/addp/actions/runs/50084659731/job/154414362583) `e5fd675c54e625dc1ede8b4a5cc7250178fee2fd` 复验目录与节点撤权。普通用户经 Console、Gateway 从 Meta 可见树按 DataItem ID 定位 Manager。页面 `include_children=true`、默认祖先链与逐节点直接子项的可见表、计数和路径一致，旁支未展开后代。

| Grant 范围 | Meta 可见表数 | Manager 定位目标 | 对照的祖先层数 | 失效后原定位请求 |
| --- | --- | --- | --- | --- |
| `science` 直属 | 2 | 新表 `science/later`，DataItem `9` | 2 | 撤销后 404 |
| `science` 递归 | 3 | `science/nested/observations`，DataItem `8` | 3 | 撤销后 404 |
| 整引擎递归 | 5 | 新表 `outside/later`，DataItem `10` | 2 | 自然到期后 404 |

直属授权拒绝嵌套表。递归授权后页面保留游标，接口读完 20、1 行，双引擎各核 21 个站点。撤权后页面原游标与新预览均 403 无数据，新查询均 `permission_denied`，未请求临时凭据。整引擎授权复验新增表、分片和相邻文件，到期后原表和新表均拒读。官方工件（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/50084659731)；原链接：`https://github.com/pampa0629/addp/actions/runs/50084659731/artifacts/17132234823`）摘要和三份文件 CRC 通过，清理通过、Infra 零残留。计数只含 Catalog 代理，未统计对象 GET。

#### RustFS 完整部署读取与撤权

[Hosted 48514210938](https://github.com/pampa0629/addp/actions/runs/48514210938/job/149039948547) `c4b78a56a7cb1178a12b1ada7bc420c255074df7` 的 `iceberg-rustfs-table-read` 已覆盖 Polaris/RustFS 登记、按项 `read`、首屏和双引擎 41 行。撤权后 System、旧游标和双引擎均无行，清理和 Infra 零残留。[RustFS 冲突联验](Iceberg分片隔离与空间出口.md#rustfs-已有-grant-的接入与改绑冲突) · 原始回执（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/48514210938)；原链接：`https://github.com/pampa0629/addp/actions/runs/48514210938/artifacts/16392480260`）

#### 同名表重建与旧快照过期联验

MinIO 和 RustFS 均用精确表读权、同一普通用户、Manager 原游标和 Develop DuckDB 多页查询。以下两项只验 DuckDB 查询路径。

[前六次尝试](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L139-L150)只保留为历史缺口，主要问题是隔离 Compose 项目、执行失败和镜像依赖，不能计为通过。最终规则已确认：旧游标 409 或 `preview_source_refresh_required` 后只能刷新当前快照，旧 Grant 拒读时管理员必须显式撤销，再签发新 Grant，不能同参复活。

[Hosted 47596700856](https://github.com/pampa0629/addp/actions/runs/47596700856/job/145915269319) `f77c6fbf502832884bdea9d72d001645ee248ce3` 在独占 Polaris 和 MinIO 通过，官方 PyPI 构建成功。

- 首次表级请求取得快照后，第二次请求到达时由 Catalog 提交过期。Manager 原游标 409、`preview_source_refresh_required`，无数据，刷新当前首屏 200。DuckDB 同次执行 `failed`、`execution/query_failed`，零行。
- 换 UUID 后 Meta 重扫。保留旧 Grant 时 System、Manager 均 403，新查询 `permission_denied`。显式撤销后仍拒绝，另签新 Grant 后两入口各读到唯一的 `new-table-only` 行。

GeoParquet、MinIO Parquet 追加分片和 Iceberg 双引擎撤权均回归通过。清理通过、Infra 零残留。浏览器及清理回执（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/47596700856)；原链接：`https://github.com/pampa0629/addp/actions/runs/47596700856/artifacts/15966663106`）

#### RustFS 同名表重建与旧快照过期

[Hosted 48702865084](https://github.com/pampa0629/addp/actions/runs/48702865084/job/149706566817) `57a798c0e1f03975b3e1e6f9122e12609748ffab` 已覆盖 RustFS 同名表重建、旧游标 409、旧权拒读、新权单行恢复、登记/改绑冲突、双引擎各 41 行及撤权。浏览器、清理和 Infra 零残留通过。浏览器及清理回执（原 Artifact 链接已过期，改查[同一 Run](https://github.com/pampa0629/addp/actions/runs/48702865084)；原链接：`https://github.com/pampa0629/addp/actions/runs/48702865084/artifacts/16485392255`） ZIP 摘要和 CRC 已核对。
