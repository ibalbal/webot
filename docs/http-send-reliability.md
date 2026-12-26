# 通过 HTTP API 发送微信消息

用自己的服务、脚本或定时任务调用 webot，让指定机器人向微信联系人发送通知。每个机器人都可以使用这项内置能力，无需新建技能，也不会在微信访客的菜单中显示。

| 你想做什么 | 使用哪个入口 | 调用方向 |
| --- | --- | --- |
| 构建完成后发一条微信通知 | 技能菜单 → HTTP API 发送消息 | 你的服务 → webot → 微信 |
| 用户在微信中发“查订单”，机器人调用你的查询接口 | 技能菜单 → 新建技能 → HTTP 接口 | 微信 → webot → 你的服务 → 微信 |

## 先给自己的微信发一条消息

1. 在 **账号管理** 扫码绑定机器人，确认它已在线。用扫码微信给这个机器人发一条私聊消息，例如“你好”。webot 发送时会检查这个机器人与该收件人最近 24 小时内的入站会话。
2. 打开 **技能菜单 → HTTP API 发送消息 → 接入指南**，选择机器人，点击 **生成令牌**。立即复制明文令牌并保存到服务端密钥管理工具。每个机器人只有一个有效发送令牌，明文仅显示一次。
3. 在调用方设置 `WEBOT_URL` 和 `WEBOT_TOKEN`。前者是从调用方能访问的 webot 地址，末尾不带斜杠。例如在部署机器本地可用 `http://127.0.0.1:9800`，跨公网请使用 HTTPS。下面的 Bash 示例通过隐藏输入读取令牌，避免把明文写入命令历史。

```bash
export WEBOT_URL='http://127.0.0.1:9800'
read -r -s -p '粘贴机器人发送令牌并回车：' WEBOT_TOKEN
echo
export WEBOT_TOKEN

curl -i "$WEBOT_URL/bot/v1/message/send" \
  -H "Authorization: Bearer $WEBOT_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: first-notice-001' \
  --data '{"content":"webot 接入测试成功"}'
```

收到 HTTP 200 和 `"status":"accepted"`，表示微信接口已接受请求。请在微信中核对实际消息。收到 HTTP 202 时，按下文的 `job_id` 查询进度。**重复运行同一示例会复用原任务**。确定要发送一条新的测试消息时，再把 `first-notice-001` 换成新的业务编号。

**从旧版本迁移**时，请为每个机器人重新生成发送令牌，替换调用方原来的 Bridge App Token。重置或撤销令牌会让旧令牌和用它提交的待发送任务失效，已经发出的请求无法撤回。新令牌不会复用旧令牌的幂等记录，切换前请核对未完成任务，避免重复通知。

## 选择接口和参数

所有请求都使用 `Authorization: Bearer <机器人发送令牌>`。令牌决定使用哪个机器人，调用方无需传机器人 ID。POST 请求使用 `Content-Type: application/json`。

| 方法和路径 | 使用场景 | 返回与查询 |
| --- | --- | --- |
| `POST /bot/v1/message/send` | 希望立即取得结果 | 不带幂等键时直接发送，不进入任务表。带键时先保存任务并尝试发送，可能返回 202 |
| `POST /bot/v1/messages/send` | 兼容已有调用方 | 与上一行相同 |
| `POST /bot/v1/message/jobs` | 需要排队，允许等待机器人上线或收件人恢复会话 | 新任务返回 202、`job_id` 和 `Location` 响应头 |
| `GET /bot/v1/message/jobs/{id}` | 查询已保存的任务 | 使用提交时的令牌。HTTP 200 表示查询成功，实际发送结果看 `status` |

三个 POST 入口共用以下 JSON 字段。

| 字段 | 用法 |
| --- | --- |
| `to` | 可选，省略时发给扫码绑定的微信。指定其他收件人时，从对应机器人 **账号管理 → 最近消息** 的入站消息复制 `sender_id`，不要填昵称、手机号或微信号。对方也必须在会话窗口内与该机器人有过互动 |
| `type` | 默认 `text`。媒体可选 `image`、`video`、`voice`、`file` |
| `content` | 文本消息必填，不能全为空白。媒体请求请省略此字段 |
| `url`、`base64` | 媒体消息二选一。提供 webot 能访问的公网 HTTP(S) 地址，或文件内容的 Base64 编码。排队任务在执行时下载 URL，链接需保持有效 |
| `filename` | 建议提供带正确扩展名的文件名，例如 `report.pdf`。微信根据文件名判断媒体类型。语音使用 WAV 文件，文件名默认 `voice.wav` |
| `trace_id` | 可选，用于关联业务日志。去重请用请求头 `Idempotency-Key` |

例如，给指定访客发文件时，将以下 JSON 中的访客 ID 和下载链接替换为实际值。

```json
{
  "to": "替换为该访客的 sender_id",
  "type": "file",
  "url": "https://files.example.com/report.pdf",
  "filename": "report.pdf",
  "trace_id": "report-001"
}
```

## 排队发送与查询

