// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  AgentSetupGuide,
  AIControlPage,
  AITaskDetail,
  DeviceList,
  PairingList,
} from "./ai-control";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { aiControlApi } from "@/lib/ai-control";
import type { AIApproval, AIDevice, AITask } from "@/lib/ai-control";

let botsState: any;
let setAIControlMock: any;

vi.mock("@/hooks/use-bots", () => ({
  useBots: () => botsState,
  useSetBotAIControl: () => setAIControlMock,
}));
vi.mock("react-router-dom", () => ({
  useParams: () => ({}),
  Link: ({ to, children, ...props }: any) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}));

let root: Root;
let container: HTMLDivElement;

const task: AITask = {
  id: "T-example",
  bot_id: "bot-1",
  device_id: "device-1",
  session_id: "session-1",
  sender_id: "sender-1",
  engine: "codex",
  workspace: "project",
  prompt: "检查报错",
  status: "running",
  output: "<script>untrusted()</script>",
  error: "",
  created_at: 1700000000,
  updated_at: 1700000100,
  notification_status: "pending",
};

const device: AIDevice = {
  id: "device-1",
  bot_id: "bot-1",
  name: "我的电脑",
  status: "online",
  last_seen: 1700000000,
  capabilities: {
    codex: { available: true, supports_approval: true },
    claude: { available: false, supports_approval: true },
  },
  workspaces: [
    { alias: "project", policy: "read-only" },
    { alias: "docs", policy: "workspace-write" },
  ],
  default_engine: "codex",
  default_workspace: "project",
};

function renderTask(
  status = task.status,
  approvals: AIApproval[] = [],
  onCancel = vi.fn(),
  onResolve = vi.fn(),
  notification_status = task.notification_status,
) {
  act(() =>
    root.render(
      <AITaskDetail
        task={{ ...task, status, notification_status }}
        approvals={approvals}
        busy={false}
        onCancel={onCancel}
        onResolve={onResolve}
      />,
    ),
  );
  return { onCancel, onResolve };
}

function button(text: string) {
  return [...container.querySelectorAll("button")].find((element) => element.textContent === text);
}

function setField(element: HTMLInputElement | HTMLSelectElement, value: string) {
  const prototype =
    element instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(prototype, "value")!.set!.call(element, value);
  element.dispatchEvent(
    new Event(element instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }),
  );
}

beforeEach(() => {
  (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  botsState = {
    data: [{ id: "bot-1", name: "微信账号", display_name: "", ai_control_enabled: true }],
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
  };
  setAIControlMock = {
    isPending: false,
    mutateAsync: vi.fn().mockResolvedValue({ ok: true }),
  };
});

afterEach(() => {
  act(() => root.unmount());
  container.remove();
  vi.restoreAllMocks();
});

it("teaches token connection after npm installation without a second terminal or manual binding", () => {
  act(() => root.render(<AgentSetupGuide origin="http://10.10.3.2:9800" />));
  const text = container.textContent || "";
  expect(text).toContain(
    "npm install -g webot-agent@latest --registry=https://registry.npmjs.org/",
  );
  expect(text).toContain("Node.js 22.12");
  expect(text).toContain("生成连接令牌");
  expect(text).toContain("查看我的电脑");
  expect(text).toContain("连接电脑");
  expect(text).toContain("退出电脑控制");
  expect(text).not.toContain("/webot");
  act(() => root.render(<AgentSetupGuide origin="http://public.example" />));
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("请使用 HTTPS");
});

it("enables AI control directly on the page without marketplace install links", async () => {
  botsState.data = [{ id: "bot-1", name: "微信账号", display_name: "", ai_control_enabled: false }];
  act(() => root.render(<AIControlPage />));
  expect(container.textContent).toContain("尚未开启 AI 控制");
  expect(container.querySelector('a[href="/dashboard/apps"]')).toBeNull();
  expect(container.textContent).not.toContain("应用市场");
  expect(button("生成连接令牌")).toBeUndefined();

  await act(async () => {
    button("立即开启 AI 控制")!.click();
  });
  expect(setAIControlMock.mutateAsync).toHaveBeenCalledWith({ botId: "bot-1", enabled: true });
});

it("distinguishes the owner's automatic grant from additional contacts and explains local read-only limits", async () => {
  vi.spyOn(aiControlApi, "overview").mockResolvedValue({
    connections: [],
    devices: [device],
    tasks: [],
    grants: [
      {
        id: "owner",
        bot_id: "bot-1",
        device_id: device.id,
        sender_id: "owner-wechat",
        workspace: "project",
        policy: "read-only",
        owner_default: true,
      },
      {
        id: "contact",
        bot_id: "bot-1",
        device_id: device.id,
        sender_id: "friend-wechat",
        workspace: "project",
        policy: "read-only",
      },
    ],
  });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  try {
    act(() =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <AIControlPage />
        </QueryClientProvider>,
      ),
    );
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
    expect(container.textContent).toContain("本人默认授权");
    const grantRows = [...container.querySelectorAll("article")];
    expect(
      grantRows.find((row) => row.textContent?.includes("owner-wechat"))?.textContent,
    ).not.toContain("移除授权");
    expect(
      grantRows.find((row) => row.textContent?.includes("friend-wechat"))?.textContent,
    ).toContain("移除授权");
    act(() => setField(container.querySelector<HTMLSelectElement>("#ai-grant-device")!, device.id));
    act(() =>
      setField(container.querySelector<HTMLSelectElement>("#ai-grant-workspace")!, "project"),
    );
    const policy = container.querySelector<HTMLSelectElement>("#ai-grant-policy")!;
    expect(
      policy.querySelector<HTMLOptionElement>('option[value="workspace-write"]')!.disabled,
    ).toBe(true);
    act(() => setField(container.querySelector<HTMLSelectElement>("#ai-grant-workspace")!, "docs"));
    expect(
      policy.querySelector<HTMLOptionElement>('option[value="workspace-write"]')!.disabled,
    ).toBe(false);
  } finally {
    queryClient.clear();
  }
});

