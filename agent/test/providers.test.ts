import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, rm, realpath } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve } from "node:path";
import { CodexAdapter, codexArguments } from "../src/codex.js";
import { ClaudeAdapter } from "../src/claude.js";
import { RPC, type RPCMessage } from "../src/rpc.js";
import type { AdapterContext } from "../src/types.js";
import type { query, SDKMessage } from "@anthropic-ai/claude-agent-sdk";

class FakeRPC {
  onNotification: (m: RPCMessage) => void = () => {};
  onRequest: (m: RPCMessage) => Promise<unknown> = async () => ({});
  onClose: () => void = () => {};
  requests: Array<{ method: string; params: any }> = [];
  closed = false;
  constructor(private cwd: string, private terminal = "completed", private profile = "webot-agent") {}
  notify() {}
  close() { this.closed = true; }
  async request(method: string, params: any) {
    this.requests.push({ method, params });
    if (method === "initialize") return { userAgent: "fake" };
    if (method === "config/read") return { config: { mcp_servers: {}, apps: { _default: { enabled: false } } } };
    if (method === "thread/start" || method === "thread/resume") return { thread: { id: "owned-thread" }, activePermissionProfile: { id: this.profile }, cwd: this.cwd, approvalsReviewer: "user" };
    if (method === "turn/start") {
      queueMicrotask(() => {
        this.onNotification({ method: "turn/started", params: { threadId: "owned-thread", turn: { id: "turn1" } } });
        this.onNotification({ method: "item/agentMessage/delta", params: { threadId: "owned-thread", delta: "hello" } });
        if (this.terminal !== "wait") this.onNotification({ method: "turn/completed", params: { threadId: "owned-thread", turn: { id: "turn1", status: this.terminal } } });
      });
      return { turn: { id: "turn1" } };
    }
    if (method === "turn/interrupt") {
      queueMicrotask(() => this.onNotification({ method: "turn/completed", params: { threadId: "owned-thread", turn: { id: "turn1", status: "interrupted" } } })); return {};
    }
    throw new Error("Unknown fake RPC");
  }
}
function context(cwd: string, signal = new AbortController().signal): AdapterContext {
  return { cwd, policy: "read-only", prompt: "test", signal, onSession: async () => {}, onOutput: async () => {}, approve: async () => false };
}
test("Codex starts and resumes with explicit restricted profile, precise thread and terminal status", async () => {
  const cwd = "/private/tmp/synthetic-workspace";
  const rpc = new FakeRPC(cwd);
  const adapter = new CodexAdapter("codex", () => rpc as unknown as RPC);
  const ctx = { ...context(cwd), provider_session_id: "owned-thread" };
  const result = await adapter.run(ctx);
  assert.equal(result.output, "hello"); assert.equal(result.status, "succeeded"); assert.equal(rpc.closed, true);
  const resume = rpc.requests.find(r => r.method === "thread/resume")!;
  assert.equal(resume.params.threadId, "owned-thread"); assert.equal(resume.params.permissions, "webot-agent");
  assert.equal(rpc.requests.find(r => r.method === "turn/start")?.params.permissions, "webot-agent");
  assert.ok(codexArguments(cwd, "read-only").some(arg => arg.startsWith('permissions.webot-agent.filesystem={":root"="deny",":minimal"="read",":tmpdir"="deny",":slash_tmp"="deny","/private/tmp/synthetic-workspace"="read"')));
});
test("Codex refuses changed permission provenance and failed terminal turns", async () => {
  const cwd = "/private/tmp/synthetic-workspace";
  await assert.rejects(new CodexAdapter("codex", () => new FakeRPC(cwd, "completed", ":workspace") as unknown as RPC).run(context(cwd)), /required local permission/);
  await assert.rejects(new CodexAdapter("codex", () => new FakeRPC(cwd, "failed") as unknown as RPC).run(context(cwd)), /unsuccessful terminal/);
});
test("Codex interrupt RPC ACK alone is not success; confirmed interrupted terminal becomes canceled", async () => {
  const cwd = "/private/tmp/synthetic-workspace", rpc = new FakeRPC(cwd, "wait"), signal = new AbortController();
  const ctx = context(cwd, signal.signal); ctx.onOutput = async () => { signal.abort(); };
  const result = await new CodexAdapter("codex", () => rpc as unknown as RPC).run(ctx);
  assert.equal(result.status, "canceled"); assert.ok(rpc.requests.some(r => r.method === "turn/interrupt"));
});
test("Codex denies command escalation and gives exact file paths/diff for a bounded file approval", async () => {
  const cwd = await realpath(await mkdtemp(resolve(tmpdir(), "webot-provider-")));
  try {
    const rpc = new FakeRPC(cwd, "wait"), signal = new AbortController();
    let approveSummary = "";
    const ctx = { ...context(cwd, signal.signal), policy: "workspace-write" as const, approve: async (summary: string) => { approveSummary = summary; return true; } };
    ctx.onOutput = async () => {
      assert.deepEqual(await rpc.onRequest({ id: 41, method: "item/commandExecution/requestApproval", params: { threadId: "owned-thread", turnId: "turn1", command: "unsafe" } }), { decision: "decline" });
      rpc.onNotification({ method: "item/started", params: { threadId: "owned-thread", turnId: "turn1", item: { type: "fileChange", id: "file1", changes: [{ path: resolve(cwd, "a.txt"), kind: "add", diff: "+hello" }] } } });
      // Allow the notification queue to process after this output callback exits.
      setTimeout(() => { void rpc.onRequest({ id: 42, method: "item/fileChange/requestApproval", params: { threadId: "owned-thread", turnId: "turn1", itemId: "file1" } }).then(result => { assert.deepEqual(result, { decision: "accept" }); signal.abort(); }); }, 5);
    };
    // Avoid waiting on a permission callback from inside its own notification queue.
    const realOnOutput = ctx.onOutput;
    ctx.onOutput = async () => { setTimeout(() => { void realOnOutput(""); }, 0); };
    const result = await new CodexAdapter("codex", () => rpc as unknown as RPC).run(ctx);
    assert.equal(result.status, "canceled"); assert.match(approveSummary, /a.txt/); assert.match(approveSummary, /\+hello/);
  } finally { await rm(cwd, { recursive: true, force: true }); }
});
test("Claude SDK uses streaming input and a successful result, no raw provider errors", async () => {
  let options: any;
  const factory = ((args: any) => {
    assert.equal(typeof args.prompt[Symbol.asyncIterator], "function"); options = args.options;
    async function* stream() {
      yield { type: "system", subtype: "init", session_id: "claude-owned" } as SDKMessage;
      yield { type: "result", subtype: "success", is_error: false, result: "done" } as SDKMessage;
    }
    const q = stream() as any; q.close = () => {}; q.interrupt = async () => {}; return q;
  }) as typeof query;
  const result = await new ClaudeAdapter(factory).run(context("/private/tmp/synthetic-workspace"));
  assert.equal(result.provider_session_id, "claude-owned"); assert.equal(result.output, "done");
  assert.deepEqual(options.tools, []); assert.deepEqual(options.settingSources, []); assert.equal(options.permissionMode, "default");
});

