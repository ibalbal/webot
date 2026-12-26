import { randomBytes } from "node:crypto";
import { hostname } from "node:os";
import { realpath, rm, stat } from "node:fs/promises";
import { resolve } from "node:path";
import { acquireLock, Journal } from "./journal.js";
import { isWithin, loadConfig, saveConfig, serverURL, workspacePath } from "./config.js";
import { Runtime } from "./runtime.js";
import { DeviceAuthorizationError, Transport } from "./transport.js";
import { ConnectError } from "./errors.js";
import { activateGeneration, activateLegacyProfile, assertLegacyNotRunning, createGeneration, discoverLegacyProfile, locateProfile, matchingAlias, preflightGeneration, prepareProfileContainer, snapshotLegacy } from "./profiles.js";
import type { Adapter, Config, Engine, Policy, Workspace } from "./types.js";

export { ConnectError } from "./errors.js";
export interface ConnectionToken {
  v: 1; server: string; code: string; expires_at: number; transport: "tls" | "private-http";
}
export function parseConnectionToken(value: string, now = Math.floor(Date.now() / 1000)): ConnectionToken {
  const invalid = () => new ConnectError("连接令牌无效，请从 webot 的 AI 控制页面重新复制完整命令。");
  if (value.length > 4096 || !/^wb1\.[A-Za-z0-9_-]+$/.test(value)) throw invalid();
  const encoded = value.slice(4);
  let token: ConnectionToken;
  try {
    const bytes = Buffer.from(encoded, "base64url");
    if (bytes.toString("base64url") !== encoded) throw invalid();
    token = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
  } catch { throw invalid(); }
  if (!token || typeof token !== "object" || Array.isArray(token) || Object.keys(token).sort().join(",") !== "code,expires_at,server,transport,v" || token.v !== 1 || typeof token.server !== "string" || token.server.length > 512 || typeof token.code !== "string" || !/^[A-Fa-f0-9]{16}$/.test(token.code) || !Number.isSafeInteger(token.expires_at) || !["tls", "private-http"].includes(token.transport)) throw invalid();
  if (token.expires_at <= now) throw new ConnectError("连接令牌已过期，请在 webot 重新生成。已绑定的电脑可直接运行 webot-agent connect，无需新令牌。");
  if (token.expires_at > now + 600) throw invalid();
  let server: string;
  try { server = serverURL(token.server, token.transport === "private-http"); }
  catch { throw new ConnectError("此连接地址不受支持。公网使用 HTTPS；内网 HTTP 仅支持明确授权的私有 IPv4 地址。"); }
  if (token.transport === "tls" && !server.startsWith("https:")) throw invalid();
  if (token.transport === "private-http" && !server.startsWith("http:")) throw invalid();
  return { ...token, server };
}

export async function postJSON(server: string, path: string, body: unknown, signal?: AbortSignal): Promise<{ status: number; data: Record<string, any> }> {
  let response: Response;
  try {
    response = await fetch(new URL(path, server), { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), redirect: "manual", signal: signal ? AbortSignal.any([signal, AbortSignal.timeout(15000)]) : AbortSignal.timeout(15000) });
  } catch { throw new ConnectError("无法连接 webot，请检查服务器地址、网络和服务状态后重试。"); }
  const reader = response.body?.getReader();
  const chunks: Uint8Array[] = []; let size = 0;
  if (reader) for (;;) {
    const part = await reader.read(); if (part.done) break;
    size += part.value.length;
    if (size > 65536) { await reader.cancel(); throw new ConnectError("服务器响应异常，请核对 webot 服务地址。"); }
    chunks.push(part.value);
  }
  let data: Record<string, any>;
  try { data = JSON.parse(Buffer.concat(chunks).toString("utf8")); }
  catch { throw new ConnectError("服务器响应异常，请核对 webot 服务地址和版本。"); }
  if (!data || typeof data !== "object" || Array.isArray(data)) throw new ConnectError("服务器响应异常，请核对 webot 服务地址和版本。");
  if (!response.ok) {
    if (response.status === 410 || response.status === 404) throw new ConnectError("连接令牌已过期、已使用或不可用，请在 webot 重新生成。");
    if (response.status === 429) throw new ConnectError("连接尝试过于频繁，请稍后再试。");
    throw new ConnectError(`webot 拒绝连接（HTTP ${response.status}），请检查插件是否启用及服务器版本。`);
  }
  return { status: response.status, data };
}

