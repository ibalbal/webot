// @vitest-environment jsdom

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BotDetailPage } from "./bot-detail";

const navigateMock = vi.fn();
const confirmMock = vi.fn();
const deleteBotMock = vi.fn();
const toastMock = vi.fn();
const copyTextMock = vi.fn();
let messages: unknown[] = [];
let botAIEnabled = false;

vi.mock("@/lib/copy-text", () => ({
  copyText: (text: string) => copyTextMock(text),
}));

vi.mock("react-router-dom", () => ({
  Link: ({ children, to, ...props }: any) => (
    <a href={typeof to === "string" ? to : "#"} {...props}>
      {children}
    </a>
  ),
  useNavigate: () => navigateMock,
  useParams: () => ({ id: "bot-1" }),
}));

vi.mock("../lib/api", () => ({
  botDisplayName: (bot: { display_name?: string; name: string }) => bot.display_name || bot.name,
  api: {
    info: async () => ({ ai: false }),
    me: async () => ({ role: "superadmin" }),
    botDiagnostics: async () => ({
      status: "connected",
      observed_at: 1700000000,
      poll: {
        state: "healthy",
        last_poll_success_at: 1700000000,
        last_poll_error_at: 0,
        consecutive_failures: 0,
      },
      ai: { enabled: false, configured: false },
      queues_available: true,
      send_jobs: {},
      callback_jobs: {},
    }),
  },
}));

vi.mock("@/hooks/use-bots", () => ({
  useBot: () => ({
    data: {
      id: "bot-1",
      name: "bot-1",
      display_name: "Existing Bot",
      provider: "ilink",
      status: "connected",
      can_send: true,
      ai_enabled: botAIEnabled,
      ai_model: "",
      ai_control_enabled: false,
      menu_header: "欢迎使用",
      menu_footer: "回复编号即可使用",
      fallback_mode: "menu",
      fallback_reply: "",
      reminder_hours: 0,
    },
    isLoading: false,
  }),
  useAvailableModels: () => ({ data: [] }),
  useBotMessages: () => ({ data: { messages }, isLoading: false, isFetching: false, refetch: vi.fn() }),
  useDeleteBot: () => ({
    mutate: (
      id: string,
      options?: {
        onSuccess?: () => void;
        onError?: (error: Error) => void;
        onSettled?: () => void;
      },
    ) => {
      Promise.resolve(deleteBotMock(id))
        .then(() => options?.onSuccess?.())
        .catch((error) => options?.onError?.(error))
        .finally(() => options?.onSettled?.());
    },
  }),
  useUpdateBot: () => ({ mutate: vi.fn(), isPending: false }),
  useSetBotAI: () => ({ mutate: vi.fn() }),
  useSetBotAIModel: () => ({ mutate: vi.fn() }),
  useSetBotAIControl: () => ({ mutate: vi.fn(), isPending: false }),
}));

