// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SkillsPage, SkillSimulatorDialog } from "./skills";
import { api } from "@/lib/api";
import type { Skill } from "@/lib/skills";

const testMutateAsync = vi.fn();
const createSkill = vi.fn();
const menuPreviewCalls: Array<{ botId: string; role: string }> = [];

const sampleSkill: Skill = {
  id: "sk-weather",
  name: "天气查询",
  category: "常用工具",
  description: "输入城市名查询实时天气",
  usage_hint: "天气 北京",
  kind: "http",
  triggers: [{ mode: "prefix", pattern: "天气" }],
  endpoint_url: "https://api.example.com/weather",
  timeout_sec: 10,
  allow_private_net: false,
  extra_config: {},
  access_level: "all",
  daily_free_limit: 5,
  vip_daily_limit: 50,
  cost_points: 2,
  deny_reply: "额度不足",
  sort_order: 10,
  enabled: true,
  show_in_menu: true,
};

vi.mock("react-router-dom", () => ({
  Link: ({ to, children, ...props }: any) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}));

vi.mock("@/hooks/use-bots", () => ({
  useBots: () => ({
    data: [{ id: "bot-1", name: "bot-1", display_name: "主账号" }],
  }),
}));

vi.mock("@/hooks/use-skills", () => ({
  useSkills: () => ({
    data: [sampleSkill],
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
  }),
  useCreateSkill: () => ({ mutateAsync: createSkill, isPending: false }),
  useUpdateSkill: () => ({ mutate: vi.fn(), mutateAsync: vi.fn(), isPending: false }),
  useDeleteSkill: () => ({ mutate: vi.fn(), isPending: false }),
  useTestSkill: () => ({ mutateAsync: testMutateAsync, isPending: false }),
  useBotSkills: () => ({ data: [{ skill_id: "sk-weather", enabled: true }] }),
  useSetBotSkill: () => ({ mutate: vi.fn(), isPending: false }),
  useMenuPreview: (botId: string, role: string) => {
    menuPreviewCalls.push({ botId, role });
    return {
      data: { menu: `【${role} 菜单】\n1. 天气查询：天气 北京` },
      isLoading: false,
      isFetching: false,
      refetch: vi.fn(),
    };
  },
  useRouteTest: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useRouterSamples: () => ({
    data: {
      samples: [],
      total: 0,
      stats: { total: 0, verified: 0, corrected: 0, unreviewed: 0, rejected: 0 },
    },
    isLoading: false,
    isFetching: false,
    isError: false,
    refetch: vi.fn(),
  }),
  useLabelRouterSample: () => ({ mutate: vi.fn(), mutateAsync: vi.fn(), isPending: false }),
  useDeleteRouterSample: () => ({ mutate: vi.fn(), isPending: false }),
}));

vi.mock("@/hooks/use-toast", () => ({
  useToast: () => ({ toast: vi.fn() }),
}));

vi.mock("@/components/ui/confirm-dialog", () => ({
  useConfirm: () => ({ confirm: vi.fn().mockResolvedValue(true), ConfirmDialog: null }),
}));

