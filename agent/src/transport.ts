import WebSocket from "ws";
import { randomUUID } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";
import type { Envelope } from "./types.js";
import { Runtime } from "./runtime.js";
import { serverURL } from "./config.js";
import { ConnectError } from "./errors.js";

export class DeviceAuthorizationError extends ConnectError {
  constructor() { super("设备凭证已被拒绝：电脑可能已被撤销、删除，或 AI 控制插件已停用。请检查插件后，从后台复制带新令牌的连接命令重新连接；无需添加 --state-dir。"); }
}

export class Transport {
  private socket?: WebSocket;
  private epoch = "";
  private sent = new Set<string>();
  private stopped = false;
  private revoked = false;
  private lastSeen = Date.now();
  constructor(private runtime: Runtime, private socketFactory = (url: string, options: WebSocket.ClientOptions) => new WebSocket(url, options)) {}
  private transient(type: string, data: Record<string, unknown> = {}): void {
    if (this.socket?.readyState !== WebSocket.OPEN || !this.epoch) return;
    this.socket.send(JSON.stringify({ v: 1, type, event_id: randomUUID(), device_id: this.runtime.config.device_id, epoch: this.epoch, seq: 0, data }));
  }
  flush(): void {
    if (this.socket?.readyState !== WebSocket.OPEN || !this.epoch) return;
    for (const e of this.runtime.journal.snapshot().outbox) {
      if (this.sent.has(e.event_id)) continue;
      // Ordered bounded window, so a reconnect with a large backlog can drain.
      if (this.sent.size >= 16 || this.socket.bufferedAmount > 256000) break;
      const value = { ...e, device_id: this.runtime.config.device_id, epoch: this.epoch };
      const encoded = JSON.stringify(value);
      if (Buffer.byteLength(encoded) > 65536) { this.stopped = true; this.socket.close(); throw new Error("Local protocol event exceeds frame limit"); }
      this.sent.add(e.event_id); this.socket.send(encoded);
    }
  }
  async run(signal?: AbortSignal): Promise<void> {
    const { server, device_id, device_token } = this.runtime.config;
    if (!server || !device_id || !device_token) throw new Error("Pair this Agent before starting it");
    serverURL(server, this.runtime.config.allow_private_http === true);
    const endpoint = new URL("/agent/v1/connect", server); endpoint.protocol = endpoint.protocol === "https:" ? "wss:" : "ws:";
    this.runtime.onEvents = () => { try { this.flush(); } catch { this.socket?.terminate(); } };
    this.runtime.onFatal = () => { this.stopped = true; this.socket?.close(); };
    const stop = () => { this.stopped = true; this.socket?.close(); };
    signal?.addEventListener("abort", stop, { once: true });
    let attempt = 0;
    try {
      while (!this.stopped && !signal?.aborted) {
        await this.connect(endpoint.toString(), device_token);
        if (this.revoked) throw new DeviceAuthorizationError();
        if (this.stopped || signal?.aborted) break;
        const backoff = Math.min(30000, 1000 * 2 ** Math.min(attempt++, 5)) * (0.8 + Math.random() * 0.4);
        await delay(backoff, undefined, { signal }).catch(() => {});
      }
    } finally { signal?.removeEventListener("abort", stop); await this.runtime.close(); }
  }
  private connect(url: string, token: string): Promise<void> {
    return new Promise(resolve => {
      const ws = this.socketFactory(url, { headers: { Authorization: `Bearer ${token}` }, maxPayload: 65536, handshakeTimeout: 15000, followRedirects: false });
      this.socket = ws; this.epoch = ""; this.sent.clear(); this.lastSeen = Date.now();
      let queue = Promise.resolve();
      const ticker = setInterval(() => {
        if (Date.now() - this.lastSeen > 60000) { ws.terminate(); return; }
        this.transient("heartbeat"); this.flush();
      }, 20000);
      ws.on("message", raw => {
        this.lastSeen = Date.now();
        queue = queue.then(async () => {
          const e = JSON.parse(raw.toString()) as Envelope;
          if (e.v !== 1 || e.device_id !== this.runtime.config.device_id || !e.event_id || !e.epoch) throw new Error("Invalid server envelope");
          if (e.type === "device.welcome") {
            if (this.epoch || e.data.protocol_version !== 1) throw new Error("Unsupported Agent protocol");
            this.epoch = e.epoch;
            // Drain lower durable sequence numbers before appending a new hello.
            this.flush(); await this.runtime.hello(); this.flush(); return;
          }
          if (e.epoch !== this.epoch) throw new Error("Obsolete server connection epoch");
          if (e.type === "heartbeat") return;
          if (e.type === "event.ack") {
            if (typeof e.data.event_id !== "string") throw new Error("Invalid ACK");
            await this.runtime.journal.ack(e.data.event_id); this.sent.delete(e.data.event_id); this.flush(); return;
          }
          if (e.type === "protocol.error") { if (e.data.auth_revoked === true) this.revoked = true; ws.close(); return; }
          if (e.type === "state.sync") { await this.runtime.handle(e); return; }
          await this.runtime.handle(e);
          // Only acknowledge server commands after local durable state commits.
          this.transient("event.ack", { event_id: e.event_id }); this.flush();
        }).catch(() => { ws.close(1002, "Protocol state could not be applied"); });
      });
      ws.on("unexpected-response", (_req, response) => {
        response.resume();
        if (response.statusCode === 401 || response.statusCode === 403) this.revoked = true;
        ws.terminate();
      });
      ws.on("error", () => {});
      ws.once("close", code => { if (code === 1008) this.revoked = true; clearInterval(ticker); this.epoch = ""; this.sent.clear(); void queue.finally(() => resolve()); });
    });
  }
}