vi.mock("@/hooks/use-skills", () => ({
  useSkills: () => ({ data: [], isLoading: false }),
  useBotSkills: () => ({ data: [], isLoading: false }),
  useSetBotSkill: () => ({ mutate: vi.fn(), isPending: false }),
  useMenuPreview: () => ({ data: { menu: "欢迎使用\n1. 菜单" }, isFetching: false, refetch: vi.fn() }),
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

vi.mock("@/components/ui/tooltip", () => ({
  Tooltip: ({ children }: any) => <>{children}</>,
  TooltipTrigger: ({ children }: any) => <>{children}</>,
  TooltipContent: ({ children }: any) => <>{children}</>,
}));

describe("BotDetailPage", () => {
  let container: HTMLDivElement;
  let root: Root;
  let queryClient: QueryClient;

  beforeEach(() => {
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
    botAIEnabled = false;
    messages = [];
    copyTextMock.mockResolvedValue(true);
    confirmMock.mockResolvedValue(true);
    deleteBotMock.mockResolvedValue({ ok: true });
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    queryClient.clear();
    vi.clearAllMocks();
  });

  async function renderPage() {
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <BotDetailPage />
        </QueryClientProvider>,
      );
    });
  }

  function getDeleteButton() {
    const deleteButton = container.querySelector(
      'button[aria-label="删除账号"]',
    ) as HTMLButtonElement | null;
    expect(deleteButton).not.toBeNull();
    return deleteButton!;
  }

  async function clickDeleteButton() {
    const deleteButton = getDeleteButton();

    await act(async () => {
      deleteButton?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
  }

  async function openRecentMessages() {
    await renderPage();
    const tab = Array.from(container.querySelectorAll('[role="tab"]')).find(
      (el) => el.textContent === "最近消息",
    );
    expect(tab).toBeDefined();
    await act(async () => {
      tab!.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0 }));
    });
    return container.querySelector('[role="tabpanel"][data-state="active"]')!;
  }

  it("shows message items and copies only the inbound visitor ID for HTTP sends", async () => {
    messages = [
      {
        id: 1,
        direction: "inbound",
        from_user_id: "visitor-1",
        to_user_id: "bot-self",
        item_list: [{ type: "text", text: "请查收" }, { type: "file", file_name: "报告.pdf" }],
      },
      {
        id: 2,
        direction: "outbound",
        from_user_id: "bot-self",
        to_user_id: "visitor-2",
        item_list: [{ type: "text", text: "已经收到" }],
      },
    ];
    const panel = await openRecentMessages();
    expect(panel.textContent).toContain("收到visitor-1");
    expect(panel.textContent).toContain("发出visitor-2");
    expect(panel.textContent).toContain("请查收\n报告.pdf");
    expect(panel.textContent).toContain("已经收到");
    expect(panel.textContent).not.toContain("bot-self");
    const buttons = panel.querySelectorAll<HTMLButtonElement>('button[aria-label^="复制 sender_id"]');
    expect(buttons).toHaveLength(1);
    await act(async () => buttons[0].click());
    expect(copyTextMock).toHaveBeenCalledWith("visitor-1");
    expect(toastMock).toHaveBeenCalledWith({ title: "已复制 sender_id" });
  });

  it("keeps older message fields readable and reports a failed clipboard write", async () => {
    messages = [
      { id: 1, direction: "in", sender_id: "old-sender", content: "旧消息" },
      { id: 2, direction: "out", peer_id: "old-peer", text: "旧回复" },
    ];
    copyTextMock.mockResolvedValue(false);
    const panel = await openRecentMessages();
    expect(panel.textContent).toContain("收到old-sender");
    expect(panel.textContent).toContain("发出old-peer");
    expect(panel.textContent).toContain("旧消息");
    expect(panel.textContent).toContain("旧回复");
    const copy = panel.querySelector<HTMLButtonElement>('button[aria-label="复制 sender_id old-sender"]');
    await act(async () => copy!.click());
    expect(copyTextMock).toHaveBeenCalledWith("old-sender");
    expect(toastMock).toHaveBeenCalledWith(
      expect.objectContaining({ variant: "destructive", title: "复制失败" }),
    );
    expect(toastMock).not.toHaveBeenCalledWith({ title: "已复制 sender_id" });
  });

  it("shows expiry reminder controls and menu/fallback settings without marketplace clutter", async () => {
    await renderPage();

    expect(container.textContent).toContain("到期提醒");
    expect(container.textContent).toContain("菜单与兜底设置");
    expect(container.textContent).toContain("AI 智能路由");
    expect(container.textContent).toContain("自动沉淀微调训练数据");
    expect(container.textContent).toContain("本账号技能");
    expect(container.textContent).not.toContain("应用市场");
  });

  it("guides an enabled but unconfigured AI bot to settings/ai", async () => {
    botAIEnabled = true;
    await renderPage();
    await vi.waitFor(() => {
      expect(container.textContent).toContain("AI 回复暂不可用：尚未配置模型服务的 API Key");
      expect(container.querySelector('a[href="/dashboard/settings/ai"]')).not.toBeNull();
      expect(container.textContent).toContain("轮询正常");
    });
  });

  it("deletes the current bot after confirmation", async () => {
    await renderPage();
    await clickDeleteButton();

    await vi.waitFor(() => {
      expect(confirmMock).toHaveBeenCalledTimes(1);
      expect(deleteBotMock).toHaveBeenCalledWith("bot-1");
      expect(navigateMock).toHaveBeenCalledWith("/dashboard/accounts");
      expect(toastMock).toHaveBeenCalled();
    });
  });

  it("does not delete when confirmation is cancelled", async () => {
    confirmMock.mockResolvedValue(false);

    await renderPage();
    await clickDeleteButton();

    await vi.waitFor(() => {
      expect(confirmMock).toHaveBeenCalledTimes(1);
    });
    expect(deleteBotMock).not.toHaveBeenCalled();
    expect(navigateMock).not.toHaveBeenCalled();
  });

  it("does not open duplicate confirmation dialogs while confirmation is pending", async () => {
    let resolveConfirm: ((value: boolean) => void) | undefined;
    confirmMock.mockImplementation(
      () =>
        new Promise<boolean>((resolve) => {
          resolveConfirm = resolve;
        }),
    );

    await renderPage();
    const deleteButton = getDeleteButton();

    await act(async () => {
      deleteButton.click();
      deleteButton.click();
    });

    await vi.waitFor(() => {
      expect(confirmMock).toHaveBeenCalledTimes(1);
      expect(deleteButton.disabled).toBe(true);
    });

    resolveConfirm?.(false);

    await vi.waitFor(() => {
      expect(deleteButton.disabled).toBe(false);
    });
    expect(deleteBotMock).not.toHaveBeenCalled();
  });

  it("shows an error toast when deletion fails", async () => {
    deleteBotMock.mockRejectedValue(new Error("delete failed"));

    await renderPage();
    await clickDeleteButton();

    await vi.waitFor(() => {
      expect(confirmMock).toHaveBeenCalledTimes(1);
      expect(deleteBotMock).toHaveBeenCalledWith("bot-1");
      expect(toastMock).toHaveBeenCalledWith(
        expect.objectContaining({
          variant: "destructive",
          title: "删除失败",
          description: "delete failed",
        }),
      );
    });
    expect(navigateMock).not.toHaveBeenCalled();
  });
});
