import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, readFile, symlink, rm, stat, writeFile, realpath } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { Journal, acquireLock } from "../src/journal.js";
import { containedPath, digest, serverURL } from "../src/config.js";
import { Runtime } from "../src/runtime.js";
import { claudeOptions, formatToolError, guardedTool, workspaceEdit, workspaceList, workspaceRead, workspaceSearch, workspaceWrite } from "../src/claude.js";
import type { Adapter, AdapterContext, Config, Envelope } from "../src/types.js";

async function setup() {
  const dir = await realpath(await mkdtemp(resolve(tmpdir(), "webot-agent-test-")));
  const state = resolve(dir, "state"), workspace = resolve(dir, "workspace"), outside = resolve(dir, "outside");
  await Promise.all([state, workspace, outside].map(p => mkdir(p, { mode: 0o700 })));
  const config: Config = { version: 1, server: "http://localhost:19800", device_id: "d1", device_token: "synthetic-device-key", workspaces: { project: { path: workspace, policy: "workspace-write" } } };
  return { dir, state, workspace, outside, config, cleanup: () => rm(dir, { recursive: true, force: true }) };
}
async function until(condition: () => boolean, milliseconds = 3000): Promise<void> {
  const end = Date.now() + milliseconds;
  while (!condition()) { if (Date.now() > end) throw new Error("Condition timed out"); await delay(5); }
}
const available = async () => ({ available: true, supports_approval: true });
function submit(id = "t1", prompt = "test"): Envelope {
  return { v: 1, type: "task.submit", event_id: `submit:${id}`, device_id: "d1", epoch: "epoch1", seq: 0, task_id: id, session_id: "s1", data: { engine: "codex", workspace: "project", prompt, policy: "workspace-write", expires_at: Math.floor(Date.now() / 1000) + 60, timeout_seconds: 10 } };
}
const command = (type: string, data: Record<string, unknown> = {}): Envelope => ({ ...submit(), type, event_id: `${type}:t1`, data });

test("journal persists identity, seq, ACKs, permissions and rejects cross-device reuse", async () => {
  const s = await setup();
  try {
    const journal = await Journal.open(s.state); await journal.bindIdentity("http://localhost:19800", "d1");
    await journal.emit("device.hello", {}); const one = journal.snapshot().outbox[0];
    await journal.emit("test", {}); assert.equal(journal.snapshot().seq, 2);
    await journal.ack(one.event_id);
    const reopened = await Journal.open(s.state); assert.equal(reopened.snapshot().outbox.length, 1); assert.equal(reopened.snapshot().seq, 2);
    assert.equal((await stat(resolve(s.state, "journal.json"))).mode & 0o077, 0);
    await assert.rejects(reopened.bindIdentity("https://different.example", "d2"), /different/);
    const release = await acquireLock(s.state); await assert.rejects(acquireLock(s.state), /already/); await release();
  } finally { await s.cleanup(); }
});

test("workspace file tools enforce paths, symlinks and exact write approval", async () => {
  const s = await setup(); let approvals = 0;
  const ctx: AdapterContext = { cwd: s.workspace, policy: "workspace-write", prompt: "test", signal: new AbortController().signal, onSession: async () => {}, onOutput: async () => {}, approve: async () => { approvals++; return true; } };
  try {
    await writeFile(resolve(s.workspace, "a.txt"), "before");
    await writeFile(resolve(s.outside, "secret.txt"), "canary");
    await symlink(s.outside, resolve(s.workspace, "escape"));
    await assert.rejects(containedPath(s.workspace, "../outside/secret.txt"), /outside/);
    await assert.rejects(workspaceRead(ctx, "escape/secret.txt"), /Symlink/);
    await assert.rejects(workspaceWrite(ctx, "escape/new.txt", "leak"), /Symlink/);
    const listing = await workspaceList(ctx, ".") as { entries: Array<{ name: string; type: string }> };
    assert.deepEqual(listing.entries.find(e => e.name === "escape"), { name: "escape", type: "symlink" });
    const read = await workspaceRead(ctx, "a.txt") as { content: string; sha256: string };
    assert.equal(read.content, "before");
    await assert.rejects(workspaceWrite(ctx, "a.txt", "after"), /sha256/);
    await workspaceWrite(ctx, "a.txt", "after", read.sha256);
    assert.equal(await readFile(resolve(s.workspace, "a.txt"), "utf8"), "after"); assert.equal(approvals, 1);
    await assert.rejects(workspaceWrite({ ...ctx, policy: "read-only" }, "new.txt", "forbidden"), /read-only/);
    const options = claudeOptions(ctx); assert.deepEqual(options.tools, []); assert.deepEqual(options.settingSources, []); assert.deepEqual(Object.keys(options.mcpServers || {}), ["workspace"]);
    assert.equal((await options.canUseTool!("Bash", { command: "touch outside" }, { signal: ctx.signal, toolUseID: "u1", requestId: "r1" }))?.behavior, "deny");
  } finally { await s.cleanup(); }
});