export interface ConnectOptions {
  stateDir?: string; stateRoot?: string; cwd?: string; token?: string; workspace?: string; alias?: string; name?: string; policy?: Policy;
}
export interface ConnectDependencies {
  adapters: Record<Engine, Adapter>; signal?: AbortSignal; interactive?: boolean;
  chooseWorkspace?: (suggested: string, policy?: Policy) => Promise<string>;
  log?: (message: string) => void;
  request?: typeof postJSON;
}
export async function prepareConnectWorkspace(config: Config, options: ConnectOptions, deps: Pick<ConnectDependencies, "interactive" | "chooseWorkspace">): Promise<{ alias: string; workspace: Workspace }> {
  const alias = options.alias || (config.workspaces.project ? "project" : Object.keys(config.workspaces)[0]) || "project";
  if (!/^[A-Za-z0-9_-]{1,48}$/.test(alias)) throw new ConnectError("工作区别名只支持英文字母、数字、下划线或短横线，最长 48 字符。");
  const old = config.workspaces[alias];
  const policy = options.policy || old?.policy || "read-only";
  let path = options.workspace || (options.stateDir ? old?.path : undefined) || options.cwd || process.cwd();
  if (!options.workspace && deps.interactive && deps.chooseWorkspace) path = await deps.chooseWorkspace(path, policy);
  if (!["read-only", "workspace-write"].includes(policy)) throw new ConnectError("权限需为 read-only 或 workspace-write。");
  let canonical: string;
  try { canonical = await workspacePath({ path: resolve(path), policy }, options.stateDir || options.stateRoot || (await locateProfile(await realpath(resolve(path)))).container); }
  catch { throw new ConnectError("工作区不存在、不可访问，或包含 Agent 凭证目录。请选择单独的项目目录，再重试连接令牌。"); }
  if (old && canonical !== await realpath(old.path)) throw new ConnectError("这个工作区别名已绑定其他目录，不能带旧 AI 会话切换项目。请用 --alias 新别名和 --workspace 新目录，或直接运行 webot-agent start 使用原配置。");
  for (const [name, entry] of Object.entries(config.workspaces)) {
    if (name === alias) continue;
    const root = await realpath(entry.path);
    if (isWithin(root, canonical) || isWithin(canonical, root)) throw new ConnectError("工作区不能与已有别名的目录重叠，请选择独立项目目录。");
  }
  return { alias, workspace: { path: canonical, policy } };
}

export async function runConfiguredAgent(config: Config, stateDir: string, deps: ConnectDependencies): Promise<void> {
  const journal = await Journal.open(stateDir);
  const runtime = new Runtime(config, journal, stateDir, deps.adapters);
  await runtime.initialize();
  deps.log?.("Agent 正在连接；保持此进程运行，按 Ctrl+C 停止。设备令牌不会输出。");
  await new Transport(runtime).run(deps.signal);
}

