import { useState } from "react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import {
  CheckCircle2,
  ChevronDown,
  CircleAlert,
  CircleDashed,
  Clock3,
  History,
  Play,
  RefreshCw,
  Search,
  XCircle,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { Bot } from "@/lib/api";
import { cn } from "@/lib/utils";
import {
  workflowApi,
  type DebugMessage,
  type Trace,
  type Workflow,
  type WorkflowRun,
} from "@/lib/workflow";

const statuses: Record<string, string> = {
  pending: "等待执行",
  running: "执行中",
  ready: "等待入队",
  queued: "排队中",
  preparing: "准备发送",
  sending: "发送中",
  succeeded: "执行成功",
  accepted: "微信接口已接受",
  failed: "失败",
  cancelled: "已取消",
  unknown: "结果未知",
  skipped: "已跳过",
};
const routes: Record<string, string> = {
  workflow: "工作流",
  rule: "简单规则",
  skill: "技能",
  control: "电脑控制",
  system: "系统命令",
  blocked: "访客受限",
  fallback: "默认处理",
  media: "媒体消息",
  unknown: "未记录",
};
const triggers: Record<string, string> = {
  message: "私聊消息",
  schedule: "定时触发",
  webhook: "Webhook",
};
const branches: Record<string, string> = {
  yes: "条件成立",
  no: "条件不成立",
  error: "异常分支",
};
const nodeNames: Record<string, string> = {
  ...triggers,
  condition: "条件判断",
  set: "设置变量",
  delay: "等待",
  http: "HTTP 请求",
  ai: "AI 处理",
  skill: "调用技能",
  reply: "回复发信人",
  owner: "通知号主",
  end: "结束",
};
const selectStyle =
  "h-8 min-w-0 rounded-lg border border-input bg-background px-2 text-sm focus-visible:ring-2 focus-visible:ring-ring";

function statusIcon(status: string) {
  if (status === "failed") return XCircle;
  if (status === "unknown") return CircleAlert;
  if (status === "accepted" || status === "succeeded") return CheckCircle2;
  if (status === "skipped" || status === "cancelled") return CircleDashed;
  return Clock3;
}

function statusTone(status: string) {
  if (status === "failed") return "text-destructive";
  if (status === "unknown") return "text-amber-700 dark:text-amber-400";
  if (status === "accepted" || status === "succeeded")
    return "text-emerald-700 dark:text-emerald-400";
  return "text-muted-foreground";
}

function Status({ status }: { status: string }) {
  const Icon = statusIcon(status);
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center gap-1 text-[13px] font-medium",
        statusTone(status),
      )}
    >
      <Icon aria-hidden className="size-4" />
      {statuses[status] ?? status}
    </span>
  );
}

function Fields({ label, value }: { label: string; value?: Record<string, unknown> }) {
  if (!value || !Object.keys(value).length) return null;
  return (
    <details className="min-w-0 text-[13px]">
      <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">
        {label}
      </summary>
      <pre className="mt-1 max-h-64 overflow-auto rounded-md bg-muted p-2 text-[13px] leading-5 whitespace-pre-wrap [overflow-wrap:anywhere]">
        {JSON.stringify(value, null, 2)}
      </pre>
    </details>
  );
}

