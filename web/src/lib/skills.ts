import { request } from "./api";

export type SkillKind = "builtin" | "http" | "template";
export type SkillTriggerMode = "slash" | "exact" | "prefix" | "regex";
export type SkillAccessLevel = "owner" | "all" | "vip";
export type SkillPreviewRole = "free" | "vip" | "owner";

export interface SkillTrigger {
  mode: SkillTriggerMode;
  pattern: string;
}

export interface Skill {
  id: string;
  slug?: string;
  name: string;
  category: string;
  description: string;
  usage_hint: string;
  kind: SkillKind;
  builtin_key?: string;
  triggers: SkillTrigger[];
  endpoint_url?: string;
  secret?: string;
  has_secret?: boolean;
  can_edit?: boolean;
  timeout_sec?: number;
  allow_private_net?: boolean;
  extra_config?: Record<string, any> | string;
  template_body?: string;
  access_level: SkillAccessLevel;
  daily_free_limit: number;
  vip_daily_limit: number;
  cost_points: number;
  deny_reply: string;
  sort_order: number;
  enabled: boolean;
  show_in_menu: boolean;
  created_at?: number;
  updated_at?: number;
}

export type SkillInput = Omit<Skill, "id" | "created_at" | "updated_at" | "can_edit" | "has_secret"> & {
  clear_secret?: boolean;
};

export interface BotSkillBinding {
  bot_id?: string;
  skill_id: string;
  enabled: boolean;
  skill?: Skill;
  // Flat fields supported when backend merges skill + binding in list response
  name?: string;
  category?: string;
  kind?: SkillKind;
  description?: string;
  access_level?: SkillAccessLevel;
  show_in_menu?: boolean;
  sort_order?: number;
  global_enabled?: boolean;
}

export interface SkillTestRequest {
  query: string;
  trigger?: string;
  is_owner?: boolean;
  is_vip?: boolean;
  points?: number;
}

export interface SkillTestResponse {
  reply: string;
  consume: boolean;
  status: string;
  latency_ms: number;
  error?: string;
}

export interface Customer {
  id: string;
  bot_id: string;
  sender_id: string;
  nickname?: string;
  plan: "free" | "vip" | string;
  vip_expires_at: number;
  points: number;
  blocked: boolean;
  remark: string;
  total_calls?: number;
  today_calls?: number;
  last_active_at?: number;
  created_at: number;
  updated_at?: number;
}

export interface CustomerUpdateInput {
  plan?: string;
  vip_expires_at?: number;
  points?: number;
  blocked?: boolean;
  remark?: string;
}

export interface RedemptionCode {
  id: string;
  code: string;
  bot_id?: string;
  reward_type: "vip_days" | "points";
  reward_value: number;
  max_uses: number;
  used_count: number;
  expires_at: number;
  note: string;
  created_at: number;
}

export interface BatchRedemptionCodesInput {
  count: number;
  prefix?: string;
  bot_id?: string;
  reward_type: "vip_days" | "points";
  reward_value: number;
  max_uses?: number;
  expires_at?: number;
  note?: string;
}

export interface SkillUsageLog {
  id: string;
  bot_id: string;
  customer_id?: string;
  sender_id?: string;
  skill_id: string;
  skill_name?: string;
  trigger?: string;
  query?: string;
  status: string;
  billed_type?: string;
  cost_points: number;
  latency_ms: number;
  error?: string;
  created_at: number;
}

export type RouterSampleLabelStatus = "unreviewed" | "verified" | "corrected" | "rejected";

export interface RouteTestRequest {
  content: string;
  role?: "free" | "vip" | "owner";
}

export interface RouteTestResponse {
  route_source: string;
  action: string;
  skill_slug?: string;
  query?: string;
  code?: string;
  reply?: string;
  confidence?: number;
  model?: string;
  latency_ms?: number;
  error?: string;
}

