import { useEffect, useMemo, useRef, useState, type DragEvent, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Background,
  Handle,
  MarkerType,
  Position,
  ReactFlow,
  type Edge,
  type Node as FlowNode,
  type NodeProps,
  type OnNodesChange,
  type ReactFlowInstance,
  type XYPosition,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import {
  BellRing,
  Bot,
  Boxes,
  Braces,
  CheckCircle2,
  CircleAlert,
  CircleStop,
  Clock3,
  GitBranch,
  Globe2,
  GripVertical,
  Hourglass,
  LayoutGrid,
  MessageCircle,
  Minus,
  Plus,
  Scan,
  Send,
  Trash2,
  Webhook,
  X,
  type LucideIcon,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { useConfirm } from "@/components/ui/confirm-dialog";
import { cn } from "@/lib/utils";
import {
  workflowApi,
  type NodeType,
  type Port,
  type WorkflowGraph,
  type WorkflowNode,
  type WorkflowStep,
} from "@/lib/workflow";
import {
  appendNode,
  arrange,
  canConnect,
  isTrigger,
  nodeSize,
  optionalPort,
  portLabel,
  ports,
  availableOutputs,
  triggers,
  wire,
  withoutNode,
} from "./workflow-canvas-graph";

const green = "bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300";
const sky = "bg-sky-100 text-sky-800 dark:bg-sky-950 dark:text-sky-300";
const amber = "bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300";
const violet = "bg-violet-100 text-violet-800 dark:bg-violet-950 dark:text-violet-300";
const nodeKinds: Record<NodeType, { name: string; icon: LucideIcon; tone: string }> = {
  message: { name: "微信私聊", icon: MessageCircle, tone: green },
  webhook: { name: "Webhook", icon: Webhook, tone: green },
  schedule: { name: "每日定时", icon: Clock3, tone: green },
  http: { name: "HTTP 请求", icon: Globe2, tone: sky },
  set: { name: "设置变量", icon: Braces, tone: sky },
  ai: { name: "AI 处理", icon: Bot, tone: violet },
  skill: { name: "调用技能", icon: Boxes, tone: violet },
  condition: { name: "条件判断", icon: GitBranch, tone: amber },
  delay: { name: "延时", icon: Hourglass, tone: amber },
  reply: { name: "回复访客", icon: Send, tone: green },
  owner: { name: "通知号主", icon: BellRing, tone: green },
  end: { name: "结束", icon: CircleStop, tone: "bg-muted text-muted-foreground" },
};

const groups: Array<[string, NodeType[]]> = [
  ["数据与服务", ["http", "set", "ai", "skill"]],
  ["流程控制", ["condition", "delay", "end"]],
  ["微信消息", ["reply", "owner"]],
];
const matches: Record<string, string> = {
  prefix: "开头是",
  exact: "完全等于",
  contains: "包含",
  any: "任意私聊文字",
};
const operators: Record<string, string> = {
  eq: "等于",
  neq: "不等于",
  contains: "包含",
  gt: "大于",
  lt: "小于",
  exists: "存在",
};
const selectClass =
  "w-full min-w-0 rounded-lg border border-input bg-background px-2 h-9 text-sm focus-visible:ring-2 focus-visible:ring-ring";
const hint = "text-[13px] leading-5 text-muted-foreground break-words";
const dragType = "application/x-webot-node";
const fitOptions = { padding: 0.18, maxZoom: 1.08 };

function defaults(type: NodeType): Partial<WorkflowNode> {
  switch (type) {
    case "message":
      return { match: "prefix", keyword: "" };
    case "schedule":
      return {
        at: "09:00",
        timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "Asia/Kuala_Lumpur",
      };
    case "condition":
      return { field: "text", operator: "contains", value: "" };
    case "delay":
      return { seconds: 5 };
    default:
      return {};
  }
}

function summary(n: WorkflowNode) {
  switch (n.type) {
    case "message":
      return n.match === "any"
        ? matches.any
        : matches[n.match ?? "prefix"] + " " + (n.keyword || "待填写关键词");
    case "schedule":
      return "每天 " + (n.at || "待设置");
    case "webhook":
      return "接收 POST 请求";
    case "condition":
      return [n.field, operators[n.operator ?? "eq"], n.operator !== "exists" && n.value]
        .filter(Boolean)
        .join(" ");
    case "delay":
      return "等待 " + (n.seconds ?? 0) + " 秒";
    case "http":
      try {
        return new URL(n.url ?? "").host;
      } catch {
        return "待设置接口地址";
      }
    case "skill":
      return n.skill_id ? "已选择技能" : "待选择技能";
    case "end":
      return "结束当前分支";
    default:
      return n.template || "待填写内容";
  }
}

function KindIcon({ type }: { type: NodeType }) {
  const { icon: Icon, tone } = nodeKinds[type];
  return (
    <span
      className={cn("inline-flex size-7 shrink-0 items-center justify-center rounded-lg", tone)}
    >
      <Icon aria-hidden className="size-4" />
    </span>
  );
}

type DiagramNode = FlowNode<
  { item: WorkflowNode; step?: WorkflowStep; active: boolean },
  "workflow"
>;
function NodeCard({ data: { item, step, active } }: NodeProps<DiagramNode>) {
  const exits = ports(item.type);
  const failed =
    step && (["failed", "error", "unknown"].includes(step.status) || step.port === "error");
  const handleStyle = {
    width: 12,
    height: 12,
    border: "2px solid var(--card)",
    background: "var(--muted-foreground)",
    boxShadow: "0 0 0 1px var(--border)",
  };
  return (
    <div
      style={nodeSize}
      className={cn(
        "relative flex items-center gap-2 rounded-xl border bg-card px-3 text-card-foreground shadow-sm transition-[border-color,box-shadow] hover:border-primary",
        exits.length > 1 && "pr-14",
        step && "border-emerald-500",
        failed && "border-destructive",
        active && "border-emerald-600 ring-[3px] ring-primary/20",
      )}
    >
      {!isTrigger(item.type) && (
        <Handle type="target" position={Position.Left} style={handleStyle} />
      )}
      <KindIcon type={item.type} />
      <div className="min-w-0 flex-1 space-y-0.5">
        <div className="flex items-center gap-1">
          <p className="truncate text-sm font-semibold" title={item.label}>
            {item.label || nodeKinds[item.type].name}
          </p>
          {step &&
            (failed ? (
              <CircleAlert aria-label="执行异常" className="size-4 shrink-0 text-destructive" />
            ) : (
              <CheckCircle2 aria-label="已执行" className="size-4 shrink-0 text-emerald-600" />
            ))}
        </div>
        <p className="truncate text-[13px] text-muted-foreground">{summary(item)}</p>
      </div>
      {exits.map((port, i) => {
        const top = exits.length === 1 ? "50%" : i === 0 ? "27%" : "73%";
        const color = port === "error" ? "#d97706" : port === "no" ? "#64748b" : "#059669";
        return (
          <div key={port}>
            {exits.length > 1 && (
              <span
                className={cn(
                  "absolute right-3 -translate-y-1/2 text-[13px]",
                  i === 0
                    ? "text-emerald-700 dark:text-emerald-400"
                    : port === "error"
                      ? "text-amber-700 dark:text-amber-400"
                      : "text-muted-foreground",
                )}
                style={{ top }}
              >
                {port === "next" ? "成功" : portLabel[port]}
              </span>
            )}
            <Handle
              id={port}
              type="source"
              position={Position.Right}
              title={portLabel[port]}
              style={{ ...handleStyle, top, background: color }}
            />
          </div>
        );
      })}
    </div>
  );
}
const nodeTypes = { workflow: NodeCard };

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="grid min-w-0 gap-1.5 text-sm font-medium">
      {label}
      {children}
    </label>
  );
}