test("write revalidates canonical parents after approval", async () => {
  const s = await setup(); await mkdir(resolve(s.workspace, "folder"));
  const ctx: AdapterContext = { cwd: s.workspace, policy: "workspace-write", prompt: "", signal: new AbortController().signal, onSession: async () => {}, onOutput: async () => {}, approve: async () => {
    await rm(resolve(s.workspace, "folder"), { recursive: true }); await symlink(s.outside, resolve(s.workspace, "folder")); return true;
  } };
  try { await assert.rejects(workspaceWrite(ctx, "folder/new.txt", "unsafe"), /Symlink/); await assert.rejects(stat(resolve(s.outside, "new.txt"))); }
  finally { await s.cleanup(); }
});

test("task duplicate does not rerun, exact provider session is saved, outbox is bounded for tiny deltas", async () => {
  const s = await setup(); let runs = 0;
  const adapter: Adapter = { probe: available, run: async ctx => {
    runs++; await ctx.onSession("thread-owned-by-agent");
    for (let i = 0; i < 4500; i++) await ctx.onOutput("x");
    return { status: "succeeded", provider_session_id: "thread-owned-by-agent", output: "x".repeat(4500) };
  } };
  const j = await Journal.open(s.state), runtime = new Runtime(s.config, j, s.state, { codex: adapter, claude: adapter });
  try {
    await runtime.initialize(); const event = submit(); await runtime.handle(event);
    await until(() => j.snapshot().tasks.t1.state === "succeeded");
    await runtime.handle(event); assert.equal(runs, 1); assert.equal(j.snapshot().sessions.s1.provider_id, "thread-owned-by-agent");
    assert.ok(j.snapshot().outbox.length < 12, "streaming must coalesce token deltas");
    await assert.rejects(runtime.handle({ ...event, data: { ...event.data, prompt: "different" } }), /identity changed/);
  } finally { await runtime.close(); await s.cleanup(); }
});

test("cancel at accepted/pump race remains canceled without running a provider", async () => {
  const s = await setup(); let runs = 0;
  const adapter: Adapter = { probe: available, run: async () => { runs++; return { status: "succeeded", provider_session_id: "x", output: "" }; } };
  const j = await Journal.open(s.state), runtime = new Runtime(s.config, j, s.state, { codex: adapter, claude: adapter });
  try {
    await runtime.initialize(); await runtime.handle(submit()); await runtime.handle(command("task.cancel"));
    await until(() => j.snapshot().tasks.t1.state === "canceled"); await delay(30);
    assert.equal(j.snapshot().tasks.t1.state, "canceled"); assert.equal(runs, 0);
  } finally { await runtime.close(); await s.cleanup(); }
});

test("approval is bound to exact task/id, then task resumes", async () => {
  const s = await setup();
  const adapter: Adapter = { probe: available, run: async ctx => {
    await ctx.onSession("owned-thread"); const allow = await ctx.approve("Write test.txt", "provider-request1");
    return { status: "succeeded", provider_session_id: "owned-thread", output: allow ? "approved" : "denied" };
  } };
  const j = await Journal.open(s.state), runtime = new Runtime(s.config, j, s.state, { codex: adapter, claude: adapter });
  try {
    await runtime.initialize(); await runtime.handle(submit());
    await until(() => j.snapshot().tasks.t1.state === "waiting_approval");
    const approval = j.snapshot().outbox.find(e => e.type === "approval.requested")!;
    await runtime.handle({ ...command("approval.resolve", { approval_id: approval.data.approval_id, allow: true }), event_id: "resolve:a1" });
    await until(() => j.snapshot().tasks.t1.state === "succeeded"); assert.equal(j.snapshot().tasks.t1.output, "approved");
  } finally { await runtime.close(); await s.cleanup(); }
});

