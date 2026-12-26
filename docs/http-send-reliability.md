# HTTP 发送可靠性（二开）

使用现有 Bridge App Token，鉴权头为 `Authorization: Bearer <APP_TOKEN>`。
持久化任务与幂等键覆盖 App/Bot HTTP 发送入口。所有由Manager启动的iLink Provider共用收件人/上下文和媒体大小策略；MCP及App WebSocket复用HTTP发送校验，通道HTTP/WS和管理台使用同一收件人策略。其他入口尚未接入持久化队列和幂等键。

## 同步发送与幂等

原 `POST /bot/v1/message/send` 及 `/bot/v1/messages/send` 保留。未带幂等键时，调用方式不变。
需要安全重试时，每条业务通知生成一个稳定且唯一的 `Idempotency-Key`，重试始终沿用该值：

```sh
curl http://localhost:19800/bot/v1/message/send \
  -H "Authorization: Bearer $APP_TOKEN" \
  -H 'Idempotency-Key: order-123-paid' \
  -H 'Content-Type: application/json' \
  -d '{"content":"订单 123 已支付"}'
```

- 幂等键按安装隔离，最长128字节，仅允许无空格的可打印ASCII字符。
- 同一安装、同一key、相同发送参数复用原任务和结果，不重复调用微信；参数改变返回409。
- 省略 `type` 等同于 `text`；JSON空白与属性顺序不影响匹配；`trace_id` 不参与幂等匹配。
- 已完成结果的重复请求保持原HTTP状态码，增加 `Idempotency-Replayed: true`。进行中的任务返回202及 `job_id`。
- 幂等结果至少保留7天；清理后再次使用旧key会被视为新通知。新通知使用新key。
- 明确失败的任务也保留结果；确认需要重新发送时，另建新key。结果未知时先核对微信记录。
- 请求持久化后，即使调用方断开连接，服务仍尝试完成本次同步发送并保存回执。
- 带幂等键的同步请求遇到共享发送配额不足时返回202，任务保留在queued中等待；这时不要换key重复提交。

## 排队发送

`POST /bot/v1/message/jobs` 使用与同步接口相同的请求体。支持现有文本和媒体参数；建议始终提供幂等键。

```sh
curl http://localhost:19800/bot/v1/message/jobs \
  -H "Authorization: Bearer $APP_TOKEN" \
  -H 'Idempotency-Key: report-20261106' \
  -H 'Content-Type: application/json' \
  -d '{"content":"日报生成完毕"}'
```

新任务返回202，例如：

```json
{"ok":true,"job_id":"sj_example","status":"queued"}
```

查询任务：

```sh
curl http://localhost:19800/bot/v1/message/jobs/sj_example \
  -H "Authorization: Bearer $APP_TOKEN"
```

查询接口返回200，包含 `status`、`attempts`、原发送 `http_status` 及 `result`。
其他安装无法查询此任务。执行前重新读取安装的启用状态和 `message:write` 权限。

| 状态 | 含义 |
| --- | --- |
| queued | 已落库，等待执行或等待安全的准备阶段重试 |
| preparing | 正在校验连接、获取收件人上下文、准备媒体 |
| sending | 已记录发送意图，即将或正在调用微信 |
| accepted | 微信接口接受；不表示客户端已读或已送达 |
| failed | 明确拒绝、非法请求、权限撤销或等待超时 |
| unknown | 超时、崩溃等导致实际发送结果无法确认；停止自动重试 |

任务最多等待24小时。离线、上下文缺失、限流等准备失败在10秒后再检查；其他准备阶段服务错误最多尝试5次。
媒体URL在执行时下载，base64媒体随任务落库；完成后清除任务正文，原消息历史按现有逻辑保存。
省略 `to` 时，在提交时固定扫码账号为收件人；重新绑定机器人不会把旧任务转发给新账号。
重绑清空上下文后，仍需对应收件人重新发消息，才能按现有24小时策略发送。

## 恢复和资源边界

- SQLite 和 PostgreSQL 增加 `send_jobs` 表，不改写现有账号、机器人及消息表。
- 每个机器人至多100个未完成任务，总正文不超过64 MiB；超限返回429和 `Retry-After`。
- 一个机器人同时只执行一个持久化任务；每个进程最多执行4个后台任务。
- 所有由Manager启动的iLink Provider在调用微信前，从SQL领取同一机器人共享的配额：每秒补充1次、最多突发5次。使用数据库时钟与事务锁，多个进程及重启共用预算；数据库故障时不放行发送。
- 普通同步发送超额返回429及`Retry-After: 1`；持久化任务在安全的准备阶段等待，不会因此误记为unknown。HTTP/MCP、App WS、通道发送、管理台、App/AI回复及提醒都经过该Provider包装。App WS目前仅发送文本；媒体使用HTTP或MCP入口。
- 执行任务持有2分钟租约，每20秒续约。进程退出后，准备阶段租约失效可重新排队；发送阶段租约失效变为unknown。
- 不自动重试已经调用微信的任务。微信接受后本地崩溃仍无法承诺严格的端到端“恰好一次”，但会保留unknown结果并阻止盲目重复发送。
- 长时间静默发送仍受微信和上游上下文规则约束；队列不提供绕过微信限制或永久保活的能力。

本地开发的内存演示存储不支持持久化任务及幂等键，相关请求返回501。

## 管理台和部署验证

账号详情进入“发送任务”，可筛选状态、分页、查看结果；unknown状态不提供直接重发按钮。页面仅展示持久化任务，普通、不带幂等键的历史同步消息仍在消息记录中。

`GET /api/bots/{id}/send-jobs?status=unknown&limit=25`使用管理台登录会话，校验机器人所有者。支持返回的`next_cursor`继续分页；不会返回任务正文、幂等键散列、指纹或租约持有者。

SQLite/原生PostgreSQL的跨进程配额和备份恢复已实际验证，操作方法及恢复边界见[部署验证](deployment-verification.md)。恢复旧数据库快照会丢失备份之后的回执；必须先隔离备份中的未完成任务再核对微信记录，不能将数据库备份理解为端到端消息去重保证。
