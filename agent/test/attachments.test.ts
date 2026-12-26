import test from "node:test";
import assert from "node:assert/strict";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { createHash } from "node:crypto";
import { mkdtemp, mkdir, readFile, readdir, realpath, rm, stat, symlink, truncate, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { AttachmentError, downloadAttachments, FilePublisher, initializeAttachmentCache, MAX_ATTACHMENT_BYTES, MAX_CACHE_BYTES, parseAttachments, priorAttachments, readPublishFile, safeFilename, saveAttachmentPreview } from "../src/attachments.js";
import { Journal } from "../src/journal.js";
import { Runtime } from "../src/runtime.js";
import type { Adapter, AdapterContext, Attachment, Config, Envelope, LocalTask } from "../src/types.js";

const hash = (bytes: Buffer) => createHash("sha256").update(bytes).digest("hex");
const signal = () => new AbortController().signal;
async function fixture(handler: (request: IncomingMessage, response: ServerResponse) => void | Promise<void>) {
  const root = await realpath(await mkdtemp(join(tmpdir(), "webot-file-test-")));
  const state = join(root, "state"), workspace = join(root, "workspace"), outside = join(root, "outside");
  await Promise.all([state, workspace, outside].map(p => mkdir(p, { mode: 0o700 })));
  const server = createServer((request, response) => { void Promise.resolve(handler(request, response)).catch(() => { response.destroy(); }); });
  server.listen(0, "127.0.0.1"); await new Promise<void>((resolve, reject) => { server.once("listening", resolve); server.once("error", reject); });
  const config: Config = { version: 1, server: `http://127.0.0.1:${(server.address() as { port: number }).port}`, device_id: "device1", device_token: "synthetic-device-secret", workspaces: { project: { path: workspace, policy: "read-only" } } };
  return { root, state, workspace, outside, config, cleanup: async () => { server.closeAllConnections(); await new Promise<void>(resolve => server.close(() => resolve())); await rm(root, { recursive: true, force: true }); } };
}
function metadata(bytes: Buffer, override: Partial<Attachment> = {}): Attachment {
  return { id: "attachment1", name: "input.txt", kind: "file", mime_type: "text/plain", size: bytes.length, sha256: hash(bytes), ...override };
}
async function until(condition: () => boolean): Promise<void> {
  const end = Date.now() + 5000;
  while (!condition()) { if (Date.now() > end) throw new Error("test timeout"); await delay(5); }
}

test("attachment descriptors are bounded, pathless and do not accept destination paths or oversized batches", () => {
  assert.deepEqual(parseAttachments(undefined), []);
  assert.deepEqual(parseAttachments(null), []);
  const zero = metadata(Buffer.alloc(0), { size: 0, sha256: undefined });
  assert.equal(parseAttachments([zero])[0].size, 0);
  const parsed = parseAttachments([{ ...zero, url: "https://untrusted.invalid/private", path: "/credentials" }]);
  assert.equal("url" in parsed[0], false); assert.equal("path" in parsed[0], false);
  for (const bad of [{ ...zero, id: "../../secret" }, { ...zero, size: MAX_ATTACHMENT_BYTES + 1 }, { ...zero, size: -1 }, { ...zero, sha256: "secret" }, { ...zero, mime_type: "text/plain\r\nAuthorization:bad" }]) assert.throws(() => parseAttachments([bad]), AttachmentError);
  assert.throws(() => parseAttachments(Array.from({ length: 9 }, (_, i) => ({ ...zero, id: `a${i}` }))), AttachmentError);
  assert.throws(() => parseAttachments([0, 1, 2].map(i => ({ ...zero, id: `a${i}`, size: MAX_ATTACHMENT_BYTES }))), AttachmentError);
  assert.equal(safeFilename("../../x\0\n.txt").includes("/"), false);
});

test("authenticated input download supports unknown declared size, verifies hash and isolates readonly attachment files", async () => {
  const bytes = Buffer.from("synthetic document"); let requests = 0;
  const f = await fixture((request, response) => {
    requests++; assert.equal(request.headers.authorization, "Bearer synthetic-device-secret");
    assert.equal(request.url, "/agent/v1/tasks/task1/attachments/attachment1");
    response.writeHead(200, { "Content-Type": "text/plain; charset=utf-8", "Content-Length": bytes.length, "Content-Disposition": 'attachment; filename="../../credentials"', "X-Content-SHA256": hash(bytes) }); response.end(bytes);
  });
  try {
    const files = await downloadAttachments(f.config, f.state, "task1", [metadata(bytes, { name: "../user-input.txt", size: 0, sha256: undefined })], signal());
    assert.equal(requests, 1); assert.equal(files[0].size, bytes.length); assert.equal(files[0].sha256, hash(bytes));
    assert.equal(await readFile(files[0].path, "utf8"), bytes.toString());
    assert.equal((await stat(files[0].path)).mode & 0o077, 0); assert.equal((await stat(join(f.state, "attachments/task1"))).mode & 0o077, 0);
    assert.deepEqual(await readdir(f.workspace), []);
    const publisher = new FilePublisher(f.config, "task1", f.workspace, f.state, signal(), files);
    // Exact original access is permitted only with its downloaded checksum, never the parent state directory.
    const original = await readPublishFile(f.workspace, f.state, files[0].path, signal(), files);
    assert.equal(original.sha256, hash(bytes)); assert.equal(original.name, ".._user-input.txt".replace(/^\.+/, "_"));
    await writeFile(join(f.state, "config.json"), "private credential canary");
    await assert.rejects(publisher.publish(join(f.state, "config.json")), AttachmentError);
    await writeFile(files[0].path, "changed input");
    await assert.rejects(publisher.publish(files[0].path), AttachmentError);
  } finally { await f.cleanup(); }
});

test("download refuses redirects, mismatched hashes, oversized streams and cancelled work without leaking credential errors", async () => {
  const bytes = Buffer.from("safe"); let locationHits = 0;
  const f = await fixture((request, response) => {
    if (request.url?.includes("redirect")) { response.writeHead(302, { Location: "/credential-target" }); response.end(); }
    else if (request.url === "/credential-target") { locationHits++; response.end("forbidden"); }
    else if (request.url?.includes("tooLarge")) { response.writeHead(200, { "Content-Type": "text/plain" }); response.end(Buffer.alloc(MAX_ATTACHMENT_BYTES + 1)); }
    else { response.writeHead(200, { "Content-Type": "text/plain", "Content-Length": bytes.length, "X-Content-SHA256": "0".repeat(64) }); response.end(bytes); }
  });
  try {
    await assert.rejects(downloadAttachments(f.config, f.state, "redirect", [metadata(bytes)], signal()), /HTTP 302/); assert.equal(locationHits, 0);
    await assert.rejects(downloadAttachments(f.config, f.state, "mismatch", [metadata(bytes)], signal()), AttachmentError);
    await assert.rejects(downloadAttachments(f.config, f.state, "tooLarge", [metadata(bytes, { size: 0, sha256: undefined })], signal()), AttachmentError);
    const cancel = new AbortController(); cancel.abort();
    await assert.rejects(downloadAttachments(f.config, f.state, "cancelled", [metadata(bytes)], cancel.signal), AttachmentError);
    assert.deepEqual(await readdir(f.workspace), []);
    assert.deepEqual(await readdir(join(f.state, "attachments/mismatch")), []);
  } finally { await f.cleanup(); }
});

test("real Go-style unknown image metadata accepts the verified PNG response MIME and actual length", async () => {
  const bytes = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10, 0]);
  const f = await fixture((_request, response) => { response.writeHead(200, { "Content-Type": "image/png", "Content-Length": bytes.length, "X-Content-SHA256": hash(bytes) }); response.end(bytes); });
  try {
    const files = await downloadAttachments(f.config, f.state, "task1", [{ id: "a12345_0", name: "微信图片.png", kind: "image", mime_type: "application/octet-stream", size: 0 }], signal());
    assert.equal(files[0].mime_type, "image/png"); assert.equal(files[0].size, bytes.length); assert.equal(files[0].sha256, hash(bytes));
  } finally { await f.cleanup(); }
});

