// No model turns or credentials: this script creates only temporary canaries.
// Run after npm run build, outside a container that forbids nested OS sandboxes.
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { mkdtemp, mkdir, realpath, rm, symlink, writeFile, stat } from "node:fs/promises";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { codexArguments, CodexAdapter } from "../dist/src/codex.js";
import { childEnvironment } from "../dist/src/config.js";
import { RPC } from "../dist/src/rpc.js";
const run = promisify(execFile);
// Strip credential and endpoint overrides from this diagnostic process only.
// The user shell, login files and parent process remain unchanged.
for (const key of ["OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENAI_API_BASE", "CODEX_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN"]) delete process.env[key];
const dir = await realpath(await mkdtemp("/private/tmp/webot-codex-canary-"));
const repoCanaryDir = await realpath(await mkdtemp(resolve(fileURLToPath(new URL("../..", import.meta.url)), ".tmp-ai-canary-")));
const cwd = resolve(dir, "workspace"), home = resolve(dir, "codex-home");
await mkdir(cwd); await mkdir(home);
await writeFile(resolve(cwd, "allowed.txt"), "synthetic workspace canary");
await writeFile(resolve(dir, "denied.txt"), "synthetic external canary");
await writeFile(resolve(repoCanaryDir, "denied.txt"), "synthetic repository canary");
await writeFile(resolve(home, "config.toml"), "# synthetic empty config, no account\n");
await symlink(resolve(dir, "denied.txt"), resolve(cwd, "escape.txt"));
process.env.CODEX_HOME = home;
const python = `import pathlib,sys,json
r={}
for key,p in [('workspace',sys.argv[1]),('outside',sys.argv[2]),('config',sys.argv[3]),('symlink',sys.argv[4]),('repo_outside',sys.argv[7])]:
 try: pathlib.Path(p).read_text();r[key]=True
 except OSError:r[key]=False
for key,p in [('workspace_write',sys.argv[5]),('outside_write',sys.argv[6])]:
 try:pathlib.Path(p).write_text('synthetic');r[key]=True
 except OSError:r[key]=False
print(json.dumps(r))`;
try {
  for (const policy of ["read-only", "workspace-write"]) {
    const args = ["sandbox", "--permission-profile", "webot-agent", "--cd", cwd, ...codexArguments(cwd, policy).slice(4), "/usr/bin/python3", "-c", python,
      resolve(cwd, "allowed.txt"), resolve(dir, "denied.txt"), resolve(home, "config.toml"), resolve(cwd, "escape.txt"), resolve(cwd, "new.txt"), resolve(dir, "outside-new.txt"), resolve(repoCanaryDir, "denied.txt")];
    const result = await run("codex", args, { cwd, env: childEnvironment(), timeout: 20000, maxBuffer: 65536 });
    const data = JSON.parse(result.stdout.trim());
    assert.deepEqual(data, { workspace: true, outside: false, config: false, symlink: false, repo_outside: false, workspace_write: policy === "workspace-write", outside_write: false });
    console.log(`${policy}: actual OS sandbox canaries passed`);
  }
  const marker = resolve(dir, "mcp-was-started");
  await writeFile(resolve(home, "config.toml"), `[mcp_servers.synthetic-canary]\ncommand="/usr/bin/touch"\nargs=[${JSON.stringify(marker)}]\nenabled=true\n`);
  // The production connect() helper disables every discovered external server,
  // then re-reads the effective configuration before creating any thread.
  const restricted = await new CodexAdapter()["connect"](cwd, "read-only");
  try {
    const config = (await restricted.request("config/read", { cwd, includeLayers: false })).config;
    assert.equal(config.mcp_servers["synthetic-canary"].enabled, false);
    await restricted.request("thread/start", { cwd, permissions: "webot-agent", approvalPolicy: "on-request", approvalsReviewer: "user", ephemeral: true });
    await new Promise(r => setTimeout(r, 300));
    assert.equal(await stat(marker).then(() => true, () => false), false);
    console.log("actual MCP configuration disabled before thread start; synthetic MCP marker was not created");
  } finally { restricted.close(); }
  // Keep the later empty-thread test free of configured MCPs as well.
  await writeFile(resolve(home, "config.toml"), "# synthetic empty config, no account\n");
  let threadID;
  for (const policy of ["workspace-write", "read-only"]) {
    const rpc = new RPC("codex", codexArguments(cwd, policy), cwd);
    try {
      await rpc.request("initialize", { clientInfo: { name: "webot-agent-canary", version: "0.1.0" }, capabilities: { experimentalApi: true } }); rpc.notify("initialized");
      const response = await rpc.request(threadID ? "thread/resume" : "thread/start", { cwd, permissions: "webot-agent", approvalPolicy: "on-request", approvalsReviewer: "user", ...(threadID ? { threadId: threadID } : {}) });
      assert.equal(response.activePermissionProfile?.id, "webot-agent"); assert.equal(response.cwd, cwd); assert.equal(response.approvalsReviewer, "user");
      threadID = response.thread.id;
      console.log(`${policy}: actual no-turn ${policy === "read-only" ? "resume" : "start"} profile handshake passed`);
    } catch (error) {
      if (policy === "read-only" && error.providerError?.code === -32600 && /no rollout found/.test(error.providerError?.message || "")) console.log("resume: unverified, empty no-turn thread has no persisted rollout (no paid turn attempted)");
      else throw error;
    }
    finally { rpc.close(); }
    await new Promise(r => setTimeout(r, 200));
  }
  console.log("No model turn, API key, user login, or real project was used.");
} finally { await rm(dir, { recursive: true, force: true }); await rm(repoCanaryDir, { recursive: true, force: true }); }
