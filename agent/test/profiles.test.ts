import test from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { mkdtemp, mkdir, readFile, readdir, realpath, rm, stat, symlink, chmod, access } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { randomUUID } from "node:crypto";
import { WebSocketServer } from "ws";
import { commandStateDir, connectAndRun, type ConnectOptions } from "../src/connect.js";
import { loadConfig, saveConfig } from "../src/config.js";
import { acquireLock, Journal } from "../src/journal.js";
import { locateProfile } from "../src/profiles.js";
import type { Adapter, Config, LocalTask } from "../src/types.js";

const now = () => Math.floor(Date.now() / 1000);
async function setup() {
  const root = await realpath(await mkdtemp(join(tmpdir(), "webot-project-profiles-")));
  const home = join(root, "home"), stateRoot = join(home, ".webot-agent"), project = join(root, "project"), other = join(root, "other");
  await Promise.all([home, project, other].map(path => mkdir(path, { mode: 0o700 })));
  const devices = new Map<string, string>(); const claims: string[] = [];
  let next = 0, current: AbortController | undefined, denyStatus = 0, oldServer = false, upgrades = 0, beforeComplete: (() => Promise<void>) | undefined;
  const http = createServer(async (request, response) => {
    response.setHeader("Content-Type", "application/json");
    if (request.method === "GET" && request.url === "/agent/v1/device") {
      if (oldServer) { response.writeHead(404); response.end("{}"); return; }
      const id = devices.get(request.headers.authorization?.slice(7) || "");
      response.writeHead(id ? 200 : 401); response.end(JSON.stringify(id ? { device: { id } } : { error: "not authorized" })); return;
    }
    let raw = ""; for await (const part of request) raw += part;
    const data = JSON.parse(raw);
    if (request.url?.endsWith("claim")) {
      claims.push(data.code);
      if (data.code === "FFFFFFFFFFFFFFFF") { response.writeHead(410); response.end("{}"); return; }
      response.end(JSON.stringify({ pairing_id: "pairing", claim_token: "synthetic-claim-token" }));
    } else {
      await beforeComplete?.();
      const id = `device${++next}`, token = `synthetic-device-token-${next}`; devices.set(token, id);
      response.end(JSON.stringify({ device_id: id, device_token: token }));
    }
  });
  const ws = new WebSocketServer({ noServer: true });
  http.on("upgrade", (request, socket, head) => {
    upgrades++;
    const id = devices.get(request.headers.authorization?.slice(7) || "");
    if (!id || denyStatus) { socket.end(`HTTP/1.1 ${denyStatus || 401} Rejected\r\nConnection: close\r\nContent-Length: 0\r\n\r\n`); return; }
    ws.handleUpgrade(request, socket, head, connection => ws.emit("connection", connection, id));
  });
  ws.on("connection", (socket, id: unknown) => {
    const epoch = randomUUID();
    const send = (type: string, data: Record<string, unknown>) => socket.send(JSON.stringify({ v: 1, type, event_id: randomUUID(), device_id: id, epoch, seq: 0, data }));
    send("device.welcome", { protocol_version: 1 });
    socket.on("message", bytes => { const event = JSON.parse(bytes.toString()); if (event.seq) send("event.ack", { event_id: event.event_id }); if (event.type === "device.hello") current?.abort(); });
  });
  await new Promise<void>(resolve => http.listen(0, "127.0.0.1", resolve));
  const server = `http://127.0.0.1:${(http.address() as { port: number }).port}`;
  const token = (code = "0123456789ABCDEF", expires_at = now() + 300) => "wb1." + Buffer.from(JSON.stringify({ v: 1, server, code, expires_at, transport: "private-http" })).toString("base64url");
  const adapter: Adapter = { probe: async () => ({ available: true, supports_approval: true }), run: async () => { throw new Error("No model task is part of a profile connection test"); } };
  const run = async (options: ConnectOptions) => {
    current = new AbortController();
    const timer = setTimeout(() => current?.abort(), 6000);
    try { await connectAndRun({ stateRoot, cwd: project, ...options }, { adapters: { codex: adapter, claude: adapter }, signal: current.signal }); }
    finally { clearTimeout(timer); current = undefined; }
  };
  const legacy = async (suffix: string, workspace = project, valid = true) => {
    const path = join(home, ".webot-agent" + suffix); await mkdir(path, { recursive: true, mode: 0o700 });
    const config: Config = { version: 1, server, device_id: "legacy" + suffix.replace(/\W/g, ""), device_token: "legacy-token" + suffix, allow_private_http: true, workspaces: { project: { path: workspace, policy: "workspace-write" } } };
    if (valid) devices.set(config.device_token!, config.device_id!);
    await saveConfig(path, config); await (await Journal.open(path)).bindIdentity(server, config.device_id!); return path;
  };
  return { root, home, stateRoot, project, other, devices, claims, server, token, run, legacy,
    denied: (status: number) => { denyStatus = status; }, old: () => { oldServer = true; }, upgrades: () => upgrades, beforeComplete: (hook: () => Promise<void>) => { beforeComplete = hook; },
    cleanup: async () => { current?.abort(); for (const client of ws.clients) client.terminate(); http.closeAllConnections(); await new Promise<void>(resolve => ws.close(() => resolve())); await new Promise<void>(resolve => http.close(() => resolve())); await rm(root, { recursive: true, force: true }); } };
}
const historicalTask = (state: LocalTask["state"]): LocalTask => ({ task_id: "previous", session_id: "previous-session", engine: "codex", workspace: "project", prompt: "synthetic", policy: "workspace-write", expires_at: now() + 60, timeout_seconds: 60, state, updated_at: now(), output: "done", provider_session_id: "old-provider-session" });