test("restart during execution reports unknown without launching provider again", async () => {
  const s = await setup(); let runs = 0;
  const adapter: Adapter = { probe: available, run: async () => { runs++; throw new Error("must not run"); } };
  const j = await Journal.open(s.state); await j.bindIdentity(s.config.server!, s.config.device_id!);
  await j.transaction(state => { state.tasks.t1 = { ...submit().data, task_id: "t1", session_id: "s1", engine: "codex", workspace: "project", prompt: "test", policy: "read-only", expires_at: 0, timeout_seconds: 1800, state: "starting", updated_at: Math.floor(Date.now() / 1000), output: "" }; });
  const reopened = await Journal.open(s.state), runtime = new Runtime(s.config, reopened, s.state, { codex: adapter, claude: adapter });
  try { await runtime.initialize(); assert.equal(reopened.snapshot().tasks.t1.state, "unknown"); assert.equal(reopened.snapshot().outbox.at(-1)?.data.unknown, true); assert.equal(runs, 0); }
  finally { await runtime.close(); await s.cleanup(); }
});

test("overlapping aliases and unsafe origins are refused", async () => {
  const s = await setup(); s.config.workspaces.duplicate = { path: s.workspace, policy: "read-only" };
  const adapter: Adapter = { probe: available, run: async () => { throw new Error("not called"); } };
  try {
    const runtime = new Runtime(s.config, await Journal.open(s.state), s.state, { codex: adapter, claude: adapter });
    await assert.rejects(runtime.initialize(), /overlap/);
    assert.throws(() => serverURL("http://remote.example"), /HTTPS/); assert.throws(() => serverURL("https://user:secret@example.com"), /credentials/);
    assert.equal(serverURL("http://localhost:19800"), "http://localhost:19800");
  } finally { await s.cleanup(); }
});

test("authoritative long final result replaces stream through chunks without losing its tail", async () => {
  const s = await setup(), finalText = "a".repeat(3999) + "😀" + "结果".repeat(6000);
  const adapter: Adapter = { probe: available, run: async ctx => { await ctx.onSession("thread1"); await ctx.onOutput("different interim stream"); return { status: "succeeded", provider_session_id: "thread1", output: finalText }; } };
  const j = await Journal.open(s.state), runtime = new Runtime(s.config, j, s.state, { codex: adapter, claude: adapter });
  try {
    await runtime.initialize(); await runtime.handle(submit()); await until(() => j.snapshot().tasks.t1.state === "succeeded");
    const state = j.snapshot(); let reconstructed = "";
    for (const event of state.outbox.filter(e => e.type === "output.delta")) reconstructed = (event.data.reset ? "" : reconstructed) + event.data.text;
    assert.equal(reconstructed, finalText); assert.equal(state.tasks.t1.output, finalText);
    const completed = state.outbox.find(e => e.type === "task.completed")!; assert.equal(completed.data.output_truncated, true); assert.ok(String(completed.data.output).length <= 8000);
  } finally { await runtime.close(); await s.cleanup(); }
});

test("ninth approval fails locally without poisoning durable outbox", async () => {
  const s = await setup(); let deniedNinth = false;
  const adapter: Adapter = { probe: available, run: async ctx => {
    await ctx.onSession("owned-thread");
    for (let i = 0; i < 8; i++) await ctx.approve(`write ${i}`, `r${i}`);
    try { await ctx.approve("ninth", "r9"); } catch { deniedNinth = true; }
    return { status: "succeeded", provider_session_id: "owned-thread", output: "done" };
  } };
  const j = await Journal.open(s.state), runtime = new Runtime(s.config, j, s.state, { codex: adapter, claude: adapter });
  try {
    await runtime.initialize(); await runtime.handle(submit());
    for (let i = 0; i < 8; i++) {
      await until(() => j.snapshot().outbox.filter(e => e.type === "approval.requested").length > i);
      const approval = j.snapshot().outbox.filter(e => e.type === "approval.requested")[i];
      await runtime.handle({ ...command("approval.resolve", { approval_id: approval.data.approval_id, allow: false }), event_id: `resolve:${i}` });
    }
    await until(() => j.snapshot().tasks.t1.state === "succeeded");
    assert.equal(deniedNinth, true); assert.equal(j.snapshot().outbox.filter(e => e.type === "approval.requested").length, 8);
  } finally { await runtime.close(); await s.cleanup(); }
});