export interface RouterSample {
  id: number;
  bot_id: string;
  customer_id: string;
  sender_id: string;
  route_source: string;
  user_input: string;
  context_json: string;
  available_skills_json: string;
  predicted_action: string;
  predicted_skill_slug: string;
  predicted_query: string;
  predicted_json: string;
  confidence: number;
  model_name: string;
  latency_ms: number;
  execution_status: string;
  label_status: RouterSampleLabelStatus;
  corrected_json: string;
  created_at: number;
}

export interface RouterSampleStats {
  total: number;
  verified: number;
  corrected: number;
  unreviewed: number;
  rejected: number;
}

export interface RouterSamplesListParams {
  bot_id?: string;
  route_source?: string;
  label_status?: string;
  limit?: number;
  offset?: number;
}

export interface RouterSampleLabelInput {
  label_status: RouterSampleLabelStatus;
  corrected_json?: string;
}

export interface RouterSampleExportParams {
  bot_id?: string;
  only_good?: boolean;
  include_fast_path?: boolean;
}

/** Normalize triggers returned as either an array or JSON string. */
export function normalizeTriggers(raw: unknown): SkillTrigger[] {
  let list: unknown = raw;
  if (typeof raw === "string") {
    const trimmed = raw.trim();
    if (!trimmed) return [];
    try {
      list = JSON.parse(trimmed);
    } catch {
      return [];
    }
  }
  if (!Array.isArray(list)) return [];
  return list
    .filter((item): item is Record<string, any> => !!item && typeof item === "object")
    .map((item) => ({
      mode: (["slash", "exact", "prefix", "regex"].includes(item.mode)
        ? item.mode
        : "exact") as SkillTriggerMode,
      pattern: String(item.pattern ?? ""),
    }))
    .filter((t) => t.pattern.trim().length > 0);
}

/** Format a trigger for compact badge display. */
export function formatTriggerLabel(trigger: SkillTrigger): string {
  switch (trigger.mode) {
    case "slash":
      return trigger.pattern.startsWith("/") ? trigger.pattern : `/${trigger.pattern}`;
    case "prefix":
      return `${trigger.pattern}…`;
    case "regex":
      return `/${trigger.pattern}/`;
    default:
      return trigger.pattern;
  }
}

/** Format extra_config safely for JSON textarea editing. */
export function formatExtraConfig(raw: Record<string, any> | string | undefined): string {
  if (!raw) return "";
  if (typeof raw === "string") {
    const trimmed = raw.trim();
    if (!trimmed || trimmed === "{}") return "";
    try {
      return JSON.stringify(JSON.parse(trimmed), null, 2);
    } catch {
      return trimmed;
    }
  }
  if (typeof raw === "object" && Object.keys(raw).length === 0) return "";
  return JSON.stringify(raw, null, 2);
}

/** Parse extra_config textarea string into an object or return an error message. */
export function parseExtraConfigJson(text: string): {
  value: Record<string, any>;
  error: string | null;
} {
  const trimmed = text.trim();
  if (!trimmed) return { value: {}, error: null };
  try {
    const parsed = JSON.parse(trimmed);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return { value: {}, error: "扩展配置必须是合法的 JSON 对象（例如 {\"key\": \"value\"}）" };
    }
    return { value: parsed, error: null };
  } catch {
    return { value: {}, error: "JSON 格式无效，请检查引号与逗号" };
  }
}

