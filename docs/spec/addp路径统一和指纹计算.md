# ADDP 路径字段与指纹计算规范

本文统一 ResourceLocator、物理路径和边界指纹。资源身份由 Meta 事实确认，本文不替代授权上下文、组成规则或 Owner 读取裁决。

## 一、字段与路径

| 类型 | 稳定路径字段 | 关键规则 |
| --- | --- | --- |
| 对象存储 | `engine_id / bucket / key` | bucket 和 key 分段保留，key 不按 POSIX 目录解释；endpoint 属连接身份，不进入资源 path。 |
| 数据库表 | `engine_id / database / schema / table` | database/schema/table 分段保留，大小写和引用规则按 Provider；表名不能承载任意 SQL。 |
| 文件系统 | `engine_id / root / relative_path` | root 是登记的物理根，relative_path 只能在根内，禁止 `..`、外部 URI 和未证明 symlink 穿越。 |
| Iceberg REST | Catalog、namespace、table 的原生标识 | 使用 Catalog 事实和表 UUID，不能以路径或显示名猜测身份。 |

`ResourceLocator` 至少包含 `engine_id`、资源类型、规范化 path 和可选版本／事实摘要。已有资源返回真实 locator，待创建目标使用父 locator + name，不把待创建对象伪装为已存在资源。路径仅定位，不携带凭据、查询、授权或业务值。

## 二、指纹计算

指纹采用两步：先对规范化字段按固定顺序编码，再对编码后的 bytes 做 SHA-256。编码必须明确版本、字段名、长度和空值，避免拼接歧义。身份指纹只包含稳定身份字段，边界指纹另包含布局、组成、规范版本和规则摘要；内容大小、mtime、展示名和请求顺序不得意外进入身份指纹。

- **对象**：engine identity、bucket、完整 key 和声明的 layout／composition。prefix 不是 object，邻近 key 不能命中。
- **数据库**：engine identity、database、schema、table、表 UUID 或 Provider 证明的稳定 ID；同名重建按新身份处理。
- **文件**：engine identity、root identity、relative path、format、layout 和完整 refs；sidecar／multi 成员按正式组成契约纳入边界。
- **Iceberg**：Catalog、namespace、table UUID、snapshot／schema 事实按读取契约冻结，显示名变化不改变已绑定原生 ID，表重建或 UUID 变化拒绝旧引用。

同一资源的规范化输入必须得到同一指纹，不同租户、引擎、namespace、组成或规则版本不能碰撞。指纹用于授权、缓存、血缘和审计绑定，不能单独授予读取权限，也不能替代当前事实重核。

## 三、通用定位器与校验

Common 统一提供 path 构造、解析、归一和指纹函数。调用方必须先校验类型、engine_id、segment 数量、禁止字符、根边界和版本格式，再交给 Provider。解析失败返回稳定错误，不猜测默认引擎、bucket、schema 或路径。API、Meta、Manager、Service、Transfer、Meilisearch 和前端只复用该实现，不复制拼接逻辑。

Meta 扫描从 locator 读取资源事实并回显同一规范化 path。Manager 预览、Service 发布、Transfer 配置、查询和索引都必须绑定该 locator 与当前权限；页面显示名不作为身份。目标创建、replace、append 和 upsert 另按各 Owner 事务契约处理。

## 四、迁移与常见错误

迁移前按类型抽样核旧 path、fingerprint、租户、引擎和组成。无法无歧义映射时停止并保留旧值，不批量刷新或以显示名补齐。旧 API 字段、表名或兼容 path 不再作为第二事实源。

常见错误包括 path 版本不支持、segment 缺失、根外路径、跨引擎复用、同名碰撞、组成变化、UUID 变化、指纹版本不一致和待创建对象冒充已存在对象。均应在信任边界返回类型化错误，并保留失败原因和清理事实。

## 兼容旧链接
历史章节已归并到现行主题，以下锚点用于旧链接定位。
<a id="addp-路径字段统一规范"></a><a id="一对象存储-minios3"></a><a id="字段定义"></a><a id="指纹计算两步方式"></a><a id="常见错误"></a><a id="二数据库表"></a><a id="iceberg-rest-catalog-原生表"></a><a id="三文件系统"></a><a id="root-的定义"></a><a id="四通用原则"></a><a id="五resourcelocator-资源定位符规范"></a><a id="51-定义"></a><a id="511-资源树事实入口与-locator-回显"></a><a id="512-已有资源与待创建资源"></a><a id="52-path-字段语义"></a><a id="53-为什么-path-包含-bucketschema"></a><a id="54-不同资源类型的示例"></a><a id="对象存储-minios3"></a><a id="数据库表-postgresql"></a><a id="图数据库-neo4j"></a><a id="文件系统"></a><a id="kafka-topic"></a><a id="55-path-构建规则"></a><a id="56-对比总结"></a><a id="六common-模块工具函数"></a><a id="核心指纹函数"></a><a id="路径工具函数"></a><a id="验证函数"></a><a id="六影响范围"></a><a id="1-common-模块"></a><a id="2-meta-模块-元数据扫描"></a><a id="3-manager-模块-向量化和检索"></a><a id="4-meilisearch-索引"></a><a id="七迁移检查清单"></a><a id="八meta-查询定位规则"></a><a id="九数据库表字段对照"></a><a id="十指纹计算示例汇总"></a><a id="对象存储"></a><a id="数据库表"></a><a id="十一常见问题-faq"></a>