describe("SkillsPage & SkillSimulatorDialog", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    menuPreviewCalls.length = 0;
    testMutateAsync.mockReset();
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    vi.restoreAllMocks();
  });

  it("renders skills list, top-level router studio tab, and switches WeChat menu preview roles", () => {
    act(() => root.render(<SkillsPage />));
    expect(container.textContent).toContain("技能库与菜单");
    expect(container.textContent).toContain("自然语言路由测试 & 训练数据");
    expect(container.textContent).toContain("天气查询");
    expect(container.textContent).toContain("天气…");
    expect(container.textContent).toContain("【free 菜单】");

    const vipBtn = [...container.querySelectorAll("button")].find(
      (b) => b.textContent === "VIP 会员",
    );
    expect(vipBtn).toBeDefined();
    act(() => vipBtn!.click());
    expect(container.textContent).toContain("【vip 菜单】");
    expect(menuPreviewCalls.some((c) => c.botId === "bot-1" && c.role === "vip")).toBe(true);
  });

  it("opens a personal template draft and only creates it after confirmation", async () => {
    act(() => root.render(<SkillsPage />));
    const tab = [...container.querySelectorAll("button")].find((b) => b.textContent?.includes("技能模板库"))!;
    act(() => { tab.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0 })); });
    expect(container.querySelectorAll("[aria-label^='使用模板 ']")).toHaveLength(6);
    act(() => container.querySelector<HTMLButtonElement>("[aria-label='使用模板 查询访客 ID']")!.click());
    expect(document.querySelector<HTMLTextAreaElement>("#skill-template")!.value).toContain("{{sender_id}}");
    expect(createSkill).not.toHaveBeenCalled();
    const create = [...document.querySelectorAll("button")].find((b) => b.textContent?.trim() === "创建技能")!;
    await act(async () => create.click());
    expect(createSkill).toHaveBeenCalledWith(expect.objectContaining({
      name: "查询访客 ID", kind: "template", access_level: "all", daily_free_limit: 0,
      triggers: [{ mode: "exact", pattern: "我的ID" }], template_body: expect.stringContaining("{{sender_id}}"),
    }));
  });

  it("offers HTTP sending by default and keeps the one-time token display out of snippets and reopens", async () => {
    const info = vi.spyOn(api, "sendTokenInfo")
      .mockResolvedValueOnce({ enabled: false })
      .mockResolvedValue({ enabled: true, suffix: "abc123" });
    const issue = vi.spyOn(api, "issueSendToken").mockResolvedValue({
      enabled: true, token: "wbs_private_abc123", suffix: "abc123",
    });
    const revoke = vi.spyOn(api, "revokeSendToken").mockResolvedValue({ ok: true });
    const click = async (name: string) => {
      const button = [...document.body.querySelectorAll("button")].find(
        (b) => b.textContent?.trim() === name,
      );
      expect(button).toBeDefined();
      await act(async () => button!.click());
    };

    act(() => root.render(<SkillsPage />));
    expect(container.textContent).toContain("HTTP API 发送消息");
    expect(info).not.toHaveBeenCalled();
    await click("接入指南");
    expect(info).toHaveBeenCalledWith("bot-1", expect.any(AbortSignal));
    expect(document.body.textContent).toContain("24 小时");
    expect(document.querySelector("[role=dialog] pre")?.textContent).toContain("/bot/v1/message/send");
    expect(document.querySelector("[role=dialog] pre")?.textContent).toContain("Bearer $WEBOT_TOKEN");
    await click("生成令牌");
    expect(issue).toHaveBeenCalledWith("bot-1", false);
    expect(document.body.textContent).toContain("wbs_private_abc123");
    expect(document.querySelector("[role=dialog] pre")?.textContent).not.toContain("wbs_private");
    await click("Close");
    await click("接入指南");
    expect(document.body.textContent).not.toContain("wbs_private");
    expect(document.body.textContent).toContain("••••••abc123");
    await click("撤销令牌");
    expect(revoke).toHaveBeenCalledWith("bot-1");
    expect(document.body.textContent).toContain("生成令牌");
  });

  it("invokes POST /api/skills/{id}/test from the online simulator and displays reply, consume, and latency", async () => {
    testMutateAsync.mockResolvedValue({
      reply: "北京：晴 23°C",
      consume: true,
      status: "ok",
      latency_ms: 88,
    });

    act(() => root.render(<SkillSimulatorDialog skill={sampleSkill} onOpenChange={vi.fn()} />));

    const queryInput = document.body.querySelector<HTMLInputElement>("#sim-query");
    expect(queryInput).not.toBeNull();
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
        queryInput!,
        "北京",
      );
      queryInput!.dispatchEvent(new Event("input", { bubbles: true }));
    });

    const sendBtn = [...document.body.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("发送测试"),
    );
    expect(sendBtn).toBeDefined();

    await act(async () => {
      sendBtn!.click();
    });

    expect(testMutateAsync).toHaveBeenCalledWith({
      id: "sk-weather",
      payload: {
        query: "北京",
        trigger: "天气",
        is_owner: false,
        is_vip: false,
        points: 20,
      },
    });
    expect(document.body.textContent).toContain("北京：晴 23°C");
    expect(document.body.textContent).toContain("consume=true");
    expect(document.body.textContent).toContain("88 ms");
  });
});
