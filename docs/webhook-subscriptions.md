# 通过 HTTP 接收微信消息和机器人事件

## 接通第一条消息

1. 准备一个公网 HTTPS POST 接口，例如 `https://example.com/webot/events`。请使用自己控制的地址，确保 webot 可以连通，公网证书有效，且接口不依赖重定向。
2. 进入 **自动化 → 事件订阅**，选择机器人，点击 **新建订阅**。勾选「收到私聊消息」，填入地址，点击 **创建并启用**。
3. 立即将一次性显示的签名密钥存入接收端的 `WEBOT_WEBHOOK_SECRET`。密钥丢失时需要重新创建订阅。请给不同订阅分别配置接收路径和密钥，避免混用。
4. 用微信私聊该机器人，发送一条普通文字。打开 **投递记录**，对照接收服务的事件 ID 和 HTTP 状态。创建订阅前的历史消息不会补发。

订阅与现有技能路由并行。若外部服务负责回复，请检查当前机器人的技能和兜底回复设置，避免同一条消息得到两次回复。

## 推送格式

每个请求都使用 `Content-Type: application/json`。下方是便于阅读的示例，验签必须使用实际收到的原始字节。

```json
{
  "event_id": "message.123",
  "event": "message.received",
  "bot_id": "bot-id",
  "created_at": 1798200000,
  "data": {
    "message_id": "123",
    "sender_id": "alice",
    "items": [
      {"type": "text", "text": "你好"},
      {"type": "file", "file_name": "说明.pdf", "file_size": 3210}
    ]
  }
}
```

| 事件 | 触发条件 | data 字段 |
| --- | --- | --- |
| `message.received` | 新入库的私聊消息 | `message_id`、`sender_id`、`items` |
| `customer.created` | 创建访客记录 | `customer_id`、`sender_id` |
| `bot.offline` | 从正常状态进入断开、会话过期或错误状态 | `status` |
| `send.accepted` | 微信接口接受了持久化发送任务 | `job_id`、`status`、`http_status`、`attempts` |
| `send.failed` | 持久化发送任务明确失败 | 同上 |
| `send.unknown` | 持久化任务的发送结果无法确定 | 同上，请先核对微信记录 |

`message_id` 是 webot 消息记录的字符串 ID。消息项支持 text、image、file、voice 和 video，仅传可用的文字、文件名和字节数。群聊、已进入电脑控制模式的对话、以 `/webot`、`@ai`、`/redeem`、`redeem`、`兑换`、`卡密` 开头的指令会跳过。原始协议包、引用项、会话令牌、下载地址和媒体密钥不参与投递。**普通消息中手动输入的隐私内容仍会随正文发送**，请按需勾选。

仅持久化任务产生 `send.*` 事件。无幂等键的直接发送不会生成此类回调。微信接口接受请求不代表收件人已收到或已读。

## 验签、去重和回执

- `X-Webot-Event-Id` 对应正文的 `event_id`，重试保持不变。使用验签后的正文 ID 去重。
- `X-Webot-Timestamp` 是本次请求的 Unix 秒数。重试会重新签名，请检查这个请求时间，正文的 `created_at` 表示事件入队时间。
- `X-Webot-Signature` 为 `sha256=` 加小写十六进制 HMAC-SHA256。密钥直接使用界面给出的字符串编码为 UTF-8，无需 Base64 解码。签名内容按顺序拼接时间戳字符串、一个英文句点和原始请求体。不要先解析再序列化。

下面的 Python 函数可以接入已有 POST 路由。传入框架提供的大小写不敏感请求头和原始字节，将返回值作为 HTTP 状态码。示例使用 SQLite 保存已验证的事件，按机器人和事件 ID 去重。请把数据库放在受限目录，后台消费后及时清理正文，保留去重记录至少 24 小时。

```python
import hashlib
import hmac
import json
import os
import sqlite3
import time
from contextlib import closing

def receive(headers, raw_body: bytes) -> int:
    stamp = headers.get("X-Webot-Timestamp", "")
    if not (stamp.isascii() and stamp.isdigit() and len(stamp) <= 12):
        return 401
    if abs(time.time() - int(stamp)) > 300:
        return 401
    secret = os.environ["WEBOT_WEBHOOK_SECRET"].encode("utf-8")
    mac = hmac.new(secret, stamp.encode("ascii") + b"." + raw_body, hashlib.sha256)
    expected = b"sha256=" + mac.hexdigest().encode("ascii")
    provided = headers.get("X-Webot-Signature", "").encode("utf-8")
    if not hmac.compare_digest(provided, expected):
        return 401
    event = json.loads(raw_body)
    if event["event_id"] != headers.get("X-Webot-Event-Id"):
        return 400
    if event["bot_id"] != os.environ["WEBOT_BOT_ID"]:
        return 403
    try:
        with closing(sqlite3.connect("inbox.sqlite", timeout=2)) as db, db:
            db.execute("""CREATE TABLE IF NOT EXISTS inbox(
                bot_id TEXT, event_id TEXT, body BLOB,
                PRIMARY KEY(bot_id, event_id))""")
            db.execute("""INSERT INTO inbox VALUES (?, ?, ?)
                ON CONFLICT(bot_id, event_id) DO NOTHING""",
                (event["bot_id"], event["event_id"], raw_body))
    except sqlite3.Error:
        return 503
    return 204
```

接收端设置 `WEBOT_BOT_ID` 为所选机器人的 ID，可从该机器人详情页地址中取得。可靠保存后请在 8 秒内返回 2xx，重复事件也返回 2xx。网络错误、408、429 或 5xx 通常在 10 秒、60 秒后分别重试一次，总计最多 3 次。其他非 2xx 响应标记为失败。请求可能重复或乱序，排队超过 24 小时会过期。投递结束后 webot 清除该投递的正文，终态元数据保留约 7 天，列表最多显示最近 50 条。原始微信消息有独立的历史记录。

## 如何回复

回调响应体会被忽略。后台处理已验证的 `message.received` 时，用同一机器人的[发送令牌](http-send-reliability.md)调用发送接口。下面的示例针对上面的示例事件，实际接入时从已验证事件读取 `event_id` 和 `data.sender_id`，使用 JSON 编码器构造请求体。

```bash
curl -i "$WEBOT_URL/bot/v1/message/send" \
  -H "Authorization: Bearer $WEBOT_TOKEN" \
  -H "Idempotency-Key: message.123" \
  -H "Content-Type: application/json" \
  --data '{"to":"alice","content":"已收到你的消息"}'
```

## 订阅管理接口

使用机器人所有者的登录会话。每个机器人最多配置 10 个订阅，停用项计入总数。地址只展示协议和主机，密钥仅在创建响应中返回。更换 URL 或事件集合需要重建订阅。

| 方法和路径 | 作用 |
| --- | --- |
| `GET /api/bots/{id}/webhooks` | 列出订阅 |
| `POST /api/bots/{id}/webhooks` | 例如提交 `{"url":"https://example.com/webot/events","events":["message.received","send.failed"]}` |
| `PUT /api/bots/{id}/webhooks/{hookID}` | 提交 `{"enabled":false}` 停用，或 `{"enabled":true}` 恢复 |
| `DELETE /api/bots/{id}/webhooks/{hookID}` | 删除订阅及投递记录 |
| `GET /api/bots/{id}/webhooks/{hookID}/deliveries` | 查看事件 ID、状态、尝试次数、响应码和下次重试时间 |

停用会取消待投递任务，恢复后只接收新事件。已经发出的请求无法撤回。HTTP 状态码为 0 表示尚未取得 HTTP 响应。
