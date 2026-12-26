// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { RouterStudioPanel, RouterSampleCorrectionDialog } from "./router-studio-panel";
import type { RouterSample, Skill } from "@/lib/skills";

const routeTestMutateAsync = vi.fn();
const labelMutate = vi.fn();
const labelMutateAsync = vi.fn();
const deleteMutate = vi.fn();
const refetchSamples = vi.fn();
const confirmMock = vi.fn();
const toastMock = vi.fn();

const sampleRow: RouterSample = {
  id: 101,
  bot_id: "bot-1",
  customer_id: "cust-1",
  sender_id: "wxid_abc123456",
  route_source: "ai_router",
  user_input: "帮我查一下最近的热门内容",
  context_json: "{}",
  available_skills_json: "[]",
  predicted_action: "call_skill",
  predicted_skill_slug: "trending",
  predicted_query: "最近热门内容",
  predicted_json: '{"action":"call_skill","skill_slug":"trending","query":"最近热门内容"}',
  confidence: 0.91,
  model_name: "qwen-turbo",
  latency_ms: 162,
  execution_status: "ok",
  label_status: "unreviewed",
  corrected_json: "",
  created_at: 1700000000,
};

const sampleSkills: Skill[] = [
  {
    id: "sk-1",
    slug: "trending",
    name: "热门内容",
    category: "资讯",
    description: "查询热门资讯",
    usage_hint: "热门 关键词",
    kind: "http",
    triggers: [{ mode: "prefix", pattern: "热门" }],
    access_level: "all",
    daily_free_limit: 5,
    vip_daily_limit: 0,
    cost_points: 0,
    deny_reply: "",
    sort_order: 10,
    enabled: true,
    show_in_menu: true,
  },
];

vi.mock("react-router-dom", () => ({
  Link: ({ to, children, ...props }: any) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}));

vi.mock("@/hooks/use-skills", () => ({
  useRouteTest: () => ({ mutateAsync: routeTestMutateAsync, isPending: false }),
  useRouterSamples: () => ({
    data: {
      samples: [sampleRow],
      total: 1,
      stats: { total: 12, verified: 5, corrected: 2, unreviewed: 4, rejected: 1 },
    },
    isLoading: false,
    isFetching: false,
    isError: false,
    refetch: refetchSamples,
  }),
  useLabelRouterSample: () => ({
    mutate: labelMutate,
    mutateAsync: labelMutateAsync,
    isPending: false,
  }),
  useDeleteRouterSample: () => ({
    mutate: deleteMutate,
    isPending: false,
  }),
}));

vi.mock("@/hooks/use-toast", () => ({
  useToast: () => ({ toast: toastMock }),
}));

vi.mock("@/components/ui/confirm-dialog", () => ({
  useConfirm: () => ({
    confirm: (...args: any[]) => confirmMock(...args),
    ConfirmDialog: null,
  }),
}));