test("cwd profiles reuse credentials, isolate different projects and consume every explicit replacement token", { timeout: 15000 }, async () => {
  const f = await setup();
  try {
    await f.run({ token: f.token(), policy: "workspace-write" });
    const first = await commandStateDir(undefined, f.project, f.stateRoot); const original = await loadConfig(first);
    assert.equal(original.workspaces.project.path, f.project); assert.equal(original.workspaces.project.policy, "workspace-write");
    assert.ok(first.startsWith(join(f.stateRoot, "projects"))); assert.equal(first.startsWith(f.project), false);
    await f.run({}); assert.equal(f.claims.length, 1); assert.equal((await loadConfig(await commandStateDir(undefined, f.project, f.stateRoot))).device_id, original.device_id);
    const oldJournal = await Journal.open(first); await oldJournal.transaction(state => { state.tasks.previous = historicalTask("succeeded"); state.sessions["previous-session"] = { provider_id: "old-provider-session", engine: "codex", workspace: "project" }; });
    await f.run({ token: f.token("1111111111111111") });
    const replaced = await commandStateDir(undefined, f.project, f.stateRoot); assert.notEqual(replaced, first);
    assert.notEqual((await loadConfig(replaced)).device_id, original.device_id); assert.equal(f.claims.length, 2);
    assert.equal((await loadConfig(first)).device_token, original.device_token); assert.ok((await Journal.open(first)).snapshot().tasks.previous);
    assert.deepEqual((await Journal.open(replaced)).snapshot().tasks, {}); assert.deepEqual((await Journal.open(replaced)).snapshot().sessions, {});
    await f.run({ cwd: f.other, token: f.token("2222222222222222") });
    const other = await commandStateDir(undefined, f.other, f.stateRoot); assert.notEqual(other, replaced); assert.equal((await loadConfig(other)).workspaces.project.path, f.other);
    await f.run({}); assert.equal(await commandStateDir(undefined, f.project, f.stateRoot), replaced); assert.equal(f.claims.length, 3);
  } finally { await f.cleanup(); }
});

test("expired or refused tokens and unwritable staging preserve the original active credential", { timeout: 15000 }, async () => {
  const f = await setup();
  try {
    await f.run({ token: f.token() });
    const profile = await locateProfile(f.project, undefined, f.stateRoot), pointer = join(profile.container, "active.json");
    const before = await readFile(pointer, "utf8"), config = await loadConfig(profile.stateDir!);
    await assert.rejects(f.run({ token: f.token(undefined, now() - 1) }), /已过期/);
    await assert.rejects(f.run({ token: f.token("FFFFFFFFFFFFFFFF") }), /已过期|已使用/);
    const count = f.claims.length;
    await chmod(join(profile.container, "generations"), 0o500);
    try { await assert.rejects(f.run({ token: f.token() })); } finally { await chmod(join(profile.container, "generations"), 0o700); }
    assert.equal(f.claims.length, count); assert.equal(await readFile(pointer, "utf8"), before); assert.equal((await loadConfig(profile.stateDir!)).device_token, config.device_token);
  } finally { await f.cleanup(); }
});

test("live project or legacy locks and in-flight journals prevent replacement before claiming", { timeout: 15000 }, async () => {
  const f = await setup();
  try {
    await f.run({ token: f.token() }); const profile = await locateProfile(f.project, undefined, f.stateRoot), count = f.claims.length;
    const release = await acquireLock(profile.container);
    try { await assert.rejects(f.run({ token: f.token() }), /已有 Agent/); } finally { await release(); }
    const oldLock = await acquireLock(profile.stateDir!);
    try { await assert.rejects(f.run({ token: f.token() }), /已有 Agent/); } finally { await oldLock(); }
    const journal = await Journal.open(profile.stateDir!); await journal.transaction(state => { state.tasks.previous = historicalTask("running"); });
    await assert.rejects(f.run({ token: f.token() }), /未结束的任务/); assert.equal(f.claims.length, count); assert.equal(journal.snapshot().tasks.previous.state, "running");
  } finally { await f.cleanup(); }
});

