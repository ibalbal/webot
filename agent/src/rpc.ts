import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { createInterface } from "node:readline";
import { childEnvironment } from "./config.js";

export interface RPCMessage { id?: number | string; method?: string; params?: Record<string, unknown>; result?: any; error?: unknown }
export class RPC {
  private nextID = 0;
  private pending = new Map<number, { resolve: (value: any) => void; reject: (e: Error) => void; timer: NodeJS.Timeout }>();
  private dead = false;
  readonly child: ChildProcessWithoutNullStreams;
  onNotification: (m: RPCMessage) => void = () => {};
  onRequest: (m: RPCMessage) => Promise<unknown> = async () => { throw new Error("Unsupported provider request"); };
  onClose: () => void = () => {};
  constructor(command: string, args: string[], cwd: string) {
    this.child = spawn(command, args, { cwd, env: childEnvironment(), stdio: "pipe", windowsHide: true });
    // Provider stderr is deliberately not forwarded to remote clients or logs.
    this.child.stderr.resume();
    const lines = createInterface({ input: this.child.stdout });
    lines.on("line", line => {
      if (Buffer.byteLength(line) > 4 * 1024 * 1024) { this.close(); return; }
      let m: RPCMessage;
      try { m = JSON.parse(line) as RPCMessage; } catch { this.close(); return; }
      if (m.method && m.id !== undefined) {
        void this.onRequest(m).then(result => this.write({ id: m.id, result }), () => this.write({ id: m.id, error: { code: -32601, message: "Request denied by local host" } }));
      } else if (m.method) this.onNotification(m);
      else if (typeof m.id === "number") {
        const p = this.pending.get(m.id); if (!p) return;
        clearTimeout(p.timer); this.pending.delete(m.id);
        if (m.error) {
          const error = new Error("Provider rejected RPC request");
          // Available to an explicitly local diagnostic, never in the public
          // message/stack or the remote task error serialization.
          Object.defineProperty(error, "providerError", { value: m.error }); p.reject(error);
        } else p.resolve(m.result);
      }
    });
    const ended = () => {
      if (this.dead) return; this.dead = true;
      for (const p of this.pending.values()) { clearTimeout(p.timer); p.reject(new Error("Provider process exited")); }
      this.pending.clear(); this.onClose();
    };
    this.child.once("error", ended); this.child.once("exit", ended);
  }
  private write(value: unknown): void {
    if (this.dead) return;
    this.child.stdin.write(JSON.stringify(value) + "\n");
  }
  notify(method: string, params?: unknown): void { this.write({ method, ...(params === undefined ? {} : { params }) }); }
  request(method: string, params: unknown, timeout = 15000): Promise<any> {
    if (this.dead) return Promise.reject(new Error("Provider process is closed"));
    const id = ++this.nextID;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => { this.pending.delete(id); reject(new Error("Provider RPC timed out")); }, timeout);
      this.pending.set(id, { resolve, reject, timer }); this.write({ id, method, params });
    });
  }
  close(): void {
    if (!this.dead) { this.child.stdin.end(); this.child.kill("SIGTERM"); const timer = setTimeout(() => this.child.kill("SIGKILL"), 2000); timer.unref(); }
  }
}