export async function connectAndRun(options: ConnectOptions, deps: ConnectDependencies): Promise<void> {
  // Parse before touching persistent state: invalid/expired tickets cannot change an active connection.
  const token = options.token ? parseConnectionToken(options.token) : undefined;
  if (options.policy !== undefined && !["read-only", "workspace-write"].includes(options.policy)) throw new ConnectError("权限需为 read-only 或 workspace-write。");
  let candidate: string;
  try { candidate = await realpath(resolve(options.workspace || options.cwd || process.cwd())); }
  catch { throw new ConnectError("当前工作区不存在或不可访问，请进入真实项目目录后重试。"); }
  const statuses = new Map<string, number>();
  const lookup = async (workspace: string) => discoverLegacyProfile(await locateProfile(workspace, options.stateDir, options.stateRoot), options.stateRoot, deps.signal, statuses);
  let profile = await lookup(candidate);
  let existing = profile.stateDir ? await loadConfig(profile.stateDir) : { version: 1 as const, workspaces: {} };
  // An explicitly chosen legacy state directory keeps its existing project selection.
  if (options.stateDir && !options.workspace && !options.cwd) {
    const alias = options.alias || (existing.workspaces.project ? "project" : Object.keys(existing.workspaces)[0]);
    const saved = existing.workspaces[alias];
    if (saved) candidate = await realpath(saved.path).catch(() => { throw new ConnectError("原工作区不可访问，请用 --workspace 指定存在的目录。"); });
  }
  let alias = options.alias || await matchingAlias(existing, candidate) || "project";
  const inherited = existing.workspaces[alias];
  let policy = options.policy || (inherited && await realpath(inherited.path).catch(() => "") === candidate ? inherited.policy : "read-only");
  if (!["read-only", "workspace-write"].includes(policy)) throw new ConnectError("权限需为 read-only 或 workspace-write。");
  if (!options.workspace && deps.interactive && deps.chooseWorkspace) {
    const chosen = await deps.chooseWorkspace(candidate, policy);
    try { candidate = await realpath(resolve(chosen)); }
    catch { throw new ConnectError("工作区不存在或不可访问，请进入真实项目目录后重试。"); }
  }
  profile = await lookup(candidate);
  await prepareProfileContainer(profile, options.stateRoot);
  const releases: Array<() => Promise<void>> = [];
  let staged: string | undefined, legacyArchive: string | undefined, deviceSaved = false, operationFailed = false;
  const lock = async (dir: string) => {
    try { releases.push(await acquireLock(dir)); }
    catch { throw new ConnectError("这个项目已有 Agent 运行，或状态目录不可写。请先停止原 Agent，再执行连接命令。"); }
  };
  try {
    await lock(profile.container);
    profile = await lookup(candidate);
    if (profile.automatic) await assertLegacyNotRunning(candidate, options.stateRoot);
    if (profile.stateDir && profile.stateDir !== profile.container) await lock(profile.stateDir);
    existing = profile.stateDir ? await loadConfig(profile.stateDir) : { version: 1, workspaces: {} };
    alias = options.alias || await matchingAlias(existing, candidate) || "project";
    const oldWorkspace = existing.workspaces[alias];
    policy = options.policy || (oldWorkspace && await realpath(oldWorkspace.path).catch(() => "") === candidate ? oldWorkspace.policy : "read-only");
    const paired = Boolean(existing.device_id && existing.device_token && existing.server);
    if (!token && !paired) { if (profile.legacyRejected) throw new DeviceAuthorizationError(); throw new ConnectError("当前项目尚未绑定电脑，请从 webot 的 AI 控制页面复制带新令牌的连接命令。"); }
    const base = token ? { version: 1 as const, workspaces: {} } : existing;
    const selected = await prepareConnectWorkspace(base, { ...options, stateDir: profile.container, workspace: candidate, alias, policy }, {});
    deps.log?.(`工作区 ${selected.alias}：${selected.workspace.path}（${selected.workspace.policy}）`);
    if (deps.signal?.aborted) throw new ConnectError("连接已取消，未启动新的 Agent 进程。");
    let config: Config, runDir: string;
    if (token) {
      if (profile.stateDir) {
        const journal = await Journal.open(profile.stateDir);
        if (Object.values(journal.snapshot().tasks).some(task => !["succeeded", "failed", "canceled", "unknown"].includes(task.state))) throw new ConnectError("原连接还有未结束的任务。请先停止并核对在途任务，再用新令牌换绑；旧任务不会移到新电脑。");
      }
      const name = options.name || existing.name || hostname().replace(/\s+/g, "-");
      if (!name.trim() || Buffer.byteLength(name) > 80) throw new ConnectError("电脑名称不能为空，且最多 80 字节。可用 --name 指定简短名称。");
      let generation: Awaited<ReturnType<typeof createGeneration>>;
      config = { version: 1, workspaces: { [selected.alias]: selected.workspace } };
      try {
        generation = await createGeneration(profile); staged = generation.stateDir;
        await preflightGeneration(staged);
        await lock(staged);
        await saveConfig(staged, config);
        legacyArchive = await snapshotLegacy(profile);
      } catch (error) { if (error instanceof ConnectError) throw error; throw new ConnectError("无法准备新连接的私有状态或归档，未领取新凭证。请检查磁盘空间与目录权限。"); }
      if (token.expires_at <= Math.floor(Date.now() / 1000)) throw new ConnectError("确认目录期间令牌已过期，请在 webot 重新生成，原连接未改变。");
      const request = deps.request || postJSON;
      const claimed = await request(token.server, "/agent/v1/pairings/claim", { code: token.code, name, fingerprint: randomBytes(16).toString("hex") }, deps.signal);
      if (typeof claimed.data.pairing_id !== "string" || typeof claimed.data.claim_token !== "string") throw new ConnectError("服务器未返回有效连接凭据，请核对 webot 版本。原连接未改变。");
      const completed = await request(token.server, "/agent/v1/pairings/complete", { pairing_id: claimed.data.pairing_id, claim_token: claimed.data.claim_token }, deps.signal);
      if (completed.status === 202) throw new ConnectError("服务端仍要求网页批准。请升级 webot 并重新生成一键连接令牌。原连接未改变。");
      if (typeof completed.data.device_id !== "string" || !/^[A-Za-z0-9_-]{1,128}$/.test(completed.data.device_id) || typeof completed.data.device_token !== "string" || !completed.data.device_token || completed.data.device_token.length > 512) throw new ConnectError("服务器未返回有效设备凭证，请核对 webot 版本。原连接未改变。");
      Object.assign(config, { server: token.server, device_id: completed.data.device_id, device_token: completed.data.device_token, name, allow_private_http: token.transport === "private-http" });
      await rm(resolve(staged, "write-check.json"), { force: true });
      await saveConfig(staged, config); deviceSaved = true;
      try { await activateGeneration(profile, generation.generation, candidate); }
      catch { throw new ConnectError("新凭证已安全保存，但项目连接索引未能完整确认。请保留私有状态目录，以便检查磁盘与目录权限后恢复。"); }
      runDir = staged;
      deps.log?.(paired ? "新令牌已完成换绑，原凭证与任务日志已保留；新连接使用独立会话。" : "电脑已绑定，正在自动上线；当前账号的微信会自动关联。");
    } else {
      config = existing; runDir = profile.stateDir!;
      const previousPolicy = oldWorkspace?.policy;
      config.workspaces[selected.alias] = selected.workspace;
      await saveConfig(runDir, config);
      await activateLegacyProfile(profile);
      if (previousPolicy && previousPolicy !== selected.workspace.policy) {
        deps.log?.(`工作区 ${selected.alias} 权限已更新：${previousPolicy} -> ${selected.workspace.policy}。`);
      }
      deps.log?.("复用当前项目已保存的连接，无需新令牌。");
    }
    await runConfiguredAgent(config, runDir, deps);
  } catch (error) {
    operationFailed = true; throw error;
  } finally {
    let lockFailure = false;
    for (const release of releases.reverse()) { try { await release(); } catch { lockFailure = true; } }
    if (staged && !deviceSaved) await rm(staged, { recursive: true, force: true }).catch(() => {});
    if (legacyArchive && !deviceSaved) await rm(legacyArchive, { recursive: true, force: true }).catch(() => {});
    if (lockFailure && !operationFailed) throw new ConnectError("Agent 已停止，但状态锁未能释放。请保留状态目录并检查目录权限后重试。");
  }
}

