// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Bot } from "@/lib/api";
import { workflowApi, type DebugMessage, type Workflow, type WorkflowRun } from "@/lib/workflow";
import { WorkflowDebug, WorkflowTimeline } from "./workflow-debug";

function flow(id: string, kind: "message" | "webhook" = "message"): Workflow {
  return {
    id,
    bot_id: "a",
    version: 1,
    revision: 2,
    enabled: true,
    has_token: false,
    next_run_at: 0,
    created_at: 1,
    updated_at: 1,
    draft: {
      name: id,
      priority: 10,
      edges: [],
      nodes: [{ id: "start", type: kind, label: "开始", x: 0, y: 0 }],
    },
  };
}
const message: DebugMessage = {
  message_id: 123,
  created_at: 1700000010,
  route: "workflow",
  workflow_id: "订单",
  version: 1,
  run_id: "test-run-3",
  replayable: true,
  status: "queued",
  steps: [
    {
      node_id: "a",
      type: "http",
      label: "查询订单状态",
      status: "succeeded",
      http_status: 200,
      duration_ms: 9,
      input: { query: "[已隐藏]" },
      output: { fields: ["data"], field_count: 1 },
    },
    {
      node_id: "b",
      type: "condition",
      label: "已发货",
      status: "succeeded",
      duration_ms: 1,
      port: "yes",
    },
    {
      node_id: "c",
      type: "reply",
      label: "回复",
      status: "queued",
      duration_ms: 7,
      job_id: "send-id-2",
    },
  ],
};
const run: WorkflowRun = {
  id: "test-run-4",
  workflow_id: "订单",
  version: 3,
  trigger: "schedule",
  created_at: 1700000050,
  updated_at: 1700000055,
  steps: [],
  status: "failed",
  detail: "无法连接到接口",
};

describe("WorkflowDebug", () => {
  let root: Root;
  let host: HTMLDivElement;
  let client: QueryClient;
  const replay = vi.fn();
  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity } },
    });
    vi.spyOn(workflowApi, "list").mockResolvedValue([
      flow("通知"),
      flow("订单"),
      flow("接收", "webhook"),
    ]);
    vi.spyOn(workflowApi, "messages").mockResolvedValue([
      message,
      {
        ...message,
        message_id: 88,
        route: "control",
        replayable: false,
        status: "succeeded",
        steps: [],
        run_id: undefined,
        workflow_id: undefined,
      },
    ]);
    vi.spyOn(workflowApi, "runs").mockResolvedValue([run]);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    client.clear();
    replay.mockClear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
  async function settle() {
    // Let Query's batched observer notifications reach React.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
  }
  async function render(bot = "a", workflowId?: string) {
    await act(async () =>
      root.render(
        <QueryClientProvider client={client}>
          <WorkflowDebug bot={{ id: bot } as Bot} onReplay={replay} workflowId={workflowId} />
        </QueryClientProvider>,
      ),
    );
    await settle();
  }
  async function click(label: string) {
    const target = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(label));
    expect(target).toBeDefined();
    await act(async () => target!.click());
    await settle();
  }
  function set(label: string, value: string) {
    const el = host.querySelector<HTMLInputElement | HTMLSelectElement>(`[aria-label="${label}"]`)!;
    act(() => {
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
      el.dispatchEvent(
        new Event(el instanceof HTMLInputElement ? "input" : "change", { bubbles: true }),
      );
    });
  }
  it("inspects steps, filters by task and route, and sends only a replayable message ID to the editor", async () => {
    await render();
    expect(host.querySelectorAll("article")).toHaveLength(2);
    await click("消息 #88");
    expect(host.textContent).not.toContain("带入模拟");
    set("筛选处理方式", "workflow");
    expect(host.querySelectorAll("article")).toHaveLength(1);
    set("按 ID 查找", "send-id-2");
    await click("消息 #123");
    for (const text of [
      "HTTP 200",
      "条件成立",
      "[已隐藏]",
      "17 ms",
      "发送任务 ID",
      "send-id-2",
      "test-run-3",
    ]) {
      expect(host.textContent).toContain(text);
    }
    const picker = host.querySelector<HTMLSelectElement>('[aria-label="选择模拟工作流"]')!;
    expect([...picker.options].map((option) => option.value)).toEqual(["通知", "订单"]);
    expect(picker.value).toBe("订单");
    set("选择模拟工作流", "通知");
    await click("带入模拟");
    expect(replay).toHaveBeenCalledWith(flow("通知"), 123);
    set("筛选状态", "failed");
    expect(host.querySelectorAll("article")).toHaveLength(0);
    await click("清除筛选");
    set("按本地日期筛选", "2000-01-01");
    expect(host.querySelectorAll("article")).toHaveLength(0);
    await click("清除筛选");
    expect(host.querySelectorAll("article")).toHaveLength(2);
  });
  it("paginates by oldest ID, then drops page state and prior data when switching bots", async () => {
    vi.mocked(workflowApi.messages).mockImplementation(async (id, before) => {
      if (id === "b") return [];
      if (before) return [{ ...message, message_id: 1 }];
      return Array.from({ length: 50 }, (_, index) => ({ ...message, message_id: 100 - index }));
    });
    await render();
    await click("加载更早消息");
    expect(workflowApi.messages).toHaveBeenLastCalledWith("a", 51);
    expect(host.querySelectorAll("article")).toHaveLength(51);
    expect(host.textContent).not.toContain("加载更早消息");
    await render("b");
    expect(workflowApi.messages).toHaveBeenLastCalledWith("b", undefined);
    expect(host.querySelectorAll("article")).toHaveLength(0);
    expect(host.textContent).not.toContain("订单");
  });
  it("loads scheduled runs separately and scopes a workflow's log view", async () => {
    await render();
    expect(workflowApi.runs).not.toHaveBeenCalled();
    await click("工作流运行");
    expect(workflowApi.runs).toHaveBeenCalledWith("a", undefined);
    expect(host.querySelector("article")?.textContent).toContain("定时触发");
    await click("订单");
    expect(host.textContent).toContain("无法连接到接口");
    expect(host.textContent).not.toContain("带入模拟");
    await render("a", "订单");
    expect(workflowApi.runs).toHaveBeenLastCalledWith("a", "订单");
    expect(host.querySelector('[aria-label="记录类型"]')).toBeNull();
  });
  it("displays simulated content as text and handles a skipped empty trace", () => {
    act(() =>
      root.render(
        <WorkflowTimeline
          trace={{
            status: "succeeded",
            steps: [
              {
                node_id: "reply",
                type: "reply",
                label: "回复",
                status: "succeeded",
                duration_ms: 0,
                content: "<b>完成</b>",
              },
            ],
          }}
        />,
      ),
    );
    expect(host.textContent).toContain("<b>完成</b>");
    expect(host.querySelector("b")).toBeNull();
    act(() =>
      root.render(
        <WorkflowTimeline trace={{ status: "skipped", steps: [], detail: "条件未命中" }} />,
      ),
    );
    expect(host.textContent).toContain("已跳过");
    expect(host.textContent).toContain("条件未命中");
  });
});
