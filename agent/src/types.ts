export type Policy = "read-only" | "workspace-write";
export type Engine = "codex" | "claude";
export interface Workspace { path: string; policy: Policy }
export interface Config {
  version: 1;
  server?: string;
  device_id?: string;
  device_token?: string;
  name?: string;
  allow_private_http?: boolean;
  workspaces: Record<string, Workspace>;
}
export interface Envelope {
  v: 1; type: string; event_id: string; device_id: string; epoch: string; seq: number;
  task_id?: string; session_id?: string; data: Record<string, unknown>;
}
export interface TaskInput {
  task_id: string; session_id: string; engine: Engine; workspace: string;
  prompt: string; policy: Policy; provider_session_id?: string; expires_at: number;
  timeout_seconds: number;
  attachments?: Attachment[];
}
export type AttachmentKind = "image" | "file" | "video" | "voice";
export interface Attachment {
  id: string; name: string; kind: AttachmentKind; mime_type: string; size: number; sha256?: string;
}
export interface LocalAttachment extends Attachment { path: string }
export interface PublishedFile { id: string; name: string; status: string }
export type TaskState = "accepted" | "starting" | "running" | "waiting_approval" |
  "succeeded" | "failed" | "canceled" | "unknown";
export interface LocalTask extends TaskInput {
  state: TaskState; updated_at: number; output: string; provider_session_id?: string;
  cancel_requested?: boolean; error?: string;
  approval_count?: number;
}
export interface AdapterContext {
  cwd: string; policy: Policy; prompt: string; provider_session_id?: string;
  signal: AbortSignal;
  attachments?: LocalAttachment[];
  priorAttachments?: LocalAttachment[];
  publishFile?: (path: string) => Promise<PublishedFile>;
  onSession(id: string): Promise<void>;
  onOutput(text: string): Promise<void>;
  approve(summary: string, requestId: string): Promise<boolean>;
}
export interface AdapterResult { status: "succeeded" | "canceled"; provider_session_id: string; output: string }
export interface Capability { available: boolean; supports_approval: boolean; supports_attachments?: boolean; version?: string; error?: string }
export interface Adapter { probe(): Promise<Capability>; run(ctx: AdapterContext): Promise<AdapterResult> }
export class UnknownExecutionError extends Error {}