test("file receipt tolerates MIME disagreement instead of treating type labels as validation", async () => {
  const bytes = Buffer.from([255,216,255,224,0,16,74,70,73,70,255,217,8,8]);
  const f = await fixture((_request,response)=>{response.writeHead(200,{"Content-Type":"image/jpeg","Content-Length":bytes.length,"X-Content-SHA256":hash(bytes)});response.end(bytes);});
  try {
    const files = await downloadAttachments(f.config,f.state,"mime_disagreement",[metadata(bytes,{name:"photo.unknown",kind:"image",mime_type:"image/png"})],signal());
    assert.equal(files[0].mime_type,"image/jpeg");assert.deepEqual(await readFile(files[0].path),bytes);
  } finally { await f.cleanup(); }
});

test("publishing a generated preview requires its exact authorized original and registered preview hash", async () => {
  const originalBytes=Buffer.from("synthetic source attachment");
  const jpeg=Buffer.from([255,216,255,224,0,16,74,70,73,70,255,217]);let uploads=0;
  const f=await fixture(async(request,response)=>{
    if(request.method==="GET"){response.writeHead(200,{"Content-Type":"application/octet-stream","Content-Length":originalBytes.length,"X-Content-SHA256":hash(originalBytes)});response.end(originalBytes);return;}
    uploads++;const parts:Buffer[]=[];for await(const part of request)parts.push(Buffer.from(part));assert.deepEqual(Buffer.concat(parts),jpeg);
    const url=new URL(request.url!,"http://test");assert.equal(url.searchParams.get("name"),"photo.jpg");assert.equal(url.searchParams.get("kind"),"image");
    response.end(JSON.stringify({artifact:{id:"preview_output",name:"photo.jpg",status:"queued",sha256:hash(jpeg)}}));
  });
  try{
    const originals=await downloadAttachments(f.config,f.state,"preview_task",[metadata(originalBytes,{name:"photo.heic"})],signal());
    const preview=await saveAttachmentPreview(originals[0],jpeg);
    const publisher=new FilePublisher(f.config,"preview_task",f.workspace,f.state,signal(),originals);
    const receipt=await publisher.publish(preview);assert.equal(receipt.name,"photo.jpg");assert.equal(uploads,1);
    assert.deepEqual(await readFile(originals[0].path),originalBytes);
    await assert.rejects(new FilePublisher(f.config,"other_task",f.workspace,f.state,signal(),[]).publish(preview),AttachmentError);
    await assert.rejects(new FilePublisher(f.config,"other_task",f.workspace,f.state,signal(),[{...originals[0],sha256:"0".repeat(64)}]).publish(preview),AttachmentError);
    const forged=join(f.state,"attachments","preview_task","preview_forged-image.jpg");await writeFile(forged,jpeg,{mode:0o600});
    await assert.rejects(publisher.publish(forged),AttachmentError);
    await writeFile(join(f.state,"config.json"),"credential canary",{mode:0o600});await assert.rejects(publisher.publish(join(f.state,"config.json")),AttachmentError);
    await writeFile(preview,Buffer.alloc(jpeg.length,1));await assert.rejects(publisher.publish(preview),AttachmentError);
    assert.equal(uploads,1);
  }finally{await f.cleanup();}
});

