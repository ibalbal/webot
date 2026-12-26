import { lazy, Suspense, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  ArrowRight,
  Blocks,
  Clock,
  GitBranch,
  History,
  KeyRound,
  MessageSquare,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
  Webhook,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/hooks/use-toast";
import { type Bot, botDisplayName } from "@/lib/api";
import { dateLabel } from "@/lib/automation";
import { workflowApi, type Workflow, type WorkflowGraph } from "@/lib/workflow";
import { workflowTemplates, type WorkflowTemplate } from "@/lib/workflow-templates";
import { WorkflowDebug } from "./workflow-debug";

const Editor = lazy(() => import("./workflow-editor"));
type EditorState = { flow?: Workflow; template?: WorkflowTemplate; messageId?: number };
type Panel = { kind: "versions" | "logs" | "token"; flow: Workflow };
function entry(graph: WorkflowGraph) {
  const t = graph.nodes.find((n) => ["message", "schedule", "webhook"].includes(n.type));
  if (t?.type === "webhook") return { icon: Webhook, text: "Webhook 事件" };
  if (t?.type === "schedule")
    return { icon: Clock, text: `每天 ${t.at ?? "未设置"} · ${t.timezone ?? ""}` };
  const match =
    t?.match === "any"
      ? "任意私聊文字"
      : t?.match === "prefix"
        ? "开头是"
        : t?.match === "contains"
          ? "包含"
          : "完全等于";
  return {
    icon: MessageSquare,
    text: t?.match === "any" ? match : match + "「" + (t?.keyword || "未设置") + "」",
  };
}

function Templates({ choose }: { choose: (t: WorkflowTemplate) => void }) {
  return (
    <div className="grid min-w-0 gap-3 md:grid-cols-2 xl:grid-cols-3">
      {workflowTemplates.map((t) => {
        const Icon = entry(t.graph).icon;
        return (
          <button
            type="button"
            key={t.id}
            className="group flex min-w-0 flex-col gap-3 rounded-xl border bg-card p-4 text-left hover:border-primary/60 focus-visible:ring-2 focus-visible:ring-ring"
            onClick={() => choose(t)}
          >
            <div className="flex w-full items-center gap-2.5">
              <span className="grid size-8 place-items-center rounded-lg bg-primary/10 text-emerald-700 dark:text-emerald-300">
                <Icon className="size-4" />
              </span>
              <span className="font-semibold">{t.title}</span>
              <ArrowRight className="ml-auto size-4 text-muted-foreground group-hover:text-foreground" />
            </div>
            <span className="flex-1 text-sm leading-6 text-muted-foreground">{t.description}</span>
            <span className="text-[13px] text-muted-foreground">
              {t.graph.nodes.length} 个节点 · 含模拟数据
            </span>
          </button>
        );
      })}
    </div>
  );
}

export default function Workflows({ bot, debug = false }: { bot: Bot; debug?: boolean }) {
  const client = useQueryClient();
  const queryKey = ["automation", bot.id, "workflows"];
  const {
    data: flows = [],
    isLoading,
    isError,
    isFetching,
    refetch,
  } = useQuery({ queryKey, queryFn: () => workflowApi.list(bot.id), enabled: !debug });
  const [editor, setEditor] = useState<EditorState>();
  const [panel, setPanel] = useState<Panel>();
  const [busy, setBusy] = useState(false);
  const [token, setToken] = useState("");
  const [showTemplates, setShowTemplates] = useState(false);
  const { toast } = useToast();
  const { confirm, ConfirmDialog } = useConfirm();
  const versions = useQuery({
    queryKey: [...queryKey, panel?.flow.id, "versions", panel?.flow.version],
    queryFn: () => workflowApi.versions(bot.id, panel!.flow),
    enabled: panel?.kind === "versions",
  });
  const refresh = () => client.invalidateQueries({ queryKey });
  function replay(flow: Workflow, messageId: number) {
    setPanel(undefined);
    setEditor({ flow, messageId });
  }
  function closePanel() {
    setPanel(undefined);
    setToken("");
  }
  async function act(
    flow: Workflow,
    kind: "remove" | "toggle" | "restore" | "token" | "revoke",
    version = 0,
  ) {
    if (busy) return;
    const descriptions = {
      remove: "删除后不能恢复草稿和版本。后续触发和待发消息会取消。",
      toggle: flow.enabled
        ? "停用后不再接收触发，尚未发送的任务也会取消。"
        : "只启用已发布的版本，草稿不会生效。",
      restore:
        "历史版本会覆盖当前草稿。正在运行的版本保持不变。历史令牌不会恢复，请检查接口认证后重新发布。",
      token: "新令牌只显示一次。原令牌立即失效，接入方需要更新配置。",
      revoke: "接入方将无法再用原令牌触发该工作流。",
    };
    const action = {
      remove: "删除",
      toggle: flow.enabled ? "停用" : "启用",
      restore: "恢复为草稿",
      token: flow.has_token ? "重新生成令牌" : "生成令牌",
      revoke: "撤销令牌",
    }[kind];
    if (
      !(await confirm({
        title: action + " · " + flow.draft.name,
        description: descriptions[kind],
        confirmText: action,
        variant: kind === "remove" || kind === "revoke" ? "destructive" : "default",
      }))
    )
      return;
    setBusy(true);
    try {
      if (kind === "remove") await workflowApi.remove(bot.id, flow);
      if (kind === "toggle") await workflowApi.toggle(bot.id, flow);
      if (kind === "restore") {
        const next = await workflowApi.restore(bot.id, flow, version);
        closePanel();
        setEditor({ flow: next });
      }
      if (kind === "token" || kind === "revoke") {
        const result = await workflowApi.token(bot.id, flow, kind === "revoke");
        setPanel({ kind: "token", flow: result.workflow });
        setToken(result.token ?? "");
      }
      await refresh();
      toast({ title: action + "成功" });
    } catch (e) {
      toast({ title: "操作失败", description: (e as Error).message, variant: "destructive" });
    } finally {
      setBusy(false);
    }
  }
  const templates = (
    <section className="space-y-3">
      <div>
        <h3 className="font-semibold">工作流模板库</h3>
        <p className="mt-1 text-sm text-muted-foreground">
          选择模板进入画布，可直接模拟。填写真实接口并发布后才会执行。
        </p>
      </div>
      <Templates choose={(template) => setEditor({ template })} />
    </section>
  );
  return (
    <>
      {ConfirmDialog}
      {debug ? (
        <WorkflowDebug bot={bot} onReplay={replay} />
      ) : (
        <section className="min-w-0 space-y-5">
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="max-w-xl space-y-1">
              <h2 className="text-lg font-semibold">我的工作流</h2>
              <p className="text-sm leading-6 text-muted-foreground">
                私聊先处理系统命令和电脑控制，再按优先级从小到大执行首个匹配的工作流。未命中时继续匹配简单规则和技能。
              </p>
            </div>
            <div className="flex flex-wrap gap-2">
              <Button
                size="icon"
                variant="outline"
                aria-label="刷新工作流"
                disabled={isFetching}
                onClick={() => refetch()}
              >
                <RefreshCw className={isFetching ? "animate-spin" : ""} />
              </Button>
              {flows.length > 0 && (
                <Button
                  variant="outline"
                  aria-expanded={showTemplates}
                  onClick={() => setShowTemplates(!showTemplates)}
                >
                  <Blocks />
                  {showTemplates ? "收起模板" : "模板库"}
                </Button>
              )}
              <Button onClick={() => setEditor({})}>
                <Plus />
                新建工作流
              </Button>
            </div>
          </div>
          {isLoading ? (
            <p role="status">正在加载工作流…</p>
          ) : isError ? (
            <p role="alert">读取工作流失败，请刷新重试。</p>
          ) : (
            flows.length > 0 && (
              <div className="divide-y rounded-xl border bg-card">
                {flows.map((f) => {
                  const active = f.published ?? f.draft;
                  const { icon: Icon, text } = entry(active);
                  return (
                    <article
                      key={f.id}
                      className="flex flex-wrap items-center justify-between gap-4 p-4"
                    >
                      <div className="min-w-0 flex-1 basis-64 space-y-1.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <h3 className="break-all font-semibold">
                            {f.draft.name || "未命名工作流"}
                          </h3>
                          <span
                            className={
                              f.enabled
                                ? "text-sm text-emerald-700 dark:text-emerald-300"
                                : "text-sm text-muted-foreground"
                            }
                          >
                            {!f.version
                              ? "仅草稿"
                              : `v${f.version} · ${f.enabled ? "运行中" : "已停用"}`}
                          </span>
                          {f.published &&
                            JSON.stringify(f.draft) !== JSON.stringify(f.published) && (
                              <span className="text-sm text-muted-foreground">有未发布修改</span>
                            )}
                        </div>
                        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
                          <span className="flex min-w-0 items-center gap-1.5 break-all">
                            <Icon className="size-4 shrink-0" />
                            {text}
                          </span>
                          <span>{active.nodes.length} 个节点</span>
                          <span>优先级 {active.priority}</span>
                        </div>
                        {f.next_run_at > 0 && (
                          <p className="text-sm text-muted-foreground">
                            下次运行 {dateLabel(f.next_run_at)}
                          </p>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        {f.version > 0 && (
                          <Switch
                            checked={f.enabled}
                            aria-label={"切换工作流 " + f.draft.name}
                            disabled={busy}
                            onCheckedChange={() => act(f, "toggle")}
                          />
                        )}
                        <Button variant="outline" size="sm" onClick={() => setEditor({ flow: f })}>
                          <Pencil />
                          编辑
                        </Button>
                        {f.version > 0 && (
                          <>
                            <Button
                              variant="outline"
                              size="sm"
                              onClick={() => setPanel({ kind: "versions", flow: f })}
                            >
                              <History />
                              版本
                            </Button>
                            <Button
                              variant="outline"
                              size="sm"
                              onClick={() => setPanel({ kind: "logs", flow: f })}
                            >
                              <Activity />
                              运行记录
                            </Button>
                          </>
                        )}
                        {(f.has_token || f.published?.nodes.some((n) => n.type === "webhook")) && (
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => setPanel({ kind: "token", flow: f })}
                          >
                            <KeyRound />
                            接入
                          </Button>
                        )}
                        <Button
                          aria-label={"删除工作流 " + f.draft.name}
                          size="icon-sm"
                          variant="ghost"
                          disabled={busy}
                          onClick={() => act(f, "remove")}
                        >
                          <Trash2 />
                        </Button>
                      </div>
                    </article>
                  );
                })}
              </div>
            )
          )}
          {!isLoading && !isError && (showTemplates || !flows.length) && templates}
        </section>
      )}
      {panel && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !busy) closePanel();
          }}
        >
          <DialogContent className="max-h-[90dvh] w-[calc(100%-1.5rem)] max-w-3xl grid-cols-1 overflow-y-auto">
            <DialogHeader>
              <DialogTitle>
                {panel.kind === "versions"
                  ? "版本历史"
                  : panel.kind === "logs"
                    ? "运行记录"
                    : "Webhook 接入"}
              </DialogTitle>
              <DialogDescription className="break-all">
                {botDisplayName(bot)} · {panel.flow.draft.name}
              </DialogDescription>
            </DialogHeader>
            {panel.kind === "logs" ? (
              <WorkflowDebug bot={bot} workflowId={panel.flow.id} onReplay={replay} />
            ) : panel.kind === "versions" ? (
              <div className="divide-y">
                {versions.isLoading && <p>载入版本中…</p>}
                {versions.isError && <p role="alert">无法读取版本，请重新打开。</p>}
                {versions.data?.map((v) => (
                  <div
                    key={v.version}
                    className="flex flex-wrap items-center justify-between gap-3 py-3"
                  >
                    <div className="min-w-0 flex-1 basis-52">
                      <p className="break-all font-medium">
                        v{v.version} · {v.graph.name}{" "}
                        {v.version === panel.flow.version && "（当前发布版本）"}
                      </p>
                      <p className="text-sm text-muted-foreground">
                        {dateLabel(v.created_at)} · {v.graph.nodes.length} 个节点
                      </p>
                      <details className="mt-1 text-sm">
                        <summary className="cursor-pointer">查看节点与连线</summary>
                        <pre className="mt-2 max-h-60 overflow-auto rounded-lg bg-muted p-3 text-xs">
                          {JSON.stringify(v.graph, null, 2)}
                        </pre>
                      </details>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => act(panel.flow, "restore", v.version)}
                    >
                      <GitBranch />
                      恢复为草稿
                    </Button>
                  </div>
                ))}
              </div>
            ) : (
              <div className="min-w-0 space-y-4 text-sm leading-6">
                <p>
                  接收 JSON 对象，最大 256
                  KiB。为每个事件设置唯一幂等键，重试同一事件时保持不变。使用公网时请通过 HTTPS
                  接入。
                </p>
                <pre className="overflow-auto rounded-lg bg-muted p-3 text-xs leading-6">{`curl -X POST '${window.location.origin}/bot/v1/workflows/${bot.id}/${panel.flow.id}' \\
  -H "Authorization: Bearer $WEBOT_FLOW_TOKEN" \\
  -H 'Content-Type: application/json' \\
  -H 'Idempotency-Key: event-001' \\
  -d '{"level":"critical","service":"web","message":"服务响应超时"}'`}</pre>
                <p>
                  节点中使用 <code>{"{{payload.level}}"}</code> 等变量读取数据。HTTP 202
                  表示已接收，可在运行记录中检查结果。
                </p>
                {token && (
                  <div className="space-y-2">
                    <p className="font-medium">此令牌仅显示一次，请立即保存</p>
                    <code className="block break-all rounded-lg bg-muted p-3 select-all">
                      {token}
                    </code>
                  </div>
                )}
                <div className="flex flex-wrap gap-2">
                  {panel.flow.published?.nodes.some((n) => n.type === "webhook") && (
                    <Button disabled={busy} onClick={() => act(panel.flow, "token")}>
                      {panel.flow.has_token ? "重新生成令牌" : "生成令牌"}
                    </Button>
                  )}
                  {panel.flow.has_token && (
                    <Button
                      disabled={busy}
                      variant="outline"
                      onClick={() => act(panel.flow, "revoke")}
                    >
                      撤销令牌
                    </Button>
                  )}
                </div>
              </div>
            )}
          </DialogContent>
        </Dialog>
      )}
      {editor && (
        <Suspense fallback={<p role="status">加载编辑器…</p>}>
          <Editor
            bot={bot}
            {...editor}
            onClose={() => setEditor(undefined)}
            onSaved={() => void refresh()}
          />
        </Suspense>
      )}
    </>
  );
}
