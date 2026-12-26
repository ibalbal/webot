import { request, type SendJobStatus } from "./api";

export type RuleMatch = "exact" | "prefix" | "contains";
export type RuleOperator = "success" | "eq" | "neq" | "contains" | "gt" | "lt" | "exists";
export type RuleTarget = "reply" | "owner" | "none";
export interface RuleAction {
  target: RuleTarget;
  template: string;
}
export interface RuleConfig {
  name: string;
  priority: number;
  match: RuleMatch;
  keyword: string;
  url: string;
  field: string;
  operator: RuleOperator;
  value: string;
  then: RuleAction;
  else: RuleAction;
  on_error: RuleAction;
}
export interface RuleInput extends RuleConfig {
  enabled: boolean;
  revision?: number;
  secret?: string;
  clear_secret?: boolean;
}
export interface Rule extends RuleConfig {
  id: string;
  bot_id: string;
  enabled: boolean;
  revision: number;
  has_secret: boolean;
  created_at: number;
  updated_at: number;
}
export interface RuleSample {
  text: string;
  sender_id?: string;
  responseJSON?: string;
  failed?: boolean;
}
export interface RulePreview {
  matched: boolean;
  query: string;
  branch: "then" | "else" | "error" | "";
  target: RuleTarget | "";
  content: string;
  reason: string;
}
export interface RuleRun {
  id: string;
  rule_id: string;
  revision: number;
  status: SendJobStatus | "pending" | "running" | "ready" | "skipped" | "cancelled";
  branch: RulePreview["branch"];
  target: RulePreview["target"];
  http_status: number;
  detail: string;
  job_id: string;
  created_at: number;
  updated_at: number;
}
const path = (bot: string, id?: string) =>
  `/api/bots/${encodeURIComponent(bot)}/rules${id ? "/" + encodeURIComponent(id) : ""}`;
async function list<T>(url: string) {
  const res = await request<{ items: T[] }>(url, { cache: "no-store" });
  return res.items;
}
// Keep the editor and simulator independent of stored IDs and write-only credentials.
export function ruleConfig(input: RuleConfig): RuleConfig {
  const {
    name,
    priority,
    match,
    keyword,
    url,
    field,
    operator,
    value,
    then,
    else: otherwise,
    on_error,
  } = input;
  return {
    name,
    priority,
    match,
    keyword,
    url,
    field,
    operator,
    value,
    then,
    else: otherwise,
    on_error,
  };
}

function previewSample(sample: RuleSample): string {
  const { text, sender_id = "", failed, responseJSON } = sample;
  if (failed || responseJSON === undefined) return JSON.stringify({ text, sender_id, failed });
  let response: unknown;
  try {
    response = JSON.parse(responseJSON);
  } catch {
    throw new Error('请填写有效的 JSON 对象，例如 {"state":"ok"}。');
  }
  if (!response || typeof response !== "object" || Array.isArray(response))
    throw new Error("模拟响应必须是 JSON 对象。");
  if (new TextEncoder().encode(responseJSON).length > 256 * 1024)
    throw new Error("模拟响应不能超过 256 KiB。");
  // Only embed a validated, complete JSON object. Reserializing parsed numbers
  // would round identifiers larger than Number.MAX_SAFE_INTEGER before Go sees them.
  return `{"text":${JSON.stringify(text)},"sender_id":${JSON.stringify(sender_id)},"response":${responseJSON}}`;
}

export const rulesApi = {
  list: (bot: string) => list<Rule>(path(bot)),
  runs: (bot: string, id: string) => list<RuleRun>(path(bot, id) + "/runs"),
  save: (bot: string, input: RuleInput, id?: string) =>
    request<Rule>(path(bot, id), { method: id ? "PUT" : "POST", body: JSON.stringify(input) }),
  toggle: (bot: string, rule: Rule) =>
    request<Rule>(path(bot, rule.id), {
      method: "PATCH",
      body: JSON.stringify({ enabled: !rule.enabled, revision: rule.revision }),
    }),
  remove: (bot: string, id: string) => request(path(bot, id), { method: "DELETE" }),
  preview: (bot: string, input: RuleInput, sample: RuleSample) => {
    // A preview needs only the template and the sample. Never submit a bearer token.
    return request<RulePreview>(path(bot) + "/preview", {
      method: "POST",
      body: `{"rule":${JSON.stringify(ruleConfig(input))},"sample":${previewSample(sample)}}`,
    });
  },
};
