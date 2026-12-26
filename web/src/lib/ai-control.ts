import { request, type Bot } from "./api";

export type AIPolicy = "read-only" | "workspace-write";

export interface AIConnection {
  id: string;
  bot_id: string;
  status: string;
  expires_at: number;
  name?: string;
  fingerprint?: string;
  device_id?: string;
  connection_token?: boolean;
}

export interface AIDevice {
  id: string;
  bot_id: string;
  name: string;
  status: "online" | "offline" | "revoked";
  last_seen: number;
  default_engine?: "codex" | "claude" | "";
  default_workspace?: string;
  capabilities: Record<
    string,
    { available: boolean; supports_approval: boolean; supports_attachments?: boolean }
  > | null;
  workspaces: { alias: string; policy: AIPolicy }[] | null;
}

export interface AIGrant {
  id: string;
  bot_id: string;
  sender_id: string;
  device_id: string;
  workspace: string;
  policy: AIPolicy;
  owner_default?: boolean;
}

export interface AIDeviceUpdate {
  name: string;
  default_engine: "codex" | "claude" | "";
  default_workspace: string;
}

export interface AISession {
  id: string;
  bot_id: string;
  sender_id: string;
  device_id: string;
  engine: string;
  workspace: string;
  updated_at: number;
}

export interface AITask {
  attachments?: AIAttachment[];
  artifacts?: AIArtifact[];
  id: string;
  bot_id: string;
  device_id: string;
  session_id: string;
  sender_id: string;
  engine: string;
  workspace: string;
  prompt: string;
  status: string;
  output: string;
  error: string;
  created_at: number;
  updated_at: number;
  notification_status: string;
  notification_job_id?: string;
}

export interface AIAttachment {
  id: string;
  name: string;
  kind: "image" | "file" | "video" | "voice";
  mime_type: string;
  size: number;
  sha256?: string;
}

export interface AIArtifact extends AIAttachment {
  status?: string;
  job_id?: string;
}

export interface AIApproval {
  id: string;
  task_id: string;
  summary: string;
  status: string;
  expires_at: number;
  allow: boolean;
}

export interface AIOverview {
  bots?: Bot[] | null;
  devices: AIDevice[] | null;
  grants: AIGrant[] | null;
  sessions?: AISession[] | null;
  tasks: AITask[] | null;
  connections: AIConnection[] | null;
}

export interface AIConnectTokenResponse {
  token: string;
  command: string;
  expires_at: number;
  transport?: string;
  connection_id?: string;
}

const itemPath = (type: string, id: string) => `/api/ai-control/${type}/${encodeURIComponent(id)}`;

/** Bot-scoped AI Control v2 API client; all management requests use the webot session. */
export const aiControlApi = {
  overview: (botId: string) =>
    request<AIOverview>(`/api/ai-control/overview?${new URLSearchParams({ bot_id: botId })}`),
  createConnectToken: (bot_id: string) =>
    request<AIConnectTokenResponse>("/api/ai-control/connect-token", {
      method: "POST",
      body: JSON.stringify({ bot_id }),
    }),
  approveConnection: (id: string) =>
    request<{ ok: boolean }>(`${itemPath("pairings", id)}/approve`, { method: "POST" }),
  deleteConnection: (id: string) =>
    request<{ ok: boolean }>(itemPath("pairings", id), { method: "DELETE" }),
  revokeDevice: (id: string) =>
    request<{ ok: boolean }>(itemPath("devices", id), { method: "DELETE" }),
  deleteDevice: (id: string) =>
    request<{ ok: boolean }>(`${itemPath("devices", id)}/record`, { method: "DELETE" }),
  updateDevice: (id: string, update: AIDeviceUpdate) =>
    request<{ device: AIDevice }>(itemPath("devices", id), {
      method: "PATCH",
      body: JSON.stringify(update),
    }),
  saveGrant: (grant: Omit<AIGrant, "id" | "owner_default">) =>
    request<{ grant: AIGrant }>("/api/ai-control/grants", {
      method: "PUT",
      body: JSON.stringify(grant),
    }),
  deleteGrant: (id: string) =>
    request<{ ok: boolean }>(itemPath("grants", id), { method: "DELETE" }),
  task: (id: string) =>
    request<{ task: AITask; approvals: AIApproval[] | null }>(itemPath("tasks", id)),
  cancelTask: (id: string) =>
    request<{ ok: boolean }>(`${itemPath("tasks", id)}/cancel`, { method: "POST" }),
  deleteTask: (id: string) => request<{ ok: boolean }>(itemPath("tasks", id), { method: "DELETE" }),
  resolveApproval: (id: string, allow: boolean) =>
    request<{ ok: boolean }>(`${itemPath("approvals", id)}/resolve`, {
      method: "POST",
      body: JSON.stringify({ allow }),
    }),
};
