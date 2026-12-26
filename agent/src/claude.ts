import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { constants } from "node:fs";
import { lstat, mkdir, open, readdir, realpath, stat } from "node:fs/promises";
import { dirname, join, relative, sep } from "node:path";
import { createHash, randomUUID } from "node:crypto";
import { z } from "zod";
import { query, tool, createSdkMcpServer, type Options, type Query, type SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";
import { childEnvironment, containedPath, digest, isWithin } from "./config.js";
import { boundedText } from "./journal.js";
import { UnknownExecutionError } from "./types.js";
import { AGENT_VERSION } from "./version.js";
import type { Adapter, AdapterContext, AdapterResult, Capability } from "./types.js";
import { AttachmentError } from "./attachments.js";
import { attachmentRead, claudeAttachmentContent, readBoundedHandle } from "./adapter-files.js";

const exec = promisify(execFile);
const MAX_TEXT_READ_BYTES = 4 * 1024 * 1024;
const MAX_TEXT_WRITE_BYTES = 1024 * 1024;
const MAX_BINARY_BYTES = 20 * 1024 * 1024;
const MAX_SEARCH_FILES = 5000;
const MAX_SEARCH_DEPTH = 32;
const MAX_SEARCH_FILE_BYTES = 1024 * 1024;
const MAX_SEARCH_TOTAL_BYTES = 16 * 1024 * 1024;
const SEARCH_SKIP_DIRS = new Set([".git", "node_modules"]);
const DEFAULT_ERROR_MESSAGE = "File operation failed or its result could not be confirmed. Check workspace policy, approval and webot receipts; do not blindly repeat sending or claim delivery.";

const CONTAINED_PATH_ERRORS: Record<string, string> = {
  "Path is invalid": "INVALID_PATH",
  "Path is outside the selected workspace": "OUTSIDE_WORKSPACE",
  "Symlink escapes the selected workspace": "SYMLINK_ESCAPE",
};

const ERRNO_MESSAGES: Record<string, { code: string; error: string }> = {
  ENOENT: { code: "ENOENT", error: "File or directory does not exist (ENOENT)." },
  EISDIR: { code: "EISDIR", error: "Target path is a directory, not a regular file (EISDIR)." },
  ENOTDIR: { code: "ENOTDIR", error: "A path component is not a directory (ENOTDIR)." },
  EACCES: { code: "EACCES", error: "Permission denied by the local filesystem (EACCES)." },
  EPERM: { code: "EACCES", error: "Permission denied by the local filesystem (EPERM)." },
  ELOOP: { code: "ELOOP", error: "Refused to follow symbolic link (ELOOP)." },
  EEXIST: { code: "EEXIST", error: "File already exists (EEXIST); read it and provide expected_sha256 before replacing it." },
  ENOSPC: { code: "ENOSPC", error: "No space left on local disk (ENOSPC)." },
  ENAMETOOLONG: { code: "ENAMETOOLONG", error: "Path or filename is too long (ENAMETOOLONG)." },
};

export class WorkspaceToolError extends Error {
  constructor(readonly code: string, message: string) {
    super(message);
    this.name = "WorkspaceToolError";
  }
}

export function formatToolError(error: unknown): { error: string; code: string } {
  if (error instanceof WorkspaceToolError) return { error: error.message, code: error.code };
  if (error instanceof AttachmentError) return { error: error.message, code: "ATTACHMENT_ERROR" };
  if (error instanceof Error) {
    const known = CONTAINED_PATH_ERRORS[error.message];
    if (known) return { error: error.message, code: known };
    const code = (error as NodeJS.ErrnoException).code;
    if (code && ERRNO_MESSAGES[code]) return ERRNO_MESSAGES[code];
  }
  return { error: DEFAULT_ERROR_MESSAGE, code: "INTERNAL_ERROR" };
}

const reply = (value: unknown) => ({ content: [{ type: "text" as const, text: JSON.stringify(value) }] });

export function guardedTool(fn: () => Promise<unknown>): Promise<{ content: Array<{ type: "text"; text: string }>; isError?: boolean }> {
  return fn().then(reply, error => ({ ...reply(formatToolError(error)), isError: true }));
}

async function ensureParentDir(root: string, target: string): Promise<void> {
  const canonicalRoot = await realpath(root);
  await containedPath(canonicalRoot, target);
  const parentDir = dirname(target);
  if (parentDir === canonicalRoot) return;
  const rel = relative(canonicalRoot, parentDir);
  if (!rel || rel.startsWith(`..${sep}`) || rel === "..") throw new WorkspaceToolError("OUTSIDE_WORKSPACE", "Path is outside the selected workspace");
  let current = canonicalRoot;
  for (const segment of rel.split(sep).filter(Boolean)) {
    current = join(current, segment);
    const existing = await lstat(current).catch((error: NodeJS.ErrnoException) => {
      if (error.code === "ENOENT") return undefined;
      throw error;
    });
    if (!existing) {
      await mkdir(current, { mode: 0o755 }).catch((error: NodeJS.ErrnoException) => {
        if (error.code !== "EEXIST") throw error;
      });
    }
    const info = await lstat(current);
    if (info.isSymbolicLink()) {
      const resolved = await realpath(current).catch(() => {
        throw new WorkspaceToolError("SYMLINK_ESCAPE", "Symlink escapes the selected workspace");
      });
      if (!isWithin(canonicalRoot, resolved)) throw new WorkspaceToolError("SYMLINK_ESCAPE", "Symlink escapes the selected workspace");
      if (!(await stat(resolved)).isDirectory()) throw new WorkspaceToolError("NOT_A_DIRECTORY", "Parent path is not a directory.");
    } else if (!info.isDirectory()) {
      throw new WorkspaceToolError("NOT_A_DIRECTORY", "Parent path is not a directory.");
    }
  }
  await containedPath(canonicalRoot, target);
}

async function displayPath(root: string, full: string): Promise<string> {
  const canonicalRoot = await realpath(root);
  return relative(canonicalRoot, full) || ".";
}

function matchGlob(pattern: string, text: string): boolean {
  let p = 0, t = 0, star = -1, match = 0;
  while (t < text.length) {
    if (p < pattern.length && (pattern[p] === "?" || pattern[p] === text[t])) { p++; t++; }
    else if (p < pattern.length && pattern[p] === "*") { star = p++; match = t; }
    else if (star !== -1) { p = star + 1; t = ++match; }
    else return false;
  }
  while (p < pattern.length && pattern[p] === "*") p++;
  return p === pattern.length;
}

function matchFilename(pattern: string, relPosix: string, name: string, caseSensitive: boolean): boolean {
  const target = pattern.includes("/") ? relPosix : name;
  const hay = caseSensitive ? target : target.toLowerCase();
  const needle = caseSensitive ? pattern : pattern.toLowerCase();
  return needle.includes("*") || needle.includes("?") ? matchGlob(needle, hay) : hay.includes(needle);
}

function countLines(text: string): number {
  if (!text.length) return 0;
  let lines = 1;
  for (let i = 0; i < text.length; i++) if (text.charCodeAt(i) === 10) lines++;
  return lines;
}

function sliceUtf16Safe(text: string, offset: number, length: number): { content: string; end: number } {
  const start = Math.max(0, Math.min(offset, text.length));
  let end = Math.min(text.length, start + length);
  if (end < text.length && end > start) {
    const code = text.charCodeAt(end - 1);
    if (code >= 0xd800 && code <= 0xdbff) end--;
  }
  return { content: text.slice(start, end), end };
}

/** Trusted, host-owned file tools. No shell, automatic project tools or recursive symlink following. */
export async function workspaceList(ctx: AdapterContext, path: string): Promise<unknown> {
  const full = await containedPath(ctx.cwd, path);
  const entries = await readdir(full, { withFileTypes: true });
  entries.sort((a, b) => a.name.localeCompare(b.name));
  return {
    path,
    entries: entries.slice(0, 1000).map(e => ({ name: e.name, type: e.isSymbolicLink() ? "symlink" : e.isDirectory() ? "directory" : "file" })),
    truncated: entries.length > 1000,
  };
}

export async function workspaceRead(
  ctx: AdapterContext,
  path: string,
  offset = 0,
  length = 40000,
  options?: { start_line?: number; end_line?: number },
): Promise<unknown> {
  const full = await containedPath(ctx.cwd, path);
  const file = await open(full, constants.O_RDONLY | constants.O_NOFOLLOW);
  try {
    const info = await file.stat();
    if (!info.isFile()) throw new WorkspaceToolError("NOT_A_FILE", "Target path is not a regular file.");
    if (info.size > MAX_TEXT_READ_BYTES) throw new WorkspaceToolError("FILE_TOO_LARGE", "File exceeds the 4 MiB text read limit; use workspace.read_binary for large files.");
    const data = await readBoundedHandle(file, MAX_TEXT_READ_BYTES);
    const text = data.toString("utf8");
    const sha256 = digest(text);
    const totalLines = countLines(text);
    if (options?.start_line !== undefined || options?.end_line !== undefined) {
      const lines = text.length ? text.split("\n") : [];
      const startLine = Math.max(1, options.start_line ?? 1);
      const requestedEnd = options.end_line !== undefined ? Math.max(startLine, options.end_line) : lines.length;
      const endLine = Math.min(lines.length, requestedEnd);
      const selected = startLine <= lines.length ? lines.slice(startLine - 1, endLine).join("\n") : "";
      const { content, end } = sliceUtf16Safe(selected, 0, length);
      const eof = end >= selected.length && endLine >= lines.length;
      return {
        path,
        sha256,
        content,
        start_line: startLine,
        end_line: endLine,
        total_lines: totalLines,
        total_length: text.length,
        truncated: !eof,
        eof,
      };
    }
    const { content, end } = sliceUtf16Safe(text, offset, length);
    const eof = end >= text.length;
    return {
      path,
      sha256,
      content,
      offset,
      total_length: text.length,
      total_lines: totalLines,
      truncated: !eof,
      eof,
    };
  } finally { await file.close(); }
}

export async function workspaceWrite(ctx: AdapterContext, path: string, content: string, expected?: string): Promise<unknown> {
  if (ctx.policy !== "workspace-write") throw new WorkspaceToolError("READ_ONLY", "Workspace is read-only. Enable write access with: webot-agent workspace policy <alias> workspace-write (or webot-agent connect --policy workspace-write).");
  if (ctx.signal.aborted) throw new WorkspaceToolError("STOPPING", "Task is stopping or canceled.");
  const bytes = Buffer.byteLength(content, "utf8");
  if (bytes > MAX_TEXT_WRITE_BYTES) throw new WorkspaceToolError("FILE_TOO_LARGE", "Write exceeds the 1 MiB text write limit.");
  let full = await containedPath(ctx.cwd, path);
  let exists = false;
  try {
    const info = await lstat(full);
    exists = true;
    if (info.isSymbolicLink()) throw new WorkspaceToolError("SYMLINK_ESCAPE", "Symlink target cannot be overwritten directly.");
    if (!info.isFile()) throw new WorkspaceToolError("NOT_A_FILE", "Target path exists and is not a regular file.");
    if (info.size > MAX_TEXT_READ_BYTES) throw new WorkspaceToolError("FILE_TOO_LARGE", "Existing file exceeds the 4 MiB text limit.");
    if (!expected) throw new WorkspaceToolError("SHA256_REQUIRED", "Read the current file and provide its exact expected_sha256 before replacing it.");
    const existingHandle = await open(full, constants.O_RDONLY | constants.O_NOFOLLOW);
    let currentSha: string;
    try { currentSha = digest((await readBoundedHandle(existingHandle, MAX_TEXT_READ_BYTES)).toString("utf8")); }
    finally { await existingHandle.close(); }
    if (currentSha !== expected) throw new WorkspaceToolError("SHA256_MISMATCH", "Provided expected_sha256 does not match the current file sha256; re-read the file first.");
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code !== "ENOENT") throw e;
    if (expected) throw new WorkspaceToolError("NOT_FOUND", "Expected file no longer exists (ENOENT).");
  }
  const newSha = digest(content);
  const rel = await displayPath(ctx.cwd, full);
  if (!await ctx.approve(`Write ${rel} (${bytes} bytes, sha256 ${newSha})`, randomUUID()) || ctx.signal.aborted) {
    throw new WorkspaceToolError("APPROVAL_DECLINED", "File change declined");
  }
  // Re-check canonical path, safely create missing parent directories, and verify contents after approval.
  full = await containedPath(ctx.cwd, path);
  if (!exists) {
    await ensureParentDir(ctx.cwd, full);
    full = await containedPath(ctx.cwd, path);
  }
  const file = await open(full, exists ? constants.O_RDWR | constants.O_NOFOLLOW : constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL | constants.O_NOFOLLOW, 0o644);
  try {
    if (exists) {
      const latest = (await readBoundedHandle(file, MAX_TEXT_READ_BYTES)).toString("utf8");
      if (digest(latest) !== expected) throw new WorkspaceToolError("CONCURRENT_MODIFICATION", "File changed while awaiting approval; re-read and retry.");
    }
    await file.truncate(0); await file.write(content, 0, "utf8"); await file.sync();
  } finally { await file.close(); }
  return { path, sha256: newSha, bytes };
}

