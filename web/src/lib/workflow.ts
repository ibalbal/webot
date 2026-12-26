import { request } from "./api";

export type NodeType =
  | "message"
  | "schedule"
  | "webhook"
  | "http"
  | "condition"
  | "set"
  | "delay"
  | "reply"
  | "owner"
  | "ai"
  | "skill"
  | "end";
export type Port = "next" | "yes" | "no" | "error";
export interface WorkflowNode {
  id: string;
  type: NodeType;
  label: string;
  x: number;
  y: number;
  match?: string;
  keyword?: string;
  url?: string;
  field?: string;
  operator?: string;
  value?: string;
  template?: string;
  seconds?: number;
  skill_id?: string;
  at?: string;
  timezone?: string;
  has_secret?: boolean;
  secret?: string;
  clear_secret?: boolean;
}
export interface WorkflowEdge {
  from: string;
  to: string;
  port: Port;
}
export interface WorkflowGraph {
  name: string;
  priority: number;
  nodes: WorkflowNode[];
  edges: WorkflowEdge[];
}
export interface WorkflowStep {
  node_id: string;
  type: string;
  label: string;
  status: string;
  detail?: string;
  port?: string;
  job_id?: string;
  content?: string;
  http_status?: number;
  duration_ms: number;
  input?: Record<string, unknown>;
  output?: Record<string, unknown>;
}
export interface Workflow {
  id: string;
  bot_id: string;
  revision: number;
  version: number;
  enabled: boolean;
  draft: WorkflowGraph;
  published?: WorkflowGraph;
  has_token: boolean;
  next_run_at: number;
  created_at: number;
  updated_at: number;
}
export interface WorkflowVersion {
  version: number;
  graph: WorkflowGraph;
  created_at: number;
}
export interface Trace {
  status: string;
  steps: WorkflowStep[];
  detail?: string;
}
export interface WorkflowRun extends Trace {
  id: string;
  workflow_id: string;
  version: number;
  trigger: string;
  message_id?: number;
  created_at: number;
  updated_at: number;
}
export interface DebugMessage extends Trace {
  message_id: number;
  created_at: number;
  route: string;
  replayable: boolean;
  run_id?: string;
  workflow_id?: string;
  version?: number;
}
export interface WorkflowSample {
  text: string;
  sender_id?: string;
  response_json: string;
  payload_json?: string;
  message_id?: number;
}
const path = (bot: string, id?: string) =>
  `/api/bots/${encodeURIComponent(bot)}/workflows${id ? "/" + encodeURIComponent(id) : ""}`;
const list = async <T>(url: string) =>
  (await request<{ items: T[] }>(url, { cache: "no-store" })).items;
const send = <T>(url: string, body: unknown, method = "POST") =>
  request<T>(url, { method, body: JSON.stringify(body) });
export const workflowApi = {
  list: (bot: string) => list<Workflow>(path(bot)),
  skills: (bot: string) => list<{ id: string; name: string }>(path(bot) + "/skills"),
  save: (bot: string, graph: WorkflowGraph, flow?: Workflow) =>
    send<Workflow>(path(bot, flow?.id), { graph, revision: flow?.revision }, flow ? "PUT" : "POST"),
  publish: (bot: string, f: Workflow) =>
    send<Workflow>(path(bot, f.id) + "/publish", { revision: f.revision }),
  toggle: (bot: string, f: Workflow) =>
    send<Workflow>(path(bot, f.id), { revision: f.revision, enabled: !f.enabled }, "PATCH"),
  remove: (bot: string, f: Workflow) =>
    send<{ ok: boolean }>(path(bot, f.id), { revision: f.revision }, "DELETE"),
  versions: (bot: string, f: Workflow) => list<WorkflowVersion>(path(bot, f.id) + "/versions"),
  restore: (bot: string, f: Workflow, version: number) =>
    send<Workflow>(path(bot, f.id) + "/restore", { revision: f.revision, version }),
  token: (bot: string, f: Workflow, revoke = false) =>
    send<{ workflow: Workflow; token?: string }>(path(bot, f.id) + "/token", {
      revision: f.revision,
      revoke,
    }),
  preview: (bot: string, graph: WorkflowGraph, sample: WorkflowSample) =>
    send<Trace>(path(bot) + "/preview", {
      graph: {
        ...graph,
        nodes: graph.nodes.map(({ secret: _secret, clear_secret: _clear, ...node }) => node),
      },
      sample,
    }),
  runs: (bot: string, id?: string) =>
    list<WorkflowRun>(path(bot) + "/runs" + (id ? "?workflow=" + encodeURIComponent(id) : "")),
  messages: (bot: string, before?: number) =>
    list<DebugMessage>(path(bot) + "/messages" + (before ? "?before=" + before : "")),
};