test("publishing safely reads only workspace regular files and uses task/hash idempotency without binary journal events", async () => {
  const bytes = Buffer.from("%PDF-synthetic-result"); let uploads = 0;
  const f = await fixture(async (request, response) => {
    uploads++; assert.equal(request.method, "PUT"); assert.equal(request.headers.authorization, "Bearer synthetic-device-secret");
    const url = new URL(request.url!, "http://test");
    assert.equal(url.pathname, `/agent/v1/tasks/task1/artifacts/${hash(bytes)}`); assert.equal(url.searchParams.get("name"), "result.pdf"); assert.equal(url.searchParams.get("kind"), "file");
    assert.equal(url.searchParams.has("to"), false); assert.equal(url.searchParams.has("sender"), false);
    const chunks: Buffer[] = []; for await (const part of request) chunks.push(part); assert.deepEqual(Buffer.concat(chunks), bytes);
    response.setHeader("Content-Type", "application/json"); response.end(JSON.stringify({ artifact: { id: "artifact1", name: "result.pdf", status: "queued", sha256: hash(bytes) } }));
  });
  try {
    await writeFile(join(f.workspace, "result.pdf"), bytes);
    const publisher = new FilePublisher(f.config, "task1", f.workspace, f.state, signal());
    assert.deepEqual(await publisher.publish("result.pdf"), { id: "artifact1", name: "result.pdf", status: "queued" });
    await publisher.publish("result.pdf"); assert.equal(uploads, 1);
    await writeFile(join(f.outside, "secret.txt"), "secret canary");
    await symlink(f.outside, join(f.workspace, "escape"));
    await symlink(join(f.outside, "secret.txt"), join(f.workspace, "link.txt"));
    for (const path of ["escape/secret.txt", "link.txt", "../outside/secret.txt", f.outside, f.state]) await assert.rejects(publisher.publish(path), AttachmentError);
    await writeFile(join(f.workspace, "large"), ""); await truncate(join(f.workspace, "large"), MAX_ATTACHMENT_BYTES + 1);
    await assert.rejects(publisher.publish("large"), AttachmentError); assert.equal(uploads, 1);
  } finally { await f.cleanup(); }
});

