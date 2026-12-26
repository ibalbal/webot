#!/usr/bin/env node
import { randomBytes } from "node:crypto";
import { parseArgs } from "node:util";
import { mkdir, realpath, stat } from "node:fs/promises";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { setTimeout as delay } from "node:timers/promises";
import { createInterface } from "node:readline/promises";
import { defaultStateDir, loadConfig, saveConfig, serverURL, workspacePath, isWithin } from "./config.js";
import { acquireLock } from "./journal.js";
import { CodexAdapter } from "./codex.js";
import { ClaudeAdapter } from "./claude.js";
import { commandStateDir, ConnectError, connectAndRun, postJSON, updateWorkspacePolicy } from "./connect.js";
import { AGENT_VERSION } from "./version.js";
import type { Policy } from "./types.js";

export const post = postJSON;
const usage = "首次或换绑：webot-agent connect --token CONNECTION_TOKEN\n已绑定：webot-agent connect\n默认使用当前项目目录，自动保存和选择独立项目配置；显式新令牌会实际换绑，旧凭证与日志保留。\n可选：--workspace DIR --alias NAME --name NAME --policy read-only|workspace-write\nwebot-agent pair --server https://webot.example --code CODE --name NAME（旧配对）\nwebot-agent workspace add ALIAS DIR [--policy read-only|workspace-write]\nwebot-agent workspace policy ALIAS read-only|workspace-write\nwebot-agent workspace list\nwebot-agent doctor\nwebot-agent start\nwebot-agent --version\n高级兼容选项：--state-dir DIR。通常无需设置；connect 在一个进程内连接，不需要额外 SSH 终端，不安装自启动服务。";
async function main(): Promise<void> {
  const parsed = parseArgs({ allowPositionals: true, options: {
    "state-dir": { type: "string" }, server: { type: "string" }, code: { type: "string" }, name: { type: "string" }, policy: { type: "string" }, token: { type: "string" }, workspace: { type: "string" }, alias: { type: "string" }, help: { type: "boolean", short: "h" }, version: { type: "boolean", short: "v" },
  } });
  const [command, subcommand, alias, path] = parsed.positionals;
  if (parsed.values.version) { console.log(AGENT_VERSION); return; }
  if (parsed.values.help || !command) { console.log(usage); return; }
  if (command === "connect" || command === "start") {
    const controller = new AbortController();
    const stop = () => controller.abort(); process.once("SIGINT", stop); process.once("SIGTERM", stop);
    const interactive = command === "connect" && Boolean(process.stdin.isTTY && process.stdout.isTTY);
    try {
      await connectAndRun({ stateDir: parsed.values["state-dir"], token: parsed.values.token, workspace: parsed.values.workspace, alias: parsed.values.alias, name: parsed.values.name, policy: parsed.values.policy as Policy | undefined }, {
        adapters: { codex: new CodexAdapter(), claude: new ClaudeAdapter() }, signal: controller.signal, interactive, log: console.log,
        chooseWorkspace: async (suggested, policy) => {
          const input = createInterface({ input: process.stdin, output: process.stdout });
          try { const answer = await input.question(`确认 AI 工作区（${policy === "workspace-write" ? "允许工作区修改" : "只读"}，可填写其他项目目录）[${suggested}]：`, { signal: controller.signal }); return answer.trim() || suggested; }
          finally { input.close(); }
        },
      });
    } finally { process.removeListener("SIGINT", stop); process.removeListener("SIGTERM", stop); }
    return;
  }
  if (command === "workspace" && subcommand === "policy") {
    const targetPolicy = path || parsed.values.policy;
    if (!alias || !targetPolicy) throw new ConnectError("用法：webot-agent workspace policy <alias> <read-only|workspace-write>");
    const result = await updateWorkspacePolicy({ stateDir: parsed.values["state-dir"], workspace: parsed.values.workspace, alias, policy: targetPolicy });
    console.log(result.previous === result.policy ? `工作区 ${result.alias} 权限已为 ${result.policy}。` : `已将工作区 ${result.alias} 权限从 ${result.previous} 更新为 ${result.policy}。重启 Agent 后生效。`);
    return;
  }
  const dir = command === "pair" ? resolve(parsed.values["state-dir"] || defaultStateDir()) : await commandStateDir(parsed.values["state-dir"], parsed.values.workspace || process.cwd());
  if (command !== "doctor" && !(command === "workspace" && subcommand === "list")) await mkdir(dir, { recursive: true, mode: 0o700 });
  const config = await loadConfig(dir);
  if (command === "pair") {
    const release = await acquireLock(dir);
    try {
    if (config.device_id || config.device_token || await stat(resolve(dir, "journal.json")).then(() => true, () => false)) throw new Error("This directory was already paired or used; use a new --state-dir and revoke the old device");
    if (!parsed.values.server || !parsed.values.code || !parsed.values.name) throw new Error("pair requires --server, --code and --name");
    const server = serverURL(parsed.values.server);
    const fingerprint = randomBytes(16).toString("hex");
    const claim = await post(server, "/agent/v1/pairings/claim", { code: parsed.values.code, name: parsed.values.name, fingerprint });
    if (typeof claim.data.pairing_id !== "string" || typeof claim.data.claim_token !== "string") throw new Error("Invalid pairing claim response");
    console.log(`核对指纹 ${fingerprint}，然后在 webot 页面批准此电脑。`);
    const deadline = Math.min(Number(claim.data.expires_at) * 1000, Date.now() + 300000);
    if (!Number.isFinite(deadline)) throw new Error("Invalid pairing expiry");
    while (Date.now() < deadline) {
      const completed = await post(server, "/agent/v1/pairings/complete", { pairing_id: claim.data.pairing_id, claim_token: claim.data.claim_token });
      if (completed.status === 202) { await delay(2000); continue; }
      if (typeof completed.data.device_id !== "string" || typeof completed.data.device_token !== "string") throw new Error("Invalid device response");
      Object.assign(config, { server, device_id: completed.data.device_id, device_token: completed.data.device_token, name: parsed.values.name });
      await saveConfig(dir, config); console.log("配对完成。请配置本地工作区，然后运行 webot-agent start。"); return;
    }
    throw new Error("Pairing expired; create a fresh code in webot");
    } finally { await release(); }
  }
  if (command === "workspace" && subcommand === "add") {
    if (!alias || !path || !/^[A-Za-z0-9_-]{1,48}$/.test(alias)) throw new Error("workspace add requires a simple alias and local directory");
    const policy = (parsed.values.policy || "read-only") as Policy;
    if (!["read-only", "workspace-write"].includes(policy)) throw new Error("policy must be read-only or workspace-write");
    const entry = { path: await realpath(path), policy }; await workspacePath(entry, dir);
    for (const [oldAlias, old] of Object.entries(config.workspaces)) {
      const oldRoot = await realpath(old.path);
      if (oldAlias !== alias && (isWithin(oldRoot, entry.path) || isWithin(entry.path, oldRoot))) throw new Error("Workspace aliases must not point to overlapping directories");
    }
    config.workspaces[alias] = entry; await saveConfig(dir, config); console.log(`已设置工作区 ${alias} (${policy})。重启 Agent 后生效。`); return;
  }
  if (command === "workspace" && subcommand === "list") {
    console.log(JSON.stringify(Object.entries(config.workspaces).map(([name, value]) => ({ name, ...value })), null, 2)); return;
  }
  const adapters = { codex: new CodexAdapter(), claude: new ClaudeAdapter() };
  if (command === "doctor") {
    console.log(JSON.stringify({ paired: Boolean(config.device_id && config.device_token), server: config.server, engines: { codex: await adapters.codex.probe(), claude: await adapters.claude.probe() }, workspaces: Object.keys(config.workspaces) }, null, 2)); return;
  }
  console.log(usage);
}
if (process.argv[1] && import.meta.url === pathToFileURL(await realpath(process.argv[1])).href) {
  main().catch(error => { console.error(error instanceof ConnectError ? error.message : "Agent 操作失败。请检查本地配置、权限、网络及 webot 配对状态；未输出可能含凭证的原始错误。"); process.exitCode = 1; });
}
