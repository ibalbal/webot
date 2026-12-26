import { lstat, mkdir, open, readFile, readdir, realpath, stat } from "node:fs/promises";
import { createHash, randomUUID } from "node:crypto";
import { basename, dirname, join, resolve } from "node:path";
import { atomicJSON, defaultStateDir, loadConfig, serverURL } from "./config.js";
import { ConnectError } from "./errors.js";
import type { Config } from "./types.js";

const generationPattern = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;
interface ActiveProfile { version: 1; workspace: string; generation?: string; legacy_state_dir?: string }
export interface ProjectProfile { container: string; stateDir?: string; workspace: string; generation?: string; automatic: boolean; legacyRejected?: boolean }
interface LegacyCandidate { stateDir: string; config: Config; activity: number }
const legacyName = /^\.webot-agent(?:-[A-Za-z0-9_.-]{1,96})?$/;
async function canonicalLocation(value: string): Promise<string> {
  let path = resolve(value); const tail: string[] = [];
  for (;;) {
    try { return join(await realpath(path), ...tail.reverse()); }
    catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "ENOENT" || dirname(path) === path) throw error;
      tail.push(basename(path)); path = dirname(path);
    }
  }
}

async function exists(path: string): Promise<boolean> { return stat(path).then(() => true, error => { if (error.code === "ENOENT") return false; throw error; }); }
export async function privateDirectory(path: string): Promise<void> {
  await mkdir(path, { recursive: true, mode: 0o700 });
  const info = await lstat(path);
  if (!info.isDirectory() || info.isSymbolicLink() || (info.mode & 0o077) !== 0) throw new ConnectError("Agent 状态目录必须是仅当前用户可访问的真实目录，请检查目录权限。");
}
async function activeProfile(container: string): Promise<ActiveProfile | undefined> {
  const file = join(container, "active.json");
  let info;
  try { info = await lstat(file); } catch (error) { if ((error as NodeJS.ErrnoException).code === "ENOENT") return; throw error; }
  if (!info.isFile() || info.isSymbolicLink() || info.size > 8192 || (info.mode & 0o077) !== 0) throw new ConnectError("当前项目的连接索引不安全或已损坏，请保留状态目录后检查，未覆盖原凭证。");
  let value: ActiveProfile;
  try { value = JSON.parse(await readFile(file, "utf8")); } catch { throw new ConnectError("当前项目的连接索引已损坏，请保留状态目录后检查，未覆盖原凭证。"); }
  const generation = typeof value.generation === "string" && generationPattern.test(value.generation);
  const legacy = typeof value.legacy_state_dir === "string" && value.legacy_state_dir.length <= 4096;
  if (value.version !== 1 || typeof value.workspace !== "string" || !value.workspace || generation === legacy) throw new ConnectError("当前项目的连接索引无效，未覆盖原凭证。");
  return value;
}
export async function matchingAlias(config: Config, workspace: string): Promise<string | undefined> {
  for (const alias of Object.keys(config.workspaces).sort((a, b) => a === "project" ? -1 : b === "project" ? 1 : a.localeCompare(b))) {
    if (await realpath(config.workspaces[alias].path).catch(() => "") === workspace) return alias;
  }
}
/** Pure lookup: doctor/help do not create state directories. */
export async function locateProfile(workspace: string, explicitState?: string, stateRoot = defaultStateDir()): Promise<ProjectProfile> {
  const base = explicitState ? undefined : await canonicalLocation(stateRoot);
  const container = explicitState ? await canonicalLocation(explicitState) : join(base!, "projects", createHash("sha256").update(workspace).digest("hex"));
  const active = await activeProfile(container);
  if (active) {
    if (!explicitState && active.workspace !== workspace) throw new ConnectError("当前目录的连接索引与工作区不一致，未复用其他项目的会话。");
    const path = active.legacy_state_dir || join(container, "generations", active.generation!);
    const info = await lstat(path).catch(() => undefined);
    if (!info?.isDirectory() || info.isSymbolicLink() || (info.mode & 0o077) !== 0 || await realpath(path) !== path) throw new ConnectError("当前项目的连接目录不可用，请保留状态目录后检查，未覆盖原凭证。");
    if (active.legacy_state_dir) {
      if (explicitState ? path !== container : path !== base! && (dirname(path) !== dirname(base!) || !legacyName.test(basename(path)))) throw new ConnectError("历史连接索引超出当前用户的受管目录，未读取其他位置的凭证。");
      if (!await matchingAlias(await loadConfig(path), active.workspace)) throw new ConnectError("历史连接的工作区已改变，未把其他项目的会话带入当前目录。");
    }
    return { container, stateDir: path, generation: active.generation, workspace: active.workspace, automatic: !explicitState };
  }
  if (explicitState) {
    return { container, stateDir: await exists(join(container, "config.json")) || await exists(join(container, "journal.json")) ? container : undefined, workspace, automatic: false };
  }
  return { container, workspace, automatic: true };
}
export async function legacyCandidates(workspace: string, stateRoot = defaultStateDir()): Promise<LegacyCandidate[]> {
  const base = await canonicalLocation(stateRoot), parent = dirname(base);
  const entries = await readdir(parent).catch((error: NodeJS.ErrnoException) => { if (error.code === "ENOENT") return []; throw error; });
  const names = entries.filter(name => legacyName.test(name)).sort().slice(0, 32);
  // Synthetic/custom roots may have an explicit legacy config with a different basename.
  if (!names.includes(basename(base)) && await exists(join(base, "config.json"))) names.unshift(basename(base));
  const candidates: LegacyCandidate[] = [];
  for (const name of names.slice(0, 32)) {
    const stateDir = join(parent, name);
    try {
      const info = await lstat(stateDir), file = await lstat(join(stateDir, "config.json"));
      if (!info.isDirectory() || info.isSymbolicLink() || (info.mode & 0o077) !== 0 || !file.isFile() || file.isSymbolicLink() || (file.mode & 0o077) !== 0 || file.size > 65536 || await realpath(stateDir) !== stateDir) continue;
      const config = await loadConfig(stateDir);
      if (!config.server || !config.device_id || !config.device_token || !await matchingAlias(config, workspace)) continue;
      serverURL(config.server, config.allow_private_http === true);
      const journal = await lstat(join(stateDir, "journal.json")).catch(() => undefined);
      if (journal && (!journal.isFile() || journal.isSymbolicLink() || (journal.mode & 0o077) !== 0)) continue;
      candidates.push({ stateDir, config, activity: journal?.mtimeMs || file.mtimeMs });
    } catch { /* One invalid legacy directory must not hide another valid binding. */ }
  }
  return candidates.sort((a, b) => b.activity - a.activity || a.stateDir.localeCompare(b.stateDir));
}
export async function inspectLegacyDevice(config: Config, signal?: AbortSignal): Promise<number> {
  try {
    const response = await fetch(new URL("/agent/v1/device", serverURL(config.server!, config.allow_private_http === true)), { headers: { Authorization: `Bearer ${config.device_token}` }, redirect: "manual", signal: signal ? AbortSignal.any([signal, AbortSignal.timeout(5000)]) : AbortSignal.timeout(5000) });
    if (response.status !== 200) { await response.body?.cancel(); return response.status; }
    const reader = response.body?.getReader(); let size = 0; const chunks: Uint8Array[] = [];
    if (reader) for (;;) { const part = await reader.read(); if (part.done) break; size += part.value.length; if (size > 65536) { await reader.cancel(); return 502; } chunks.push(part.value); }
    const value = JSON.parse(Buffer.concat(chunks).toString("utf8"));
    return value.device?.id === config.device_id && value.device?.status !== "revoked" ? 200 : 401;
  } catch { return 503; }
}
export async function discoverLegacyProfile(profile: ProjectProfile, stateRoot = defaultStateDir(), signal?: AbortSignal, cache = new Map<string, number>()): Promise<ProjectProfile> {
  if (profile.stateDir || !profile.automatic) return profile;
  const candidates = await legacyCandidates(profile.workspace, stateRoot);
  const statuses = new Map<string, number>();
  for (let offset = 0; offset < candidates.length; offset += 4) {
    await Promise.all(candidates.slice(offset, offset + 4).map(async candidate => {
      const key = candidate.stateDir + ":" + createHash("sha256").update(candidate.config.device_token!).digest("hex");
      let status = cache.get(key); if (status === undefined) { status = await inspectLegacyDevice(candidate.config, signal); cache.set(key, status); }
      statuses.set(candidate.stateDir, status);
    }));
    const valid = candidates.find(candidate => statuses.get(candidate.stateDir) === 200);
    if (valid) return { ...profile, stateDir: valid.stateDir };
    if (signal?.aborted) break;
  }
  const compatible = candidates.find(candidate => statuses.get(candidate.stateDir) === 404);
  return compatible ? { ...profile, stateDir: compatible.stateDir } : { ...profile, legacyRejected: [...statuses.values()].some(status => status === 401 || status === 403) };
}
export async function assertLegacyNotRunning(workspace: string, stateRoot = defaultStateDir()): Promise<void> {
  for (const candidate of await legacyCandidates(workspace, stateRoot)) {
    const lock = join(candidate.stateDir, "run.lock");
    const info = await lstat(lock).catch(() => undefined); if (!info) continue;
    if (!info.isDirectory() || info.isSymbolicLink()) throw new ConnectError("此项目的历史连接锁异常，请先核对并停止原 Agent。");
    const raw = await readFile(join(lock, "pid"), "utf8").catch(() => "");
    const pid = Number(raw);
    if (!Number.isSafeInteger(pid) || pid < 1) throw new ConnectError("此项目的历史连接锁不完整，请先核对并停止原 Agent。");
    try { process.kill(pid, 0); throw new ConnectError("这个项目的原 Agent 仍在运行，请先在原终端按 Ctrl+C，再执行连接命令。"); }
    catch (error) { if (error instanceof ConnectError) throw error; if ((error as NodeJS.ErrnoException).code !== "ESRCH") throw new ConnectError("无法确认原 Agent 是否已经停止，请先核对原进程。"); }
  }
}
export async function activateLegacyProfile(profile: ProjectProfile): Promise<void> {
  if (!profile.stateDir || profile.generation || !profile.automatic) return;
  await atomicJSON(join(profile.container, "active.json"), { version: 1, workspace: profile.workspace, legacy_state_dir: profile.stateDir } satisfies ActiveProfile);
}
export async function prepareProfileContainer(profile: ProjectProfile, stateRoot = defaultStateDir()): Promise<void> {
  if (profile.automatic) {
    const root = await canonicalLocation(stateRoot);
    await privateDirectory(root); await privateDirectory(join(root, "projects"));
  }
  await privateDirectory(profile.container);
}
export async function createGeneration(profile: ProjectProfile): Promise<{ generation: string; stateDir: string }> {
  await privateDirectory(join(profile.container, "generations"));
  const generation = randomUUID(), stateDir = join(profile.container, "generations", generation);
  await privateDirectory(stateDir);
  return { generation, stateDir };
}
export async function activateGeneration(profile: ProjectProfile, generation: string, workspace: string): Promise<void> {
  if (!generationPattern.test(generation)) throw new ConnectError("新连接索引无效，未覆盖原凭证。");
  await atomicJSON(join(profile.container, "active.json"), { version: 1, workspace, generation } satisfies ActiveProfile);
}
export async function preflightGeneration(stateDir: string): Promise<void> {
  // Reserve/write actual bytes before consuming a one-use server ticket.
  const file = join(stateDir, "write-check.json");
  const handle = await open(file, "wx", 0o600);
  try { await handle.writeFile(" ".repeat(8192)); await handle.sync(); }
  finally { await handle.close(); }
}
export async function snapshotLegacy(profile: ProjectProfile): Promise<string | undefined> {
  if (!profile.stateDir || profile.generation) return;
  const root = join(profile.container, "history"); await privateDirectory(root);
  const path = join(root, randomUUID()); await privateDirectory(path);
  for (const name of ["config.json", "journal.json"]) {
    const source = join(profile.stateDir, name);
    const info = await lstat(source).catch((error: NodeJS.ErrnoException) => { if (error.code === "ENOENT") return undefined; throw error; });
    if (!info) continue;
    if (!info.isFile() || info.isSymbolicLink() || (info.mode & 0o077) !== 0 || info.size > 16 * 1024 * 1024) throw new ConnectError("旧连接记录无法安全归档，未领取新设备凭证。");
    const handle = await open(join(path, name), "wx", 0o600);
    try { await handle.writeFile(await readFile(source)); await handle.sync(); } finally { await handle.close(); }
  }
  await atomicJSON(join(path, "archive.json"), { version: 1, original_state_dir: profile.stateDir, attachments_retained_at: join(profile.stateDir, "attachments") });
  return path;
}
