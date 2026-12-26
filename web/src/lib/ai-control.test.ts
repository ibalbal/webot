import { afterEach, expect, it, vi } from "vitest";
import { aiControlApi } from "./ai-control";
import {
  connectionTokenTransport,
  aiApprovalLabel,
  aiNotificationExplanation,
  aiTaskExplanation,
  buildConnectCommand,
  canCancelAITask,
  shellQuote,
} from "./ai-control-status";

afterEach(() => vi.unstubAllGlobals());

it("encodes bot and task identifiers and uses the existing cookie session", async () => {
  const fetchMock = vi
    .fn()
    .mockImplementation(
      async () =>
        new Response(JSON.stringify({ devices: [], grants: [], tasks: [], connections: [] }), {
          status: 200,
        }),
    );
  vi.stubGlobal("fetch", fetchMock);
  await aiControlApi.overview("bot&other=value");
  expect(fetchMock.mock.calls[0][0]).toBe(
    "/api/ai-control/overview?bot_id=bot%26other%3Dvalue",
  );
  expect(fetchMock.mock.calls[0][1].credentials).toBe("same-origin");
  await aiControlApi.cancelTask("task/other");
  expect(fetchMock.mock.calls[1][0]).toBe("/api/ai-control/tasks/task%2Fother/cancel");
  expect(fetchMock.mock.calls[1][1].method).toBe("POST");
});

it("sends a narrowly scoped bot grant and an explicit one-time approval decision", async () => {
  const fetchMock = vi
    .fn()
    .mockImplementation(async () => new Response(JSON.stringify({ ok: true }), { status: 200 }));
  vi.stubGlobal("fetch", fetchMock);
  const grant = {
    bot_id: "bot-1",
    sender_id: "sender",
    device_id: "device",
    workspace: "project",
    policy: "read-only" as const,
  };
  await aiControlApi.saveGrant(grant);
  expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual(grant);
  expect(fetchMock.mock.calls[0][1].method).toBe("PUT");
  await aiControlApi.resolveApproval("A-one", false);
  expect(fetchMock.mock.calls[1][0]).toBe("/api/ai-control/approvals/A-one/resolve");
  expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({ allow: false });
});

it("updates device defaults and deletes a connection record through separate owner endpoints", async () => {
  const fetchMock = vi
    .fn()
    .mockImplementation(async () => new Response(JSON.stringify({ ok: true }), { status: 200 }));
  vi.stubGlobal("fetch", fetchMock);
  const update = {
    name: "工作电脑",
    default_engine: "codex" as const,
    default_workspace: "project",
  };
  await aiControlApi.updateDevice("device/one", update);
  expect(fetchMock.mock.calls[0][0]).toBe("/api/ai-control/devices/device%2Fone");
  expect(fetchMock.mock.calls[0][1].method).toBe("PATCH");
  expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual(update);
  await aiControlApi.deleteConnection("pairing/one");
  expect(fetchMock.mock.calls[1][0]).toBe("/api/ai-control/pairings/pairing%2Fone");
  expect(fetchMock.mock.calls[1][1].method).toBe("DELETE");
  expect(fetchMock.mock.calls[1][1].credentials).toBe("same-origin");
});

it("does not turn uncertain execution or notification into a success or retry promise", () => {
  expect(canCancelAITask("unknown")).toBe(false);
  expect(canCancelAITask("cancel_requested")).toBe(false);
  expect(aiTaskExplanation("cancel_requested")).toContain("可能仍在运行");
  expect(aiNotificationExplanation("failed")).toContain("AI 执行结果仍保存在这里");
  expect(aiNotificationExplanation("accepted")).toContain("不代表");
});

