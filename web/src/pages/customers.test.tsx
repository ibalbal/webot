// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BatchCreateCodesDialog, CustomersPage } from "./customers";

let currentTab = "customers";
const batchCreateMock = vi.fn();

vi.mock("react-router-dom", () => ({
  useSearchParams: () => [
    new URLSearchParams({ tab: currentTab }),
    (next: Record<string, string>) => {
      currentTab = next.tab || "customers";
    },
  ],
}));

vi.mock("@/hooks/use-bots", () => ({
  useBots: () => ({
    data: [{ id: "bot-1", name: "bot-1", display_name: "主账号" }],
  }),
}));

vi.mock("@/hooks/use-skills", () => ({
  useSkills: () => ({
    data: [{ id: "sk-1", name: "翻译助手" }],
  }),
  useCustomers: () => ({
    data: {
      total: 1,
      customers: [
        {
          id: "cust-1",
          bot_id: "bot-1",
          sender_id: "wxid_demo_001",
          plan: "vip",
          vip_expires_at: Math.floor(Date.now() / 1000) + 86400 * 10,
          points: 120,
          blocked: false,
          remark: "核心测试员",
          created_at: 1700000000,
        },
      ],
    },
    isLoading: false,
    isFetching: false,
    isError: false,
    refetch: vi.fn(),
  }),
  useUpdateCustomer: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useRedemptionCodes: () => ({
    data: {
      total: 1,
      codes: [
        {
          id: "code-1",
          code: "WB-ABCD-1234",
          bot_id: "",
          reward_type: "vip_days",
          reward_value: 30,
          max_uses: 1,
          used_count: 0,
          expires_at: 0,
          note: "月卡批次",
          created_at: 1700000000,
        },
      ],
    },
    isLoading: false,
    isFetching: false,
    isError: false,
    refetch: vi.fn(),
  }),
  useBatchCreateCodes: () => ({ mutateAsync: batchCreateMock, isPending: false }),
  useDeleteRedemptionCode: () => ({ mutate: vi.fn(), isPending: false }),
  useSkillUsageLogs: () => ({
    data: [
      {
        id: "log-1",
        bot_id: "bot-1",
        sender_id: "wxid_demo_001",
        skill_id: "sk-1",
        skill_name: "翻译助手",
        trigger: "翻译",
        status: "ok",
        billed_type: "vip",
        cost_points: 0,
        latency_ms: 65,
        created_at: 1700000000,
      },
    ],
    isLoading: false,
    isFetching: false,
    isError: false,
    refetch: vi.fn(),
  }),
}));

vi.mock("@/hooks/use-toast", () => ({
  useToast: () => ({ toast: vi.fn() }),
}));

vi.mock("@/components/ui/confirm-dialog", () => ({
  useConfirm: () => ({ confirm: vi.fn().mockResolvedValue(true), ConfirmDialog: null }),
}));

describe("CustomersPage", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    currentTab = "customers";
    batchCreateMock.mockReset();
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
  });

  it("renders VIP customers with points and remark in the customers tab", () => {
    act(() => root.render(<CustomersPage />));
    expect(container.textContent).toContain("wxid_demo_001");
    expect(container.textContent).toContain("VIP");
    expect(container.textContent).toContain("120");
    expect(container.textContent).toContain("核心测试员");
  });

  it("renders redemption codes in the codes tab", () => {
    currentTab = "codes";
    act(() => root.render(<CustomersPage />));
    expect(container.textContent).toContain("WB-ABCD-1234");
    expect(container.textContent).toContain("VIP +30 天");
    expect(container.textContent).toContain("月卡批次");
  });

  it("renders skill usage logs in the logs tab", () => {
    currentTab = "logs";
    act(() => root.render(<CustomersPage />));
    expect(container.textContent).toContain("翻译助手");
    expect(container.textContent).toContain("VIP 权益");
    expect(container.textContent).toContain("65 ms");
  });

  it("generates batch codes and offers one-click copy all", async () => {
    batchCreateMock.mockResolvedValue([
      { id: "1", code: "WB-AAA1" },
      { id: "2", code: "WB-BBB2" },
    ]);

    act(() =>
      root.render(
        <BatchCreateCodesDialog
          open={true}
          onOpenChange={vi.fn()}
          bots={[{ id: "bot-1", name: "bot-1", display_name: "主账号" }]}
        />,
      ),
    );

    const submitBtn = [...document.body.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("立即生成"),
    );
    expect(submitBtn).toBeDefined();

    await act(async () => {
      submitBtn!.click();
    });

    expect(batchCreateMock).toHaveBeenCalledOnce();
    expect(document.body.textContent).toContain("已生成 2 个卡密");
    expect(document.body.textContent).toContain("一键复制全部");
    const textarea = document.body.querySelector<HTMLTextAreaElement>("textarea");
    expect(textarea?.value).toBe("WB-AAA1\nWB-BBB2");
  });
});
