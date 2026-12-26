import test from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { mkdtemp, mkdir, realpath, rm, stat } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve } from "node:path";
import { randomUUID } from "node:crypto";
import { WebSocketServer } from "ws";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { commandStateDir, connectAndRun, parseConnectionToken, prepareConnectWorkspace, updateWorkspacePolicy } from "../src/connect.js";
import { loadConfig, saveConfig, serverURL } from "../src/config.js";
import { AGENT_VERSION } from "../src/version.js";
import type { Adapter, Config, Envelope } from "../src/types.js";

const timestamp = () => Math.floor(Date.now() / 1000);
function token(extra: Record<string, unknown> = {}) {
  return "wb1." + Buffer.from(JSON.stringify({ v: 1, server: "https://webot.example", code: "0123456789ABCDEF", expires_at: timestamp() + 300, transport: "tls", ...extra })).toString("base64url");
}
async function dirs() {
  const root = await realpath(await mkdtemp(resolve(tmpdir(), "webot-connect-")));
  const state = resolve(root, "state"), workspace = resolve(root, "workspace");
  await mkdir(state, { mode: 0o700 }); await mkdir(workspace);
  return { root, state, workspace };
}
const fake: Adapter = { probe: async () => ({ available: false, supports_approval: false }), run: async () => { throw new Error("No actual provider may run"); } };

test("connection token strictly validates identity, time and allowed fields", () => {
  assert.equal(parseConnectionToken(token()).server, "https://webot.example");
  assert.throws(() => parseConnectionToken(token({ expires_at: timestamp() - 1 })), /已过期/);
  assert.throws(() => parseConnectionToken(token({ expires_at: timestamp() + 10000 })), /无效/);
  for (const extra of [{ v: 2 }, { command: "run arbitrary command" }, { workspace: "/" }, { env: { KEY: "bad" } }, { code: "not-a-pairing-code" }, { expires_at: "12345" }]) assert.throws(() => parseConnectionToken(token(extra)), /无效/);
  assert.throws(() => parseConnectionToken("wb1." + "a".repeat(5000)), /无效/);
  assert.throws(() => parseConnectionToken(token() + "="), /无效/);
  for (const origin of ["https://user:pass@webot.example", "https://webot.example/api", "https://webot.example/?code=secret", "https://webot.example/#secret", "https://webot.example/.", "https://webot.example/%2e", "https://webot.example?", "https://webot.example#", "https://webot.example\\"]) assert.throws(() => parseConnectionToken(token({ server: origin })), /连接地址不受支持/);
});

test("HTTP is limited to an explicit private transport and private literal or loopback", () => {
  for (const host of ["10.10.3.2", "172.16.0.1", "172.31.255.255", "192.168.0.1", "127.0.0.1", "localhost", "[::1]"]) assert.equal(parseConnectionToken(token({ server: `http://${host}:9800`, transport: "private-http" })).server, `http://${host}:9800`);
  for (const host of ["8.8.8.8", "172.15.0.1", "172.32.0.1", "192.169.0.1", "169.254.169.254", "webot.lan", "0x0a0a0302", "010.010.003.002"]) assert.throws(() => parseConnectionToken(token({ server: `http://${host}:9800`, transport: "private-http" })), /连接地址不受支持/);
  assert.throws(() => parseConnectionToken(token({ server: "http://10.10.3.2:9800" })), /连接地址不受支持/);
  assert.throws(() => serverURL("http://10.10.3.2:9800"), /HTTPS/);
  assert.equal(serverURL("https://webot.example"), "https://webot.example");
  assert.equal(serverURL("http://127.0.0.1:19801"), "http://127.0.0.1:19801");
});