it("deletes a computer record separately from legacy credential revocation", async () => {
  const fetchMock = vi
    .fn()
    .mockImplementation(async () => new Response(JSON.stringify({ ok: true }), { status: 200 }));
  vi.stubGlobal("fetch", fetchMock);
  await aiControlApi.deleteDevice("device/one");
  expect(fetchMock.mock.calls[0][0]).toBe("/api/ai-control/devices/device%2Fone/record");
  expect(fetchMock.mock.calls[0][1].method).toBe("DELETE");
  expect(fetchMock.mock.calls[0][1].credentials).toBe("same-origin");
  await aiControlApi.revokeDevice("device/one");
  expect(fetchMock.mock.calls[1][0]).toBe("/api/ai-control/devices/device%2Fone");
});

it("interprets a resolved approval using its actual decision and rejects an expired waiting request", () => {
  expect(aiApprovalLabel({ status: "resolved", allow: true, expires_at: 1 })).toBe("已批准");
  expect(aiApprovalLabel({ status: "resolved", allow: false, expires_at: 1 })).toBe("已拒绝");
  expect(aiApprovalLabel({ status: "pending", allow: false, expires_at: 1 }, 2000)).toBe("已过期");
});

function decodeCommand(command: string) {
  const token = command.match(/^webot-agent connect --token '(wb1\.[A-Za-z0-9_-]+)'$/)?.[1];
  expect(token).toBeDefined();
  return JSON.parse(Buffer.from(token!.slice(4), "base64url").toString("utf8"));
}

it("creates a one-use connection token without local authority or shell syntax", () => {
  const expiry = Math.floor(Date.now() / 1000) + 300;
  const command = buildConnectCommand("http://10.10.3.2:9800", "ABCDEF0123456789", expiry);
  expect(decodeCommand(command)).toEqual({
    v: 1,
    server: "http://10.10.3.2:9800",
    code: "ABCDEF0123456789",
    expires_at: expiry,
    transport: "private-http",
  });
  expect(command).not.toContain("--server");
  expect(command).not.toContain("--workspace");
  expect(shellQuote("a'b $(touch bad) `touch bad` ;")).toBe("'a'\\''b $(touch bad) `touch bad` ;'");
  expect(() => buildConnectCommand("https://webot.example", "';touch bad;abcde", expiry)).toThrow();
  expect(() => buildConnectCommand("https://webot.example", "ABCDEF0123456789", NaN)).toThrow();
});

it("allows private IPv4 and loopback HTTP while preserving HTTPS", () => {
  for (const origin of [
    "http://10.0.0.1:9800",
    "http://172.16.0.1",
    "http://172.31.255.255",
    "http://192.168.0.1",
    "http://localhost:19801",
    "http://127.0.0.1",
    "http://[::1]:9800",
  ])
    expect(connectionTokenTransport(origin).transport).toBe("private-http");
  for (const origin of [
    "http://172.15.255.255",
    "http://172.32.0.1",
    "http://192.169.0.1",
    "http://8.8.8.8",
    "http://0.0.0.0",
    "http://127.0.0.2",
    "http://private.example",
    "http://[fd00::1]",
  ])
    expect(() => connectionTokenTransport(origin)).toThrow();
  expect(connectionTokenTransport("https://bot.example.com:9443")).toEqual({
    server: "https://bot.example.com:9443",
    transport: "tls",
  });
  expect(connectionTokenTransport("https://[2001:db8::1]").transport).toBe("tls");
  expect(
    decodeCommand(buildConnectCommand("https://例子.测试", "ABCDEF0123456789", 2000000000)).server,
  ).toBe(new URL("https://例子.测试").origin);
});

it("requests bot-scoped connect token via POST /api/ai-control/connect-token", async () => {
  const fetchMock = vi
    .fn()
    .mockImplementation(
      async () =>
        new Response(
          JSON.stringify({
            token: "wb1.abc",
            command: "webot-agent connect --token 'wb1.abc'",
            expires_at: 2000000000,
            transport: "private-http",
          }),
          { status: 200 },
        ),
    );
  vi.stubGlobal("fetch", fetchMock);
  await aiControlApi.createConnectToken("bot-1");
  expect(fetchMock.mock.calls[0][0]).toBe("/api/ai-control/connect-token");
  expect(fetchMock.mock.calls[0][1].method).toBe("POST");
  expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ bot_id: "bot-1" });
});
