import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, Copy, KeyRound, Send } from "lucide-react";
import { api, botDisplayName, type Bot, type SendTokenInfo } from "@/lib/api";
import { copyText } from "@/lib/copy-text";
import { useToast } from "@/hooks/use-toast";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

function CopyButton({ value, label }: { value: string; label: string }) {
  const { toast } = useToast();
  return (
    <Button
      size="sm"
      variant="outline"
      onClick={async () => {
        const ok = await copyText(value);
        toast(
          ok
            ? { title: "已复制" }
            : { title: "复制失败，请手动选中并复制", variant: "destructive" },
        );
      }}
    >
      <Copy className="size-3.5" />
      {label}
    </Button>
  );
}

function SendTokenPanel({ botId }: { botId: string }) {
  const [info, setInfo] = useState<SendTokenInfo>();
  const [secret, setSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [refresh, setRefresh] = useState(0);
  const { confirm, ConfirmDialog } = useConfirm();

  useEffect(() => {
    const controller = new AbortController();
    setError("");
    api
      .sendTokenInfo(botId, controller.signal)
      .then(setInfo)
      .catch(() => {
        if (!controller.signal.aborted) setError("无法读取令牌状态，请重试。");
      });
    return () => controller.abort();
  }, [botId, refresh]);

  async function changeToken(action: "create" | "rotate" | "revoke") {
    const label = action === "revoke" ? "撤销令牌" : "重置令牌";
    if (
      action !== "create" &&
      !(await confirm({
        title: label,
        description: "旧令牌会立即失效，使用它的排队任务将被取消。已发出的请求无法撤回。",
        variant: "destructive",
        confirmText: label,
      }))
    )
      return;
    setError("");
    setBusy(true);
    try {
      if (action === "revoke") {
        await api.revokeSendToken(botId);
        setSecret("");
        setInfo({ enabled: false });
      } else {
        const { token, ...metadata } = await api.issueSendToken(botId, action === "rotate");
        setSecret(token);
        setInfo(metadata);
      }
    } catch (e) {
      setSecret("");
      setInfo(undefined);
      setError(e instanceof Error ? e.message : "操作失败，请刷新令牌状态。");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-2">
      {ConfirmDialog}
      {error ? (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-destructive">
          {error}
          <Button size="sm" variant="outline" onClick={() => setRefresh((x) => x + 1)}>
            刷新状态
          </Button>
        </div>
      ) : !info ? (
        <p role="status" className="text-muted-foreground">
          正在读取令牌状态…
        </p>
      ) : info.enabled ? (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <span className="mr-auto font-mono">••••••{info.suffix}</span>
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => changeToken("rotate")}
            >
              重置令牌
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="text-destructive"
              disabled={busy}
              onClick={() => changeToken("revoke")}
            >
              撤销令牌
            </Button>
          </div>
          {secret && (
            <div
              role="status"
              className="space-y-2 rounded-lg border border-primary/30 bg-primary/5 p-3"
            >
              <p className="font-medium">完整令牌仅显示一次，请在切换账号或关闭窗口前保存。</p>
              <code className="block select-all break-all">{secret}</code>
              <div className="flex items-center gap-2">
                <CopyButton value={secret} label="复制令牌" />
                <Button variant="ghost" size="sm" onClick={() => setSecret("")}>
                  已保存，隐藏
                </Button>
              </div>
            </div>
          )}
        </>
      ) : (
        <Button size="sm" disabled={busy} onClick={() => changeToken("create")}>
          <KeyRound className="size-4" />
          生成令牌
        </Button>
      )}
    </div>
  );
}

function SendExamples() {
  const base = window.location.origin + "/bot/v1/message";
  const post = (path: string, key: string) =>
    [
      `curl -i '${base}/${path}'`,
      '  -H "Authorization: Bearer $WEBOT_TOKEN"',
      "  -H 'Content-Type: application/json'",
      `  -H 'Idempotency-Key: ${key}'`,
      `  --data '{"content":"webot 接入测试成功"}'`,
    ].join(" \\\n");
  const examples = [
    { name: "直接发送", code: post("send", "first-notice-001") },
    { name: "排队发送", code: post("jobs", "queued-notice-001") },
    {
      name: "查询任务",
      code: `JOB_ID='替换为返回的 job_id'
curl -i "${base}/jobs/$JOB_ID" \\
  -H "Authorization: Bearer $WEBOT_TOKEN"`,
    },
  ];

  return (
    <section className="min-w-0 space-y-2">
      <h3 className="font-semibold">2. 在服务端调用接口</h3>
      <p className="text-muted-foreground">
        先在 Bash 或 Zsh 里运行 <code className="text-foreground">read -rs WEBOT_TOKEN</code>
        ，粘贴令牌并回车，再运行下面的示例。公网请使用 HTTPS。
      </p>
      <Tabs defaultValue={examples[0].name} className="min-w-0">
        <TabsList className="h-auto flex-wrap">
          {examples.map(({ name }) => (
            <TabsTrigger value={name} key={name} className="px-2.5">
              {name}
            </TabsTrigger>
          ))}
        </TabsList>
        {examples.map(({ name, code }) => (
          <TabsContent value={name} key={name} className="space-y-2">
            <pre className="whitespace-pre-wrap break-all rounded-lg bg-muted px-3 py-3 font-mono text-[13px] leading-5">
              <code>{code}</code>
            </pre>
            <div className="flex justify-end">
              <CopyButton label="复制示例" value={code} />
            </div>
          </TabsContent>
        ))}
      </Tabs>
      <p className="text-muted-foreground">
        默认发给扫码微信。发给其他人时，在 JSON 中增加 <code>{'"to":"访客 ID"'}</code>
        ，从账号的「最近消息」复制对方的 sender_id。
      </p>
      <p className="text-muted-foreground">
        同一通知重试时保留幂等键。发送新通知请更换 <code>Idempotency-Key</code>，否则会复用原结果。
      </p>
    </section>
  );
}

export function HttpSendSkill({ bots, defaultBotId }: { bots: Bot[]; defaultBotId: string }) {
  const [open, setOpen] = useState(false);
  const [selected, setSelected] = useState("");
  const bot = bots.find((b) => b.id === selected);
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-xl border border-border/60 bg-card/80 p-4 sm:p-5">
      <div className="flex min-w-0 flex-1 items-start gap-3 basis-64">
        <span className="rounded-lg bg-primary/10 p-2 text-primary">
          <Send className="size-5" />
        </span>
        <div className="space-y-1">
          <div className="flex flex-wrap items-baseline gap-x-2">
            <h3 className="font-semibold">HTTP API 发送消息</h3>
            <span className="text-[13px] text-muted-foreground">内置 · 仅号主</span>
          </div>
          <p className="text-sm leading-6 text-muted-foreground">
            通过脚本或业务系统发送微信通知，不消耗访客额度。
          </p>
        </div>
      </div>
      <Button
        size="sm"
        variant="outline"
        onClick={() => {
          setSelected(bots.some((b) => b.id === defaultBotId) ? defaultBotId : bots[0]?.id || "");
          setOpen(true);
        }}
      >
        接入指南 <ArrowRight className="size-4" />
      </Button>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] max-w-2xl grid-cols-1 gap-5 overflow-y-auto rounded-xl p-4 text-sm leading-6 sm:p-6">
          <DialogHeader className="pr-6 text-left">
            <DialogTitle>HTTP API 发送消息</DialogTitle>
            <DialogDescription>
              外部服务调用 webot 发送微信通知。每个机器人都有独立的发送令牌。
            </DialogDescription>
          </DialogHeader>
          <section className="min-w-0 space-y-3">
            <h3 className="font-semibold">1. 选择机器人并获取令牌</h3>
            {bots.length ? (
              <>
                <select
                  aria-label="发送机器人"
                  className="h-9 w-full rounded-md border bg-background px-2"
                  value={selected}
                  onChange={(event) => setSelected(event.target.value)}
                >
                  {!bot && <option value="">请选择机器人</option>}
                  {bots.map((b) => (
                    <option key={b.id} value={b.id}>
                      {botDisplayName(b)} · {b.status === "connected" ? "在线" : "未连接"}
                    </option>
                  ))}
                </select>
                {bot && open && <SendTokenPanel key={bot.id} botId={bot.id} />}
                <p className="text-muted-foreground">
                  令牌仅供服务端使用。发送前，请让收件人在最近 24
                  小时内给这个机器人发一条微信私聊消息。
                </p>
              </>
            ) : (
              <Link
                className="inline-flex items-center gap-1 text-primary underline"
                to="/dashboard/accounts"
              >
                先去账号管理扫码绑定机器人 <ArrowRight className="size-4" />
              </Link>
            )}
          </section>
          <SendExamples />
          <section className="space-y-2 border-t pt-4">
            <h3 className="font-semibold">3. 核对发送结果</h3>
            <p>
              <code>200 accepted</code> 表示微信接口已接受，请在微信确认是否收到。<code>202</code>{" "}
              表示任务尚未完成，用 <code>job_id</code> 查询。
            </p>
            <p className="text-muted-foreground">
              401 请检查令牌。409
              请检查会话时间和幂等键。任务明确失败后，修复问题并用新键重新提交。遇到{" "}
              <code>unknown</code> 请先核对微信记录，避免重复发送。
            </p>
            {bot && (
              <Link
                to={`/dashboard/accounts/${bot.id}/send-jobs`}
                className="inline-flex items-center gap-1 font-medium text-primary hover:underline"
              >
                查看发送任务 <ArrowRight className="size-4" />
              </Link>
            )}
            {bot && (
              <div className="flex flex-wrap gap-x-4 gap-y-1 text-primary">
                <Link to={`/dashboard/automation?bot=${bot.id}&tab=webhooks`}>接收消息与事件 →</Link>
                <Link to={`/dashboard/automation?bot=${bot.id}&tab=schedules`}>配置定时通知 →</Link>
              </div>
            )}
          </section>
        </DialogContent>
      </Dialog>
    </div>
  );
}
