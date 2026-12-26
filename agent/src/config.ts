import { createHash, randomUUID } from "node:crypto";
import { open, lstat, mkdir, readFile, rename, realpath, stat, chmod, unlink } from "node:fs/promises";
import { homedir } from "node:os";
import { dirname, isAbsolute, relative, resolve, sep } from "node:path";
import { isIP } from "node:net";
import type { Config, Policy, Workspace } from "./types.js";

export function defaultStateDir(): string { return resolve(homedir(), ".webot-agent"); }
export function isWithin(root: string, target: string): boolean {
  const rel = relative(root, target);
  return rel === "" || (!rel.startsWith(`..${sep}`) && rel !== ".." && !isAbsolute(rel));
}
export async function atomicJSON(file: string, value: unknown): Promise<void> {
  await mkdir(dirname(file), { recursive: true, mode: 0o700 });
  const temporary = `${file}.${randomUUID()}.tmp`;
  const handle = await open(temporary, "wx", 0o600);
  try { await handle.writeFile(JSON.stringify(value)); await handle.sync(); }
  finally { await handle.close(); }
  try {
    await rename(temporary, file); await chmod(file, 0o600);
    const dir = await open(dirname(file), "r");
    try { await dir.sync(); } finally { await dir.close(); }
  } catch (error) { await unlink(temporary).catch(() => {}); throw error; }
}
export async function loadConfig(stateDir: string): Promise<Config> {
  try {
    const file = resolve(stateDir, "config.json");
    const info = await stat(file);
    if ((info.mode & 0o077) !== 0) throw new Error("config.json must only be readable by its owner (chmod 600)");
    const config = JSON.parse(await readFile(file, "utf8")) as Config;
    if (config.version !== 1 || !config.workspaces) throw new Error("Unsupported agent configuration");
    if (config.allow_private_http !== undefined && typeof config.allow_private_http !== "boolean") throw new Error("Invalid transport configuration");
    for (const [alias, w] of Object.entries(config.workspaces)) {
      if (!/^[A-Za-z0-9_-]{1,48}$/.test(alias) || !w || typeof w.path !== "string" || !["read-only", "workspace-write"].includes(w.policy)) throw new Error("Invalid local workspace configuration");
    }
    return config;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return { version: 1, workspaces: {} };
    throw error;
  }
}
export async function saveConfig(stateDir: string, config: Config): Promise<void> {
  await atomicJSON(resolve(stateDir, "config.json"), config);
}
export function isPrivateIPv4(host: string): boolean {
  if (isIP(host) !== 4) return false;
  const [a, b] = host.split(".").map(Number);
  return a === 10 || a === 172 && b >= 16 && b <= 31 || a === 192 && b === 168;
}
export function serverURL(value: string, allowPrivateHttp = false): string {
  if (!/^https?:\/\/[^/?#\\\s]+\/?$/i.test(value)) throw new Error("Use a server origin without credentials, path, query or fragment");
  const url = new URL(value);
  if (url.username || url.password || url.search || url.hash || url.pathname !== "/") throw new Error("Use a server origin without credentials, path, query or fragment");
  const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
  const authority = value.match(/^http:\/\/([^/?#]+)\/?$/i)?.[1];
  const rawHost = authority?.split(":")[0] || "";
  const explicitPrivate = allowPrivateHttp && isPrivateIPv4(rawHost) && rawHost === url.hostname;
  if (url.protocol !== "https:" && !(url.protocol === "http:" && (loopback || explicitPrivate))) throw new Error("HTTPS is required outside loopback or explicitly authorized private IPv4 networks");
  return url.origin;
}
export async function workspacePath(workspace: Workspace, stateDir: string): Promise<string> {
  const root = await realpath(workspace.path);
  const protectedDir = await realpath(stateDir).catch(() => resolve(stateDir));
  if (isWithin(root, protectedDir) || isWithin(protectedDir, root)) throw new Error("Workspace must not contain agent credentials or journal");
  if (!(await stat(root)).isDirectory()) throw new Error("Workspace is not a directory");
  return root;
}
export async function containedPath(root: string, value: string): Promise<string> {
  if (typeof value !== "string" || value.includes("\0")) throw new Error("Path is invalid");
  const canonicalRoot = await realpath(root);
  const rawRoot = resolve(root);
  let target: string;
  if (isAbsolute(value)) {
    const abs = resolve(value);
    if (isWithin(canonicalRoot, abs)) target = abs;
    else if (isWithin(rawRoot, abs)) target = resolve(canonicalRoot, relative(rawRoot, abs));
    else throw new Error("Path is outside the selected workspace");
  } else {
    target = resolve(canonicalRoot, value);
    if (!isWithin(canonicalRoot, target)) throw new Error("Path is outside the selected workspace");
  }
  let existing = target;
  for (;;) {
    try {
      const canonical = await realpath(existing);
      if (!isWithin(canonicalRoot, canonical)) throw new Error("Symlink escapes the selected workspace");
      return target;
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
      const link = await lstat(existing).catch(() => undefined);
      if (link?.isSymbolicLink()) throw new Error("Symlink escapes the selected workspace");
      const parent = dirname(existing);
      if (parent === existing) throw error;
      existing = parent;
    }
  }
}
export function effectivePolicy(local: Policy, remote: Policy): Policy {
  if (!["read-only", "workspace-write"].includes(remote)) throw new Error("Invalid remote policy");
  return local === "read-only" || remote === "read-only" ? "read-only" : "workspace-write";
}
export function childEnvironment(): NodeJS.ProcessEnv {
  // Never pass the bridge's device credential/configuration to a provider process.
  const allowed = /^(PATH|HOME|USER|LOGNAME|SHELL|TMPDIR|TEMP|TMP|LANG|LC_[A-Z_]+|TERM|SSL_CERT_FILE|SSL_CERT_DIR|NODE_EXTRA_CA_CERTS|ANTHROPIC_API_KEY|ANTHROPIC_BASE_URL|OPENAI_API_KEY|OPENAI_BASE_URL|CODEX_HOME|CLAUDE_CONFIG_DIR)$/;
  return Object.fromEntries(Object.entries(process.env).filter(([key]) => allowed.test(key)));
}
export function digest(value: string): string { return createHash("sha256").update(value).digest("hex"); }
