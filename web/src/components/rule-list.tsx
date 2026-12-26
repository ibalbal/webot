import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import {
  ArrowRight,
  ListOrdered,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Trash2,
  Workflow,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { useConfirm } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogDescription,
  DialogTitle,
} from "@/components/ui/dialog";
import { useToast } from "@/hooks/use-toast";
import { RuleEditor } from "@/components/rule-editor";
import { type Bot } from "@/lib/api";
import { dateLabel } from "@/lib/automation";
import { rulesApi, type Rule, type RuleRun } from "@/lib/rules";

const matchLabels = { exact: "完全等于", prefix: "开头是", contains: "包含" };
const targets = { reply: "回复发信人", owner: "通知号主", none: "不发送" };
const operators = {
  eq: "等于",
  neq: "不等于",
  contains: "包含",
  gt: "大于",
  lt: "小于",
  exists: "存在",
  success: "成功",
};
const branches = { then: "条件成立", else: "条件不成立", error: "接口异常" };
const statuses: Record<RuleRun["status"], string> = {
  pending: "等待执行",
  running: "执行中",
  ready: "等待入队",
  queued: "排队中",
  preparing: "准备发送",
  sending: "发送中",
  accepted: "微信接口已接受",
  failed: "失败",
  skipped: "已跳过",
  cancelled: "已取消",
  unknown: "结果未知，请核对记录",
};

function endpointHost(url: string) {
  try {
    return new URL(url).host;
  } catch {
    return "接口地址无效，请编辑规则";
  }
}

function RuleSummary({ rule }: { rule: Rule }) {
  return (
    <div className="min-w-0 space-y-2 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="break-all text-base font-semibold">{rule.name}</h3>
        <span className="rounded-md bg-muted px-2 py-0.5 text-xs text-muted-foreground">
          优先级 {rule.priority}
        </span>
        <span
          className={
            rule.enabled ? "text-emerald-700 dark:text-emerald-400" : "text-muted-foreground"
          }
        >
          {rule.enabled ? "已启用" : "已停用"}
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 leading-6">
        <span className="break-all">
          消息{matchLabels[rule.match]}「{rule.keyword}」
        </span>
        {rule.url && (
          <>
            <ArrowRight className="size-3.5 text-muted-foreground" />
            <span className="break-all">调用 {endpointHost(rule.url)}</span>
          </>
        )}
        <ArrowRight className="size-3.5 text-muted-foreground" />
        <span className="break-all">
          {rule.operator !== "success" &&
            `${rule.field} ${operators[rule.operator]} ${rule.value} 时`}
          {targets[rule.then.target]}
        </span>
      </div>
      {rule.url && (
        <p className="text-muted-foreground">
          {rule.operator !== "success" && <>条件不成立时{targets[rule.else.target]} · </>}接口异常时
          {targets[rule.on_error.target]}
        </p>
      )}
    </div>
  );
}

