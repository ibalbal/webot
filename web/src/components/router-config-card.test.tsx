// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { RouterConfigCard } from "./router-config-card";

let query: any;
let save: any;
let test: any;
let del: any;
const toast = vi.fn();
const confirmMock = vi.fn();

vi.mock("@/hooks/use-admin", () => ({
  useRouterConfig: () => query,
  useSaveRouterConfig: () => save,
  useTestRouterConfig: () => test,
  useDeleteRouterConfig: () => del,
}));
vi.mock("@/hooks/use-toast", () => ({ useToast: () => ({ toast }) }));
vi.mock("@/components/ui/confirm-dialog", () => ({
  useConfirm: () => ({
    confirm: (...args: any[]) => confirmMock(...args),
    ConfirmDialog: null,
  }),
}));

let root: Root;
let container: HTMLDivElement;

beforeEach(() => {
  (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
  query = {
    data: {
      enabled: false,
      configured: false,
      base_url: "",
      api_key: "",
      has_api_key: false,
      model: "",
      timeout_ms: 5000,
      system_prompt: "",
    },
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
  };
  save = { isPending: false, mutateAsync: vi.fn().mockResolvedValue({ ok: true }) };
  test = {
    isPending: false,
    mutateAsync: vi.fn().mockResolvedValue({
      ok: true,
      category: "success",
      message: "路由模型连接成功",
      elapsed_ms: 48,
    }),
  };
  del = { isPending: false, mutateAsync: vi.fn().mockResolvedValue({ ok: true }) };
  toast.mockClear();
  confirmMock.mockReset();
  confirmMock.mockResolvedValue(true);
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(() => {
  act(() => root.unmount());
  container.remove();
});

function button(label: string) {
  return [...container.querySelectorAll("button")].find((el) => el.textContent?.trim() === label)!;
}

function setInput(id: string, value: string) {
  const input = container.querySelector<HTMLInputElement>(`#${id}`)!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

it("applies local Ollama quick-fill preset and allows testing without API key", async () => {
  act(() => root.render(<RouterConfigCard />));
  expect(button("测试连接").disabled).toBe(true);

  act(() => button("本地 Ollama").click());

  expect(container.querySelector<HTMLInputElement>("#router-base-url")?.value).toBe(
    "http://127.0.0.1:11434/v1",
  );
  expect(container.querySelector<HTMLInputElement>("#router-model")?.value).toBe("qwen2.5:7b");
  expect(button("测试连接").disabled).toBe(false);

  await act(async () => button("测试连接").click());
  expect(test.mutateAsync).toHaveBeenCalledWith(
    expect.objectContaining({
      base_url: "http://127.0.0.1:11434/v1",
      model: "qwen2.5:7b",
      api_key: "",
      timeout_ms: 5000,
    }),
  );
  expect(save.mutateAsync).not.toHaveBeenCalled();
  expect(container.textContent).toContain("路由模型连接成功");
  expect(container.textContent).toContain("48 ms");
});

it("saves router config with toggle, model, timeout, and prompt", async () => {
  act(() => root.render(<RouterConfigCard />));

  const toggle = container.querySelector<HTMLButtonElement>("#router-enabled")!;
  act(() => toggle.click());
  act(() => button("通义千问 DashScope").click());
  act(() => setInput("router-api-key", "sk-test-123"));
  act(() => setInput("router-timeout-ms", "4000"));

  await act(async () => button("保存配置").click());

  expect(save.mutateAsync).toHaveBeenCalledWith({
    enabled: true,
    base_url: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    api_key: "sk-test-123",
    model: "qwen-turbo",
    timeout_ms: 4000,
    system_prompt: "",
  });
  expect(toast).toHaveBeenCalledWith(expect.objectContaining({ title: "AI 意图路由配置已保存" }));
});

it("displays classified error category on test failure and keeps masked key", async () => {
  query.data = {
    enabled: true,
    configured: true,
    base_url: "https://api.deepseek.com/v1",
    api_key: "sk-****89",
    has_api_key: true,
    model: "deepseek-chat",
    timeout_ms: 5000,
    system_prompt: "",
  };
  test.mutateAsync.mockResolvedValue({
    ok: false,
    category: "authentication",
    message: "API Key 无效",
    elapsed_ms: 19,
  });

  act(() => root.render(<RouterConfigCard />));
  await act(async () => button("测试连接").click());

  const alert = container.querySelector('[role="alert"]');
  expect(alert?.textContent).toContain("鉴权失败");
  expect(alert?.textContent).toContain("API Key 无效");
  expect(alert?.textContent).toContain("19 ms");
  expect(container.querySelector<HTMLInputElement>("#router-api-key")?.type).toBe("password");
  expect(container.querySelector<HTMLInputElement>("#router-api-key")?.value).toBe("sk-****89");
});

it("clears router config after confirmation", async () => {
  query.data = {
    enabled: true,
    configured: true,
    base_url: "http://127.0.0.1:11434/v1",
    api_key: "",
    has_api_key: false,
    model: "qwen2.5:7b",
    timeout_ms: 5000,
    system_prompt: "",
  };

  act(() => root.render(<RouterConfigCard />));
  await act(async () => button("清除配置").click());

  expect(confirmMock).toHaveBeenCalledTimes(1);
  expect(del.mutateAsync).toHaveBeenCalledTimes(1);
  expect(toast).toHaveBeenCalledWith(expect.objectContaining({ title: "AI 意图路由配置已清除" }));
});

it("offers retry when loading fails and disables controls when busy", () => {
  query.isError = true;
  act(() => root.render(<RouterConfigCard />));
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("暂时无法读取意图路由配置");
  act(() => button("重新加载").click());
  expect(query.refetch).toHaveBeenCalledTimes(1);
  expect(button("保存配置").disabled).toBe(true);

  query.isError = false;
  test.isPending = true;
  act(() => root.render(<RouterConfigCard />));
  expect(container.querySelector<HTMLFieldSetElement>("fieldset")?.disabled).toBe(true);
  expect(button("正在测试…").disabled).toBe(true);
});
