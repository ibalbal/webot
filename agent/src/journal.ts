import { randomUUID } from "node:crypto";
import { mkdir, open, readFile, rm, stat } from "node:fs/promises";
import { resolve } from "node:path";
import { atomicJSON, digest } from "./config.js";
import type { Envelope, LocalTask } from "./types.js";

interface State {
  version: 1; seq: number; tasks: Record<string, LocalTask>;
  identity?: { server: string; device_id: string };
  outbox: Envelope[]; inbox: Record<string, { fingerprint: string; at: number }>;
  sessions: Record<string, { provider_id: string; engine: string; workspace: string }>;
}
export function boundedText(text: string, bytes = 48000): string {
  if (Buffer.byteLength(text) <= bytes) return text;
  return Buffer.from(text).subarray(0, bytes - 30).toString("utf8").replace(/\uFFFD$/, "") + "\n[output truncated]";
}
export function* textChunks(text: string, size = 4000): Generator<string> {
  for (let start = 0; start < text.length;) {
    let end = Math.min(text.length, start + size);
    if (end < text.length && /[\uD800-\uDBFF]/.test(text[end - 1]) && /[\uDC00-\uDFFF]/.test(text[end])) end--;
    yield text.slice(start, end); start = end;
  }
}
export function eventFingerprint(e: Envelope): string {
  // Reconnect rewrites only the transport epoch, not the operation identity.
  return digest(JSON.stringify({ type: e.type, task_id: e.task_id, session_id: e.session_id, data: e.data }));
}
export class Journal {
  private state: State;
  private tail: Promise<unknown> = Promise.resolve();
  private constructor(private file: string, state: State) { this.state = state; }
  static async open(dir: string): Promise<Journal> {
    await mkdir(dir, { recursive: true, mode: 0o700 });
    if (((await stat(dir)).mode & 0o077) !== 0) throw new Error("Agent state directory must have mode 700");
    const file = resolve(dir, "journal.json");
    let state: State;
    try {
      if (((await stat(file)).mode & 0o077) !== 0) throw new Error("Journal must have mode 600");
      const data = await readFile(file, "utf8");
      if (Buffer.byteLength(data) > 16 * 1024 * 1024) throw new Error("Agent journal exceeds capacity");
      state = JSON.parse(data) as State;
      if (state.version !== 1 || !state.tasks || !state.outbox || !state.inbox || !state.sessions || !Number.isSafeInteger(state.seq)) throw new Error("Invalid journal; restore its backup before starting");
    } catch (e) {
      if ((e as NodeJS.ErrnoException).code !== "ENOENT") throw e;
      state = { version: 1, seq: 0, tasks: {}, outbox: [], inbox: {}, sessions: {} };
    }
    return new Journal(file, state);
  }
  snapshot(): State { return structuredClone(this.state); }
  async bindIdentity(server: string, device_id: string): Promise<void> {
    await this.transaction(s => {
      if (s.identity && (s.identity.server !== server || s.identity.device_id !== device_id)) throw new Error("Journal belongs to a different server/device; use a new state directory");
      if (!s.identity && (Object.keys(s.tasks).length || s.outbox.length)) throw new Error("Unbound journal cannot be reassigned; use a new state directory");
      s.identity = { server, device_id };
    });
  }
  async transaction<T>(fn: (s: State) => T): Promise<T> {
    const operation = this.tail.then(async () => {
      const next = structuredClone(this.state);
      const result = fn(next);
      if (Buffer.byteLength(JSON.stringify(next)) > 16 * 1024 * 1024) throw new Error("Agent journal capacity reached; reconnect to flush pending events");
      await atomicJSON(this.file, next);
      this.state = next;
      return result;
    });
    this.tail = operation.catch(() => {});
    return operation;
  }
  append(s: State, type: string, data: Record<string, unknown>, task?: LocalTask): Envelope {
    const e: Envelope = { v: 1, type, event_id: randomUUID(), device_id: "", epoch: "", seq: ++s.seq, data };
    if (task) { e.task_id = task.task_id; e.session_id = task.session_id; }
    s.outbox.push(e); return e;
  }
  async emit(type: string, data: Record<string, unknown>, task?: LocalTask): Promise<void> {
    await this.transaction(s => { this.append(s, type, data, task); });
  }
  async ack(eventID: string): Promise<void> {
    await this.transaction(s => { s.outbox = s.outbox.filter(e => e.event_id !== eventID); });
  }
  async prune(now = Math.floor(Date.now() / 1000)): Promise<void> {
    await this.transaction(s => {
      for (const [id, t] of Object.entries(s.tasks)) {
        if (["succeeded", "failed", "canceled", "unknown"].includes(t.state) && t.updated_at < now - 7 * 86400 && !s.outbox.some(e => e.task_id === id)) delete s.tasks[id];
      }
      for (const [id, e] of Object.entries(s.inbox)) if (e.at < now - 7 * 86400) delete s.inbox[id];
    });
  }
}

/** Directory creation is atomic. Never steal a lock from a live/reused PID. */
export async function acquireLock(dir: string): Promise<() => Promise<void>> {
  await mkdir(dir, { recursive: true, mode: 0o700 });
  const lock = resolve(dir, "run.lock");
  async function claim(): Promise<void> {
    await mkdir(lock, { mode: 0o700 });
    const f = await open(resolve(lock, "pid"), "wx", 0o600);
    try { await f.writeFile(String(process.pid)); await f.sync(); } finally { await f.close(); }
  }
  try { await claim(); }
  catch (e) {
    if ((e as NodeJS.ErrnoException).code !== "EEXIST") throw e;
    const raw = await readFile(resolve(lock, "pid"), "utf8").catch(() => "");
    const pid = Number(raw);
    if (!Number.isSafeInteger(pid) || pid < 1) throw new Error("Agent lock is incomplete; verify no Agent is running before removing run.lock");
    let alive = true;
    try { process.kill(pid, 0); } catch (error) { alive = (error as NodeJS.ErrnoException).code !== "ESRCH"; }
    if (alive) throw new Error("An Agent already holds this state directory");
    await rm(lock, { recursive: true }); await claim();
  }
  return async () => { await rm(lock, { recursive: true, force: true }); };
}
