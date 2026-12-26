# Outdoor 业务理解

> 本文是 Outdoor 业务对象、关系、状态和指标口径的基线，不规定 ADDP 模块实现。物理字段是现状证据，源码和历史 MongoDB 快照有时点边界，不能直接提升为通用不变量。

## 1. 范围与事实来源

第一阶段只处理人员、活动、报名、参加、主领队和群组关系。照片与人脸属于后续专题。活动主体事实优先来自 `Outdoors`，人员数组只作索引校验，历史样本数量、Engine ID 和扫描页状态不属于业务定义。

```mermaid
flowchart LR
  Person[Person] -->|主领队/报名/参加| Activity[Outdoor Activity]
  Person -->|加入| Group[Group]
  Activity -.后续专题.-> Photo[Photo/Face]
```

## 2. Person

| 字段 | 语义 |
| --- | --- |
| `Persons._id` | Outdoor 内部人员稳定标识 |
| `Persons._openid` | 外部账号标识，不能替代内部身份 |
| `userInfo.nickName` | 展示名称，不是稳定唯一键 |
| `myOutdoors[]` | 当前主领队活动摘要 |
| `entriedOutdoors[]` | 报名关系摘要 |
| `caredOutdoors[]` | 关注/收藏摘要 |
| `career`、`facecodes` | 人员自填履历和敏感人脸登记，暂不纳入指标 |

人员侧数组是缓存索引，可能有悬空或过期项，不能独立证明当前领队、报名或参加。电话、OpenID、紧急联系人和人脸向量属于隐私字段，模型不能默认输出原值。

## 3. Outdoor Activity

### 3.1 身份与主领队

- `Outdoors._id` 是活动稳定身份和去重键。
- `Outdoors._openid` 是创建账号背景，不是当前主领队。
- 当前主领队优先取非空 `leader.personid`，缺失时取原始 `members[0].personid`。不能先过滤成员再取首位，两者都缺失时保持未知并告警。
- `members[]` 包含报名人员、主领队、领队组和其他状态成员。`addMembers[]` 是手工附加队员，`aaMembers[]` 是费用分摊名单，均不自动等同报名或参加。

### 3.2 标题与状态

`title.date`、`title.place`、`title.during`、`title.loaded`、`title.level`、`title.whole` 分别表达日期、地点、时长、负重、最终强度和展示标题。查询结构化字段使用对应成员，不从 `title.whole` 反解析。

持久状态观察到 `拟定中`、`已发布`、`报名截止`、`已成行`、`已取消`、`已结束`。第一阶段统计统一为：`拟定中` 是草稿，`已取消` 是未成行，其他状态视为成行。进行中、已结束可能是客户端按日期推导的展示状态。

统计有效活动必须满足：非草稿、非取消、`title.date` 可解析，并按执行日排除未来活动。缺日期、`null` 或空字符串的活动不进入数量、分时段或重叠计算。

### 3.3 报名与实际参加

| 成员状态 | 报名 | 实际参加 |
| --- | --- | --- |
| `报名中`、`领队`、`领队组` | 是 | 是 |
| `替补中`、`占坑中` | 是 | 否 |
| `浏览中` | 否 | 否 |

报名和参加是两个指标。事实源为有效活动的 `Outdoors.members[]`，人员数组只作校验。活动 ID 去重，`addMembers[]` 与 `aaMembers[]` 暂不计入。

### 3.4 活动内容

`brief`、`route`、`meets[]`、`traffic`、`limits`、`websites`、`chat/messages` 和 `photos` 只按实际字段读取。`route` 存在 object/array 两种历史形态，不能假设统一 schema。

## 4. Group

群组是沟通关系，不与活动建立必然组织关系。`Groups._id` 是记录标识，`groupOpenid` 是业务引用，`owner` 保存群主快照，`members` 是以 OpenID 为动态键的映射，`rank` 保存排行摘要。`Persons.groups[].openid` 可与 `groupOpenid` 对照，但群成员数不能替代活动报名关系。

## 5. 照片与人脸：后续专题

`Photos` 顶层常见 `_id`、`_openid`、`faces`，与活动创建账号只有部分交集。`Outdoors.photos` 以照片 ID 为动态键，历史路径可能含 `undefined`。人脸向量、阈值、人工确认、隐私和授权需另行定义。第一阶段指标不依赖 Photos，也不建立隐含活动归属。

## 6. 已确认的关系与事实来源

| 关系 | 事实源 | 备注 |
| --- | --- | --- |
| 初始发起活动 | `Outdoors._openid` | 创建账号背景 |
| 当前主领队 | `leader.personid`，缺失时原始 `members[0].personid` | 主体事实 |
| 报名 | `Outdoors.members[]` | 人员数组仅校验 |
| 实际参加 | `members[].entryInfo.status` | 只计报名中/领队/领队组 |
| 关注、领队摘要、群组 | `Persons` 与 `Groups` | 缓存或关系索引 |

## 7. 已确认的指标口径

### 7.1 当前负责活动数

在有效活动中按当前主领队统计去重活动 ID。初始发起人只取 `Outdoors._openid`，不从当前成员首位回推。

### 7.2 报名活动数

有效活动中成员状态为报名中、领队、领队组、替补中或占坑中的活动 ID 去重，不含浏览中。该指标不回答实际参加。

### 7.3 成员参加关系与已落地参加次数

有效活动中成员状态为报名中、领队或领队组的活动 ID，和当前主领队活动集合取去重并集。结果按 `title.date` 支持分时段，空集合为 0。

### 7.4 当前负责或参加的不同活动数

```text
|当前负责活动集合 ∪ 实际参加活动集合|
```

### 7.5 两人的定向活动重叠率

设 A、B 为两人的有效参加集合，C=A∩B，则 A 视角为 `|C|/|A|`，B 视角为 `|C|/|B|`。任一分母为空时对应结果为 0。活动集合必须按活动 ID 去重。

## 8. 源码依据与时点边界

源码证据来自 2026-08-24 的 EntryOutdoor master 和 2019 年导出，生产 MongoDB 为另一时点。已确认转让会调整主领队和人员索引，强制退坑或活动删除可能留下悬空摘要，取消不等于删除，旧“报名截止”不由当前代码主动写入。正式实现见[Outdoor 数据治理与指标实现规范](../spec/Outdoor数据治理与指标实现规范.md)，未决问题见[后续事项](../plan/Outdoor业务数据治理推进方案.md#尚未闭合的业务问题)。