export interface WorkspaceEditOptions {
  replace_all?: boolean;
  expected_sha256?: string;
}

export async function workspaceEdit(
  ctx: AdapterContext,
  path: string,
  oldString: string,
  newString: string,
  options: WorkspaceEditOptions = {},
): Promise<unknown> {
  if (ctx.policy !== "workspace-write") throw new WorkspaceToolError("READ_ONLY", "Workspace is read-only. Enable write access with: webot-agent workspace policy <alias> workspace-write (or webot-agent connect --policy workspace-write).");
  if (ctx.signal.aborted) throw new WorkspaceToolError("STOPPING", "Task is stopping or canceled.");
  if (!oldString) throw new WorkspaceToolError("EDIT_NOOP", "old_string must be non-empty.");
  if (oldString === newString) throw new WorkspaceToolError("EDIT_NOOP", "old_string and new_string are identical.");

  let full = await containedPath(ctx.cwd, path);
  const readHandle = await open(full, constants.O_RDONLY | constants.O_NOFOLLOW);
  let current: string;
  try {
    const info = await readHandle.stat();
    if (!info.isFile()) throw new WorkspaceToolError("NOT_A_FILE", "Target path is not a regular file.");
    if (info.size > MAX_TEXT_READ_BYTES) throw new WorkspaceToolError("FILE_TOO_LARGE", "File exceeds the 4 MiB text limit.");
    current = (await readBoundedHandle(readHandle, MAX_TEXT_READ_BYTES)).toString("utf8");
  } finally { await readHandle.close(); }

  const currentSha = digest(current);
  if (options.expected_sha256 && options.expected_sha256 !== currentSha) {
    throw new WorkspaceToolError("SHA256_MISMATCH", "Provided expected_sha256 does not match the current file sha256; re-read the file first.");
  }

  let count = 0;
  let searchPos = 0;
  let firstIndex = -1;
  for (;;) {
    const idx = current.indexOf(oldString, searchPos);
    if (idx < 0) break;
    if (firstIndex < 0) firstIndex = idx;
    count++;
    searchPos = idx + oldString.length;
  }
  if (count === 0) throw new WorkspaceToolError("EDIT_NO_MATCH", "old_string was not found in the file. Re-read the file and provide exact matching text.");
  if (count > 1 && !options.replace_all) {
    throw new WorkspaceToolError("EDIT_AMBIGUOUS", `old_string matched ${count} occurrences in the file. Provide more surrounding context or set replace_all: true.`);
  }

  const updated = options.replace_all
    ? current.split(oldString).join(newString)
    : current.slice(0, firstIndex) + newString + current.slice(firstIndex + oldString.length);
  const replacements = options.replace_all ? count : 1;
  const bytes = Buffer.byteLength(updated, "utf8");
  if (bytes > MAX_TEXT_WRITE_BYTES) throw new WorkspaceToolError("FILE_TOO_LARGE", "Edited file exceeds the 1 MiB text write limit.");

  const newSha = digest(updated);
  const rel = await displayPath(ctx.cwd, full);
  const previewOld = oldString.length > 400 ? `${oldString.slice(0, 400)}...` : oldString;
  const previewNew = newString.length > 400 ? `${newString.slice(0, 400)}...` : newString;
  const summary = `Edit ${rel} (${replacements} replacement${replacements === 1 ? "" : "s"}, ${bytes} bytes, sha256 ${newSha})\n--- old\n${previewOld}\n+++ new\n${previewNew}`;
  if (!await ctx.approve(summary, randomUUID()) || ctx.signal.aborted) {
    throw new WorkspaceToolError("APPROVAL_DECLINED", "File change declined");
  }

  full = await containedPath(ctx.cwd, path);
  const handle = await open(full, constants.O_RDWR | constants.O_NOFOLLOW);
  try {
    const latest = (await readBoundedHandle(handle, MAX_TEXT_READ_BYTES)).toString("utf8");
    if (digest(latest) !== currentSha) throw new WorkspaceToolError("CONCURRENT_MODIFICATION", "File changed while awaiting approval; re-read and retry.");
    await handle.truncate(0); await handle.write(updated, 0, "utf8"); await handle.sync();
  } finally { await handle.close(); }

  return { path, sha256: newSha, bytes, replacements };
}