test("a failure after device completion preserves the old pointer and durable new credentials for recovery", { timeout: 15000 }, async () => {
  const f = await setup();
  try {
    await f.run({ token: f.token() }); const profile = await locateProfile(f.project, undefined, f.stateRoot);
    const before = await readFile(join(profile.container, "active.json"), "utf8"), previous = await loadConfig(profile.stateDir!);
    f.beforeComplete(() => chmod(profile.container, 0o500));
    try { await assert.rejects(f.run({ token: f.token("3333333333333333") }), /新凭证已安全保存/); }
    finally { await chmod(profile.container, 0o700); await rm(join(profile.container, "run.lock"), { recursive: true, force: true }); }
    assert.equal(await readFile(join(profile.container, "active.json"), "utf8"), before);
    assert.equal((await loadConfig(profile.stateDir!)).device_token, previous.device_token);
    const stored = [];
    for (const name of await readdir(join(profile.container, "generations"))) stored.push(await loadConfig(join(profile.container, "generations", name)));
    assert.equal(stored.filter(config => config.device_id && config.device_id !== previous.device_id).length, 1);
    assert.equal(f.claims.length, 2);
  } finally { await f.cleanup(); }
});

test("legacy discovery skips revoked defaults, registers valid custom binding and preserves sessions until explicit rebind", { timeout: 15000 }, async () => {
  const f = await setup();
  try {
    await f.legacy("", f.project, false); await f.legacy("-new", f.project, false); const custom = await f.legacy("-v03");
    await f.legacy("-wrong"); f.devices.set("legacy-token-wrong", "other-device-identity");
    const journal = await Journal.open(custom); await journal.transaction(state => { state.tasks.previous = historicalTask("succeeded"); state.sessions["previous-session"] = { provider_id: "old-provider-session", engine: "codex", workspace: "project" }; });
    await f.run({}); assert.equal(f.claims.length, 0); assert.equal(await commandStateDir(undefined, f.project, f.stateRoot), custom); assert.ok((await Journal.open(custom)).snapshot().tasks.previous);
    const pointer = await locateProfile(f.project, undefined, f.stateRoot); const record = JSON.parse(await readFile(join(pointer.container, "active.json"), "utf8")); assert.equal(record.legacy_state_dir, custom);
    f.devices.delete("legacy-token-v03"); await f.legacy("-v04");
    await assert.rejects(f.run({}), /设备凭证已被拒绝/);
    assert.equal(await commandStateDir(undefined, f.project, f.stateRoot), custom, "an existing active selection must never silently switch device");
    await f.run({ token: f.token() }); const replaced = await commandStateDir(undefined, f.project, f.stateRoot); assert.notEqual(replaced, custom);
    assert.deepEqual((await Journal.open(replaced)).snapshot().sessions, {}); assert.ok((await Journal.open(custom)).snapshot().tasks.previous);
    assert.equal((await loadConfig(custom)).device_id, "legacyv03");
  } finally { await f.cleanup(); }
});

test("matching running custom legacy agent is rejected and older servers choose most recent matching journal", { timeout: 15000 }, async () => {
  const f = await setup();
  try {
    await f.legacy(""); const custom = await f.legacy("-v03"); const release = await acquireLock(custom);
    try { await assert.rejects(f.run({}), /原 Agent 仍在运行/); assert.equal(f.upgrades(), 0); } finally { await release(); }
    f.old(); await f.run({}); assert.equal(await commandStateDir(undefined, f.project, f.stateRoot), custom);
    assert.equal(f.claims.length, 0);
  } finally { await f.cleanup(); }
});

test("HTTP401/403 are clear recoverable connection errors and readonly lookup creates no project state", { timeout: 15000 }, async () => {
  const f = await setup();
  try {
    const unused = join(f.home, ".webot-agent-unused"); await commandStateDir(undefined, f.other, unused);
    assert.equal(await access(unused).then(() => true, () => false), false);
    await f.run({ token: f.token() }); const before = await commandStateDir(undefined, f.project, f.stateRoot);
    for (const status of [401, 403]) { f.denied(status); await assert.rejects(f.run({}), error => error instanceof Error && /凭证.*拒绝/.test(error.message) && error.message.includes("新令牌") && !error.message.includes("synthetic-device-token")); }
    assert.equal(await commandStateDir(undefined, f.project, f.stateRoot), before);
  } finally { await f.cleanup(); }
});

test("explicit legacy state directories and canonical parent aliases reuse the active generation on restart", { timeout: 15000 }, async () => {
  const f = await setup();
  try {
    const explicit = join(f.root, "explicit"); const alias = join(f.root, "parent-alias"); await symlink(f.root, alias);
    await f.run({ stateDir: join(alias, "explicit"), token: f.token() });
    const actual = await commandStateDir(explicit, f.project, f.stateRoot); assert.equal(actual, await commandStateDir(join(alias, "explicit"), f.project, f.stateRoot));
    await f.run({ stateDir: join(alias, "explicit") }); assert.equal(f.claims.length, 1); assert.equal((await stat(join(actual, "config.json"))).mode & 0o077, 0);
  } finally { await f.cleanup(); }
});