export function normalizeSkill(raw: any): Skill {
  return {
    id: String(raw?.id ?? ""),
    slug: raw?.slug ?? "",
    name: String(raw?.name ?? ""),
    category: String(raw?.category ?? "通用"),
    description: String(raw?.description ?? ""),
    usage_hint: String(raw?.usage_hint ?? ""),
    kind: (["builtin", "http", "template"].includes(raw?.kind) ? raw.kind : "http") as SkillKind,
    builtin_key: raw?.builtin_key ?? "",
    triggers: normalizeTriggers(raw?.triggers),
    endpoint_url: raw?.endpoint_url ?? "",
    has_secret: Boolean(raw?.has_secret),
    can_edit: raw?.can_edit !== false,
    timeout_sec: typeof raw?.timeout_sec === "number" ? raw.timeout_sec : 15,
    allow_private_net: Boolean(raw?.allow_private_net),
    extra_config: raw?.extra_config ?? {},
    template_body: raw?.template_body ?? "",
    access_level: (["owner", "all", "vip"].includes(raw?.access_level)
      ? raw.access_level
      : "all") as SkillAccessLevel,
    daily_free_limit: Number(raw?.daily_free_limit ?? 0),
    vip_daily_limit: Number(raw?.vip_daily_limit ?? 0),
    cost_points: Number(raw?.cost_points ?? 0),
    deny_reply: String(raw?.deny_reply ?? ""),
    sort_order: Number(raw?.sort_order ?? 100),
    enabled: raw?.enabled !== false,
    show_in_menu: raw?.show_in_menu !== false,
    created_at: raw?.created_at,
    updated_at: raw?.updated_at,
  };
}

/** Check whether a customer currently has active VIP access. */
export function isCustomerVipActive(customer: Pick<Customer, "plan" | "vip_expires_at">, nowSec = Date.now() / 1000): boolean {
  if (customer.plan !== "vip") return false;
  if (!customer.vip_expires_at) return true;
  return customer.vip_expires_at > nowSec;
}

