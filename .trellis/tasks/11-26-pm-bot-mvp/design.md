# 技术设计

## 设计原则

- 单体 Go 服务、单实例部署、SQLite 存储；不引入消息队列、缓存、微服务。
- 平台能力收敛到一个 `Messenger` 端口，企业微信是唯一实现；后续钉钉/飞书新增适配器即可。
- 所有定时行为由进程内调度驱动，通知统一走数据库任务表，保证「至少一次」并可重试。
- 时区固定 `Asia/Shanghai`，所有截止与提醒按自然日计算。

## 分层

```
cmd/bot                 启动、配置加载、调度注册
internal/wecom          回调验签解密、消息解析、卡片构造、发送 API 客户端
internal/app            用例：项目创建、节点配置、提交、验收、查询
internal/domain         项目/节点实体、状态机、逾期判定
internal/store          SQLite 仓储与迁移
internal/scheduler      定时扫描：每日汇总、截止预警、逾期提醒
internal/notify         通知任务生成、发送、重试
```

依赖方向：`cmd → app → domain`，`app → store / notify / wecom(端口实现)`。`domain` 不依赖基础设施。

## 数据模型

### project

| 字段 | 说明 |
| --- | --- |
| id | 主键 |
| name | 项目名 |
| template_key | 内置模板标识 |
| chat_id | 项目群会话 id |
| owner_userid | 项目负责人（创建者） |
| status | `active` / `archived` |
| created_at | 创建时间 |

### node

| 字段 | 说明 |
| --- | --- |
| id | 主键 |
| project_id | 所属项目 |
| seq | 顺序 |
| name | 节点名 |
| deliverable_hint | 交付内容说明 |
| owner_userid | 负责人 |
| due_at | 截止时间 |
| status | `pending` / `submitted` / `approved` |
| submission_text | 提交的链接或文字 |
| reject_reason | 最近一次驳回原因 |
| reviewed_by | 验收人 |
| reviewed_at | 验收时间 |
| updated_at | 更新时间 |

### wizard_session

记录向导进度：`chat_id`、`userid`、`step`、`draft_json`、`expires_at`。同一用户同一会话只保留一个进行中的向导。

### inbound_event

`msg_id` 唯一索引，用于回调去重；保留 7 天。

### notification_job

`id`、`kind`（`digest` / `due_soon` / `overdue` / `review_request` / `result`）、`project_id`、`node_id`、`biz_date`、`payload_json`、`status`（`pending` / `sent` / `failed`）、`retry_count`、`next_retry_at`、`created_at`。
唯一约束 `(kind, node_id, biz_date)` 防止同日重复提醒。

### audit_log

记录创建项目、修改节点、提交、验收等关键动作：`actor_userid`、`action`、`target`、`detail_json`、`created_at`。

## 状态机与逾期判定

节点状态：

```
pending ──提交──> submitted ──通过──> approved
   ^                   │
   └──────驳回──────────┘
```

- 逾期：`due_at < now` 且 `status != approved`。驳回后回到 `pending`，继续按原截止时间判逾期。
- 项目进度：已完成节点数 / 总节点数，附逾期节点列表。

## 企微接入

### 入站

1. 接收 HTTP 回调（XML），按 `token + encoding_aes_key` 验签并解密。
2. 解析 `MsgType`：文本指令 / 卡片按钮事件 / 进入会话事件。
3. 以 `msg_id` 做幂等去重，重复事件直接返回成功。
4. 业务处理完成后，优先使用回调上下文回复；耗时操作通过通知任务表异步发送，避免超时。

### 出站

- 即时回复：使用回调响应的回复通道。
- 主动发送：优先智能机器人主动发送 API；第一阶段验证不可用时切换到群机器人 Webhook。
- `Messenger` 端口方法：`ReplyCard`、`SendCard`、`SendText`、`MentionUser`。
- 发送结果写回 `notification_job`，失败按 1/5/15 分钟退避重试，超过 5 次标记 `failed` 并写审计日志。

### 成员解析

- 项目负责人输入姓名 → 调用通讯录检索；唯一命中直接使用，多命中返回候选卡片。
- 结果按 `(keyword, 日期)` 缓存在进程内，避免重复请求。

## 定时任务

单实例进程内调度，每分钟扫描一次：

| 任务 | 触发条件 | 行为 |
| --- | --- | --- |
| 每日进度 | 每日 10:00（可配置） | 每个 active 项目生成一条 `digest` 通知，逾期节点 @ 负责人 |
| 截止预警 | 截止时间前 1 天 | 生成 `due_soon` 通知，@ 负责人 |
| 逾期催办 | 每工作日 10:00 | 对逾期节点生成 `overdue` 通知，@ 负责人 |

所有任务先写 `notification_job`，由发送器消费；同一 `(kind, node_id, biz_date)` 唯一，重启不会重复发送。

## 配置

环境变量：

- `WECOM_CORP_ID`、`WECOM_ROBOT_TOKEN`、`WECOM_ROBOT_AES_KEY`
- `WECOM_CONTACT_SECRET`（通讯录检索，可选）
- `WECOM_WEBHOOK_URL`（降级推送用，可选）
- `DB_PATH`、`TZ`、`DIGEST_CRON`

缺少必填项时启动即失败并打印缺失项，不静默降级。

## 风险与应对

- 主动推送能力不确定：实现顺序上先做「回调 + 即时回复」，再做主动发送验证；不可用则启用 Webhook 降级，不影响 MVP 行为。
- 卡片事件格式差异：先做真实企业联调，按实际回调字段收敛解析逻辑，并保留原始报文日志（脱敏）。
- 回调超时：所有耗时操作异步化，立即 ACK。
- 单实例约束：部署文档明确禁止多副本，避免定时任务重复触发；若未来扩容需引入分布式锁，不在 MVP 范围。
- 时区与工作日：工作日判断先按周一至周五，法定节假日调休不做特殊处理，后续可扩展。

## 不在本设计内

- 多平台适配实现、文件存储、自定义模板、统计报表。