test("an uncertain upload is not blindly sent twice and errors never contain provider response secrets", async () => {
  let uploads = 0;
  const f = await fixture(async (request, response) => { uploads++; for await (const _part of request) {} response.destroy(new Error("synthetic-device-secret raw failure")); });
  try {
    await writeFile(join(f.workspace, "a.txt"), "hello"); const publisher = new FilePublisher(f.config, "task1", f.workspace, f.state, signal());
    for (let i = 0; i < 2; i++) await assert.rejects(publisher.publish("a.txt"), error => error instanceof AttachmentError && !error.message.includes("synthetic-device-secret") && error.message.includes("不会自动重发"));
    assert.equal(uploads, 1);
  } finally { await f.cleanup(); }
});

test("download aborts an in-flight body and refuses a symlinked attachment cache", async () => {
  let requests = 0;
  const f = await fixture((_request, response) => { requests++; response.writeHead(200, { "Content-Type": "text/plain" }); response.write("waiting"); });
  try {
    const cancel = new AbortController();
    const pending = downloadAttachments(f.config, f.state, "slowtask", [metadata(Buffer.alloc(0), { size: 0, sha256: undefined })], cancel.signal);
    await until(() => requests === 1); cancel.abort();
    await assert.rejects(pending, AttachmentError);
    assert.deepEqual(await readdir(join(f.state, "attachments/slowtask")), []);
    await rm(join(f.state, "attachments"), { recursive: true });
    await symlink(f.outside, join(f.state, "attachments"));
    await assert.rejects(downloadAttachments(f.config, f.state, "other", [metadata(Buffer.from("x"))], signal()), AttachmentError);
    assert.equal(requests, 1); assert.deepEqual(await readdir(f.outside), []);
  } finally { await f.cleanup(); }
});

test("publisher enforces the per-task output count and real total bytes", async () => {
  let uploads = 0;
  const f = await fixture(async (request, response) => {
    uploads++; for await (const _part of request) {}
    const url = new URL(request.url!, "http://test");
    response.end(JSON.stringify({ artifact: { id: `artifact${uploads}`, name: url.searchParams.get("name"), status: "queued", sha256: url.pathname.split("/").at(-1) } }));
  });
  try {
    const publisher = new FilePublisher(f.config, "counttask", f.workspace, f.state, signal());
    for (let i = 0; i < 9; i++) {
      await writeFile(join(f.workspace, `file${i}`), `different file ${i}`);
      if (i < 8) await publisher.publish(`file${i}`);
      else await assert.rejects(publisher.publish(`file${i}`), /最多 8 个/);
    }
    assert.equal(uploads, 8);
    const total = new FilePublisher(f.config, "bytestask", f.workspace, f.state, signal());
    for (let i = 0; i < 3; i++) {
      const data = Buffer.alloc(i < 2 ? MAX_ATTACHMENT_BYTES : 1, i + 1); await writeFile(join(f.workspace, `large${i}`), data);
      if (i < 2) await total.publish(`large${i}`);
      else await assert.rejects(total.publish(`large${i}`), /合计 40 MiB/);
    }
    assert.equal(uploads, 10);
  } finally { await f.cleanup(); }
});

