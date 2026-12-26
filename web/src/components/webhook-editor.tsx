import { useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Copy, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";
import { botDisplayName, type Bot } from "@/lib/api";
import {
  automationApi,
  eventLabels,
  dateLabel,
  type EventName,
  type Webhook,
} from "@/lib/automation";
import { copyText } from "@/lib/copy-text";

const dialogStyle =
  "max-h-[90dvh] w-[calc(100%-2rem)] grid-cols-1 overflow-y-auto rounded-xl sm:max-w-xl";
const statuses = {
  pending: "待投递",
  sending: "投递中",
  delivered: "已送达",
  failed: "投递失败",
  cancelled: "已取消",
};

export function WebhookEditor({
  bot,
  onSaved,
  onClose,
}: {
  bot: Bot;
  onSaved: () => void;
  onClose: () => void;
}) {
  const [url, setUrl] = useState("");
  const [events, setEvents] = useState<EventName[]>(["message.received"]);
  const [secret, setSecret] = useState("");
  const [copyStatus, setCopyStatus] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (busy || !events.length) return;
    setBusy(true);
    setError("");
    try {
      const result = await automationApi.createWebhook(bot.id, url.trim(), events);
      setSecret(result.secret);
      setUrl("");
      onSaved();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy && !secret) onClose();
      }}
    >
      <DialogContent className={dialogStyle + (secret ? " [&>button]:hidden" : "")}>
        <DialogHeader>
          <DialogTitle>{secret ? "订阅已启用" : "新建事件订阅"}</DialogTitle>
          <DialogDescription className="break-words">
            {secret
              ? "签名密钥仅显示这一次，请立即保存到接收服务的密钥配置中。丢失后需重建订阅。"
              : "为 " + botDisplayName(bot) + " 配置回调地址。保存后即开始投递所选事件。"}
          </DialogDescription>
        </DialogHeader>
        {secret ? (
          <div className="space-y-4">
            <code className="block select-all break-all rounded-lg bg-muted p-3">{secret}</code>
            <p className="text-sm text-muted-foreground">
              接收端用这段原始字符串校验 X-Webot-Signature。调用发送接口时请使用单独的发送令牌。
            </p>
            {copyStatus && (
              <p role="status" className="text-sm">
                {copyStatus}
              </p>
            )}
            <DialogFooter className="gap-2">
              <Button
                type="button"
                variant="outline"
                onClick={async () =>
                  setCopyStatus((await copyText(secret)) ? "密钥已复制" : "复制失败，请手动复制")
                }
              >
                <Copy />
                复制密钥
              </Button>
              <Button type="button" onClick={onClose}>
                我已保存密钥
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <form className="min-w-0 space-y-3 sm:space-y-5" onSubmit={save}>
            <label className="grid gap-2 text-sm font-medium">
              公网 HTTPS 回调地址
              <Input
                required
                type="url"
                maxLength={2048}
                autoComplete="off"
                placeholder="https://example.com/webot/events"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
              />
            </label>
            <fieldset>
              <legend className="mb-2 text-sm font-medium">订阅事件</legend>
              <div className="grid gap-2 sm:grid-cols-2">
                {(Object.keys(eventLabels) as EventName[]).map((event) => (
                  <label
                    key={event}
                    className="flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-1.5 text-sm sm:items-start sm:gap-3 sm:py-3 has-checked:border-primary/50 has-checked:bg-primary/5"
                  >
                    <input
                      type="checkbox"
                      className="accent-primary sm:mt-1"
                      checked={events.includes(event)}
                      onChange={(e) =>
                        setEvents(
                          e.target.checked ? [...events, event] : events.filter((v) => v !== event),
                        )
                      }
                    />
                    <span className="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-1 sm:block">
                      {eventLabels[event]}
                      <code className="block text-xs text-muted-foreground">{event}</code>
                    </span>
                  </label>
                ))}
              </div>
            </fieldset>
            <p className="text-sm leading-6 text-muted-foreground">
              请使用你信任的服务。
              {events.includes("message.received") && "私聊事件会传送访客 ID、消息文字和附件信息。"}
              停用订阅会取消待投递事件。
            </p>
            {error && (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
            <DialogFooter className="gap-2">
              <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
                取消
              </Button>
              <Button disabled={!events.length || busy} type="submit">
                {busy ? "创建中…" : "创建并启用"}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

export function DeliveryLog({ hook, onClose }: { hook: Webhook; onClose: () => void }) {
  const {
    data: items = [],
    isError,
    isPending,
    isFetching,
    refetch,
  } = useQuery({
    queryKey: ["automation", hook.bot_id, "webhooks", hook.id, "deliveries"],
    queryFn: () => automationApi.deliveries(hook.bot_id, hook.id),
    refetchInterval: 10000,
    staleTime: 0,
  });
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className={dialogStyle}>
        <DialogHeader>
          <DialogTitle>投递记录</DialogTitle>
          <DialogDescription className="break-all">
            {hook.url} · 最多显示最近 50 条。时间以浏览器时区为准。
          </DialogDescription>
        </DialogHeader>
        <Button
          className="justify-self-start"
          size="sm"
          variant="outline"
          onClick={() => refetch()}
          disabled={isFetching}
        >
          <RefreshCw className={isFetching ? "animate-spin" : ""} />
          刷新记录
        </Button>
        {isPending ? (
          <p role="status">加载中…</p>
        ) : isError ? (
          <p role="alert">记录加载失败，请刷新重试。</p>
        ) : !items.length ? (
          <p className="py-6 text-center text-sm text-muted-foreground">还没有投递记录</p>
        ) : (
          <ul className="divide-y text-sm">
            {items.map((d) => (
              <li key={d.id} className="space-y-1 py-3">
                <div className="flex flex-wrap justify-between gap-1 font-medium">
                  <span>{eventLabels[d.event]}</span>
                  <span className={d.status === "failed" ? "text-destructive" : ""}>
                    {statuses[d.status]}
                  </span>
                </div>
                <p className="break-all font-mono text-xs text-muted-foreground">{d.event_id}</p>
                <p>
                  {dateLabel(d.created_at)} · 尝试 {d.attempts} 次{" "}
                  {d.http_status
                    ? "· HTTP " + d.http_status
                    : d.attempts && d.status !== "sending"
                      ? "· 无 HTTP 响应"
                      : ""}
                </p>
                {d.next_attempt_at > 0 && d.attempts > 0 && (
                  <p>下次重试　{dateLabel(d.next_attempt_at)}</p>
                )}
              </li>
            ))}
          </ul>
        )}
      </DialogContent>
    </Dialog>
  );
}

export function WebhookGuide() {
  return (
    <details className="min-w-0 rounded-xl border bg-card p-4 text-sm">
      <summary className="cursor-pointer font-medium">接入指南 · 接收私聊消息并回复</summary>
      <div className="mt-4 min-w-0 space-y-3 leading-6 text-muted-foreground">
        <p>
          1. 在你的服务上开放一个公网 HTTPS POST
          接口。新建订阅，勾选「收到私聊消息」，保存签名密钥。以下是请求体示例。
        </p>
        <pre className="overflow-auto rounded-lg bg-muted p-3 text-xs text-foreground">
          {JSON.stringify(
            {
              event_id: "message.123",
              event: "message.received",
              bot_id: "bot-id",
              created_at: 1798200000,
              data: {
                message_id: "123",
                sender_id: "alice",
                items: [{ type: "text", text: "你好" }],
              },
            },
            null,
            2,
          )}
        </pre>
        <p className="break-words">
          2. 读取 X-Webot-Timestamp 的 Unix 秒数并检查时差。用密钥对「时间戳 + 英文句点 +
          原始请求体」做 HMAC-SHA256，给小写十六进制结果加上 sha256= 前缀，使用恒定时间比较校验
          X-Webot-Signature。验签前请保留原始字节。
        </p>
        <p>
          3. 用 event_id 去重，可靠保存后在 8 秒内返回 2xx。网络错误、408、429 和 5xx
          最多重试两次。请勿依赖事件到达顺序。
        </p>
        <p>
          4. 如需回复，在
          <Link className="font-medium text-primary underline" to="/dashboard/skills">
            技能菜单
          </Link>
          中获取该机器人的 HTTP 发送令牌。将 data.sender_id 填入发送接口的 to 字段，用 event_id
          作为幂等键。回调响应体不会发送给微信。
        </p>
      </div>
    </details>
  );
}
