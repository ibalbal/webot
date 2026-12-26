import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { Journal } from "../../agent/dist/src/journal.js";
import { Runtime } from "../../agent/dist/src/runtime.js";
import { Transport } from "../../agent/dist/src/transport.js";

const { WEBOT_FILES_SERVER: server, WEBOT_FILES_DEVICE: device_id, WEBOT_FILES_TOKEN: device_token,
  WEBOT_FILES_STATE: state, WEBOT_FILES_WORKSPACE: workspace } = process.env;
if (![server, device_id, device_token, state, workspace].every(Boolean)) throw new Error("Missing synthetic test configuration");
const config = { version: 1, server, device_id, device_token,
  workspaces: { project: { path: workspace, policy: "workspace-write" } } };
let calls = 0;
const checks = [];
const adapter = {
  probe: async () => ({ available: true, supports_approval: true, supports_attachments: true }),
  run: async ctx => {
    calls++;
    assert.equal(ctx.attachments.length, 2);
    const image = ctx.attachments.find(a => a.kind === "image");
    const document = ctx.attachments.find(a => a.kind === "file");
    assert.ok(image && document);
    assert.equal(image.mime_type, "image/png");
    assert.ok((await readFile(image.path)).subarray(0, 8).equals(Buffer.from([137,80,78,71,13,10,26,10])));
    assert.match(await readFile(document.path, "utf8"), /hello from WeChat/);
    checks.push("real-inbound-download", "unknown-mime-to-png", "document-bytes");
    await ctx.onSession("synthetic-media-session");
    const report = join(ctx.cwd, "report.txt");
    await writeFile(report, "generated from 2 attachments\n");
    const [first, replay] = await Promise.all([ctx.publishFile(report), ctx.publishFile(report)]);
    assert.equal(first.id, replay.id);
    assert.ok(["pending", "queued", "accepted"].includes(first.status));
    const original = await ctx.publishFile(image.path);
    assert.notEqual(first.id, original.id);
    checks.push("workspace-file-upload", "exact-original-image-return", "idempotent-publish");
    return { status: "succeeded", provider_session_id: "synthetic-media-session", output: "synthetic media transfer complete" };
  },
};
const journal = await Journal.open(state);
const runtime = new Runtime(config, journal, state, { codex: adapter, claude: adapter });
await runtime.initialize();
const controller = new AbortController();
const deadline = setTimeout(() => controller.abort(), 20000);
const monitor = setInterval(() => {
  const snapshot = journal.snapshot();
  if (Object.values(snapshot.tasks).some(t => t.state === "succeeded") && snapshot.outbox.length === 0) controller.abort();
}, 20);
try {
  await new Transport(runtime).run(controller.signal);
  assert.equal(calls, 1);
  const tasks = Object.values(journal.snapshot().tasks);
  assert.equal(tasks.length, 1);
  assert.equal(tasks[0].state, "succeeded", JSON.stringify({ calls, checks, error: tasks[0].error }));
  assert.equal(journal.snapshot().outbox.length, 0);
  checks.push("one-model-execution", "durable-event-drain");
  console.log(JSON.stringify({ ok: true, checks }));
} finally { clearInterval(monitor); clearTimeout(deadline); }