function SkillChoice({
  botId,
  node,
  patch,
}: {
  botId: string;
  node: WorkflowNode;
  patch: (p: Partial<WorkflowNode>) => void;
}) {
  const {
    data: items = [],
    isPending,
    isError,
  } = useQuery({ queryKey: ["workflow-skills", botId], queryFn: () => workflowApi.skills(botId) });
  return (
    <>
      <Field label="选择技能">
        <select
          className={selectClass}
          disabled={isPending || isError}
          value={node.skill_id ?? ""}
          onChange={(e) => patch({ skill_id: e.target.value })}
        >
          <option value="">
            {isPending ? "正在加载…" : isError ? "技能加载失败" : "选择已启用的技能"}
          </option>
          {node.skill_id && !items.some((s) => s.id === node.skill_id) && (
            <option value={node.skill_id} disabled>
              原技能不可用
            </option>
          )}
          {items.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      </Field>
      <p className={hint}>仅显示本机器人已启用、向所有人开放且无用量限制的模板与公网 HTTP 技能。</p>
    </>
  );
}

function references(graph: WorkflowGraph, node: WorkflowNode) {
  const vars: Array<[string, string]> = [];
  if (graph.nodes.some((n) => n.type === "message"))
    vars.push(["text", "触发内容"], ["query", "查询内容"], ["sender_id", "访客 ID"]);
  if (graph.nodes.some((n) => n.type === "webhook")) vars.push(["payload.data", "Webhook 字段"]);
  const before = availableOutputs(graph, node.id);
  for (const n of graph.nodes) {
    if (!before.has(n.id)) continue;
    if (n.type === "http") vars.push(["nodes." + n.id + ".data.state", n.label + " · 响应字段"]);
    if (["set", "skill", "ai"].includes(n.type))
      vars.push(["nodes." + n.id + ".value", n.label + " · 输出"]);
  }
  return vars;
}

function TemplateField({
  graph,
  node,
  patch,
}: {
  graph: WorkflowGraph;
  node: WorkflowNode;
  patch: (p: Partial<WorkflowNode>) => void;
}) {
  const input = useRef<HTMLTextAreaElement>(null);
  const vars = references(graph, node);
  const caption =
    node.type === "http" || node.type === "skill"
      ? "查询内容（选填）"
      : node.type === "ai"
        ? "提示词"
        : node.type === "set"
          ? "变量值"
          : "消息模板";
  const optional = node.type === "http" || node.type === "skill";
  function insert(value: string) {
    const el = input.current;
    if (!el || !value) return;
    const token = "{{" + value + "}}";
    const { selectionStart: start, selectionEnd: end } = el;
    const text = node.template ?? "";
    patch({ template: text.slice(0, start) + token + text.slice(end) });
    requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(start + token.length, start + token.length);
    });
  }
  return (
    <div className="min-w-0 space-y-2">
      <Field label={caption}>
        <Textarea
          ref={input}
          value={node.template ?? ""}
          onChange={(e) => patch({ template: e.target.value })}
          rows={optional ? 2 : 4}
          placeholder={optional ? "留空使用原始查询内容" : "填写文字，或从下方插入变量"}
        />
      </Field>
      <select
        aria-label="插入变量"
        className={selectClass}
        value=""
        onChange={(e) => insert(e.target.value)}
      >
        <option value="" disabled>
          插入变量
        </option>
        {vars.map(([path, name]) => (
          <option key={path} value={path}>
            {name} · {path}
          </option>
        ))}
      </select>
      {vars.some(([path]) => path.endsWith(".data.state") || path === "payload.data") && (
        <p className={hint}>
          插入的字段路径仅为示例，请按实际 JSON 修改。仅使用当前分支中已执行节点的输出。
        </p>
      )}
    </div>
  );
}

