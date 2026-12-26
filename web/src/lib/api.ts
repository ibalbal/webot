import type { BotDiagnostics } from "./bot-diagnostics";

export type FallbackMode = "ai_router" | "menu" | "ai" | "reply" | "silent";

export interface Bot {
  id: string;
  name: string;
  display_name: string;
  provider: string;
  status: string;
  can_send: boolean;
  send_disabled_reason?: string;
  ai_enabled: boolean;
  ai_model: string;
  ai_control_enabled?: boolean;
  menu_header?: string;
  menu_footer?: string;
  fallback_mode?: FallbackMode | string;
  fallback_reply?: string;
  msg_count: number;
  reminder_hours: number;
  last_msg_at?: number;
  last_reminded_at?: number;
  created_at: number;
  extra?: Record<string, any>;
}

export interface OverviewStats {
  bots_total: number;
  bots_online: number;
  skills_enabled: number;
  customers_total: number;
  customers_vip: number;
  today_calls: number;
  today_denied: number;
}

export interface SendTokenInfo {
  enabled: boolean;
  suffix?: string;
  created_at?: number;
}

export type SendJobStatus = "queued" | "preparing" | "sending" | "accepted" | "failed" | "unknown";
export interface SendJob {
  id: string;
  installation_id?: string;
  bot_id?: string;
  status: SendJobStatus;
  attempts: number;
  http_status: number;
  result: { error?: string; client_id?: string; trace_id?: string; history_saved?: boolean };
  created_at: number;
  updated_at: number;
  available_at: number;
  expires_at: number;
}

export function botDisplayName(bot: Pick<Bot, "display_name" | "name">): string {
  return bot.display_name || bot.name;
}

export interface AIConfigInput {
  base_url?: string;
  api_key?: string;
  model?: string;
  system_prompt?: string;
  max_history?: string;
  hide_thinking?: string;
  strip_markdown?: string;
  available_models?: string;
  custom_headers?: string;
}

export interface AIConnectionTest {
  ok: boolean;
  category:
    | "success"
    | "authentication"
    | "model"
    | "timeout"
    | "network"
    | "upstream"
    | "response";
  message: string;
  elapsed_ms: number;
}

export interface RouterConfig {
  enabled: boolean;
  configured: boolean;
  base_url: string;
  api_key: string;
  has_api_key: boolean;
  model: string;
  timeout_ms: number;
  system_prompt: string;
}

export interface RouterConfigInput {
  enabled?: boolean;
  base_url?: string;
  api_key?: string;
  model?: string;
  timeout_ms?: number;
  system_prompt?: string;
}

export interface BotUpdateInput {
  name?: string;
  display_name?: string;
  reminder_hours?: number;
  menu_header?: string;
  menu_footer?: string;
  fallback_mode?: string;
  fallback_reply?: string;
}

export async function request<T>(url: string, options?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...options?.headers },
    ...options,
  });
  if (res.status === 401) {
    const path = window.location.pathname;
    const isPublic = path === "/";
    if (!isPublic) {
      window.location.href = "/login";
    }
    throw new Error("unauthorized");
  }
  let data: any;
  try {
    data = await res.json();
  } catch {
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    throw new Error("invalid response");
  }
  if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
  return data as T;
}