export async function commandStateDir(explicitState?: string, workspace = process.cwd(), stateRoot?: string): Promise<string> {
  const canonical = await realpath(resolve(workspace));
  const profile = await discoverLegacyProfile(await locateProfile(canonical, explicitState, stateRoot), stateRoot);
  return profile.stateDir || profile.container;
}

export async function updateWorkspacePolicy(options: { stateDir?: string; stateRoot?: string; workspace?: string; cwd?: string; alias: string; policy: string }): Promise<{ stateDir: string; alias: string; previous: Policy; policy: Policy }> {
  if (!options.alias || !/^[A-Za-z0-9_-]{1,48}$/.test(options.alias)) throw new ConnectError("工作区别名无效，请提供已配置的工作区别名。");
  if (options.policy !== "read-only" && options.policy !== "workspace-write") throw new ConnectError("权限需为 read-only 或 workspace-write。");
  const dir = await commandStateDir(options.stateDir, options.workspace || options.cwd || process.cwd(), options.stateRoot);
  const config = await loadConfig(dir);
  const existing = config.workspaces[options.alias];
  if (!existing) {
    const names = Object.keys(config.workspaces);
    throw new ConnectError(names.length ? `未找到工作区 ${options.alias}。当前可用别名：${names.join(", ")}。` : "当前目录尚未配置任何工作区，请先运行 webot-agent connect 或 webot-agent workspace add。");
  }
  const previous = existing.policy;
  config.workspaces[options.alias] = { ...existing, policy: options.policy };
  await saveConfig(dir, config);
  return { stateDir: dir, alias: options.alias, previous, policy: options.policy };
}