export const skillsApi = {
  // Skills CRUD
  list: async () => {
    const res = await request<{ skills: any[] | null }>("/api/skills");
    return (res.skills || []).map(normalizeSkill);
  },
  create: async (input: SkillInput) => {
    const res = await request<{ skill: any }>("/api/skills", {
      method: "POST",
      body: JSON.stringify(input),
    });
    return normalizeSkill(res.skill);
  },
  update: async (id: string, input: Partial<SkillInput>) => {
    const res = await request<{ skill: any }>(`/api/skills/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    });
    return normalizeSkill(res.skill);
  },
  delete: (id: string) =>
    request<{ ok: boolean }>(`/api/skills/${encodeURIComponent(id)}`, { method: "DELETE" }),
  test: (id: string, payload: SkillTestRequest) =>
    request<SkillTestResponse>(`/api/skills/${encodeURIComponent(id)}/test`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),

  // Bot skill bindings & menu preview
  listBotSkills: async (botId: string) => {
    const res = await request<{ skills: BotSkillBinding[] | null }>(
      `/api/bots/${encodeURIComponent(botId)}/skills`,
    );
    return res.skills || [];
  },
  setBotSkill: (botId: string, skillId: string, enabled: boolean) =>
    request<{ bot_skill: BotSkillBinding }>(
      `/api/bots/${encodeURIComponent(botId)}/skills/${encodeURIComponent(skillId)}`,
      {
        method: "PUT",
        body: JSON.stringify({ enabled }),
      },
    ),
  menuPreview: (botId: string, role: SkillPreviewRole = "free") =>
    request<{ menu: string }>(
      `/api/bots/${encodeURIComponent(botId)}/menu-preview?${new URLSearchParams({ role })}`,
    ),
};

export const customersApi = {
  list: (params: { bot_id?: string; q?: string; plan?: string; limit?: number; offset?: number }) => {
    const qs = new URLSearchParams();
    if (params.bot_id) qs.set("bot_id", params.bot_id);
    if (params.q) qs.set("q", params.q);
    if (params.plan) qs.set("plan", params.plan);
    if (params.limit != null) qs.set("limit", String(params.limit));
    if (params.offset != null) qs.set("offset", String(params.offset));
    return request<{ customers: Customer[] | null; total: number }>(`/api/customers?${qs}`).then(
      (res) => ({
        customers: res.customers || [],
        total: res.total ?? (res.customers?.length || 0),
      }),
    );
  },
  update: (id: string, data: CustomerUpdateInput) =>
    request<{ customer: Customer }>(`/api/customers/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(data),
    }),

  // Redemption Codes
  listCodes: (params: { bot_id?: string; limit?: number; offset?: number }) => {
    const qs = new URLSearchParams();
    if (params.bot_id) qs.set("bot_id", params.bot_id);
    if (params.limit != null) qs.set("limit", String(params.limit));
    if (params.offset != null) qs.set("offset", String(params.offset));
    return request<{ codes: RedemptionCode[] | null; total: number }>(
      `/api/redemption-codes?${qs}`,
    ).then((res) => ({
      codes: res.codes || [],
      total: res.total ?? (res.codes?.length || 0),
    }));
  },
  batchCreateCodes: (input: BatchRedemptionCodesInput) =>
    request<{ codes: Array<RedemptionCode | string> | null }>("/api/redemption-codes/batch", {
      method: "POST",
      body: JSON.stringify(input),
    }).then((res) => res.codes || []),
  deleteCode: (id: string) =>
    request<{ ok: boolean }>(`/api/redemption-codes/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  // Usage Logs
  listUsage: (params: { bot_id?: string; customer_id?: string; skill_id?: string; limit?: number }) => {
    const qs = new URLSearchParams();
    if (params.bot_id) qs.set("bot_id", params.bot_id);
    if (params.customer_id) qs.set("customer_id", params.customer_id);
    if (params.skill_id) qs.set("skill_id", params.skill_id);
    if (params.limit != null) qs.set("limit", String(params.limit));
    return request<{ logs: SkillUsageLog[] | null }>(`/api/skill-usage?${qs}`).then(
      (res) => res.logs || [],
    );
  },
};

const EMPTY_ROUTER_SAMPLE_STATS: RouterSampleStats = {
  total: 0,
  verified: 0,
  corrected: 0,
  unreviewed: 0,
  rejected: 0,
};

export const routerApi = {
  simulate: (botId: string, payload: RouteTestRequest) =>
    request<RouteTestResponse>(`/api/bots/${encodeURIComponent(botId)}/route-test`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),

  listSamples: (params: RouterSamplesListParams = {}) => {
    const qs = new URLSearchParams();
    if (params.bot_id) qs.set("bot_id", params.bot_id);
    if (params.route_source) qs.set("route_source", params.route_source);
    if (params.label_status) qs.set("label_status", params.label_status);
    if (params.limit != null) qs.set("limit", String(params.limit));
    if (params.offset != null) qs.set("offset", String(params.offset));
    const suffix = qs.toString();
    return request<{
      samples: RouterSample[] | null;
      total: number;
      stats?: RouterSampleStats;
    }>(`/api/router-samples${suffix ? `?${suffix}` : ""}`).then((res) => ({
      samples: res.samples || [],
      total: res.total ?? (res.samples?.length || 0),
      stats: res.stats ?? { ...EMPTY_ROUTER_SAMPLE_STATS, total: res.total ?? 0 },
    }));
  },

  labelSample: (id: number, payload: RouterSampleLabelInput) =>
    request<{ sample: RouterSample }>(`/api/router-samples/${encodeURIComponent(String(id))}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),

  deleteSample: (id: number) =>
    request<{ ok: boolean }>(`/api/router-samples/${encodeURIComponent(String(id))}`, {
      method: "DELETE",
    }),

  exportUrl: (params: RouterSampleExportParams = {}) => {
    const qs = new URLSearchParams();
    if (params.bot_id) qs.set("bot_id", params.bot_id);
    if (params.only_good !== undefined) qs.set("only_good", String(params.only_good));
    if (params.include_fast_path !== undefined) {
      qs.set("include_fast_path", String(params.include_fast_path));
    }
    const suffix = qs.toString();
    return suffix ? `/api/router-samples/export?${suffix}` : "/api/router-samples/export";
  },
};
