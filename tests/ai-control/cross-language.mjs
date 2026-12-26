// Real Go API + SQLite and real TypeScript agent state/transport; fake model only.
// Launched by TestAIControlCrossLanguageRuntime, not a deployable service.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdtemp, mkdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { Journal } from "../../agent/dist/src/journal.js";
import { Runtime } from "../../agent/dist/src/runtime.js";
import { Transport } from "../../agent/dist/src/transport.js";
import WebSocket from "../../agent/node_modules/ws/wrapper.mjs";

let source = "";
for await (const chunk of process.stdin) source += chunk;
const fixture = JSON.parse(source);
const directory = await mkdtemp(resolve(tmpdir(), "webot-cross-runtime-"));
const clients = [];
const runs = [];
const delayedResults = new Map();
const longOutput = "a".repeat(3999) + "😀" + "结果".repeat(6000) + "FINAL-TAIL";
async function http(method, path, body, cookie = fixture.session, expected = 200) {
  const response = await fetch(new URL(path, fixture.server), {
    method, headers: { "Content-Type": "application/json", Cookie: `session=${cookie}` },
    body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(5000),
  });
  const data = await response.json();
  assert.equal(response.status, expected, `${method} ${path}: ${JSON.stringify(data)}`);
  return data;
}
async function until(check, label, limit = 12000) {
  const deadline = Date.now() + limit;
  while (Date.now() < deadline) { const value = await check(); if (value) return value; await delay(50); }
  throw new Error(`Timed out: ${label}`);
}
async function chat(text, id = randomUUID(), sender = fixture.sender) {
  await http("POST", "/test/chat", { Source: id, Text: text, Sender: sender }); return id;
}
async function task(prompt) {
  return (await http("GET", `/api/ai-control/tasks?installation_id=${fixture.installation_id}`)).tasks.find(t => t.prompt === prompt);
}
async function waitTask(prompt, status) { return until(async () => { const t = await task(prompt); return t?.status === status && t; }, `${prompt} -> ${status}`); }
class FakeAdapter {
  constructor(device) { this.device = device; }
  async probe() { return { available: true, supports_approval: true }; }
  async run(ctx) {
    const providerID = ctx.provider_session_id || `owned-${this.device}-${randomUUID()}`;
    runs.push({ device: this.device, prompt: ctx.prompt, resume: ctx.provider_session_id, providerID });
    await ctx.onSession(providerID);
    await ctx.onOutput(`output:${ctx.prompt}`);
    if (ctx.prompt === "late-deleted") {
      await new Promise(resolve => delayedResults.set(ctx.prompt, resolve));
      return { status: "succeeded", provider_session_id: providerID, output: "late result whose history was deleted" };
    }
    if (ctx.prompt === "long-output") {
      // The authoritative SDK result may differ from its interim assistant text.
      return { status: "succeeded", provider_session_id: providerID, output: longOutput };
    }
    if (ctx.prompt === "needs-approval") {
      assert.equal(await ctx.approve("Replace sample.txt with the requested content", "provider-write-1"), true);
    }
    if (ctx.prompt === "server-approval-cap") {
      for (let index = 0; index < 8; index++) {
        assert.equal(await ctx.approve(`Bounded operation ${index + 1}`, `provider-limit-${index}`), true);
      }
    }
    if (ctx.prompt === "wait-for-stop" || ctx.prompt === "server-approval-cap") {
      await new Promise(resolve => { if (ctx.signal.aborted) resolve(); else ctx.signal.addEventListener("abort", resolve, { once: true }); });
      return { status: "canceled", provider_session_id: providerID, output: "confirmed stopped" };
    }
    return { status: "succeeded", provider_session_id: providerID, output: `done:${ctx.prompt}` };
  }
}
async function pair(name) {
  const created = await http("POST", "/api/ai-control/pairings", { installation_id: fixture.installation_id });
  const claimed = await http("POST", "/agent/v1/pairings/claim", { code: created.code, name, fingerprint: "a".repeat(32) });
  await http("POST", "/agent/v1/pairings/complete", { pairing_id: claimed.pairing_id, claim_token: claimed.claim_token }, fixture.session, 202);
  await http("POST", `/api/ai-control/pairings/${claimed.pairing_id}/approve`, {});
  const completed = await http("POST", "/agent/v1/pairings/complete", { pairing_id: claimed.pairing_id, claim_token: claimed.claim_token });
  await http("POST", "/agent/v1/pairings/complete", { pairing_id: claimed.pairing_id, claim_token: claimed.claim_token }, fixture.session, 410);
  return completed;
}
async function start(name) {
  const credentials = await pair(name);
  const state = resolve(directory, name), workspace = resolve(directory, `workspace-${name}`);
  await mkdir(state, { mode: 0o700 }); await mkdir(workspace, { mode: 0o700 });
  const config = { version: 1, server: fixture.server, ...credentials, workspaces: { repo: { path: workspace, policy: "workspace-write" } } };
  const journal = await Journal.open(state);
  const adapter = new FakeAdapter(name);
  const runtime = new Runtime(config, journal, state, { codex: adapter, claude: adapter });
  await runtime.initialize();
  const client = { name, runtime, journal, sockets: [], epochs: [], heartbeats: 0, controller: new AbortController(), done: undefined };
  const transport = new Transport(runtime, (url, options) => {
    const socket = new WebSocket(url, options); client.sockets.push(socket);
    socket.on("message", raw => {
      const event = JSON.parse(raw);
      if (event.type === "device.welcome") client.epochs.push(event.epoch);
      if (event.type === "heartbeat") client.heartbeats++;
    });
    return socket;
  });
  client.done = transport.run(client.controller.signal); client.done.catch(() => {}); clients.push(client);
  await until(async () => (await http("GET", `/api/ai-control/devices?installation_id=${fixture.installation_id}`)).devices.some(d => d.id === credentials.device_id && d.status === "online"), `${name} online`);
  await http("PUT", "/api/ai-control/grants", { installation_id: fixture.installation_id, sender_id: fixture.sender, device_id: credentials.device_id, workspace: "repo", policy: "workspace-write" });
  return client;
}
try {
  const first = await start("first"), second = await start("second");
  await http("GET", `/api/ai-control/devices?installation_id=${fixture.installation_id}`, undefined, fixture.other_session, 404);
  await chat("使用 first codex repo");
  const duplicateSource = await chat("first-task");
  const initial = await waitTask("first-task", "succeeded");
  assert.equal(initial.output, "done:first-task");
  await chat("first-task", duplicateSource);
  await delay(1100);
  assert.equal(runs.filter(r => r.prompt === "first-task").length, 1, "source replay ran model twice");
  assert.equal(runs.filter(r => r.device === "second").length, 0, "task leaked to another computer");
  await chat("follow-up"); await waitTask("follow-up", "succeeded");
  assert.equal(runs.find(r => r.prompt === "follow-up").resume, runs.find(r => r.prompt === "first-task").providerID, "provider conversation was not resumed precisely");
  await chat("long-output");
  const longResult = await waitTask("long-output", "succeeded");
  assert.equal(longResult.output, longOutput, "completion preview discarded or corrupted final chunks");
  await chat("needs-approval");
  const waiting = await waitTask("needs-approval", "waiting_approval");
  const oldEpoch = first.epochs[0]; first.sockets.at(-1).terminate();
  await until(() => first.epochs.length > 1, "reconnect welcome");
  await until(async () => (await http("GET", `/api/ai-control/devices?installation_id=${fixture.installation_id}`)).devices.find(d => d.id === first.runtime.config.device_id)?.status === "online", "reconnect hello");
  assert.notEqual(first.epochs.at(-1), oldEpoch);
  assert.equal((await http("POST", "/test/stale-epoch", { Device: first.runtime.config.device_id, Epoch: oldEpoch })).rejected, true);
  const detail = await http("GET", `/api/ai-control/tasks/${waiting.id}`);
  const approval = detail.approvals.find(a => a.status === "pending"); assert.ok(approval);
  await http("POST", `/api/ai-control/approvals/${approval.id}/resolve`, { allow: true }, fixture.other_session, 404);
  await chat(`批准 ${approval.id}`); await waitTask("needs-approval", "succeeded");
  assert.equal(runs.filter(r => r.prompt === "needs-approval").length, 1, "reconnect reran an in-flight task");
  await chat("wait-for-stop"); const stopping = await waitTask("wait-for-stop", "running");
  await http("POST", `/api/ai-control/tasks/${stopping.id}/cancel`, {});
  await waitTask("wait-for-stop", "canceled");
  await chat("late-deleted");
  const lateTask = await waitTask("late-deleted", "running");
  await until(() => delayedResults.has("late-deleted"), "late provider result waiting");
  await first.journal.emit("task.failed", { unknown: true, error: "result awaiting reconciliation" }, first.journal.snapshot().tasks[lateTask.id]);
  first.runtime.onEvents();
  await waitTask("late-deleted", "unknown");
  await http("DELETE", `/api/ai-control/tasks/${lateTask.id}`);
  const deletedEpochs = first.epochs.length;
  delayedResults.get("late-deleted")();
  await until(() => first.journal.snapshot().tasks[lateTask.id]?.state === "succeeded" && !first.journal.snapshot().outbox.some(e => e.task_id === lateTask.id), "late deleted-task output ACK");
  assert.equal(first.epochs.length, deletedEpochs, "late removed history revoked a valid device");
  await http("GET", `/api/ai-control/tasks/${lateTask.id}`, undefined, fixture.session, 404);
  await chat("server-approval-cap");
  const capTask = await until(() => task("server-approval-cap"), "approval cap task");
  const handled = new Set();
  for (let index = 0; index < 8; index++) {
    const pending = await until(async () => {
      const detail = await http("GET", `/api/ai-control/tasks/${capTask.id}`);
      return detail.approvals.find(a => a.status === "pending" && !handled.has(a.id));
    }, `approval ${index + 1}`);
    handled.add(pending.id);
    await http("POST", `/api/ai-control/approvals/${pending.id}/resolve`, { allow: true });
  }
  await waitTask("server-approval-cap", "running");
  await until(() => first.journal.snapshot().tasks[capTask.id]?.state === "running", "eighth approval applied locally");
  // Simulate an older Agent that has no local approval quota. Its ninth durable
  // request must receive an ACK and reliable cancellation, not a reconnect loop.
  const capEpochs = first.epochs.length;
  const localCapTask = first.journal.snapshot().tasks[capTask.id];
  await first.journal.emit("approval.requested", { approval_id: "old-client-ninth", summary: "Ninth operation must be denied" }, localCapTask);
  const ninthID = first.journal.snapshot().outbox.at(-1).event_id;
  first.runtime.onEvents();
  await waitTask("server-approval-cap", "canceled");
  await until(() => !first.journal.snapshot().outbox.some(e => e.event_id === ninthID), "ninth approval durable ACK");
  assert.equal(first.epochs.length, capEpochs, "quota exceeded request poisoned the connection");
  await chat("使用 second claude repo"); await chat("second-device");
  await waitTask("second-device", "succeeded");
  assert.equal(runs.find(r => r.prompt === "second-device").device, "second");
  // Exercise the real twenty-second heartbeat, checking the server's reply rather
  // than merely waiting less than the sixty-second idle deadline.
  const connections = second.epochs.length;
  await until(() => second.heartbeats > 0, "actual heartbeat reply", 25000);
  assert.equal(second.epochs.length, connections);
  await until(async () => (await task("first-task"))?.notification_status === "accepted", "separate fake WeChat receipt");
  assert.equal(runs.filter(r => r.prompt === "first-task").length, 1);
  await http("DELETE", `/api/ai-control/devices/${second.runtime.config.device_id}`);
  await second.done.then(() => { throw new Error("revoked transport exited without diagnostic"); }, error => assert.match(error.message, /revoked|disabled/));
  console.log(JSON.stringify({ ok: true, model_runs: runs.length, checks: ["pairing-confirmation-and-one-time-claim", "actual-bearer-websocket", "two-device-isolation", "source-dedup", "exact-session-resume", "complete-long-output", "approval-after-reconnect", "old-epoch-rejection", "cross-owner-rejection", "confirmed-stop", "late-deleted-history-ack", "ninth-approval-ack-and-stop", "heartbeat", "notification-separation", "revocation"] }));
} finally {
  for (const client of clients) client.controller.abort();
  await Promise.allSettled(clients.map(client => client.done));
  await rm(directory, { recursive: true, force: true });
}