export interface WorkspaceSearchOptions {
  path?: string;
  query?: string;
  filename?: string;
  case_sensitive?: boolean;
  max_results?: number;
}

export async function workspaceSearch(ctx: AdapterContext, options: WorkspaceSearchOptions): Promise<unknown> {
  const queryText = options.query ?? "";
  const filenamePattern = options.filename ?? "";
  if (!queryText && !filenamePattern) {
    throw new WorkspaceToolError("INVALID_INPUT", "Provide a non-empty query or filename pattern to search.");
  }
  const caseSensitive = Boolean(options.case_sensitive);
  const maxResults = Math.min(Math.max(1, options.max_results ?? 50), 200);
  const needle = caseSensitive ? queryText : queryText.toLowerCase();

  const canonicalRoot = await realpath(ctx.cwd);
  const startPath = await containedPath(canonicalRoot, options.path || ".");
  const startInfo = await lstat(startPath);
  if (startInfo.isSymbolicLink()) throw new WorkspaceToolError("SYMLINK_ESCAPE", "Symlinks are not followed by workspace.search.");

  const matches: Array<{ path: string; line?: number; text?: string }> = [];
  let truncated = false;
  let filesScanned = 0;
  let bytesRead = 0;

  const inspectFile = async (fullPath: string, name: string): Promise<void> => {
    if (ctx.signal.aborted) throw new WorkspaceToolError("STOPPING", "Task is stopping or canceled.");
    if (matches.length >= maxResults || filesScanned >= MAX_SEARCH_FILES) { truncated = true; return; }
    const relPosix = relative(canonicalRoot, fullPath).split(sep).join("/");
    if (filenamePattern && !matchFilename(filenamePattern, relPosix, name, caseSensitive)) return;
    filesScanned++;
    if (!queryText) {
      matches.push({ path: relPosix });
      return;
    }
    if (bytesRead >= MAX_SEARCH_TOTAL_BYTES) { truncated = true; return; }
    let handle;
    try {
      handle = await open(fullPath, constants.O_RDONLY | constants.O_NOFOLLOW);
      const info = await handle.stat();
      if (!info.isFile() || info.size === 0 || info.size > MAX_SEARCH_FILE_BYTES) return;
      if (bytesRead + info.size > MAX_SEARCH_TOTAL_BYTES) { truncated = true; return; }
      const buf = await readBoundedHandle(handle, MAX_SEARCH_FILE_BYTES);
      bytesRead += buf.length;
      if (buf.includes(0)) return; // Skip binary files.
      const lines = buf.toString("utf8").split(/\r?\n/);
      for (let i = 0; i < lines.length; i++) {
        const line = lines[i];
        const hay = caseSensitive ? line : line.toLowerCase();
        if (hay.includes(needle)) {
          matches.push({ path: relPosix, line: i + 1, text: line.slice(0, 300) });
          if (matches.length >= maxResults) { truncated = true; return; }
        }
      }
    } catch (error) {
      const code = (error as NodeJS.ErrnoException)?.code;
      if (code === "ENOENT" || code === "EACCES" || code === "EPERM" || code === "ELOOP") return;
      throw error;
    } finally {
      if (handle) await handle.close();
    }
  };

  if (startInfo.isFile()) {
    await inspectFile(startPath, startPath.split(sep).pop() || "");
    return { matches, truncated, files_scanned: filesScanned };
  }
  if (!startInfo.isDirectory()) throw new WorkspaceToolError("NOT_A_DIRECTORY", "Search path is neither a file nor a directory.");

  const walk = async (dirPath: string, depth: number): Promise<void> => {
    if (ctx.signal.aborted) throw new WorkspaceToolError("STOPPING", "Task is stopping or canceled.");
    if (matches.length >= maxResults || filesScanned >= MAX_SEARCH_FILES || bytesRead >= MAX_SEARCH_TOTAL_BYTES) { truncated = true; return; }
    if (depth > MAX_SEARCH_DEPTH) { truncated = true; return; }
    let entries;
    try { entries = await readdir(dirPath, { withFileTypes: true }); }
    catch (error) {
      const code = (error as NodeJS.ErrnoException)?.code;
      if (code === "ENOENT" || code === "EACCES" || code === "EPERM") return;
      throw error;
    }
    entries.sort((a, b) => a.name.localeCompare(b.name));
    for (const entry of entries) {
      if (matches.length >= maxResults || filesScanned >= MAX_SEARCH_FILES || bytesRead >= MAX_SEARCH_TOTAL_BYTES) { truncated = true; return; }
      if (entry.isSymbolicLink()) continue;
      const fullPath = join(dirPath, entry.name);
      if (entry.isDirectory()) {
        if (SEARCH_SKIP_DIRS.has(entry.name)) continue;
        await walk(fullPath, depth + 1);
      } else if (entry.isFile()) {
        await inspectFile(fullPath, entry.name);
      }
    }
  };

  await walk(startPath, 0);
  return { matches, truncated, files_scanned: filesScanned };
}