it("generates and copies a connect-token command directly for the selected bot", async () => {
  vi.spyOn(aiControlApi, "overview").mockResolvedValue({
    connections: [],
    devices: [],
    grants: [],
    tasks: [],
  });
  const expires_at = Math.floor(Date.now() / 1000) + 300;
  const create = vi.spyOn(aiControlApi, "createConnectToken").mockResolvedValue({
    token: "wb1.sampletoken",
    command: "webot-agent connect --token 'wb1.sampletoken'",
    expires_at,
    transport: "private-http",
  });
  const writeText = vi.fn().mockResolvedValue(undefined);
  const oldClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  try {
    act(() =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <AIControlPage />
        </QueryClientProvider>,
      ),
    );
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
    expect(button("生成连接令牌")).toBeDefined();
    await act(async () => {
      button("生成连接令牌")!.click();
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
    expect(create).toHaveBeenCalledWith("bot-1");
    expect(container.textContent).toContain("webot-agent connect --token 'wb1.sampletoken'");
    await act(async () => {
      button("复制命令")!.click();
    });
    expect(writeText).toHaveBeenCalledWith("webot-agent connect --token 'wb1.sampletoken'");
    expect(container.textContent).toContain("已复制");
  } finally {
    queryClient.clear();
    if (oldClipboard) Object.defineProperty(navigator, "clipboard", oldClipboard);
    else Reflect.deleteProperty(navigator, "clipboard");
  }
});

it("edits device name and actual reported defaults while keeping unsaved values after an API failure", async () => {
  const save = vi.fn().mockResolvedValueOnce(false).mockResolvedValueOnce(true);
  act(() =>
    root.render(
      <DeviceList devices={[device]} busy={false} revoke={vi.fn()} remove={vi.fn()} save={save} />,
    ),
  );
  act(() => button("编辑信息")!.click());
  const form = container.querySelector('form[aria-label="编辑电脑 我的电脑"]')!;
  expect(form).not.toBeNull();
  act(() => {
    setField(form.querySelector("input")!, "工作电脑");
    setField(form.querySelector('select[id$="-workspace"]')!, "docs");
  });
  await act(async () => button("保存电脑信息")!.click());
  expect(save).toHaveBeenCalledWith("device-1", {
    name: "工作电脑",
    default_engine: "codex",
    default_workspace: "docs",
  });
  expect(container.querySelector("form")?.querySelector("input")?.value).toBe("工作电脑");
  await act(async () => button("保存电脑信息")!.click());
  expect(container.querySelector("form")).toBeNull();
});

it("requires explicit confirmation to delete a connection record without revoking its computer", () => {
  const remove = vi.fn();
  act(() =>
    root.render(
      <PairingList
        pairings={[
          {
            id: "pair-1",
            bot_id: "bot-1",
            status: "completed",
            expires_at: 1,
            connection_token: true,
          },
        ]}
        busy={false}
        approve={vi.fn()}
        remove={remove}
      />,
    ),
  );
  act(() => button("删除连接记录")!.click());
  expect(remove).not.toHaveBeenCalled();
  act(() => button("确认删除连接记录")!.click());
  expect(remove).toHaveBeenCalledExactlyOnceWith("pair-1");
});

it("keeps unknown execution distinct from notification acceptance without a retry action", () => {
  renderTask("unknown", [], vi.fn(), vi.fn(), "accepted");
  expect(container.textContent).toContain("执行结果未知");
  expect(container.textContent).toContain("系统不会从头重跑");
  expect(container.textContent).toContain("不代表微信客户端已送达或已读");
  expect(container.querySelector("script")).toBeNull();
  expect(container.textContent).toContain("<script>untrusted()</script>");
});

it("scopes approval to the selected request and suppresses expired or resolved approvals", () => {
  const approvals: AIApproval[] = [
    {
      id: "A-valid",
      task_id: task.id,
      summary: "修改 example.ts",
      status: "pending",
      allow: false,
      expires_at: Math.floor(Date.now() / 1000) + 300,
    },
    {
      id: "A-expired",
      task_id: task.id,
      summary: "旧操作",
      status: "pending",
      allow: false,
      expires_at: 1,
    },
  ];
  const { onResolve } = renderTask("waiting_approval", approvals);
  expect(
    [...container.querySelectorAll("button")].filter(
      (element) => element.textContent === "批准一次",
    ),
  ).toHaveLength(1);
  act(() => button("批准一次")?.click());
  act(() => button("确认批准一次")?.click());
  expect(onResolve).toHaveBeenCalledExactlyOnceWith("A-valid", true);
});