test("workspace confirmation happens locally and never silently reassigns a saved alias", async () => {
  const d = await dirs();
  try {
    const config: Config = { version: 1, workspaces: {} };
    const automatic = await prepareConnectWorkspace(config, { stateDir: d.state, cwd: d.workspace }, { interactive: false });
    assert.equal(automatic.workspace.path, d.workspace);
    let confirmations = 0;
    const selected = await prepareConnectWorkspace(config, { stateDir: d.state }, { interactive: true, chooseWorkspace: async () => { confirmations++; return d.workspace; } });
    assert.equal(confirmations, 1); assert.equal(selected.alias, "project"); assert.equal(selected.workspace.policy, "read-only");
    config.workspaces.project = { path: d.workspace, policy: "workspace-write" };
    const saved = await prepareConnectWorkspace(config, { stateDir: d.state }, { interactive: false });
    assert.deepEqual(saved.workspace, config.workspaces.project);
    const other = resolve(d.root, "other"); await mkdir(other);
    await assert.rejects(prepareConnectWorkspace(config, { stateDir: d.state, workspace: other }, {}), /不能带旧 AI 会话切换项目/);
    await assert.rejects(prepareConnectWorkspace(config, { stateDir: d.state, alias: "another", workspace: d.workspace }, {}), /不能与已有别名/);
    await assert.rejects(prepareConnectWorkspace({ version: 1, workspaces: {} }, { stateDir: d.state, workspace: d.root }, {}), /凭证目录/);
  } finally { await rm(d.root, { recursive: true, force: true }); }
});

test("invalid workspace and cancellation never consume the one-time connection code and release lock", async () => {
  const d = await dirs(); let requests = 0;
  const controller = new AbortController(); controller.abort();
  const deps = { adapters: { codex: fake, claude: fake }, request: async () => { requests++; throw new Error("Unexpected request"); } };
  try {
    await assert.rejects(connectAndRun({ stateDir: d.state, token: token({ expires_at: timestamp() - 1 }) }, deps), /已过期/);
    await assert.rejects(connectAndRun({ stateDir: d.state, token: token(), workspace: resolve(d.root, "missing") }, deps), /工作区不存在/);
    await assert.rejects(connectAndRun({ stateDir: d.state, token: token(), workspace: d.workspace }, { ...deps, signal: controller.signal }), /连接已取消/);
    assert.equal(requests, 0);
    assert.equal(await stat(resolve(d.state, "run.lock")).then(() => true, () => false), false);
    assert.equal((await loadConfig(d.state)).device_id, undefined);
  } finally { await rm(d.root, { recursive: true, force: true }); }
});

