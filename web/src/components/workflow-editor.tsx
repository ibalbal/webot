import { useEffect, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { ArrowLeft, Play, Save, Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { useConfirm } from "@/components/ui/confirm-dialog";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from "@/components/ui/sheet";
import { botDisplayName, type Bot } from "@/lib/api";
import {
  workflowApi,
  type Workflow,
  type WorkflowGraph,
  type WorkflowSample,
  type Trace,
} from "@/lib/workflow";
import { blankWorkflow, type WorkflowTemplate, workflowTemplates } from "@/lib/workflow-templates";
import { WorkflowCanvas } from "./workflow-canvas";
import { WorkflowTimeline } from "./workflow-debug";

interface Props {
  bot: Bot;
  flow?: Workflow;
  template?: WorkflowTemplate;
  messageId?: number;
  onClose: () => void;
  onSaved: () => void;
}

function sampleFor(g: WorkflowGraph): WorkflowSample {
  const preset = workflowTemplates.find(
    (t) =>
      t.graph.nodes.length === g.nodes.length &&
      t.graph.nodes.every((n, i) => g.nodes[i]?.id === n.id && g.nodes[i]?.type === n.type) &&
      t.graph.name === g.name,
  );
  if (preset) return { ...preset.sample };
  const trigger = g.nodes.find((n) => n.type === "message");
  const mocks = Object.fromEntries(
    g.nodes.flatMap<[string, unknown]>((n) => {
      if (n.type === "http") return [[n.id, { data: { state: "ok" } }]];
      if (n.type === "ai" || n.type === "skill") return [[n.id, { value: "测试结果" }]];
      return [];
    }),
  );
  return {
    text: trigger?.keyword || "你好",
    sender_id: "visitor-01",
    response_json: JSON.stringify(mocks, null, 2),
    payload_json: "{}",
  };
}

export default function WorkflowEditor({
  bot,
  flow,
  template,
  messageId,
  onClose,
  onSaved,
}: Props) {
  const [saved, setSaved] = useState(flow);
  const [graph, setGraph] = useState<WorkflowGraph>(
    () => flow?.draft ?? template?.graph ?? blankWorkflow(),
  );
  const [sample, setSample] = useState<WorkflowSample>(() => ({
    ...sampleFor(graph),
    message_id: messageId,
  }));
  const [testing, setTesting] = useState(Boolean(messageId));
  const [trace, setTrace] = useState<Trace>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [testError, setTestError] = useState("");
  const [changed, setChanged] = useState(false);
  const { confirm, ConfirmDialog } = useConfirm();
  const hasChanges = !saved || changed;
  const trigger = graph.nodes.find((n) => ["message", "schedule", "webhook"].includes(n.type));
  const calls = graph.nodes.filter((n) => ["ai", "skill", "http"].includes(n.type));
  const history = sample.message_id && trigger?.type === "message";
  const [note, setNote] = useState("");
  useEffect(() => {
    if (!changed) return;
    const warn = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = true;
    };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [changed]);
  function change(next: WorkflowGraph) {
    if (busy) return;
    setGraph(next);
    setChanged(true);
    setNote("");
    setError("");
    setTrace(undefined);
  }
  async function close() {
    if (busy) return;
    if (
      changed &&
      !(await confirm({
        title: "放弃未保存的修改？",
        description: "离开后只保留上次保存的草稿，已发布的版本不受影响。",
        confirmText: "放弃修改",
        variant: "destructive",
      }))
    )
      return;
    onClose();
  }
  async function save(publish = false) {
    if (busy) return;
    if (!graph.name.trim()) {
      setError("请填写工作流名称");
      return;
    }
    if (
      publish &&
      !(await confirm({
        title: `发布 v${(saved?.version ?? 0) + 1} 并启用？`,
        description:
          "发布前会保存草稿并检查连线。成功后新触发会立即使用此版本，旧版本未完成的任务将被取消。请确认所有接收消息和数据的服务都可信。",
        confirmText: "确认发布",
      }))
    )
      return;
    setBusy(true);
    setNote("");
    setError("");
    try {
      let next = saved;
      if (!next || changed) {
        next = await workflowApi.save(bot.id, graph, saved);
        setSaved(next);
        setGraph(next.draft);
        setChanged(false);
        onSaved();
        setNote("草稿已保存");
      }
      if (publish) {
        next = await workflowApi.publish(bot.id, next);
        setSaved(next);
        setGraph(next.draft);
        onSaved();
        setNote(
          `v${next.version} 已发布并启用` +
            (trigger?.type === "webhook" && !next.has_token
              ? "，返回列表后点击「接入」生成令牌"
              : ""),
        );
      }
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  function editSample(patch: Partial<WorkflowSample>) {
    setSample((prev) => ({ ...prev, ...patch }));
    setTrace(undefined);
    setTestError("");
  }
  function openTest() {
    setTestError("");
    if (!trace) {
      const fallback = sampleFor(graph);
      setSample((prev) => ({
        ...prev,
        response_json: prev.response_json === "{}" ? fallback.response_json : prev.response_json,
        text: prev.text === "你好" ? fallback.text : prev.text,
      }));
    }
    setTesting(true);
  }
  async function runTest() {
    setBusy(true);
    setTestError("");
    setTrace(undefined);
    try {
      const result = await workflowApi.preview(bot.id, graph, {
        text: trigger?.type === "message" && !history ? sample.text : "",
        sender_id: trigger?.type === "message" && !history ? sample.sender_id : undefined,
        message_id: history ? sample.message_id : undefined,
        response_json: calls.length ? sample.response_json : "{}",
        payload_json: trigger?.type === "webhook" ? sample.payload_json : undefined,
      });
      setTrace(result);
    } catch (e) {
      setTestError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog.Root
      open
      onOpenChange={(v) => {
        if (!v) void close();
      }}
    >
      <Dialog.Portal>
        <Dialog.Content
          className="fixed inset-0 z-50 flex h-dvh min-h-0 w-screen flex-col bg-background"
          onOpenAutoFocus={(e) => e.preventDefault()}
        >
          <Dialog.Title className="sr-only">工作流编辑器</Dialog.Title>
          <Dialog.Description className="sr-only">
            添加并连接节点，测试工作流后保存草稿或发布。
          </Dialog.Description>
          {ConfirmDialog}
          <header className="flex flex-wrap items-center gap-2 border-b px-3 py-2 sm:gap-3 sm:px-4">
            <Button
              aria-label="返回工作流列表"
              variant="ghost"
              size="icon"
              disabled={busy}
              onClick={close}
            >
              <ArrowLeft />
            </Button>
            <div className="flex min-w-0 flex-1 basis-40 items-center gap-2">
              <Input
                className="min-w-0 max-w-sm font-medium"
                aria-label="工作流名称"
                maxLength={80}
                disabled={busy}
                value={graph.name}
                onChange={(e) => change({ ...graph, name: e.target.value })}
              />
              <label className="flex shrink-0 items-center gap-2 text-[13px] text-muted-foreground">
                优先级
                <Input
                  type="number"
                  className="w-16 px-2"
                  min={0}
                  max={999}
                  value={graph.priority}
                  disabled={busy}
                  onChange={(e) => change({ ...graph, priority: Number(e.target.value) })}
                />
              </label>
            </div>
            <span className="hidden max-w-52 truncate text-[13px] text-muted-foreground lg:block">
              {botDisplayName(bot)} ·{" "}
              {saved?.version ? `v${saved.version} ${saved.enabled ? "运行中" : "已停用"}` : "草稿"}
              {changed ? " · 未保存" : ""}
            </span>
            <div className="ml-auto flex items-center gap-1.5 max-sm:w-full max-sm:justify-end">
              <Button size="sm" variant="ghost" disabled={busy} onClick={openTest}>
                <Play />
                模拟测试
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={busy || !hasChanges}
                onClick={() => save()}
              >
                <Save />
                保存草稿
              </Button>
              <Button size="sm" disabled={busy} onClick={() => save(true)}>
                <Upload />
                发布
              </Button>
            </div>
          </header>
          {(note || error) && (
            <div className="flex flex-wrap gap-x-3 border-b bg-muted/40 px-4 py-2 text-sm">
              {note && <span role="status">{note}</span>}
              {error && (
                <span role="alert" className="text-destructive">
                  {error}
                </span>
              )}
            </div>
          )}
          <div className="relative flex min-h-0 flex-1 flex-col" inert={busy}>
            <WorkflowCanvas graph={graph} onChange={change} steps={trace?.steps} botId={bot.id} />
          </div>
          <Sheet
            open={testing}
            onOpenChange={(open) => {
              if (!busy) setTesting(open);
            }}
          >
            <SheetContent className="gap-0 data-[side=right]:w-full data-[side=right]:sm:max-w-lg">
              <SheetHeader className="border-b pr-12">
                <SheetTitle>{history ? "历史消息重放" : "模拟测试"}</SheetTitle>
                <SheetDescription>
                  只验证当前草稿，不会访问业务接口、调用 AI 或技能、真实等待或发送微信。
                </SheetDescription>
              </SheetHeader>
              <div className="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
                {trigger?.type === "message" &&
                  (history ? (
                    <div className="space-y-2">
                      <p>使用私聊消息 #{sample.message_id} 模拟。原文、访客和生成内容均已隐藏。</p>
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => editSample({ message_id: undefined })}
                      >
                        改用手填消息
                      </Button>
                    </div>
                  ) : (
                    <>
                      <label className="grid gap-1.5">
                        模拟私聊消息
                        <Input
                          disabled={busy}
                          value={sample.text}
                          onChange={(e) => editSample({ text: e.target.value })}
                        />
                      </label>
                      <label className="grid gap-1.5">
                        模拟访客 ID
                        <Input
                          disabled={busy}
                          value={sample.sender_id ?? ""}
                          onChange={(e) => editSample({ sender_id: e.target.value })}
                        />
                      </label>
                    </>
                  ))}
                {trigger?.type === "webhook" && (
                  <label className="grid gap-1.5">
                    Webhook 请求体（JSON 对象）
                    <Textarea
                      rows={5}
                      spellCheck={false}
                      className="font-mono"
                      disabled={busy}
                      value={sample.payload_json ?? "{}"}
                      onChange={(e) => editSample({ payload_json: e.target.value })}
                    />
                  </label>
                )}
                {trigger?.type === "schedule" && (
                  <p>
                    模拟每天 {trigger.at} 在 {trigger.timezone} 触发。
                  </p>
                )}
                {calls.length > 0 && (
                  <div className="space-y-2">
                    <label className="grid gap-1.5">
                      节点模拟响应（JSON 对象）
                      <Textarea
                        spellCheck={false}
                        rows={7}
                        className="max-h-56 min-h-32 font-mono text-[13px]"
                        disabled={busy}
                        value={sample.response_json}
                        onChange={(e) => editSample({ response_json: e.target.value })}
                      />
                    </label>
                    <p className="break-all text-[13px] leading-5 text-muted-foreground">
                      按节点 ID 填写 {calls.map((n) => n.id).join("、")}。HTTP 节点使用响应对象，AI
                      和技能返回 <code>{'{"value":"内容"}'}</code>，用{" "}
                      <code>{'{"_error":true}'}</code> 模拟失败。
                    </p>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => editSample({ response_json: sampleFor(graph).response_json })}
                    >
                      填入响应样例
                    </Button>
                  </div>
                )}
                {testError && (
                  <p role="alert" className="text-destructive">
                    {testError}
                  </p>
                )}
                {trace && <WorkflowTimeline trace={trace} />}
              </div>
              <div className="flex shrink-0 items-center justify-between border-t p-4">
                <Button variant="outline" disabled={busy} onClick={() => setTesting(false)}>
                  返回画布
                </Button>
                <Button disabled={busy} onClick={runTest}>
                  <Play />
                  {busy ? "模拟中…" : "运行模拟"}
                </Button>
              </div>
            </SheetContent>
          </Sheet>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