const binaryDigest = (bytes: Uint8Array) => createHash("sha256").update(bytes).digest("hex");
export async function workspaceReadBinary(ctx: AdapterContext, path: string, offset = 0, length = 48000): Promise<unknown> {
  const full = await containedPath(ctx.cwd, path);
  const file = await open(full, constants.O_RDONLY | constants.O_NOFOLLOW);
  try {
    const info = await file.stat();
    if (!info.isFile()) throw new WorkspaceToolError("NOT_A_FILE", "Target path is not a regular file.");
    if (info.size > MAX_BINARY_BYTES) throw new WorkspaceToolError("FILE_TOO_LARGE", "Binary read exceeds 20 MiB.");
    const bytes = await readBoundedHandle(file, MAX_BINARY_BYTES);
    return { path, sha256: binaryDigest(bytes), bytes: bytes.length, offset, base64: bytes.subarray(offset, offset + length).toString("base64"), truncated: bytes.length > offset + length };
  } finally { await file.close(); }
}

export async function workspaceWriteBinary(ctx: AdapterContext, path: string, base64: string, expected?: string): Promise<unknown> {
  if (ctx.policy !== "workspace-write") throw new WorkspaceToolError("READ_ONLY", "Workspace is read-only. Enable write access with: webot-agent workspace policy <alias> workspace-write (or webot-agent connect --policy workspace-write).");
  if (ctx.signal.aborted) throw new WorkspaceToolError("STOPPING", "Task is stopping or canceled.");
  if (base64.length > 27962028 || base64.length % 4 !== 0 || !/^[A-Za-z0-9+/]*={0,2}$/.test(base64)) throw new WorkspaceToolError("INVALID_INPUT", "Invalid binary content");
  const bytes = Buffer.from(base64, "base64");
  if (!bytes.length || bytes.length > MAX_BINARY_BYTES || bytes.toString("base64") !== base64) throw new WorkspaceToolError("FILE_TOO_LARGE", "Binary write exceeds limit or is not canonical base64.");
  let full = await containedPath(ctx.cwd, path), exists = false;
  try {
    const info = await lstat(full); exists = true;
    if (info.isSymbolicLink()) throw new WorkspaceToolError("SYMLINK_ESCAPE", "Symlink target cannot be overwritten directly.");
    if (!info.isFile()) throw new WorkspaceToolError("NOT_A_FILE", "Target path exists and is not a regular file.");
    if (info.size > MAX_BINARY_BYTES) throw new WorkspaceToolError("FILE_TOO_LARGE", "Existing binary file exceeds 20 MiB.");
    if (!expected) throw new WorkspaceToolError("SHA256_REQUIRED", "Read the binary file and provide its sha256 before replacing it.");
    const existingHandle = await open(full, constants.O_RDONLY | constants.O_NOFOLLOW);
    let previousSha: string;
    try { previousSha = binaryDigest(await readBoundedHandle(existingHandle, MAX_BINARY_BYTES)); }
    finally { await existingHandle.close(); }
    if (previousSha !== expected) throw new WorkspaceToolError("SHA256_MISMATCH", "Read the binary file and provide its sha256 before replacing it.");
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    if (expected) throw new WorkspaceToolError("NOT_FOUND", "Expected file no longer exists (ENOENT).");
  }
  const hash = binaryDigest(bytes);
  const rel = await displayPath(ctx.cwd, full);
  if (!await ctx.approve(`Write binary ${rel} (${bytes.length} bytes, sha256 ${hash})`, randomUUID()) || ctx.signal.aborted) {
    throw new WorkspaceToolError("APPROVAL_DECLINED", "File change declined");
  }
  full = await containedPath(ctx.cwd, path);
  if (!exists) {
    await ensureParentDir(ctx.cwd, full);
    full = await containedPath(ctx.cwd, path);
  }
  const handle = await open(full, exists ? constants.O_RDWR | constants.O_NOFOLLOW : constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL | constants.O_NOFOLLOW, 0o644);
  try {
    if (exists && binaryDigest(await readBoundedHandle(handle, MAX_BINARY_BYTES)) !== expected) throw new WorkspaceToolError("CONCURRENT_MODIFICATION", "File changed while awaiting approval");
    await handle.truncate(0); await handle.write(bytes, 0, bytes.length, 0); await handle.sync();
  } finally { await handle.close(); }
  return { path, sha256: hash, bytes: bytes.length };
}