test("workspaceWrite creates nested parent directories safely, supports 1 MiB writes, and blocks symlink/dangling escapes", async () => {
  const s = await setup();
  const ctx: AdapterContext = { cwd: s.workspace, policy: "workspace-write", prompt: "test", signal: new AbortController().signal, onSession: async () => {}, onOutput: async () => {}, approve: async () => true };
  try {
    await workspaceWrite(ctx, "nested/deep/dir/hello.txt", "nested content");
    assert.equal(await readFile(resolve(s.workspace, "nested/deep/dir/hello.txt"), "utf8"), "nested content");
    const mode = (await stat(resolve(s.workspace, "nested/deep/dir/hello.txt"))).mode & 0o777;
    assert.equal(mode & 0o600, 0o600);
    assert.notEqual(mode & 0o044, 0, "new files should be readable (0o644 subject to umask)");

    // Large text write (> 128 KiB, <= 1 MiB) and large read (> 1 MiB, <= 4 MiB)
    const medium = "m".repeat(300_000);
    await workspaceWrite(ctx, "nested/medium.txt", medium);
    const readMed = await workspaceRead(ctx, "nested/medium.txt", 0, 50_000) as any;
    assert.equal(readMed.total_length, 300_000);
    assert.equal(readMed.eof, false);
    assert.equal(readMed.truncated, true);
    const readEnd = await workspaceRead(ctx, "nested/medium.txt", 250_000, 100_000) as any;
    assert.equal(readEnd.content.length, 50_000);
    assert.equal(readEnd.eof, true);
    assert.equal(readEnd.truncated, false);

    const large = "L".repeat(1_500_000);
    await writeFile(resolve(s.workspace, "large.txt"), large);
    const readLarge = await workspaceRead(ctx, "large.txt", 0, 100) as any;
    assert.equal(readLarge.total_length, 1_500_000);
    assert.equal(readLarge.eof, false);

    // Line-based reading and UTF-16 surrogate pair safety
    await writeFile(resolve(s.workspace, "lines.txt"), "one\ntwo\nthree\nfour");
    const lineSlice = await workspaceRead(ctx, "lines.txt", 0, 40000, { start_line: 2, end_line: 3 }) as any;
    assert.equal(lineSlice.content, "two\nthree");
    assert.equal(lineSlice.total_lines, 4);
    assert.equal(lineSlice.eof, false);
    assert.equal(lineSlice.sha256, digest("one\ntwo\nthree\nfour"));
    await writeFile(resolve(s.workspace, "emoji.txt"), "ab😀cd");
    const emojiSlice = await workspaceRead(ctx, "emoji.txt", 0, 3) as any;
    assert.equal(emojiSlice.content, "ab");

    // Symlinked cwd works smoothly for both relative and absolute paths inside cwd
    const cwdLink = resolve(s.dir, "workspace-alias");
    await symlink(s.workspace, cwdLink);
    const viaLink = await containedPath(cwdLink, "nested/deep/dir/hello.txt");
    assert.equal(viaLink, resolve(s.workspace, "nested/deep/dir/hello.txt"));
    const viaAbsLink = await containedPath(cwdLink, resolve(cwdLink, "nested/deep/dir/hello.txt"));
    assert.equal(viaAbsLink, resolve(s.workspace, "nested/deep/dir/hello.txt"));

    // Reject traversal, escaping symlinks, and dangling symlinks
    await symlink(s.outside, resolve(s.workspace, "escape"));
    await symlink(resolve(s.outside, "nonexistent-dir"), resolve(s.workspace, "dangling"));
    await assert.rejects(workspaceWrite(ctx, "../outside/bad.txt", "x"), /outside/);
    await assert.rejects(workspaceWrite(ctx, "escape/newdir/bad.txt", "x"), /Symlink/);
    await assert.rejects(workspaceWrite(ctx, "dangling/newdir/bad.txt", "x"), /Symlink/);
    await assert.rejects(workspaceWrite(ctx, "nested/deep/dir/hello.txt/child.txt", "x"));

    // Declining approval must not create missing parent directories
    const declinedCtx = { ...ctx, approve: async () => false };
    await assert.rejects(workspaceWrite(declinedCtx, "never-created/sub/file.txt", "nope"), /declined/);
    await assert.rejects(stat(resolve(s.workspace, "never-created")));
  } finally { await s.cleanup(); }
});