test("Codex fileChange approval supports relative/absolute paths, item/updated fallback, direct params, and declines escapes", async () => {
  const root = await realpath(await mkdtemp(resolve(tmpdir(), "webot-codex-fc-")));
  const cwd = resolve(root, "ws"), outside = resolve(root, "outside");
  await mkdir(cwd); await mkdir(outside);
  try {
    const rpc = new FakeRPC(cwd, "wait"), signal = new AbortController();
    const summaries: string[] = [];
    const ctx = { ...context(cwd, signal.signal), policy: "workspace-write" as const, approve: async (summary: string) => { summaries.push(summary); return true; } };
    ctx.onOutput = async () => {
      setTimeout(() => {
        void (async () => {
          // 1. item/started with empty changes, populated by item/updated with relative path
          rpc.onNotification({ method: "item/started", params: { threadId: "owned-thread", turnId: "turn1", item: { type: "fileChange", id: "fc-updated", changes: [] } } });
          rpc.onNotification({ method: "item/updated", params: { threadId: "owned-thread", turnId: "turn1", item: { type: "fileChange", id: "fc-updated", changes: [{ path: "sub/rel.txt", kind: "add", diff: "+rel" }] } } });
          await new Promise(r => setTimeout(r, 10));
          assert.deepEqual(await rpc.onRequest({ id: 51, method: "item/fileChange/requestApproval", params: { threadId: "owned-thread", turnId: "turn1", itemId: "fc-updated" } }), { decision: "accept" });

          // 2. Direct changes in request params with absolute path
          assert.deepEqual(await rpc.onRequest({ id: 52, method: "item/fileChange/requestApproval", params: { threadId: "owned-thread", turnId: "turn1", itemId: "fc-direct", changes: [{ path: resolve(cwd, "abs.txt"), kind: "update", diff: "+abs" }] } }), { decision: "accept" });

          // 3. Path escaping workspace must be cleanly declined
          assert.deepEqual(await rpc.onRequest({ id: 53, method: "item/fileChange/requestApproval", params: { threadId: "owned-thread", turnId: "turn1", itemId: "fc-escape", changes: [{ path: resolve(outside, "leak.txt"), kind: "add", diff: "+leak" }] } }), { decision: "decline" });
          assert.deepEqual(await rpc.onRequest({ id: 54, method: "item/fileChange/requestApproval", params: { threadId: "owned-thread", turnId: "turn1", itemId: "fc-rel-escape", changes: [{ path: "../outside/leak.txt", kind: "add", diff: "+leak" }] } }), { decision: "decline" });

          signal.abort();
        })();
      }, 0);
    };
    const result = await new CodexAdapter("codex", () => rpc as unknown as RPC).run(ctx);
    assert.equal(result.status, "canceled");
    assert.equal(summaries.length, 2);
    assert.match(summaries[0], /sub\/rel\.txt/);
    assert.match(summaries[1], /abs\.txt/);
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("Codex informs model when workspace is read-only so user gets clear instructions", async () => {
  const cwd = "/private/tmp/synthetic-workspace";
  const rpc = new FakeRPC(cwd);
  await new CodexAdapter("codex", () => rpc as unknown as RPC).run(context(cwd));
  const turn = rpc.requests.find(r => r.method === "turn/start")!;
  const text = turn.params.input.find((i: any) => i.type === "text").text;
  assert.match(text, /read-only/);
  assert.match(text, /workspace policy/);
});