export function claudeOptions(ctx: AdapterContext): Options {
  // These SDK-owned tools are explicitly registered by this host. They are not
  // configuration-discovered MCP servers. Authority lives in their handlers.
  const workspace = createSdkMcpServer({ name: "workspace", version: AGENT_VERSION, tools: [
    tool("list", "List one directory in the selected workspace; symlinks are shown but never followed", { path: z.string().default(".") }, ({ path }) => guardedTool(() => workspaceList(ctx, path))),
    tool("read", "Read UTF-8 file text (up to 4 MiB) and sha256 inside the workspace with optional offset/length or 1-based start_line/end_line", {
      path: z.string(),
      offset: z.number().int().min(0).default(0),
      length: z.number().int().min(1).max(200000).default(40000),
      start_line: z.number().int().min(1).optional(),
      end_line: z.number().int().min(1).optional(),
    }, ({ path, offset, length, start_line, end_line }) => guardedTool(() => workspaceRead(ctx, path, offset, length, start_line !== undefined || end_line !== undefined ? { start_line, end_line } : undefined))),
    tool("search", "Search filenames or UTF-8 text inside the workspace (skips .git, node_modules, and symlinks; bounded results)", {
      path: z.string().default("."),
      query: z.string().max(500).optional(),
      filename: z.string().max(256).optional(),
      case_sensitive: z.boolean().default(false),
      max_results: z.number().int().min(1).max(200).default(50),
    }, params => guardedTool(() => workspaceSearch(ctx, params))),
    tool("read_binary", "Read a bounded base64 chunk plus exact SHA-256 from an existing workspace file", { path: z.string(), offset: z.number().int().min(0).default(0), length: z.number().int().min(1).max(48000).default(48000) }, ({ path, offset, length }) => guardedTool(() => workspaceReadBinary(ctx, path, offset, length))),
    tool("read_attachment", "Read a received attachment by its exact ID. Extracts UTF-8, DOCX, XLSX, PPTX and ODF text without executing scripts or macros. Images and PDFs are supplied as model inputs.", { id: z.string(), offset: z.number().int().min(0).default(0), length: z.number().int().min(1).max(40000).default(40000) }, ({ id, offset, length }) => guardedTool(() => attachmentRead(ctx, id, offset, length))),
    ...(ctx.publishFile ? [tool("send_file", "Send an existing file in the allowed workspace or an exact input attachment back to this conversation's original WeChat sender. Images are sent as images and other formats as files. The receipt describes queue/acceptance status, not confirmed delivery.", { path: z.string().max(4096) }, ({ path }) => guardedTool(() => ctx.publishFile!(path)))] : []),
    ...(ctx.policy === "workspace-write" ? [
      tool("edit", "Targeted search-and-replace in an existing UTF-8 file inside the workspace, with explicit per-edit approval. Fails if old_string is not found or matches multiple times unless replace_all is true.", {
        path: z.string(),
        old_string: z.string().min(1),
        new_string: z.string(),
        replace_all: z.boolean().default(false),
        expected_sha256: z.string().optional(),
      }, ({ path, old_string, new_string, replace_all, expected_sha256 }) => guardedTool(() => workspaceEdit(ctx, path, old_string, new_string, { replace_all, expected_sha256 }))),
      tool("write", "Create or replace a UTF-8 file (up to 1 MiB, creating missing parent directories inside the workspace), with explicit per-write approval. For existing files expected_sha256 is required from read.", { path: z.string(), content: z.string().max(MAX_TEXT_WRITE_BYTES), expected_sha256: z.string().optional() }, ({ path, content, expected_sha256 }) => guardedTool(() => workspaceWrite(ctx, path, content, expected_sha256))),
      tool("write_binary", "Create or replace a binary file from canonical base64 (up to 20 MiB, creating missing parent directories inside the workspace), with explicit per-write approval. Existing files require exact SHA-256 from read_binary. Does not execute the file.", { path: z.string(), base64: z.string().max(27962028), expected_sha256: z.string().optional() }, ({ path, base64, expected_sha256 }) => guardedTool(() => workspaceWriteBinary(ctx, path, base64, expected_sha256))),
    ] : []),
  ] });
  return {
    cwd: ctx.cwd, env: childEnvironment(), resume: ctx.provider_session_id,
    settingSources: [], permissionMode: "default", permissionPrompts: "host",
    tools: [], allowedTools: [], mcpServers: { workspace }, plugins: [],
    canUseTool: async (name, input, options) => {
      if (ctx.signal.aborted || options.signal.aborted) return { behavior: "deny", message: "Task is stopping" };
      const writing = name === "mcp__workspace__write" || name === "mcp__workspace__write_binary" || name === "mcp__workspace__edit";
      const allow = /^mcp__workspace__(list|read|read_binary|read_attachment|search|write|write_binary|edit|send_file)$/.test(name) && (!writing || ctx.policy === "workspace-write") && (name !== "mcp__workspace__send_file" || Boolean(ctx.publishFile));
      return allow
        ? { behavior: "allow", updatedInput: input }
        : { behavior: "deny", message: writing ? "Workspace is read-only; write tools are disabled" : "Only the host-owned workspace tools are permitted" };
    },
  };
}
export class ClaudeAdapter implements Adapter {
  constructor(private queryFactory: typeof query = query) {}
  async probe(): Promise<Capability> {
    try {
      const { stdout } = await exec("claude", ["--version"], { env: childEnvironment(), timeout: 10000, maxBuffer: 65536 });
      // The SDK package is pinned, but authentication availability is checked by
      // the actual session. Version checks alone do not imply a paid account.
      return { available: true, supports_approval: true, version: stdout.trim().slice(0, 100) };
    } catch { return { available: false, supports_approval: false, error: "Claude Code CLI is unavailable; install and authenticate it locally" }; }
  }
  async run(ctx: AdapterContext): Promise<AdapterResult> {
    if (ctx.signal.aborted) return { status: "canceled", provider_session_id: ctx.provider_session_id || "", output: "" };
    const content = await claudeAttachmentContent(ctx);
    let finishInput!: () => void;
    const inputDone = new Promise<void>(r => { finishInput = r; });
    async function* input(): AsyncGenerator<SDKUserMessage> {
      yield { type: "user", message: { role: "user", content }, parent_tool_use_id: null, session_id: "" };
      await inputDone;
    }
    // Streaming input is required for Query.interrupt():
    // https://code.claude.com/docs/en/agent-sdk/streaming-vs-single-mode
    const q: Query = this.queryFactory({ prompt: input(), options: claudeOptions(ctx) });
    let sessionID = ctx.provider_session_id || "", output = "", interruptConfirmed = false;
    let rejectStop!: (e: Error) => void;
    const stopTimeout = new Promise<never>((_, reject) => { rejectStop = reject; });
    void stopTimeout.catch(() => {});
    let timer: NodeJS.Timeout | undefined;
    const stop = () => {
      void q.interrupt().then(() => { interruptConfirmed = true; }, () => rejectStop(new UnknownExecutionError("Claude interrupt failed")));
      timer ??= setTimeout(() => { q.close(); rejectStop(new UnknownExecutionError("Claude stop was not confirmed")); }, 15000);
    };
    ctx.signal.addEventListener("abort", stop);
    try {
      const consume = async (): Promise<AdapterResult> => {
        for await (const message of q) {
          if (message.type === "system" && message.subtype === "init") {
            sessionID = message.session_id; await ctx.onSession(sessionID);
            if (ctx.signal.aborted) stop();
          } else if (message.type === "assistant") {
            const text = message.message.content.filter((c: { type: string }) => c.type === "text").map((c: any) => String(c.text)).join("");
            if (text) { output = boundedText(output + text); await ctx.onOutput(text); }
          } else if (message.type === "result") {
            if (message.subtype === "success" && !message.is_error) return { status: "succeeded", provider_session_id: sessionID, output: boundedText(message.result || output) };
            if (ctx.signal.aborted && interruptConfirmed) return { status: "canceled", provider_session_id: sessionID, output };
            throw new Error("Claude reported unsuccessful result");
          }
        }
        if (ctx.signal.aborted && interruptConfirmed) return { status: "canceled", provider_session_id: sessionID, output };
        throw new UnknownExecutionError("Claude exited without result");
      };
      if (ctx.signal.aborted) stop();
      return await Promise.race([consume(), stopTimeout]);
    } finally {
      finishInput(); ctx.signal.removeEventListener("abort", stop); if (timer) clearTimeout(timer); q.close();
    }
  }
}