test("guardedTool returns actionable sanitized errors without leaking secrets or external paths", async () => {
  const s = await setup();
  const roCtx: AdapterContext = { cwd: s.workspace, policy: "read-only", prompt: "", signal: new AbortController().signal, onSession: async () => {}, onOutput: async () => {}, approve: async () => true };
  const rwCtx: AdapterContext = { ...roCtx, policy: "workspace-write" };
  try {
    await writeFile(resolve(s.workspace, "existing.txt"), "hello");
    const parse = (res: { content: Array<{ text: string }>; isError?: boolean }) => ({ isError: res.isError, body: JSON.parse(res.content[0].text) });

    const roErr = parse(await guardedTool(() => workspaceWrite(roCtx, "a.txt", "hi")));
    assert.equal(roErr.isError, true); assert.equal(roErr.body.code, "READ_ONLY"); assert.match(roErr.body.error, /workspace policy/);

    const shaErr = parse(await guardedTool(() => workspaceWrite(rwCtx, "existing.txt", "new")));
    assert.equal(shaErr.isError, true); assert.equal(shaErr.body.code, "SHA256_REQUIRED"); assert.match(shaErr.body.error, /expected_sha256/);

    const enoentErr = parse(await guardedTool(() => workspaceRead(roCtx, "missing-file.txt")));
    assert.equal(enoentErr.isError, true); assert.equal(enoentErr.body.code, "ENOENT"); assert.equal(enoentErr.body.error.includes(s.workspace), false);

    const bigErr = parse(await guardedTool(() => workspaceWrite(rwCtx, "big.txt", "a".repeat(1024 * 1024 + 1))));
    assert.equal(bigErr.isError, true); assert.equal(bigErr.body.code, "FILE_TOO_LARGE");

    const declinedErr = parse(await guardedTool(() => workspaceWrite({ ...rwCtx, approve: async () => false }, "new.txt", "hi")));
    assert.equal(declinedErr.isError, true); assert.equal(declinedErr.body.code, "APPROVAL_DECLINED");

    // Arbitrary unexpected error with secret/path must be sanitized
    const secretErr = formatToolError(new Error("boom sk-secret-token /etc/passwd"));
    assert.equal(secretErr.code, "INTERNAL_ERROR");
    assert.equal(secretErr.error.includes("sk-secret-token"), false);
    assert.equal(secretErr.error.includes("/etc/passwd"), false);
  } finally { await s.cleanup(); }
});

