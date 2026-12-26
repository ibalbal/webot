import { lazy, Suspense, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import {
  CalendarClock,
  GitBranch,
  Activity,
  Workflow,
  Webhook as HookIcon,
  Trash2,
  RefreshCw,
  Plus,
  Pencil,
  ListOrdered,
} from "lucide-react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { useConfirm } from "@/components/ui/confirm-dialog";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useBots } from "@/hooks/use-bots";
import { useToast } from "@/hooks/use-toast";
import { botDisplayName, type Bot } from "@/lib/api";
import {
  automationApi,
  eventLabels,
  dateLabel,
  frequencies,
  week,
  type Schedule,
  type Webhook,
} from "@/lib/automation";
import { RuleList } from "@/components/rule-list";
import { ScheduleEditor } from "@/components/schedule-editor";
import { DeliveryLog, WebhookEditor, WebhookGuide } from "@/components/webhook-editor";

const Workflows = lazy(() => import("@/components/workflows"));

const statusLabels = {
  queued: "排队中",
  preparing: "准备中",
  sending: "发送中",
  accepted: "微信接口已接受",
  failed: "发送失败",
  unknown: "结果未知，请先核对微信",
  skipped: "已跳过",
};

export function AutomationPage() {
  const { data: bots = [], isPending, isError, refetch } = useBots();
  const [params, setParams] = useSearchParams();
  const selected = params.get("bot");
  const bot = selected ? bots.find((b) => b.id === selected) : bots[0];
  const tab = params.get("tab");
  const kind =
    tab === "webhooks" || tab === "rules" || tab === "workflows" || tab === "debug"
      ? tab
      : "schedules";
  return (
    <div className="min-w-0 space-y-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">自动化</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            编排工作流、配置自动通知，查看每条私聊的处理过程。
          </p>
        </div>
        {bots.length > 0 && (
          <label className="flex min-w-0 items-center gap-3 text-sm">
            <span className="shrink-0">机器人</span>
            <select
              aria-label="机器人"
              className="h-9 min-w-0 max-w-64 rounded-lg border bg-background px-3"
              value={bot?.id ?? ""}
              onChange={(e) => setParams({ tab: kind, bot: e.target.value })}
            >
              {!bot && <option value="">请选择机器人</option>}
              {bots.map((b) => (
                <option key={b.id} value={b.id}>
                  {botDisplayName(b)} · {b.status === "connected" ? "在线" : "未连接"}
                </option>
              ))}
            </select>
          </label>
        )}
      </header>
      <Tabs value={kind} onValueChange={(tab) => setParams(bot ? { tab, bot: bot.id } : { tab })}>
        <TabsList className="max-w-full h-auto flex-wrap justify-start gap-1 [&_svg]:max-[600px]:hidden [&_button]:max-[600px]:px-2">
          <TabsTrigger value="workflows" className="gap-1.5">
            <GitBranch className="size-4" />
            工作流
          </TabsTrigger>
          <TabsTrigger value="debug" className="gap-1.5">
            <Activity className="size-4" />
            消息调试
          </TabsTrigger>
          <TabsTrigger value="schedules" className="gap-1.5">
            <CalendarClock className="size-4" />
            定时任务
          </TabsTrigger>
          <TabsTrigger value="webhooks" className="gap-1.5">
            <HookIcon className="size-4" />
            事件订阅
          </TabsTrigger>
          <TabsTrigger value="rules" className="gap-1.5">
            <Workflow className="size-4" />
            规则编排
          </TabsTrigger>
        </TabsList>
      </Tabs>
      {isPending ? (
        <p role="status">正在加载机器人…</p>
      ) : isError ? (
        <Button variant="outline" onClick={() => refetch()}>
          重新加载机器人
        </Button>
      ) : !bot ? (
        <div className="rounded-xl border border-dashed py-12 text-center text-sm">
          {bots.length ? (
            "该机器人不可用，请重新选择。"
          ) : (
            <Link className="font-medium text-primary underline" to="/dashboard/accounts">
              先去账号管理绑定机器人
            </Link>
          )}
        </div>
      ) : kind === "workflows" || kind === "debug" ? (
        <Suspense fallback={<p role="status">正在加载自动化工具…</p>}>
          <Workflows key={bot.id + kind} bot={bot} debug={kind === "debug"} />
        </Suspense>
      ) : kind === "rules" ? (
        <RuleList key={bot.id} bot={bot} />
      ) : (
        <AutomationList key={bot.id + kind} bot={bot} kind={kind} />
      )}
      {kind === "webhooks" && <WebhookGuide />}
    </div>
  );
}

function AutomationList({ bot, kind }: { bot: Bot; kind: "schedules" | "webhooks" }) {
  const schedule = kind === "schedules";
  const queryKey = ["automation", bot.id, kind];
  const client = useQueryClient();
  const { toast } = useToast();
  const { confirm, ConfirmDialog } = useConfirm();
  const [editing, setEditing] = useState<Schedule | "new" | null>(null);
  const [log, setLog] = useState<Webhook>();
  const [busy, setBusy] = useState(false);
  const {
    data: items = [],
    isPending,
    isError,
    refetch,
    isFetching,
  } = useQuery<(Schedule | Webhook)[]>({
    queryKey,
    queryFn: () => automationApi[kind](bot.id),
    refetchInterval: schedule ? 15000 : false,
    staleTime: 0,
  });
  function refresh() {
    void client.invalidateQueries({ queryKey });
  }
  async function update(item: Schedule | Webhook, action: "toggle" | "delete") {
    const remove = action === "delete";
    if (
      remove &&
      !(await confirm({
        title: schedule ? "删除定时任务？" : "删除事件订阅？",
        description: schedule
          ? "尚未发送的排队任务会被取消，已发出的请求无法撤回。"
          : "此订阅的待投递事件和历史记录会一并删除，无法恢复。",
        confirmText: "删除",
        variant: "destructive",
      }))
    )
      return;
    setBusy(true);
    try {
      if (remove) await automationApi.remove(bot.id, kind, item.id);
      else await automationApi.toggle(bot.id, kind, item.id, !item.enabled);
      refresh();
      toast({ title: remove ? "已删除" : item.enabled ? "已停用" : "已启用" });
    } catch (e) {
      toast({ title: "操作失败", description: (e as Error).message, variant: "destructive" });
    } finally {
      setBusy(false);
    }
  }
  const createLabel = schedule ? "新建定时任务" : "新建订阅";
  return (
    <section className="min-w-0 space-y-4">
      {ConfirmDialog}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-xl text-sm leading-6 text-muted-foreground">
          {schedule
            ? "按任务时区执行。微信发送仍需收件人在最近 24 小时内主动发过消息。超过预定时间 15 分钟的通知将跳过。"
            : "选中事件发生后，webot 会向公网 HTTPS 地址发送带签名的 POST 请求。每个机器人最多创建 10 条订阅。"}
        </p>
        <div className="flex gap-2">
          <Button
            variant="outline"
            size="icon"
            aria-label="刷新列表"
            disabled={isFetching}
            onClick={() => refetch()}
          >
            <RefreshCw className={isFetching ? "animate-spin" : ""} />
          </Button>
          <Button onClick={() => setEditing("new")}>
            <Plus />
            {createLabel}
          </Button>
        </div>
      </div>
      {isPending ? (
        <p role="status">加载中…</p>
      ) : isError ? (
        <p role="alert" className="text-sm text-destructive">
          加载失败，请刷新列表重试。
        </p>
      ) : !items.length ? (
        <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed px-6 py-12 text-center">
          {schedule ? (
            <CalendarClock className="size-7 text-muted-foreground" />
          ) : (
            <HookIcon className="size-7 text-muted-foreground" />
          )}
          <h2 className="font-semibold">{schedule ? "还没有定时任务" : "还没有事件订阅"}</h2>
          <p className="max-w-md text-sm leading-6 text-muted-foreground">
            {schedule
              ? "例如，每周一上午 9 点提醒自己整理周报，或指定日期给联系人发一条通知。"
              : "订阅收到的私聊消息后，你的服务可以读取消息内容并通过 HTTP API 回复。"}
          </p>
        </div>
      ) : (
        <div className="divide-y rounded-xl border bg-card">
          {items.map((item) => (
            <article
              key={item.id}
              className="flex flex-wrap items-start justify-between gap-4 p-4 sm:p-5"
            >
              <div className="min-w-0 flex-1 basis-72 space-y-2 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <h3 className="break-all text-base font-semibold">
                    {"name" in item ? item.name : item.url}
                  </h3>
                  <span
                    className={
                      item.enabled
                        ? "text-emerald-700 dark:text-emerald-400"
                        : "text-muted-foreground"
                    }
                  >
                    {item.enabled
                      ? "已启用"
                      : "frequency" in item && item.frequency === "once" && item.last_run_at
                        ? "已结束"
                        : "已停用"}
                  </span>
                </div>
                {"frequency" in item ? (
                  <>
                    <p className="break-all">
                      {item.frequency === "once"
                        ? item.date
                        : item.frequency === "weekly"
                          ? "每" + week[item.weekday]
                          : frequencies[item.frequency]}{" "}
                      {item.time} · {item.timezone} · {item.to || "扫码微信"}
                    </p>
                    <p className="line-clamp-2 break-words text-muted-foreground">{item.content}</p>
                    {item.enabled && <p>下次执行　{dateLabel(item.next_run_at, item.timezone)}</p>}
                    {item.last_status && (
                      <p className="break-words text-muted-foreground">
                        上次执行　{dateLabel(item.last_run_at, item.timezone)} ·{" "}
                        {statusLabels[item.last_status]} {item.last_error}
                      </p>
                    )}
                    {item.last_job_id && (
                      <p className="break-all text-muted-foreground">任务 ID　{item.last_job_id}</p>
                    )}
                  </>
                ) : (
                  <>
                    <p>{item.events.map((e) => eventLabels[e]).join("、")}</p>
                    <p className="text-muted-foreground">
                      创建于 {dateLabel(item.created_at)} · 订阅 {item.id.slice(0, 8)}
                    </p>
                  </>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Switch
                  disabled={busy}
                  checked={item.enabled}
                  onCheckedChange={() => update(item, "toggle")}
                  aria-label={`切换启用状态 ${"name" in item ? item.name : item.id}`}
                />
                {"frequency" in item ? (
                  <Button variant="outline" size="sm" onClick={() => setEditing(item)}>
                    <Pencil />
                    编辑
                  </Button>
                ) : (
                  <Button variant="outline" size="sm" onClick={() => setLog(item)}>
                    <ListOrdered />
                    投递记录
                  </Button>
                )}
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy}
                  onClick={() => update(item, "delete")}
                >
                  <Trash2 />
                  删除
                </Button>
              </div>
            </article>
          ))}
        </div>
      )}
      {schedule && (
        <Link
          to={`/dashboard/accounts/${bot.id}/send-jobs`}
          className="inline-flex text-sm text-primary hover:underline"
        >
          查看发送任务 →
        </Link>
      )}
      {editing &&
        (schedule ? (
          <ScheduleEditor
            bot={bot}
            initial={editing === "new" ? undefined : editing}
            onClose={() => setEditing(null)}
            onSaved={refresh}
          />
        ) : (
          <WebhookEditor bot={bot} onClose={() => setEditing(null)} onSaved={refresh} />
        ))}
      {log && <DeliveryLog hook={log} onClose={() => setLog(undefined)} />}
    </section>
  );
}
