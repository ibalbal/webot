import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve } from "node:path";
import { randomUUID } from "node:crypto";
import { WebSocketServer } from "ws";
import { Journal } from "../src/journal.js";
import { Runtime } from "../src/runtime.js";
import { Transport } from "../src/transport.js";
import type { Adapter, Config, Envelope } from "../src/types.js";

test("actual WS contract drains old seq before new hello and executes duplicate submit once", { timeout: 15000 }, async () => {
  const root = await realpath(await mkdtemp(resolve(tmpdir(), "webot-agent-ws-")));
  const state = resolve(root, "state"), workspace = resolve(root, "workspace");
  await mkdir(state, { mode: 0o700 }); await mkdir(workspace);
  const server = new WebSocketServer({ host: "127.0.0.1", port: 0 });
  await new Promise<void>((resolve, reject) => { server.once("listening", resolve); server.once("error", reject); });
  const port = (server.address() as { port: number }).port;
  const config: Config = { version: 1, server: `http://127.0.0.1:${port}`, device_id: "d1", device_token: "synthetic-key", workspaces: { project: { path: workspace, policy: "read-only" } } };
  let calls = 0, dispatched = false;
  const adapter: Adapter = { probe: async () => ({ available: true, supports_approval: true }), run: async ctx => { calls++; await ctx.onSession("thread1"); await ctx.onOutput("hello"); return { status: "succeeded", provider_session_id: "thread1", output: "hello" }; } };
  const journal = await Journal.open(state), runtime = new Runtime(config, journal, state, { codex: adapter, claude: adapter });
  const controller = new AbortController(), seen: Envelope[] = [];
  await runtime.initialize(); await journal.emit("device.hello", { agent_version: "previous", capabilities: {}, workspaces: [] });
  const oldEventID = journal.snapshot().outbox[0].event_id;
  server.on("connection", (ws, request) => {
    assert.equal(request.headers.authorization, "Bearer synthetic-key");
    const epoch = randomUUID();
    const send = (type: string, data: Record<string, unknown>, extra: Partial<Envelope> = {}) => ws.send(JSON.stringify({ v: 1, type, event_id: randomUUID(), device_id: "d1", epoch, seq: 0, data, ...extra }));
    send("device.welcome", { protocol_version: 1 });
    ws.on("message", raw => {
      const e = JSON.parse(raw.toString()) as Envelope;
      assert.equal(e.epoch, epoch); assert.equal(e.device_id, "d1");
      if (e.seq > 0) { seen.push(e); send("event.ack", { event_id: e.event_id }); }
      if (e.type === "device.hello" && !dispatched) {
        dispatched = true; send("state.sync", { tasks: [], approvals: [] });
        const task = { event_id: "submit:t1", task_id: "t1", session_id: "s1" };
        const data = { engine: "codex", workspace: "project", policy: "read-only", prompt: "hello", expires_at: Math.floor(Date.now() / 1000) + 60, timeout_seconds: 10 };
        send("task.submit", data, task); send("task.submit", data, task);
      }
      if (e.type === "task.completed") controller.abort();
    });
  });
  try {
    await new Transport(runtime).run(controller.signal);
    assert.equal(calls, 1); assert.equal(seen[0].event_id, oldEventID);
    assert.deepEqual(seen.filter(e => e.type === "device.hello").map(e => e.seq), [1, 2]);
    const unique = [...new Map(seen.map(e => [e.event_id, e])).values()];
    assert.deepEqual(unique.map(e => e.seq), unique.map(e => e.seq).sort((a, b) => a - b));
    assert.equal(journal.snapshot().tasks.t1.state, "succeeded");
  } finally {
    controller.abort(); for (const client of server.clients) client.terminate();
    await new Promise<void>(resolve => server.close(() => resolve())); await rm(root, { recursive: true, force: true });
  }
});