test("workspaceEdit performs targeted replacements with approval, sha256, ambiguity and replace_all checks", async () => {
  const s = await setup();
  let lastSummary = "";
  const ctx: AdapterContext = { cwd: s.workspace, policy: "workspace-write", prompt: "", signal: new AbortController().signal, onSession: async () => {}, onOutput: async () => {}, approve: async summary => { lastSummary = summary; return true; } };
  try {
    const file = resolve(s.workspace, "app.ts");
    await writeFile(file, "const a = 1;\nconst b = 1;\nconst c = 2;\n");
    const beforeSha = digest("const a = 1;\nconst b = 1;\nconst c = 2;\n");

    // Single replace (including literal $& in replacement)
    const r1 = await workspaceEdit(ctx, "app.ts", "const c = 2;", "const c = '$&';", { expected_sha256: beforeSha }) as any;
    assert.equal(r1.replacements, 1);
    assert.equal(await readFile(file, "utf8"), "const a = 1;\nconst b = 1;\nconst c = '$&';\n");
    assert.match(lastSummary, /Edit app\.ts/);
    assert.match(lastSummary, /const c = 2;/);

    // Ambiguous match fails without replace_all
    await assert.rejects(workspaceEdit(ctx, "app.ts", "= 1;", "= 9;"), /multiple|2 occurrences/);

    // replace_all succeeds
    const r2 = await workspaceEdit(ctx, "app.ts", "= 1;", "= 9;", { replace_all: true }) as any;
    assert.equal(r2.replacements, 2);
    assert.equal(await readFile(file, "utf8"), "const a = 9;\nconst b = 9;\nconst c = '$&';\n");

    // Mismatched sha256 and declined approval fail cleanly
    await assert.rejects(workspaceEdit(ctx, "app.ts", "= 9;", "= 0;", { replace_all: true, expected_sha256: beforeSha }), /sha256/);
    await assert.rejects(workspaceEdit({ ...ctx, approve: async () => false }, "app.ts", "const a = 9;", "const a = 0;"), /declined/);
    assert.equal(await readFile(file, "utf8"), "const a = 9;\nconst b = 9;\nconst c = '$&';\n");

    // canUseTool enforces policy for edit and allows search
    const rwOpts = claudeOptions(ctx);
    const roOpts = claudeOptions({ ...ctx, policy: "read-only" });
    assert.equal((await rwOpts.canUseTool!("mcp__workspace__edit", {}, { signal: ctx.signal, toolUseID: "e1", requestId: "r1" }))?.behavior, "allow");
    assert.equal((await roOpts.canUseTool!("mcp__workspace__edit", {}, { signal: ctx.signal, toolUseID: "e2", requestId: "r2" }))?.behavior, "deny");
    assert.equal((await roOpts.canUseTool!("mcp__workspace__search", {}, { signal: ctx.signal, toolUseID: "s1", requestId: "r3" }))?.behavior, "allow");
  } finally { await s.cleanup(); }
});

test("workspaceSearch finds filenames and text, skips .git/node_modules/symlinks and blocks escapes", async () => {
  const s = await setup();
  const ctx: AdapterContext = { cwd: s.workspace, policy: "read-only", prompt: "", signal: new AbortController().signal, onSession: async () => {}, onOutput: async () => {}, approve: async () => false };
  try {
    await mkdir(resolve(s.workspace, "src"), { recursive: true });
    await mkdir(resolve(s.workspace, ".git"), { recursive: true });
    await mkdir(resolve(s.workspace, "node_modules/pkg"), { recursive: true });
    await writeFile(resolve(s.workspace, "src/index.ts"), "export function greet() {\n  return 'NEEDLE_VALUE';\n}\n");
    await writeFile(resolve(s.workspace, "src/notes.md"), "some needle_value in markdown\n");
    await writeFile(resolve(s.workspace, ".git/config"), "NEEDLE_VALUE in git\n");
    await writeFile(resolve(s.workspace, "node_modules/pkg/index.js"), "NEEDLE_VALUE in node_modules\n");
    await writeFile(resolve(s.outside, "secret.txt"), "NEEDLE_VALUE outside\n");
    await symlink(s.outside, resolve(s.workspace, "escape"));

    const textSearch = await workspaceSearch(ctx, { query: "needle_value" }) as any;
    assert.deepEqual(textSearch.matches.map((m: any) => m.path), ["src/index.ts", "src/notes.md"]);
    assert.equal(textSearch.matches[0].line, 2);

    const caseSearch = await workspaceSearch(ctx, { query: "NEEDLE_VALUE", case_sensitive: true }) as any;
    assert.deepEqual(caseSearch.matches.map((m: any) => m.path), ["src/index.ts"]);

    const fileSearch = await workspaceSearch(ctx, { filename: "*.ts" }) as any;
    assert.deepEqual(fileSearch.matches, [{ path: "src/index.ts" }]);

    await assert.rejects(workspaceSearch(ctx, { path: "../outside", query: "NEEDLE" }), /outside/);
    await assert.rejects(workspaceSearch(ctx, { path: "escape", query: "NEEDLE" }), /Symlink/);
  } finally { await s.cleanup(); }
});