export function RuleList({ bot }: { bot: Bot }) {
  const client = useQueryClient();
  const queryKey = ["automation", bot.id, "rules"];
  const {
    data: rules = [],
    isPending,
    isFetching,
    isError,
    refetch,
  } = useQuery({
    queryKey,
    queryFn: () => rulesApi.list(bot.id),
    staleTime: 0,
  });
  const { confirm, ConfirmDialog } = useConfirm();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const [editor, setEditor] = useState<{ rule?: Rule; testing?: boolean }>();
  const [log, setLog] = useState<Rule>();
  function refresh() {
    return client.invalidateQueries({ queryKey });
  }
  async function mutate(rule: Rule, remove = false) {
    if (
      remove &&
      !(await confirm({
        title: "删除规则？",
        description: `「${rule.name}」将停止运行，无法再查看它的记录。尚未发送的任务会被取消，已发出的请求无法撤回。`,
        variant: "destructive",
        confirmText: "删除",
      }))
    )
      return;
    setBusy(true);
    try {
      if (remove) await rulesApi.remove(bot.id, rule.id);
      else await rulesApi.toggle(bot.id, rule);
      await refresh();
      toast({ title: remove ? "规则已删除" : rule.enabled ? "规则已停用" : "规则已启用" });
    } catch (err) {
      toast({ title: "操作失败", description: (err as Error).message, variant: "destructive" });
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="min-w-0 space-y-4">
      {ConfirmDialog}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-xl text-sm leading-6 text-muted-foreground">
          按优先级从小到大匹配私聊文字，只执行首条命中的规则。系统命令和电脑控制会话优先，未命中时继续匹配技能。
        </p>
        <div className="flex gap-2">
          <Button
            variant="outline"
            size="icon"
            aria-label="刷新规则"
            disabled={isFetching}
            onClick={() => refetch()}
          >
            <RefreshCw className={isFetching ? "animate-spin" : ""} />
          </Button>
          <Button onClick={() => setEditor({})}>
            <Plus />
            新建规则
          </Button>
        </div>
      </div>
      {isPending ? (
        <p role="status">正在加载规则…</p>
      ) : isError ? (
        <p role="alert" className="text-sm text-destructive">
          规则加载失败，请刷新重试。
        </p>
      ) : !rules.length ? (
        <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed p-6 py-12 text-center">
          <Workflow className="size-7 text-muted-foreground" />
          <h2 className="font-semibold">还没有自动化规则</h2>
          <p className="max-w-md text-sm leading-6 text-muted-foreground">
            例如，收到「查订单 A1038」时查询订单接口。已发货就回复运单号，接口异常则通知号主。
          </p>
          <p className="text-sm text-muted-foreground">新建时可以填入示例，先用模拟数据测试。</p>
        </div>
      ) : (
        <div className="divide-y rounded-xl border bg-card">
          {rules.map((rule) => (
            <article
              key={rule.id}
              className="flex flex-wrap items-start justify-between gap-4 p-4 sm:p-5"
            >
              <div className="min-w-0 flex-1 basis-80">
                <RuleSummary rule={rule} />
              </div>
              <div className="flex flex-wrap items-center gap-1.5 max-sm:[&>button:not([role=switch])]:px-2 sm:gap-2">
                <Switch
                  checked={rule.enabled}
                  disabled={busy}
                  aria-label={`切换启用状态 ${rule.name}`}
                  onCheckedChange={() => mutate(rule)}
                />
                <Button size="sm" variant="outline" onClick={() => setEditor({ rule })}>
                  <Pencil />
                  编辑
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => setEditor({ rule, testing: true })}
                >
                  <Play />
                  模拟
                </Button>
                <Button size="sm" variant="outline" onClick={() => setLog(rule)}>
                  <ListOrdered />
                  运行记录
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  aria-label={`删除规则 ${rule.name}`}
                  disabled={busy}
                  onClick={() => mutate(rule, true)}
                >
                  <Trash2 />
                  <span className="max-sm:sr-only">删除</span>
                </Button>
              </div>
            </article>
          ))}
        </div>
      )}
      <details className="rounded-xl border bg-card p-4 text-sm">
        <summary className="cursor-pointer font-medium">接入指南 · 如何根据接口结果回复</summary>
        <div className="mt-3 space-y-2 leading-6 text-muted-foreground">
          <p>
            将前缀设为「查订单」，收到「查订单 A1038」后，webot 会把以下 JSON 发送到你填写的公网
            HTTPS 接口。令牌可选，使用 Authorization: Bearer
            请求头。请根据访客身份校验订单访问权限。
          </p>
          <pre className="overflow-x-auto rounded-lg bg-muted p-3 text-xs text-foreground">
            {JSON.stringify(
              {
                run_id: "run-id",
                rule_id: "rule-id",
                bot_id: "bot-id",
                message_id: "123",
                sender_id: "alice",
                text: "查订单 A1038",
                query: "A1038",
              },
              null,
              2,
            )}
          </pre>
          <p className="break-words">
            请在 8 秒内返回 2xx 和一个 JSON 对象，例如{" "}
            <code>{'{"data":{"state":"shipped","tracking":"SF123456"}}'}</code>。将条件设为
            data.state 等于 shipped，在回复中填写 <code>{"{{response.data.tracking}}"}</code>{" "}
            即可引用运单号。
          </p>
          <p>
            非 2xx、超时或无效 JSON 会走异常分支。接口不会自动重试。微信通知要求收件人在最近 24
            小时内给机器人发过私聊消息，排队超过 15 分钟后不再发送。
          </p>
        </div>
      </details>
      {editor && (
        <RuleEditor
          bot={bot}
          initial={editor.rule}
          startTesting={editor.testing}
          onClose={() => setEditor(undefined)}
          onSaved={() => {
            void refresh();
            toast({ title: "规则已保存" });
          }}
        />
      )}
      {log && <RuleLog rule={log} onClose={() => setLog(undefined)} />}
    </section>
  );
}

function RuleLog({ rule, onClose }: { rule: Rule; onClose: () => void }) {
  const {
    data: items = [],
    isPending,
    isError,
    isFetching,
    refetch,
  } = useQuery({
    queryKey: ["automation", rule.bot_id, "rules", rule.id, "runs"],
    queryFn: () => rulesApi.runs(rule.bot_id, rule.id),
    staleTime: 0,
    refetchInterval: 10000,
  });
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] grid-cols-1 overflow-y-auto rounded-xl sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>运行记录</DialogTitle>
          <DialogDescription className="break-words">
            {rule.name} · 最近 7 天内最多 50 条，按浏览器时区显示。模拟测试不产生记录。
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Button size="sm" variant="outline" onClick={() => refetch()} disabled={isFetching}>
            <RefreshCw className={isFetching ? "animate-spin" : ""} />
            刷新记录
          </Button>
          <Link
            className="text-sm text-primary hover:underline"
            to={`/dashboard/accounts/${rule.bot_id}/send-jobs`}
          >
            查看发送任务 →
          </Link>
        </div>
        {isPending ? (
          <p role="status">正在加载…</p>
        ) : isError ? (
          <p role="alert">记录读取失败，请刷新重试。</p>
        ) : !items.length ? (
          <p className="py-6 text-center text-sm text-muted-foreground">
            还没有真实消息触发这条规则
          </p>
        ) : (
          <ol className="divide-y text-sm">
            {items.map((run) => (
              <li key={run.id} className="space-y-1 py-3">
                <div className="flex flex-wrap items-center justify-between gap-2 font-medium">
                  <span>
                    {dateLabel(run.created_at)} · 版本 {run.revision}
                  </span>
                  <span
                    className={["failed", "unknown"].includes(run.status) ? "text-destructive" : ""}
                  >
                    {statuses[run.status]}
                  </span>
                </div>
                {(run.branch || run.http_status > 0) && (
                  <p>
                    {[
                      run.http_status > 0 && "HTTP " + run.http_status,
                      run.branch && branches[run.branch],
                      run.target && targets[run.target],
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </p>
                )}
                {run.detail && <p>{run.detail}</p>}
                <p className="break-all text-xs text-muted-foreground">运行 ID　{run.id}</p>
                {run.job_id && (
                  <p className="break-all text-xs text-muted-foreground">任务 ID　{run.job_id}</p>
                )}
              </li>
            ))}
          </ol>
        )}
      </DialogContent>
    </Dialog>
  );
}