```bash
curl -i "$WEBOT_URL/bot/v1/message/jobs" \
  -H "Authorization: Bearer $WEBOT_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: report-001-ready' \
  --data '{"content":"你的日报已生成"}'
```

新建任务的响应示例为 `{"ok":true,"job_id":"sj_example","status":"queued"}`。将下方的 `sj_example` 替换为实际的 `job_id`，或使用响应头 `Location` 中的任务路径。

```bash
JOB_ID='sj_example'
curl -i "$WEBOT_URL/bot/v1/message/jobs/$JOB_ID" \
  -H "Authorization: Bearer $WEBOT_TOKEN"
```

查询结果包含 `job_id`、`status`、尝试次数 `attempts`、发送时的 HTTP 状态码 `http_status` 和结果 `result`。后台也可进入 **账号管理 → 选择机器人 → 发送任务** 查看。无幂等键的直接发送只在历史保存成功后出现在最近消息里。

| 任务状态 | 应该怎么处理 |
| --- | --- |
| `queued` | 已入队。检查机器人是否在线、收件人是否需要重新发消息，等待任务继续 |
| `preparing` | 正在检查会话或准备媒体，稍后再查 |
| `sending` | 正在提交给微信，等待结果，避免重复提交 |
| `accepted` | 微信接口已接受。没有送达或已读保证。`history_saved` 仅表示本地消息历史是否保存成功 |
| `failed` | 请求被拒绝、凭证失效或排队超时等。核对错误并修复后，确需重发时使用新业务编号 |
| `unknown` | 发送中断，实际结果无法确认。系统停止自动重试，请先核对微信记录 |

## Python 示例

仅使用 Python 3 标准库，沿用上面的两个环境变量。将示例请求中的幂等键换成业务系统保存的唯一事件编号。遇到超时或网络中断时，沿用同一个编号和消息内容重试。

```python
import json
import os
from urllib.error import HTTPError
from urllib.request import Request, urlopen

base = os.environ["WEBOT_URL"].rstrip("/")
headers = {
    "Authorization": "Bearer " + os.environ["WEBOT_TOKEN"],
    "Content-Type": "application/json",
    "Idempotency-Key": "build-317-finished",
}
body = json.dumps({"content": "构建 317 已完成"}).encode("utf-8")
request = Request(base + "/bot/v1/message/send", data=body, headers=headers)
try:
    with urlopen(request, timeout=30) as response:
        result = json.load(response)
        print(response.status, result.get("status"), result.get("job_id"))
except HTTPError as error:
    print(error.code, error.read().decode("utf-8", errors="replace"))
    raise
```

## 重试、限额与排障

- **一次业务事件用一个幂等键。** `Idempotency-Key` 最长 128 字节，建议使用英文字母、数字和连字符。同一个令牌下，同一键和相同发送参数复用原任务及结果。更改消息或收件人时应使用新键。`trace_id` 不参与去重。任务进入最终状态 7 天后可能被清理，清理后再用旧键可能重复发送。
- **区分等待和重发。** 遇到 202 应查询已有任务。排队任务最多等待 24 小时，在调用微信之前可等待会话恢复、配额释放或安全重试。发送阶段中断后，系统保留 `unknown` 供人工核对。排队不会延长微信会话窗口。
- **保护令牌和消息。** 仅在可信服务端使用令牌，避免放入网页前端、URL、代码仓库或日志。任务正文会暂存于 SQLite，任务结束后清除，消息历史单独保存。发现泄露请立即撤销或重置，并同步更新调用端。

| HTTP 状态 | 排查建议 |
| --- | --- |
| 400 | 检查 JSON、消息类型、文本内容、媒体参数和幂等键 |
| 401 | 检查 Bearer 请求头、机器人令牌和重置记录。不要使用后台登录凭证或旧版 App Token |
| 403 | 检查账号是否已停用、任务执行前令牌是否已失效。请从可信服务端调用，避免浏览器跨域请求 |
| 404 | 查询时检查任务 ID、令牌是否与提交时一致，或结果是否已清理 |
| 409 | 检查同一幂等键是否被用于不同参数。若提示缺少会话，请让该收件人先给对应机器人发一条私聊消息 |
| 413 | 请求体上限 32 MiB。单个媒体下载或解码后上限 20 MiB |
| 429 | 降低发送频率，按 `Retry-After` 提示等待。每个机器人最多保留 100 个未完成任务，任务正文合计最多 64 MiB |
| 502、503 | 查看错误和任务状态，检查机器人连接及媒体下载地址。结果未知时先核对微信记录，避免换键重发 |

## 收消息和定时发送

在 **自动化 → 事件订阅** 设置[公网 HTTPS 回调](webhook-subscriptions.md)，即可在收到私聊时拿到 `data.sender_id`。回复时将它放入 `to`，用经过验签的 `event_id` 作为幂等键。回调签名密钥与发送令牌分开管理。如需自动按时间发送文字，使用[定时任务](schedules.md)，无需给定时任务提供 HTTP 令牌。