test("single connect claims credentials and automatically runs real HTTP/WS without leaking token", { timeout: 15000 }, async () => {
  const d = await dirs(); const logs: string[] = [];
  const calls: string[] = []; let hellos = 0, runs = 0;
  const first = new AbortController(), second = new AbortController();
  const http = createServer(async (request, response) => {
    let raw = ""; for await (const part of request) raw += part;
    const body = JSON.parse(raw); calls.push(request.url || "");
    response.setHeader("Content-Type", "application/json");
    assert.equal(await stat(resolve(d.state, "run.lock")).then(() => true, () => false), true);
    if (request.url?.endsWith("claim")) {
      assert.equal(body.code, "0123456789ABCDEF"); assert.equal(typeof body.name, "string"); assert.equal(body.fingerprint.length, 32);
      response.end(JSON.stringify({ pairing_id: "p1", claim_token: "claim-secret", expires_at: timestamp() + 300 }));
    } else {
      assert.equal(body.claim_token, "claim-secret"); response.end(JSON.stringify({ device_id: "device-one", device_token: "device-secret" }));
    }
  });
  const ws = new WebSocketServer({ noServer: true });
  http.on("upgrade", (request, socket, head) => { assert.equal(request.headers.authorization, "Bearer device-secret"); ws.handleUpgrade(request, socket, head, connection => ws.emit("connection", connection, request)); });
  await new Promise<void>(resolve => http.listen(0, "127.0.0.1", resolve));
  const server = `http://127.0.0.1:${(http.address() as { port: number }).port}`;
  ws.on("connection", socket => {
    const epoch = randomUUID();
    const send = (type: string, data: Record<string, unknown>, extra: Partial<Envelope> = {}) => socket.send(JSON.stringify({ v: 1, type, event_id: randomUUID(), device_id: "device-one", epoch, seq: 0, data, ...extra }));
    send("device.welcome", { protocol_version: 1 });
    socket.on("message", bytes => {
      const event = JSON.parse(bytes.toString()) as Envelope;
      if (event.seq > 0) send("event.ack", { event_id: event.event_id });
      if (event.type === "device.hello") {
        hellos++; assert.equal(event.data.agent_version, AGENT_VERSION);
        if (hellos === 1) send("task.submit", { engine: "codex", workspace: "project", policy: "read-only", prompt: "synthetic", expires_at: timestamp() + 60, timeout_seconds: 10 }, { event_id: "submit:task-one", task_id: "task-one", session_id: "session-one" });
        else second.abort();
      }
      if (event.type === "task.completed") first.abort();
    });
  });
  const adapter: Adapter = { probe: async () => ({ available: true, supports_approval: true }), run: async ctx => { runs++; await ctx.onSession("owned-thread"); return { status: "succeeded", provider_session_id: "owned-thread", output: "complete" }; } };
  try {
    await connectAndRun({ stateDir: d.state, token: token({ server, transport: "private-http" }), workspace: d.workspace }, { adapters: { codex: adapter, claude: adapter }, signal: first.signal, log: value => logs.push(value) });
    assert.deepEqual(calls, ["/agent/v1/pairings/claim", "/agent/v1/pairings/complete"]); assert.equal(runs, 1);
    const activeState = await commandStateDir(d.state, d.workspace);
    const config = await loadConfig(activeState);
    assert.equal(config.device_id, "device-one"); assert.equal(config.allow_private_http, true); assert.equal(config.workspaces.project.path, d.workspace);
    assert.equal((await stat(resolve(activeState, "config.json"))).mode & 0o077, 0);
    assert.equal(logs.join(" ").includes("device-secret"), false); assert.equal(logs.join(" ").includes("0123456789ABCDEF"), false);
    assert.equal(await stat(resolve(d.state, "run.lock")).then(() => true, () => false), false);
    const secondLogs: string[] = [];
    await connectAndRun({ stateDir: d.state, policy: "workspace-write" }, { adapters: { codex: adapter, claude: adapter }, signal: second.signal, log: value => secondLogs.push(value) });
    assert.equal(calls.length, 2, "saved connect must not redeem another ticket");
    assert.equal(hellos, 2); assert.equal(runs, 1);
    assert.equal((await loadConfig(await commandStateDir(d.state, d.workspace))).workspaces.project.policy, "workspace-write");
    assert.match(secondLogs.join("\n"), /read-only -> workspace-write/);
    await assert.rejects(connectAndRun({ stateDir: d.state, token: token({ server: "https://another.example" }) }, { adapters: { codex: adapter, claude: adapter }, request: async () => { throw new Error("synthetic claim refused"); } }), /synthetic claim refused/);
    assert.equal((await loadConfig(await commandStateDir(d.state, d.workspace))).device_id, "device-one");
  } finally {
    first.abort(); second.abort(); for (const client of ws.clients) client.terminate();
    await new Promise<void>(resolve => ws.close(() => resolve())); await new Promise<void>(resolve => http.close(() => resolve()));
    await rm(d.root, { recursive: true, force: true });
  }
});

test("updateWorkspacePolicy and CLI workspace policy switch permissions cleanly and validate inputs", async () => {
  const exec = promisify(execFile);
  const d = await dirs();
  try {
    await saveConfig(d.state, { version: 1, workspaces: { project: { path: d.workspace, policy: "read-only" } } });
    const flipped = await updateWorkspacePolicy({ stateDir: d.state, workspace: d.workspace, alias: "project", policy: "workspace-write" });
    assert.equal(flipped.previous, "read-only");
    assert.equal(flipped.policy, "workspace-write");
    assert.equal((await loadConfig(d.state)).workspaces.project.policy, "workspace-write");

    await assert.rejects(updateWorkspacePolicy({ stateDir: d.state, workspace: d.workspace, alias: "missing", policy: "read-only" }), /未找到工作区/);
    await assert.rejects(updateWorkspacePolicy({ stateDir: d.state, workspace: d.workspace, alias: "project", policy: "invalid" }), /read-only 或 workspace-write/);

    // Verify CLI subcommand `webot-agent workspace policy <alias> <policy>`
    const cliPath = new URL("../src/cli.js", import.meta.url).pathname;
    const { stdout } = await exec(process.execPath, [cliPath, "workspace", "policy", "project", "read-only", "--state-dir", d.state, "--workspace", d.workspace]);
    assert.match(stdout, /workspace-write 更新为 read-only/);
    assert.equal((await loadConfig(d.state)).workspaces.project.policy, "read-only");
  } finally { await rm(d.root, { recursive: true, force: true }); }
});
