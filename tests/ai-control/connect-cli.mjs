// Launched only by the gated Go integration test. Uses real HTTP/WS and CLI;
// fake executables prevent both installed AI providers from being contacted.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtemp, mkdir, writeFile, readFile, stat, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve, delimiter } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { commandStateDir } from "../../agent/dist/src/connect.js";

let input = "";
for await (const chunk of process.stdin) input += chunk;
const fixture = JSON.parse(input);
const directory = await mkdtemp(resolve(tmpdir(), "webot-one-command-"));
const state = resolve(directory, "state");
const workspace = resolve(directory, "workspace");
const bin = resolve(directory, "fake-bin");
await mkdir(workspace, { mode: 0o700 });
await mkdir(bin, { mode: 0o700 });
for (const name of ["codex", "claude"]) await writeFile(resolve(bin, name), "#!/bin/sh\nexit 1\n", { mode: 0o700 });

const token = "wb1." + Buffer.from(JSON.stringify({
  v: 1, server: fixture.server, code: fixture.code, expires_at: fixture.expires_at, transport: "private-http",
})).toString("base64url");
let stdout = "", stderr = "", child;
const secrets = [fixture.code, token];
const redact = text => secrets.reduce((result, secret) => result.replaceAll(secret, "[redacted]"), text);
async function request(path) {
  const response = await fetch(new URL(path, fixture.server), {
    headers: { Cookie: `session=${fixture.session}` }, signal: AbortSignal.timeout(5000),
  });
  assert.equal(response.status, 200, path);
  return response.json();
}
async function until(check, label) {
  const deadline = Date.now() + 20000;
  while (Date.now() < deadline) {
    const result = await check();
    if (result) return result;
    await delay(50);
  }
  throw new Error(`Timed out: ${label}`);
}
try {
  child = spawn(process.execPath, [resolve("agent/dist/src/cli.js"), "connect", "--token", token, "--workspace", workspace, "--state-dir", state], {
    env: { ...process.env, PATH: bin + delimiter + process.env.PATH }, stdio: ["ignore", "pipe", "pipe"],
  });
  child.stdout.on("data", chunk => { stdout += chunk; });
  child.stderr.on("data", chunk => { stderr += chunk; });
  const finished = new Promise((resolve, reject) => { child.once("error", reject); child.once("exit", (code, signal) => resolve({ code, signal })); });
  const device = await until(async () => {
    const { devices } = await request(`/api/ai-control/devices?installation_id=${fixture.installation_id}`);
    return devices.find(value => value.status === "online");
  }, "actual CLI device online without a browser approval");
  const configFile = resolve(await commandStateDir(state, workspace), "config.json");
  const config = JSON.parse(await readFile(configFile, "utf8"));
  assert.equal(config.device_id, device.id);
  assert.equal(config.server, fixture.server);
  assert.equal((await stat(configFile)).mode & 0o777, 0o600);
  assert.ok(config.device_token, "independent device credential missing");
  secrets.push(config.device_token);
  const { pairings } = await request(`/api/ai-control/pairings?installation_id=${fixture.installation_id}`);
  assert.equal(pairings.find(value => value.id === fixture.pairing_id)?.status, "completed");
  const { grants } = await request(`/api/ai-control/grants?installation_id=${fixture.installation_id}`);
  assert.equal(grants.length, 0, "connection implicitly authorized chat control");
  child.kill("SIGINT");
  const exit = await Promise.race([finished, delay(5000).then(() => { throw new Error("CLI did not stop on SIGINT"); })]);
  assert.equal(exit.code, 0, `CLI exit: ${JSON.stringify(exit)}`);
  for (const secret of secrets) {
    assert.equal((stdout + stderr).includes(secret), false, "CLI leaked a bootstrap/device credential");
  }
  console.log(JSON.stringify({ ok: true, checks: ["actual-connect-command", "no-second-browser-approval", "device-online", "credential-mode-0600", "bootstrap-not-logged", "no-implicit-operator-grant", "sigint-exit"] }));
} catch (error) {
  // Only synthetic fixture errors may be printed; never include command args.
  throw new Error(`${error.message}; CLI stdout=${redact(stdout)}; stderr=${redact(stderr)}`);
} finally {
  child?.kill("SIGKILL");
  await rm(directory, { recursive: true, force: true });
}