function ConditionFields({
  graph,
  node,
  patch,
}: {
  graph: WorkflowGraph;
  node: WorkflowNode;
  patch: (p: Partial<WorkflowNode>) => void;
}) {
  return (
    <>
      <Field label="判断字段">
        <Input
          list={"fields-" + node.id}
          placeholder="nodes.lookup.data.state"
          value={node.field ?? ""}
          onChange={(e) => patch({ field: e.target.value })}
        />
      </Field>
      <datalist id={"fields-" + node.id}>
        {references(graph, node).map(([path, name]) => (
          <option key={path} value={path}>
            {name}
          </option>
        ))}
      </datalist>
      <p className={hint}>直接输入字段路径，无需双花括号。可从输入框的建议中选择上游变量。</p>
      <Field label="判断方式">
        <select
          className={selectClass}
          value={node.operator ?? "eq"}
          onChange={(e) =>
            patch({
              operator: e.target.value as WorkflowNode["operator"],
              ...(e.target.value === "exists" ? { value: "" } : {}),
            })
          }
        >
          {Object.entries(operators).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
      </Field>
      {node.operator !== "exists" && (
        <Field label="比较值">
          <Input value={node.value ?? ""} onChange={(e) => patch({ value: e.target.value })} />
        </Field>
      )}
    </>
  );
}

interface CanvasProps {
  graph: WorkflowGraph;
  botId: string;
  steps?: WorkflowStep[];
  onChange: (graph: WorkflowGraph) => void;
}
type NodeEditorProps = CanvasProps & {
  node: WorkflowNode;
  onSelect: (id: string) => void;
  add: (type: NodeType, port?: Port, point?: XYPosition) => void;
  remove: () => void;
};

function NodeEditor({ graph, botId, node, onChange, onSelect, add, remove }: NodeEditorProps) {
  const patch = (fields: Partial<WorkflowNode>) =>
    onChange({
      ...graph,
      nodes: graph.nodes.map((n) => (n.id === node.id ? { ...n, ...fields } : n)),
    });
  const trigger = graph.nodes.find((n) => isTrigger(n.type));
  const kind = nodeKinds[node.type];
  const changeTrigger = (type: NodeType) => {
    const { id, label, x, y } = node;
    const next = {
      id,
      type,
      label: label === kind.name ? nodeKinds[type].name : label,
      x,
      y,
      ...defaults(type),
    };
    onChange({ ...graph, nodes: graph.nodes.map((n) => (n.id === id ? next : n)) });
  };
  return (
    <aside
      aria-label="节点设置"
      className="absolute inset-0 z-20 flex min-h-0 min-w-0 flex-col border-l bg-background md:static md:w-[300px] md:shrink-0 lg:w-[316px]"
    >
      <div className="flex shrink-0 items-center gap-2 border-b px-4 py-3">
        <KindIcon type={node.type} />
        <h3 className="min-w-0 flex-1 truncate text-sm font-semibold">{kind.name}</h3>
        <Button
          type="button"
          size="icon"
          variant="ghost"
          aria-label="关闭节点设置"
          onClick={() => onSelect("")}
        >
          <X />
        </Button>
      </div>
      <div className="flex-1 space-y-4 overflow-y-auto overscroll-contain p-4">
        <Field label="节点名称">
          <Input
            maxLength={80}
            value={node.label}
            onChange={(e) => patch({ label: e.target.value })}
          />
        </Field>
        <p className={cn(hint, "-mt-2 break-all")}>
          节点 ID　<code className="select-all">{node.id}</code>
        </p>
        {isTrigger(node.type) && (
          <Field label="触发方式">
            <select
              className={selectClass}
              value={node.type}
              onChange={(e) => changeTrigger(e.target.value as NodeType)}
            >
              {triggers.map((t) => (
                <option key={t} value={t}>
                  {nodeKinds[t].name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {node.type === "message" && (
          <>
            <Field label="匹配方式">
              <select
                className={selectClass}
                value={node.match ?? "prefix"}
                onChange={(e) =>
                  patch({
                    match: e.target.value,
                    ...(e.target.value === "any" ? { keyword: "" } : {}),
                  })
                }
              >
                {Object.entries(matches).map(([k, v]) => (
                  <option key={k} value={k}>
                    {v}
                  </option>
                ))}
              </select>
            </Field>
            {node.match !== "any" && (
              <Field label="关键词">
                <Input
                  maxLength={100}
                  placeholder="例如，查订单"
                  value={node.keyword ?? ""}
                  onChange={(e) => patch({ keyword: e.target.value })}
                />
              </Field>
            )}
            <p className={hint}>
              {node.match === "prefix"
                ? "去掉关键词后，剩余文字可通过 {{query}} 引用。"
                : "使用 {{query}} 可引用整条消息。"}
              匹配区分大小写。
            </p>
          </>
        )}
        {node.type === "schedule" && (
          <>
            <Field label="每日触发时间">
              <Input
                type="time"
                value={node.at ?? ""}
                onChange={(e) => patch({ at: e.target.value })}
              />
            </Field>
            <Field label="时区">
              <Input
                list="workflow-timezones"
                placeholder="Asia/Shanghai"
                value={node.timezone ?? ""}
                onChange={(e) => patch({ timezone: e.target.value })}
              />
            </Field>
            <datalist id="workflow-timezones">
              {[
                "Asia/Shanghai",
                "Asia/Kuala_Lumpur",
                "Asia/Singapore",
                "Asia/Hong_Kong",
                "UTC",
                "America/New_York",
                "Europe/London",
              ].map((t) => (
                <option key={t} value={t} />
              ))}
            </datalist>
            <p className={hint}>按所选时区每天运行。请使用 IANA 时区名称，例如 Asia/Shanghai。</p>
          </>
        )}
        {node.type === "webhook" && (
          <p className={hint}>
            从业务系统接收 JSON 对象。可在下游节点用 {"{{payload.order.id}}"}{" "}
            引用请求字段，请根据实际数据修改路径。
          </p>
        )}
        {node.type === "condition" && <ConditionFields graph={graph} node={node} patch={patch} />}
        {node.type === "http" && (
          <>
            <Field label="接口地址">
              <Input
                type="url"
                autoComplete="off"
                maxLength={2048}
                value={node.url ?? ""}
                placeholder="https://api.example.com/orders"
                onChange={(e) => patch({ url: e.target.value, secret: undefined })}
              />
            </Field>
            <p className={hint}>
              向可信的公网 HTTPS 服务发送 POST 请求，接口需返回 JSON 对象。请勿把密钥写在地址中。
            </p>
            <Field label="Bearer 令牌（选填）">
              <Input
                type="password"
                maxLength={4096}
                autoComplete="new-password"
                placeholder={node.has_secret ? "已配置，留空保留" : "填写令牌内容"}
                value={node.secret ?? ""}
                disabled={node.clear_secret}
                onChange={(e) => patch({ secret: e.target.value })}
              />
            </Field>
            {node.has_secret && (
              <>
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    className="accent-emerald-600"
                    checked={!!node.clear_secret}
                    onChange={(e) => patch({ clear_secret: e.target.checked, secret: undefined })}
                  />
                  清除原令牌
                </label>
                <p className={hint}>更换接口地址时请重填令牌，或勾选清除原令牌。</p>
              </>
            )}
          </>
        )}
        {node.type === "skill" && <SkillChoice botId={botId} node={node} patch={patch} />}
        {node.type === "delay" && (
          <>
            <Field label="等待秒数">
              <Input
                type="number"
                min={1}
                max={60}
                value={node.seconds ?? ""}
                onChange={(e) =>
                  patch({ seconds: e.target.value === "" ? undefined : Number(e.target.value) })
                }
              />
            </Field>
            <p className={hint}>每个节点等待 1 至 60 秒，全流程累计不超过 120 秒。</p>
          </>
        )}
        {node.type === "owner" && (
          <p className={hint}>
            发送给扫码绑定的微信号主。请先确认对方有权查看消息，且最近 24 小时内私聊过机器人。
          </p>
        )}
        {node.type === "ai" && (
          <p className={hint}>使用机器人配置的模型。请确认提示词中的数据可发送给相应的模型服务。</p>
        )}
        {["http", "skill", "ai", "set", "reply", "owner"].includes(node.type) && (
          <TemplateField graph={graph} node={node} patch={patch} />
        )}
        {["set", "http", "ai", "skill"].includes(node.type) && (
          <div className={hint}>
            在后续节点中引用{node.type === "http" ? "响应字段，例如" : "输出"}
            <code className="mt-1 block select-all break-all rounded-md bg-muted p-2 text-foreground">
              {"{{nodes." + node.id + (node.type === "http" ? ".data.state" : ".value") + "}}"}
            </code>
          </div>
        )}
        {node.type === "end" && <p className={hint}>到达此处时结束，不再执行后续动作。</p>}
        {trigger?.type !== "message" && ["reply", "skill"].includes(node.type) && (
          <p role="alert" className="text-sm text-destructive">
            该节点只适用于微信私聊触发的工作流。请更换触发方式或删除此节点。
          </p>
        )}
        {ports(node.type).length > 0 && (
          <div className="space-y-3 border-t pt-4">
            <h4 className="text-sm font-semibold">连接后续节点</h4>
            {ports(node.type).map((port) => {
              const dest = graph.edges.find((e) => e.from === node.id && e.port === port)?.to ?? "";
              const label =
                port === "next" && ports(node.type).length === 2 ? "成功" : portLabel[port];
              return (
                <Field key={port} label={label}>
                  <select
                    className={selectClass}
                    value={dest}
                    onChange={(e) => {
                      const value = e.target.value;
                      if (value.startsWith("+")) add(value.slice(1) as NodeType, port);
                      else onChange(wire(graph, node.id, port, value));
                    }}
                  >
                    <option value="">
                      {optionalPort(node.type, port)
                        ? port === "error"
                          ? "发生异常时停止"
                          : "至此结束"
                        : "未连接（必填）"}
                    </option>
                    <optgroup label="连接已有节点">
                      {graph.nodes
                        .filter((n) => canConnect(graph, node.id, port, n.id))
                        .map((n) => (
                          <option key={n.id} value={n.id}>
                            {n.label || nodeKinds[n.type].name} · {n.id}
                          </option>
                        ))}
                    </optgroup>
                    {graph.nodes.length < 32 && (
                      <optgroup label={dest ? "在此连线上插入" : "新建后续节点"}>
                        {groups
                          .flatMap(([, types]) => types)
                          .filter(
                            (t) =>
                              !(t === "end" && dest) &&
                              (trigger?.type === "message" || !["reply", "skill"].includes(t)),
                          )
                          .map((t) => (
                            <option key={t} value={"+" + t}>
                              ＋ {nodeKinds[t].name}
                            </option>
                          ))}
                      </optgroup>
                    )}
                  </select>
                </Field>
              );
            })}
            <p className={hint}>也可以拖动右侧圆点，连接下一节点的左侧圆点。</p>
          </div>
        )}
        {!isTrigger(node.type) && (
          <div className="border-t pt-3">
            <Button
              type="button"
              variant="ghost"
              className="text-destructive hover:bg-destructive/10 hover:text-destructive"
              onClick={remove}
            >
              <Trash2 />
              删除节点
            </Button>
          </div>
        )}
      </div>
      <Button type="button" className="m-3 mt-1 md:hidden" onClick={() => onSelect("")}>
        返回画布
      </Button>
    </aside>
  );
}

function IconAction({
  name,
  icon: Icon,
  onClick,
}: {
  name: string;
  icon: LucideIcon;
  onClick: () => void;
}) {
  return (
    <Button
      type="button"
      title={name}
      aria-label={name}
      size="icon"
      variant="ghost"
      onClick={onClick}
    >
      <Icon />
    </Button>
  );
}

export function WorkflowCanvas({ graph, onChange, steps, botId }: CanvasProps) {
  const [selected, setSelected] = useState("");
  const [palette, setPalette] = useState(false);
  const [zoom, setZoom] = useState(1);
  const flow = useRef<ReactFlowInstance<DiagramNode, Edge> | null>(null);
  const bounds = useRef<HTMLDivElement>(null);
  const active = graph.nodes.find((n) => n.id === selected);
  const trigger = graph.nodes.find((n) => isTrigger(n.type));
  const { confirm, ConfirmDialog } = useConfirm();
  const visited = useMemo(() => new Map(steps?.map((s) => [s.node_id, s])), [steps]);
  const nodes = useMemo<DiagramNode[]>(
    () =>
      graph.nodes.map((n) => ({
        id: n.id,
        type: "workflow",
        position: { x: n.x, y: n.y },
        ariaLabel: (n.label || nodeKinds[n.type].name) + "，" + summary(n),
        data: { item: n, step: visited.get(n.id), active: n.id === selected },
      })),
    [graph.nodes, visited, selected],
  );
  const edges = useMemo<Edge[]>(
    () =>
      graph.edges.map((e) => {
        const traced = visited.get(e.from)?.port === e.port;
        const color = e.port === "error" ? "#d97706" : traced ? "#059669" : "#94a3b8";
        return {
          id: e.from + "-" + e.port,
          source: e.from,
          target: e.to,
          sourceHandle: e.port,
          markerEnd: { type: MarkerType.ArrowClosed, color, width: 16, height: 16 },
          style: {
            stroke: color,
            strokeWidth: traced ? 2.5 : 1.7,
            strokeDasharray: e.port === "error" ? "5 4" : undefined,
          },
        };
      }),
    [graph.edges, visited],
  );

  function fit() {
    requestAnimationFrame(() => {
      void flow.current?.fitView(fitOptions);
    });
  }

  // Keep the selected card in view when the property pane takes some width.
  useEffect(() => {
    if (!selected) return;
    const frame = requestAnimationFrame(() => {
      const instance = flow.current;
      const wrap = bounds.current;
      const n = instance?.getNode(selected);
      if (!instance || !wrap || !n) return;
      const view = instance.getViewport();
      const x = n.position.x * view.zoom + view.x;
      const y = n.position.y * view.zoom + view.y;
      if (
        x < 12 ||
        x + nodeSize.width * view.zoom > wrap.clientWidth - 12 ||
        y < 48 ||
        y + nodeSize.height * view.zoom > wrap.clientHeight - 48
      ) {
        void instance.setCenter(
          n.position.x + nodeSize.width / 2,
          n.position.y + nodeSize.height / 2,
          { zoom: view.zoom },
        );
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [selected]);

  function choose(id: string) {
    setSelected(id);
    setPalette(false);
  }
  function add(type: NodeType, port?: Port, point?: XYPosition) {
    if (
      graph.nodes.length >= 32 ||
      !Object.prototype.hasOwnProperty.call(nodeKinds, type) ||
      (isTrigger(type) && trigger)
    )
      return;
    if (trigger?.type !== "message" && ["reply", "skill"].includes(type)) return;
    // Never reuse a deleted HTTP node's ID for an unrelated credential.
    let id: string;
    do {
      id = type + "_" + crypto.getRandomValues(new Uint32Array(1))[0].toString(36).slice(-5);
    } while (graph.nodes.some((n) => n.id === id));
    const node: WorkflowNode = {
      id,
      type,
      label: nodeKinds[type].name,
      x: 0,
      y: 0,
      ...defaults(type),
    };
    if (point) {
      node.x = Math.round(point.x - nodeSize.width / 2);
      node.y = Math.round(point.y - nodeSize.height / 2);
      onChange({ ...graph, nodes: [...graph.nodes, node] });
    } else {
      onChange(appendNode(graph, node, selected, port));
      fit();
    }
    choose(id);
  }
  async function remove() {
    if (!active || isTrigger(active.type)) return;
    if (
      !(await confirm({
        title: "删除节点？",
        description:
          "将移除「" + (active.label || active.id) + "」和它的所有连线。请检查后续节点引用的变量。",
        variant: "destructive",
        confirmText: "删除",
      }))
    )
      return;
    onChange(withoutNode(graph, active.id));
    choose("");
  }
  const move: OnNodesChange<DiagramNode> = (changes) => {
    const moved = new Map<string, XYPosition>();
    for (const change of changes) {
      if (change.type === "position" && change.position) moved.set(change.id, change.position);
    }
    if (moved.size)
      onChange({
        ...graph,
        nodes: graph.nodes.map((n) => {
          const point = moved.get(n.id);
          return point ? { ...n, x: Math.round(point.x), y: Math.round(point.y) } : n;
        }),
      });
  };
  function drop(e: DragEvent) {
    const type = e.dataTransfer.getData(dragType) as NodeType;
    if (!type || !flow.current) return;
    e.preventDefault();
    add(type, undefined, flow.current.screenToFlowPosition({ x: e.clientX, y: e.clientY }));
  }
  const paletteItem = (type: NodeType) => {
    const disabled =
      graph.nodes.length >= 32 ||
      (trigger?.type !== "message" && ["reply", "skill"].includes(type));
    return (
      <button
        key={type}
        type="button"
        disabled={disabled}
        draggable={!disabled}
        title={
          disabled
            ? graph.nodes.length >= 32
              ? "最多 32 个节点"
              : "仅适用于微信私聊触发"
            : "点击添加并排列，或拖到画布自由放置"
        }
        className="group flex h-10 w-full cursor-grab items-center gap-2 rounded-lg px-2 text-left text-sm font-medium hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring active:cursor-grabbing disabled:cursor-not-allowed disabled:opacity-45"
        onDragStart={(e) => {
          e.dataTransfer.setData(dragType, type);
          e.dataTransfer.effectAllowed = "copy";
        }}
        onClick={() => add(type)}
      >
        <KindIcon type={type} />
        {nodeKinds[type].name}
        <GripVertical
          aria-hidden
          className="ml-auto size-3.5 text-muted-foreground opacity-60 group-hover:opacity-100"
        />
      </button>
    );
  };
  return (
    <div className="relative isolate flex h-full min-h-0 min-w-0 flex-1 overflow-hidden bg-background">
      {ConfirmDialog}
      {palette && (
        <button
          type="button"
          aria-label="收起节点库"
          onClick={() => setPalette(false)}
          className="absolute inset-0 z-20 bg-black/20 lg:hidden"
        />
      )}
      <aside
        aria-label="节点库"
        className={cn(
          "z-20 min-h-0 w-[176px] shrink-0 overflow-y-auto border-r bg-background p-3 lg:block",
          palette ? "absolute inset-y-0 left-0 lg:static" : "hidden",
        )}
      >
        <div className="flex min-h-8 items-center gap-2 px-1">
          <h3 className="flex-1 text-sm font-semibold">节点库</h3>
          <span className="text-[13px] text-muted-foreground tabular-nums">
            {graph.nodes.length}/32
          </span>
          <span className="lg:hidden">
            <IconAction name="关闭节点库" icon={X} onClick={() => setPalette(false)} />
          </span>
        </div>
        <h4 className={cn(hint, "mx-1 mb-1 mt-3")}>触发方式</h4>
        {trigger ? (
          <button
            type="button"
            className="flex h-10 w-full items-center gap-2 rounded-lg px-2 text-sm font-medium hover:bg-muted"
            onClick={() => choose(trigger.id)}
          >
            <KindIcon type={trigger.type} />
            {nodeKinds[trigger.type].name}
          </button>
        ) : (
          triggers.map(paletteItem)
        )}
        {groups.map(([name, types]) => (
          <div key={name} className="mt-4">
            <h4 className={cn(hint, "mx-1 mb-1")}>{name}</h4>
            {types.map(paletteItem)}
          </div>
        ))}
        <p className={cn(hint, "mx-1 mt-4 border-t pt-3")}>
          点击添加并自动排列，或拖到画布自由放置。
        </p>
      </aside>
      <div
        ref={bounds}
        className="relative min-h-0 min-w-0 flex-1 bg-muted/40"
        onDrop={drop}
        onDragOver={(e) => {
          if (e.dataTransfer.types.includes(dragType)) {
            e.preventDefault();
            e.dataTransfer.dropEffect = "copy";
          }
        }}
      >
        <ReactFlow<DiagramNode, Edge>
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          onInit={(instance) => {
            flow.current = instance;
            setZoom(instance.getZoom());
          }}
          onNodesChange={move}
          onNodeClick={(_, n) => choose(n.id)}
          onEdgeClick={(_, e) => choose(e.source)}
          onPaneClick={() => choose("")}
          onMoveEnd={(_, v) => setZoom(v.zoom)}
          isValidConnection={(edge) =>
            canConnect(graph, edge.source, edge.sourceHandle as Port, edge.target)
          }
          onConnect={(edge) =>
            onChange(wire(graph, edge.source, edge.sourceHandle as Port, edge.target))
          }
          fitView
          fitViewOptions={fitOptions}
          minZoom={0.08}
          maxZoom={1.8}
          deleteKeyCode={null}
          edgesFocusable={false}
          edgesReconnectable={false}
          selectionOnDrag={false}
          ariaLabelConfig={{
            "node.a11yDescription.default":
              "按回车选中节点，用方向键移动。可通过画布顶部的节点选择框配置节点。",
            "handle.ariaLabel": "连线端点",
          }}
        >
          <Background
            gap={20}
            size={1.4}
            color="color-mix(in oklab, var(--muted-foreground) 27%, transparent)"
          />
        </ReactFlow>
        <div className="absolute inset-x-3 top-3 flex items-center gap-2 pointer-events-none [&>*]:pointer-events-auto">
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="h-9 shadow-sm lg:hidden"
            onClick={() => {
              setSelected("");
              setPalette(true);
            }}
          >
            <Plus />
            添加节点
          </Button>
          <select
            aria-label="定位并编辑节点"
            className={cn(selectClass, "min-w-0 max-w-48 shadow-sm")}
            value={active?.id ?? ""}
            onChange={(e) => choose(e.target.value)}
          >
            <option value="">选择节点编辑</option>
            {graph.nodes.map((n) => (
              <option key={n.id} value={n.id}>
                {n.label || nodeKinds[n.type].name} · {n.id}
              </option>
            ))}
          </select>
        </div>
        <div className="absolute bottom-4 left-3 flex items-center gap-0.5 rounded-xl border bg-background p-1 shadow-sm">
          <IconAction name="缩小" icon={Minus} onClick={() => void flow.current?.zoomOut()} />
          <span className="w-10 text-center text-[13px] tabular-nums">
            {Math.round(zoom * 100)}%
          </span>
          <IconAction name="放大" icon={Plus} onClick={() => void flow.current?.zoomIn()} />
          <IconAction name="适应画布" icon={Scan} onClick={fit} />
          <span className="mx-1 h-4 border-r" />
          <Button
            type="button"
            size="sm"
            variant="ghost"
            onClick={() => {
              onChange(arrange(graph));
              fit();
            }}
          >
            <LayoutGrid />
            自动排列
          </Button>
        </div>
      </div>
      {active && (
        <NodeEditor
          key={active.id}
          graph={graph}
          botId={botId}
          node={active}
          onChange={onChange}
          onSelect={choose}
          add={add}
          remove={remove}
        />
      )}
    </div>
  );
}