export function WorkflowTimeline({ trace }: { trace: Trace }) {
  const steps = trace.steps ?? [];
  const total = steps.reduce((sum, step) => sum + step.duration_ms, 0);
  return (
    <section className="min-w-0 space-y-3 text-sm" aria-label="执行时间线">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Status status={trace.status} />
        <span className="text-[13px] text-muted-foreground tabular-nums">
          {steps.length} 个步骤 · 节点总耗时 {total.toLocaleString()} ms
        </span>
      </div>
      {trace.detail && !steps.some((step) => step.detail === trace.detail) && (
        <p className="break-words text-muted-foreground">{trace.detail}</p>
      )}
      {steps.length > 0 && (
        <ol className="ml-2">
          {steps.map((step) => {
            const Icon = statusIcon(step.status);
            return (
              <li
                key={step.node_id}
                className="relative min-w-0 border-l pb-4 pl-5 last:border-transparent last:pb-0"
              >
                <Icon
                  aria-hidden
                  className={cn(
                    "absolute top-0.5 -left-[9px] size-4 rounded-full bg-card",
                    statusTone(step.status),
                  )}
                />
                <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
                  <span className="min-w-0 font-medium [overflow-wrap:anywhere]">
                    {step.label || nodeNames[step.type] || step.node_id}
                  </span>
                  <span className={cn("text-[13px]", statusTone(step.status))}>
                    {statuses[step.status] ?? step.status}
                  </span>
                  {step.http_status ? (
                    <span className="text-[13px] tabular-nums">HTTP {step.http_status}</span>
                  ) : null}
                  {step.port && branches[step.port] && (
                    <span className="text-[13px]">{branches[step.port]}</span>
                  )}
                  <span className="ml-auto text-[13px] text-muted-foreground tabular-nums">
                    {step.duration_ms} ms
                  </span>
                </div>
                {step.detail && (
                  <p className="mt-1 text-[13px] text-muted-foreground [overflow-wrap:anywhere]">
                    {step.detail}
                  </p>
                )}
                {step.content && (
                  <p className="mt-1.5 rounded-lg bg-muted p-2 whitespace-pre-wrap [overflow-wrap:anywhere]">
                    {step.content}
                  </p>
                )}
                {step.job_id && (
                  <p className="mt-1 break-all text-[13px] text-muted-foreground">
                    发送任务 ID　{step.job_id}
                  </p>
                )}
                <Fields label="输入" value={step.input} />
                <Fields label="输出" value={step.output} />
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}

interface DebugProps {
  bot: Bot;
  workflowId?: string;
  onReplay: (flow: Workflow, messageId: number) => void;
}

function Replay({
  message,
  workflows,
  onReplay,
}: {
  message: DebugMessage;
  workflows: Workflow[];
  onReplay: DebugProps["onReplay"];
}) {
  const [selected, setSelected] = useState(message.workflow_id);
  const options = workflows.filter((flow) =>
    flow.draft.nodes.some((node) => node.type === "message"),
  );
  const current = options.find((flow) => flow.id === selected) ?? options[0];
  if (!current)
    return (
      <p className="text-[13px] text-muted-foreground">
        新建私聊触发的工作流后，可用这条消息模拟。
      </p>
    );
  return (
    <div className="space-y-2 border-t pt-3">
      <p className="text-[13px] text-muted-foreground">
        使用历史消息测试所选草稿。不会请求外部服务或发送微信。
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <select
          className={cn(selectStyle, "max-w-full flex-1 basis-44")}
          aria-label="选择模拟工作流"
          value={current.id}
          onChange={(e) => setSelected(e.target.value)}
        >
          {options.map((f) => (
            <option key={f.id} value={f.id}>
              {f.draft.name}
            </option>
          ))}
        </select>
        <Button size="sm" variant="outline" onClick={() => onReplay(current, message.message_id)}>
          <Play />
          带入模拟
        </Button>
      </div>
    </div>
  );
}

function timestamp(seconds: number) {
  const date = new Date(seconds * 1000);
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

function DebugRecords({ bot, workflowId, onReplay, showRuns }: DebugProps & { showRuns: boolean }) {
  const [status, setStatus] = useState("");
  const [route, setRoute] = useState("");
  const [date, setDate] = useState("");
  const [search, setSearch] = useState("");
  const [expanded, setExpanded] = useState("");
  const messages = useInfiniteQuery({
    queryKey: ["automation", bot.id, "debug-messages"],
    queryFn: ({ pageParam }) => workflowApi.messages(bot.id, pageParam),
    initialPageParam: undefined as number | undefined,
    getNextPageParam: (page) => (page.length === 50 ? page[page.length - 1].message_id : undefined),
    enabled: !showRuns,
    staleTime: 0,
  });
  const runs = useQuery({
    queryKey: ["automation", bot.id, "workflow-runs", workflowId ?? ""],
    queryFn: () => workflowApi.runs(bot.id, workflowId),
    enabled: showRuns,
    staleTime: 0,
  });
  const flows = useQuery({
    queryKey: ["automation", bot.id, "workflows"],
    queryFn: () => workflowApi.list(bot.id),
    staleTime: 0,
  });
  const query = showRuns ? runs : messages;
  const records: (DebugMessage | WorkflowRun)[] = showRuns
    ? (runs.data ?? [])
    : (messages.data?.pages.flat() ?? []);
  const sourceLabels = showRuns ? triggers : routes;
  const keyword = search.trim().toLowerCase().replace(/^#/, "");
  const names = new Map(
    flows.data?.map((flow) => [flow.id, flow.published?.name || flow.draft.name]),
  );
  const filtered = records.filter((record) => {
    if (status && record.status !== status) return false;
    if (route && ("route" in record ? record.route : record.trigger) !== route) return false;
    if (date && !timestamp(record.created_at).startsWith(date)) return false;
    if (!keyword) return true;
    const ids = [
      record.message_id,
      "id" in record ? record.id : record.run_id,
      ...record.steps.map((s) => s.job_id),
    ];
    return ids.some((id) => id && String(id).toLowerCase().includes(keyword));
  });
  const hasFilters = Boolean(search || date || route || status);
  return (
    <div className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-0 flex-1 basis-48">
          <Search
            aria-hidden
            className="pointer-events-none absolute top-2 left-2.5 size-4 text-muted-foreground"
          />
          <Input
            type="search"
            className="pl-8"
            aria-label="按 ID 查找"
            placeholder="消息、运行或任务 ID"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
        <Input
          type="date"
          className="w-auto min-w-0 max-w-full flex-1 basis-36"
          aria-label="按本地日期筛选"
          value={date}
          onChange={(e) => setDate(e.target.value)}
        />
        <select
          className={cn(selectStyle, "flex-1 basis-32")}
          aria-label={showRuns ? "筛选触发方式" : "筛选处理方式"}
          value={route}
          onChange={(e) => setRoute(e.target.value)}
        >
          <option value="">{showRuns ? "全部触发" : "全部处理方式"}</option>
          {Object.entries(sourceLabels).map(([key, label]) => (
            <option key={key} value={key}>
              {label}
            </option>
          ))}
        </select>
        <select
          className={cn(selectStyle, "flex-1 basis-32")}
          aria-label="筛选状态"
          value={status}
          onChange={(e) => setStatus(e.target.value)}
        >
          <option value="">全部状态</option>
          {Object.entries(statuses).map(([key, label]) => (
            <option key={key} value={key}>
              {label}
            </option>
          ))}
        </select>
        <Button
          variant="outline"
          size="icon"
          aria-label="刷新调试记录"
          disabled={query.isFetching}
          onClick={() => {
            void query.refetch();
            void flows.refetch();
          }}
        >
          <RefreshCw className={query.isFetching ? "animate-spin" : ""} />
        </Button>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-1 text-[13px] text-muted-foreground">
        <span>
          {showRuns ? "最近 7 天内最多 50 次运行" : "仅筛选已加载的私聊消息"} · 按本地时间显示 ·
          已隐藏敏感内容
        </span>
        {hasFilters && (
          <Button
            variant="link"
            className="h-auto px-0 text-[13px]"
            onClick={() => {
              setSearch("");
              setDate("");
              setRoute("");
              setStatus("");
            }}
          >
            清除筛选
          </Button>
        )}
      </div>
      {query.isError && (
        <p role="alert" className="text-sm text-destructive">
          记录加载失败，请刷新重试。
        </p>
      )}
      {query.isPending ? (
        <p role="status" className="py-6 text-center text-sm text-muted-foreground">
          正在读取执行记录…
        </p>
      ) : filtered.length === 0 ? (
        !query.isError && (
          <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed px-4 py-10 text-center text-sm text-muted-foreground">
            <History aria-hidden className="size-6" />
            {hasFilters
              ? "已加载的记录里没有符合条件的结果"
              : showRuns
                ? "暂无工作流运行记录，模拟测试不会写入记录。"
                : "收到私聊消息后，可以在这里查看处理过程。"}
          </div>
        )
      ) : (
        <div className="min-w-0 divide-y rounded-xl border bg-card">
          {filtered.map((record) => {
            const isMessage = "route" in record;
            const id = isMessage ? String(record.message_id) : record.id;
            const runID = isMessage ? record.run_id : record.id;
            const source = isMessage ? record.route : record.trigger;
            const name = record.workflow_id && names.get(record.workflow_id);
            const open = expanded === id;
            return (
              <article key={id} className="min-w-0 text-sm">
                <button
                  type="button"
                  className="flex w-full cursor-pointer items-center gap-2 rounded-lg p-3 text-left hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring sm:px-4"
                  aria-expanded={open}
                  onClick={() => setExpanded(open ? "" : id)}
                >
                  <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-1">
                    <span className="min-w-0 font-medium [overflow-wrap:anywhere]">
                      {isMessage ? `消息 #${record.message_id}` : name || `运行 ${id.slice(0, 8)}`}
                    </span>
                    <span className="min-w-0 text-[13px] text-muted-foreground [overflow-wrap:anywhere]">
                      {sourceLabels[source] ?? source}
                      {isMessage && name ? ` · ${name}` : ""}
                      {record.version ? ` · v${record.version}` : ""}
                    </span>
                    <time className="text-[13px] text-muted-foreground tabular-nums">
                      {timestamp(record.created_at)}
                    </time>
                  </span>
                  <Status status={record.status} />
                  <ChevronDown
                    aria-hidden
                    className={cn("size-4 shrink-0 text-muted-foreground", open && "rotate-180")}
                  />
                </button>
                {open && (
                  <div className="min-w-0 space-y-4 px-3 pb-4 sm:px-4">
                    {runID && (
                      <p className="break-all text-[13px] text-muted-foreground">
                        运行 ID　{runID}
                        {!isMessage && record.message_id ? ` · 消息 #${record.message_id}` : ""}
                      </p>
                    )}
                    <WorkflowTimeline trace={record} />
                    {isMessage &&
                      record.replayable &&
                      (flows.isError ? (
                        <p role="alert">工作流读取失败，请刷新后重试。</p>
                      ) : flows.isPending ? (
                        <p role="status">正在读取工作流…</p>
                      ) : (
                        <Replay message={record} workflows={flows.data} onReplay={onReplay} />
                      ))}
                  </div>
                )}
              </article>
            );
          })}
        </div>
      )}
      {!showRuns && messages.hasNextPage && (
        <div className="text-center">
          <Button
            variant="outline"
            disabled={messages.isFetching}
            onClick={() => void messages.fetchNextPage()}
          >
            {messages.isFetchingNextPage ? "加载中…" : "加载更早消息"}
          </Button>
        </div>
      )}
    </div>
  );
}

export function WorkflowDebug(props: DebugProps) {
  const [runs, setRuns] = useState(false);
  const showRuns = !!props.workflowId || runs;
  return (
    <section className="min-w-0 space-y-4" aria-label="消息调试中心">
      {!props.workflowId && (
        <div className="flex gap-4 border-b" role="group" aria-label="记录类型">
          {["私聊消息", "工作流运行"].map((label, i) => (
            <button
              key={label}
              type="button"
              className={cn(
                "cursor-pointer border-b-2 px-1 pb-2 text-sm font-medium focus-visible:ring-2 focus-visible:ring-ring",
                showRuns === Boolean(i)
                  ? "border-emerald-600 text-foreground"
                  : "border-transparent text-muted-foreground",
              )}
              aria-pressed={showRuns === Boolean(i)}
              onClick={() => setRuns(Boolean(i))}
            >
              {label}
            </button>
          ))}
        </div>
      )}
      <DebugRecords
        {...props}
        showRuns={showRuns}
        key={JSON.stringify([props.bot.id, props.workflowId, showRuns])}
      />
    </section>
  );
}