export const api = {
  // Auth
  register: (username: string, password: string) =>
    request("/api/auth/register", { method: "POST", body: JSON.stringify({ username, password }) }),
  login: (username: string, password: string) =>
    request("/api/auth/login", { method: "POST", body: JSON.stringify({ username, password }) }),
  logout: () => request("/api/auth/logout", { method: "POST" }),
  me: () =>
    request<{
      id: string;
      username: string;
      display_name: string;
      role: string;
      email?: string;
      has_password: boolean;
      has_passkey: boolean;
    }>("/api/me"),
  info: () => request<{ ai: boolean; registration_enabled: boolean; version: string }>("/api/info"),

  // Overview
  overviewStats: () => request<OverviewStats>("/api/overview/stats"),

  // Passkeys
  listPasskeys: () => request<any[]>("/api/me/passkeys"),
  passkeyBindBegin: () => request<any>("/api/me/passkeys/register/begin", { method: "POST" }),
  passkeyBindFinishRaw: (body: string, name?: string) =>
    fetch(`/api/me/passkeys/register/finish${name ? `?name=${encodeURIComponent(name)}` : ""}`, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body,
    }).then(async (r) => {
      if (!r.ok) throw new Error((await r.json()).error);
    }),
  deletePasskey: (id: string) => request(`/api/me/passkeys/${id}`, { method: "DELETE" }),
  renamePasskey: (id: string, name: string) =>
    request(`/api/me/passkeys/${id}`, { method: "PATCH", body: JSON.stringify({ name }) }),

  // Profile
  updateProfile: (data: { display_name?: string; email?: string }) =>
    request("/api/me/profile", { method: "PUT", body: JSON.stringify(data) }),
  updateUsername: (username: string) =>
    request("/api/me/username", { method: "PUT", body: JSON.stringify({ username }) }),
  changePassword: (data: { old_password: string; new_password: string }) =>
    request("/api/me/password", { method: "PUT", body: JSON.stringify(data) }),

  // Bots
  listBots: () => request<Bot[]>("/api/bots"),
  botDiagnostics: (botId: string) =>
    request<BotDiagnostics>(`/api/bots/${encodeURIComponent(botId)}/diagnostics`),
  sendTokenInfo: (id: string, signal: AbortSignal) =>
    request<SendTokenInfo>(`/api/bots/${encodeURIComponent(id)}/send-token`, { signal, cache: "no-store" }),
  issueSendToken: (id: string, replace: boolean) =>
    request<SendTokenInfo & { token: string }>(`/api/bots/${encodeURIComponent(id)}/send-token`, {
      method: replace ? "PUT" : "POST",
    }),
  revokeSendToken: (id: string) =>
    request(`/api/bots/${encodeURIComponent(id)}/send-token`, { method: "DELETE" }),
  listSendJobs: (botId: string, status = "", cursor = "") => {
    const query = new URLSearchParams({ limit: "25" });
    if (status) query.set("status", status);
    if (cursor) query.set("cursor", cursor);
    return request<{ items: SendJob[]; next_cursor: string }>(
      `/api/bots/${encodeURIComponent(botId)}/send-jobs?${query}`,
    );
  },
  bindStart: () =>
    request<{ session_id: string; qr_url: string }>("/api/bots/bind/start", { method: "POST" }),
  reconnectBot: (id: string) =>
    request(`/api/bots/${encodeURIComponent(id)}/reconnect`, { method: "POST" }),
  deleteBot: (id: string) =>
    request(`/api/bots/${encodeURIComponent(id)}`, { method: "DELETE" }),
  updateBot: (id: string, data: BotUpdateInput) =>
    request(`/api/bots/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(data),
    }),
  setBotAI: (botId: string, enabled: boolean) =>
    request(`/api/bots/${encodeURIComponent(botId)}/ai`, {
      method: "PUT",
      body: JSON.stringify({ enabled }),
    }),
  setBotAIModel: (botId: string, model: string) =>
    request(`/api/bots/${encodeURIComponent(botId)}/ai_model`, {
      method: "PUT",
      body: JSON.stringify({ model }),
    }),
  setBotAIControl: (botId: string, enabled: boolean) =>
    request<{ ok: boolean }>(`/api/bots/${encodeURIComponent(botId)}/ai-control`, {
      method: "PUT",
      body: JSON.stringify({ enabled }),
    }),

  // Messages (under bots)
  messages: (botId: string, limit = 30, cursor?: string) =>
    request<{
      messages: any[];
      next_cursor: string;
      has_more: boolean;
      can_send?: boolean;
      send_disabled_reason?: string;
    }>(
      `/api/bots/${encodeURIComponent(botId)}/messages?limit=${limit}${cursor ? "&cursor=" + encodeURIComponent(cursor) : ""}`,
    ),
  sendMessage: (botId: string, data: any) =>
    request(`/api/bots/${encodeURIComponent(botId)}/send`, {
      method: "POST",
      body: JSON.stringify(data),
    }),

  // Public: available models list (all authenticated users)
  getAvailableModels: () => request<string[]>("/api/config/ai/available_models"),

  // Admin: AI config
  getAIConfig: () => request<any>("/api/admin/config/ai"),
  setAIConfig: (data: AIConfigInput) =>
    request("/api/admin/config/ai", { method: "PUT", body: JSON.stringify(data) }),
  testAIConfig: (data: AIConfigInput) =>
    request<AIConnectionTest>("/api/admin/config/ai/test", {
      method: "POST",
      body: JSON.stringify(data),
    }),
  deleteAIConfig: () => request("/api/admin/config/ai", { method: "DELETE" }),

  // Admin: AI Intent Router config
  getRouterConfig: () => request<RouterConfig>("/api/admin/config/router"),
  setRouterConfig: (data: RouterConfigInput) =>
    request("/api/admin/config/router", { method: "PUT", body: JSON.stringify(data) }),
  testRouterConfig: (data: RouterConfigInput) =>
    request<AIConnectionTest>("/api/admin/config/router/test", {
      method: "POST",
      body: JSON.stringify(data),
    }),
  deleteRouterConfig: () => request("/api/admin/config/router", { method: "DELETE" }),

  // Registration config
  getRegistrationConfig: () => request<{ enabled: string }>("/api/admin/config/registration"),
  setRegistrationConfig: (data: { enabled: string }) =>
    request<any>("/api/admin/config/registration", { method: "PUT", body: JSON.stringify(data) }),

  // Admin: Users
  listUsers: () => request<any[]>("/api/admin/users"),
  createUser: (data: { username: string; password: string; role?: string }) =>
    request("/api/admin/users", { method: "POST", body: JSON.stringify(data) }),
  updateUserRole: (id: string, role: string) =>
    request(`/api/admin/users/${encodeURIComponent(id)}/role`, {
      method: "PUT",
      body: JSON.stringify({ role }),
    }),
  updateUserStatus: (id: string, status: string) =>
    request(`/api/admin/users/${encodeURIComponent(id)}/status`, {
      method: "PUT",
      body: JSON.stringify({ status }),
    }),
  resetUserPassword: (id: string) =>
    request<{ password: string }>(`/api/admin/users/${encodeURIComponent(id)}/password`, {
      method: "PUT",
    }),
  deleteUser: (id: string) =>
    request(`/api/admin/users/${encodeURIComponent(id)}`, { method: "DELETE" }),
};
