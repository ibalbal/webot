// @vitest-environment jsdom
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Bot } from "@/lib/api";
import { workflowApi, type Workflow } from "@/lib/workflow";
import { blankWorkflow, workflowTemplates } from "@/lib/workflow-templates";
import WorkflowEditor from "./workflow-editor";

vi.mock("./workflow-canvas", () => ({ WorkflowCanvas: () => null }));

const bot = { id: "bot-1", name: "测试机器人" } as Bot;
const flow: Workflow = {
  id: "flow-1",
  bot_id: bot.id,
  revision: 7,
  version: 2,
  enabled: true,
  draft: { ...blankWorkflow(), name: "客服" },
  has_token: false,
  next_run_at: 0,
  created_at: 1,
  updated_at: 1,
};

describe("WorkflowEditor", () => {
  let host: HTMLDivElement;
  let root: Root;
  const onSaved = vi.fn();
  const onClose = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    vi.spyOn(workflowApi, "save").mockImplementation(async (_, draft, previous) => ({
      ...flow,
      draft,
      revision: (previous?.revision ?? 0) + 1,
      version: previous?.version ?? 0,
    }));
    vi.spyOn(workflowApi, "publish").mockImplementation(async (_, saved) => ({
      ...saved,
      enabled: true,
      revision: saved.revision + 1,
      version: saved.version + 1,
    }));
    vi.spyOn(workflowApi, "preview").mockResolvedValue({
      status: "succeeded",
      steps: [
        {
          node_id: "reply",
          label: "回复",
          type: "reply",
          status: "succeeded",
          duration_ms: 1,
          content: "模拟结果已返回",
        },
      ],
    });
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    onSaved.mockClear();
    onClose.mockClear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  async function render(props: Partial<ComponentProps<typeof WorkflowEditor>> = {}) {
    await act(async () =>
      root.render(<WorkflowEditor bot={bot} onSaved={onSaved} onClose={onClose} {...props} />),
    );
  }
  function button(label: string) {
    const match = [...document.querySelectorAll("button")].find(
      (el) => el.textContent === label || el.getAttribute("aria-label") === label,
    );
    expect(match, label).toBeDefined();
    return match!;
  }
  async function click(label: string) {
    await act(async () => button(label).click());
  }
  function input(label: string) {
    const field =
      document.querySelector<HTMLInputElement>(`[aria-label="${label}"]`) ??
      [...document.querySelectorAll("label")]
        .find((el) => el.textContent?.includes(label))
        ?.querySelector("input,textarea");
    expect(field, label).toBeTruthy();
    return field as HTMLInputElement | HTMLTextAreaElement;
  }
  function fill(label: string, value: string) {
    const el = input(label);
    act(() => {
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }

  it("previews unsaved edits with synthetic responses and clears the trace after input changes", async () => {
    const template = workflowTemplates.find((item) => item.id === "order")!;
    await render({ template });
    fill("工作流名称", "自定义查询");
    await click("模拟测试");
    expect(input("节点模拟响应").value).toBe(template.sample.response_json);
    fill("模拟私聊消息", "查订单 567");
    fill("模拟访客 ID", "guest-13");
    const response = '{"lookup":{"_error":true}}';
    fill("节点模拟响应", response);
    await click("运行模拟");
    expect(workflowApi.preview).toHaveBeenCalledWith(
      bot.id,
      { ...template.graph, name: "自定义查询" },
      { text: "查订单 567", sender_id: "guest-13", response_json: response },
    );
    expect(document.body.textContent).toContain("模拟结果已返回");
    fill("模拟私聊消息", "查订单 890");
    expect(document.body.textContent).not.toContain("模拟结果已返回");
    expect(workflowApi.save).not.toHaveBeenCalled();
    expect(workflowApi.publish).not.toHaveBeenCalled();
  });

  it("replays a private message by ID only and drops that ID when switching to manual input", async () => {
    await render({ flow, messageId: 912 });
    expect(document.body.textContent).toContain("私聊消息 #912");
    expect(document.body.textContent).not.toContain("模拟访客 ID");
    expect(workflowApi.preview).not.toHaveBeenCalled();
    await click("运行模拟");
    expect(workflowApi.preview).toHaveBeenCalledWith(bot.id, flow.draft, {
      text: "",
      message_id: 912,
      response_json: "{}",
    });
    await click("改用手填消息");
    fill("模拟私聊消息", "人工咨询");
    await click("运行模拟");
    expect(workflowApi.preview).toHaveBeenLastCalledWith(bot.id, flow.draft, {
      text: "人工咨询",
      sender_id: "visitor-01",
      response_json: "{}",
    });
  });

  it("creates a draft once and uses its assigned revision for subsequent saves", async () => {
    await render();
    fill("工作流名称", "   ");
    await click("保存草稿");
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("请填写工作流名称");
    expect(workflowApi.save).not.toHaveBeenCalled();
    fill("工作流名称", "新客服");
    await click("保存草稿");
    expect(workflowApi.save).toHaveBeenCalledWith(
      bot.id,
      { ...blankWorkflow(), name: "新客服" },
      undefined,
    );
    expect(button("保存草稿").disabled).toBe(true);
    fill("优先级", "17");
    await click("保存草稿");
    expect(workflowApi.save).toHaveBeenLastCalledWith(
      bot.id,
      expect.objectContaining({ priority: 17 }),
      expect.objectContaining({ id: flow.id, revision: 1 }),
    );
    expect(onSaved).toHaveBeenCalledTimes(2);
    expect(workflowApi.publish).not.toHaveBeenCalled();
  });

  it("waits for confirmation, then publishes the revision returned by saving pending edits", async () => {
    await render({ flow });
    fill("工作流名称", "新客服");
    await click("发布");
    await click("取消");
    expect(workflowApi.save).not.toHaveBeenCalled();
    expect(workflowApi.publish).not.toHaveBeenCalled();
    await click("发布");
    await click("确认发布");
    const draft = { ...flow.draft, name: "新客服" };
    expect(workflowApi.save).toHaveBeenCalledWith(bot.id, draft, flow);
    expect(workflowApi.publish).toHaveBeenCalledWith(bot.id, { ...flow, draft, revision: 8 });
    expect(document.body.textContent).toContain("v3 已发布并启用");
    expect(button("保存草稿").disabled).toBe(true);
  });

  it("preserves local changes and stops publication if the draft revision conflicts", async () => {
    vi.mocked(workflowApi.save).mockRejectedValueOnce(new Error("草稿已被其他窗口修改"));
    await render({ flow });
    fill("工作流名称", "我编辑的名称");
    await click("发布");
    await click("确认发布");
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("草稿已被其他窗口修改");
    expect(input("工作流名称").value).toBe("我编辑的名称");
    expect(button("保存草稿").disabled).toBe(false);
    expect(workflowApi.publish).not.toHaveBeenCalled();
    expect(onSaved).not.toHaveBeenCalled();
    await click("返回工作流列表");
    await click("取消");
    expect(onClose).not.toHaveBeenCalled();
    await click("返回工作流列表");
    await click("放弃修改");
    expect(onClose).toHaveBeenCalledOnce();
  });
});