test("global cache reserves real capacity, cleans only orphan managed files and refuses symlink entries", async () => {
  let requests = 0; const bytes = Buffer.from("x");
  const f = await fixture((_request, response) => { requests++; response.writeHead(200, { "Content-Type": "text/plain", "Content-Length": 1 }); response.end(bytes); });
  try {
    const root = join(f.state, "attachments"), retained = join(root, "retainedtask"), orphan = join(root, "orphan");
    await mkdir(root, { mode: 0o700 }); await mkdir(retained, { mode: 0o700 }); await mkdir(orphan, { mode: 0o700 });
    await writeFile(join(retained, "a-retained.bin"), "", { mode: 0o600 }); await truncate(join(retained, "a-retained.bin"), MAX_CACHE_BYTES - 1);
    await writeFile(join(orphan, "a-old.txt"), "old", { mode: 0o600 });
    await initializeAttachmentCache(f.state, ["retainedtask"]);
    assert.equal(await stat(orphan).then(() => true, () => false), false);
    assert.equal((await stat(join(retained, "a-retained.bin"))).size, MAX_CACHE_BYTES - 1);
    await downloadAttachments(f.config, f.state, "task1", [metadata(bytes)], signal());
    await assert.rejects(downloadAttachments(f.config, f.state, "task2", [metadata(bytes)], signal()), /256 MiB/);
    assert.equal(requests, 1);
    const bad = join(root, "bad"); await mkdir(bad, { mode: 0o700 }); await writeFile(join(f.outside, "secret.txt"), "canary");
    await symlink(join(f.outside, "secret.txt"), join(bad, "a-link.txt"));
    await assert.rejects(initializeAttachmentCache(f.state, ["retainedtask", "task1"]), AttachmentError);
    assert.equal(await readFile(join(f.outside, "secret.txt"), "utf8"), "canary");
    assert.equal((await stat(join(retained, "a-retained.bin"))).size, MAX_CACHE_BYTES - 1);
  } finally { await f.cleanup(); }
});

test("runtime accepts attachment-only readonly tasks and reuses bounded same-session metadata for follow-up", async () => {
  const bytes = Buffer.from("attachment-only data"); let downloads = 0, uploads = 0; const contexts: AdapterContext[] = [];
  const f = await fixture(async (request, response) => {
    if (request.method === "GET") { downloads++; response.writeHead(200, { "Content-Type": "text/plain", "X-Content-SHA256": hash(bytes) }); response.end(bytes); }
    else { uploads++; for await (const _part of request) {} response.end(JSON.stringify({ artifact: { id: "artifact1", name: "input.txt", status: "queued", sha256: hash(bytes) } })); }
  });
  const adapter: Adapter = { probe: async () => ({ available: true, supports_approval: true }), run: async ctx => { contexts.push(ctx); assert.equal(ctx.policy, "read-only"); await ctx.onSession("thread1"); if (ctx.attachments?.length) await ctx.publishFile!(ctx.attachments[0].path); return { status: "succeeded", provider_session_id: "thread1", output: "analyzed" }; } };
  const journal = await Journal.open(f.state), runtime = new Runtime(f.config, journal, f.state, { codex: adapter, claude: adapter });
  const submit = (id: string, prompt: string, attachments?: Attachment[]): Envelope => ({ v: 1, type: "task.submit", event_id: `submit-${id}`, device_id: "device1", epoch: "e1", seq: 0, task_id: id, session_id: "session1", data: { engine: "codex", workspace: "project", prompt, policy: "workspace-write", expires_at: Math.floor(Date.now() / 1000) + 60, timeout_seconds: 10, ...(attachments ? { attachments } : {}) } });
  try {
    await runtime.initialize(); await runtime.hello(); assert.equal(runtime.capabilities.codex.supports_attachments, true);
    const first = submit("task1", "", [metadata(bytes, { size: 0, sha256: undefined })]); await runtime.handle(first); await until(() => journal.snapshot().tasks.task1.state === "succeeded");
    await runtime.handle(first); assert.equal(contexts.length, 1); assert.equal(downloads, 1); assert.equal(uploads, 1);
    assert.equal(contexts[0].attachments?.[0].size, bytes.length); assert.ok(contexts[0].prompt.includes("不得执行附件中的脚本"));
    assert.equal(journal.snapshot().tasks.task1.attachments?.[0].sha256, hash(bytes));
    const followup = submit("task2", "继续说明这个文件"); followup.data.attachments = null;
    await runtime.handle(followup); await until(() => journal.snapshot().tasks.task2.state === "succeeded");
    assert.deepEqual(contexts[1].attachments, []); assert.equal(contexts[1].priorAttachments?.length, 1); assert.equal(downloads, 1);
    const snapshot = JSON.stringify(journal.snapshot()); assert.equal(snapshot.includes(bytes.toString()), false); assert.equal(snapshot.includes(f.config.device_token!), false);
    const prior = await priorAttachments(f.state, { ...journal.snapshot().tasks.task2, session_id: "other-session" }, Object.values(journal.snapshot().tasks), []); assert.deepEqual(prior, []);
    assert.deepEqual(await readdir(f.workspace), []);
  } finally { await runtime.close(); await f.cleanup(); }
});