function setInput(el: HTMLInputElement, value: string) {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

describe("RouterStudioPanel", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    routeTestMutateAsync.mockReset();
    labelMutate.mockReset();
    labelMutateAsync.mockReset();
    deleteMutate.mockReset();
    refetchSamples.mockReset();
    confirmMock.mockReset();
    confirmMock.mockResolvedValue(true);
    toastMock.mockReset();

    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
  });

  it("simulates natural language routing and renders source, action, skill, query, confidence, latency, and reply", async () => {
    routeTestMutateAsync.mockResolvedValue({
      route_source: "ai_router",
      action: "call_skill",
      skill_slug: "trending",
      query: "最近热门内容",
      confidence: 0.93,
      model: "qwen-turbo",
      latency_ms: 128,
      reply: "今日热门：1. AI 路由上线",
    });

    act(() =>
      root.render(
        <RouterStudioPanel
          bots={[{ id: "bot-1", name: "bot-1", display_name: "主账号" }]}
          skills={sampleSkills}
          defaultBotId="bot-1"
        />,
      ),
    );

    const input = container.querySelector<HTMLInputElement>("#route-test-input")!;
    act(() => setInput(input, "帮我查一下最近的热门内容"));

    const submitBtn = [...container.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("测试路由"),
    )!;
    await act(async () => {
      submitBtn.click();
    });

    expect(routeTestMutateAsync).toHaveBeenCalledWith({
      botId: "bot-1",
      payload: { content: "帮我查一下最近的热门内容", role: "free" },
    });

    const resultBox = container.querySelector('[data-testid="route-test-result"]');
    expect(resultBox?.textContent).toContain("AI 路由");
    expect(resultBox?.textContent).toContain("call_skill");
    expect(resultBox?.textContent).toContain("trending");
    expect(resultBox?.textContent).toContain("最近热门内容");
    expect(resultBox?.textContent).toContain("93%");
    expect(resultBox?.textContent).toContain("128 ms");
    expect(resultBox?.textContent).toContain("今日热门：1. AI 路由上线");
  });

  it("displays dataset stats, updates JSONL export URL switches, and runs quick verify/reject/delete actions", async () => {
    act(() =>
      root.render(
        <RouterStudioPanel
          bots={[{ id: "bot-1", name: "bot-1", display_name: "主账号" }]}
          skills={sampleSkills}
          defaultBotId="bot-1"
        />,
      ),
    );

    expect(container.textContent).toContain("总样本数：12");
    expect(container.textContent).toContain("已确认：5");
    expect(container.textContent).toContain("已纠偏：2");
    expect(container.textContent).toContain("待标注：4");

    const exportLink = container.querySelector<HTMLAnchorElement>('a[download="router-samples.jsonl"]')!;
    expect(exportLink.getAttribute("href")).toBe(
      "/api/router-samples/export?only_good=true&include_fast_path=true",
    );

    const fastPathToggle = container.querySelector<HTMLButtonElement>("#export-include-fast-path")!;
    act(() => fastPathToggle.click());
    expect(exportLink.getAttribute("href")).toBe(
      "/api/router-samples/export?only_good=true&include_fast_path=false",
    );

    const verifyBtn = container.querySelector<HTMLButtonElement>('button[aria-label="确认正确"]')!;
    act(() => verifyBtn.click());
    expect(labelMutate).toHaveBeenCalledWith(
      { id: 101, payload: { label_status: "verified" } },
      expect.any(Object),
    );

    const rejectBtn = container.querySelector<HTMLButtonElement>('button[aria-label="弃用"]')!;
    act(() => rejectBtn.click());
    expect(labelMutate).toHaveBeenCalledWith(
      { id: 101, payload: { label_status: "rejected" } },
      expect.any(Object),
    );

    const deleteBtn = container.querySelector<HTMLButtonElement>('button[aria-label="删除样本"]')!;
    await act(async () => {
      deleteBtn.click();
    });
    expect(confirmMock).toHaveBeenCalledTimes(1);
    expect(deleteMutate).toHaveBeenCalledWith(101, expect.any(Object));
  });

  it("saves corrected JSON payload from RouterSampleCorrectionDialog", async () => {
    labelMutateAsync.mockResolvedValue({ sample: { ...sampleRow, label_status: "corrected" } });
    const onOpenChange = vi.fn();

    act(() =>
      root.render(
        <RouterSampleCorrectionDialog
          sample={sampleRow}
          skills={sampleSkills}
          onOpenChange={onOpenChange}
        />,
      ),
    );

    const queryInput = document.body.querySelector<HTMLInputElement>("#corr-query")!;
    act(() => setInput(queryInput, "AI 新闻"));

    const saveBtn = [...document.body.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("保存纠偏"),
    )!;
    await act(async () => {
      saveBtn.click();
    });

    expect(labelMutateAsync).toHaveBeenCalledWith({
      id: 101,
      payload: {
        label_status: "corrected",
        corrected_json: JSON.stringify({
          action: "call_skill",
          skill_slug: "trending",
          query: "AI 新闻",
        }),
      },
    });
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });
});
