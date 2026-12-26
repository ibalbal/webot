// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, afterEach, expect, it, vi } from "vitest";
import { AIConfigCard } from "./ai-config-card";

let query: any;
let save: any;
let test: any;
const toast = vi.fn();
vi.mock("@/hooks/use-admin", () => ({
  useAIConfig: () => query,
  useSaveAIConfig: () => save,
  useTestAIConfig: () => test,
}));
vi.mock("@/hooks/use-toast", () => ({ useToast: () => ({ toast }) }));

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
  query = { data: {}, isLoading: false, isError: false, refetch: vi.fn() };
  save = { isPending: false, mutateAsync: vi.fn().mockResolvedValue({ ok: true }) };
  test = {
    isPending: false,
    mutateAsync: vi.fn().mockResolvedValue({
      ok: true,
      category: "success",
      message: "连接成功，测试未修改配置",
      elapsed_ms: 12,
    }),
  };
  toast.mockClear();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(() => {
  act(() => root.unmount());
  container.remove();
});

function button(label: string) {
  return [...container.querySelectorAll("button")].find(
    (element) => element.textContent === label,
  )!;
}
function setInput(id: string, value: string) {
  const input = container.querySelector<HTMLInputElement>(`#${id}`)!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

it("explains why an enabled bot cannot reply before a model key is configured", () => {
  act(() => root.render(<AIConfigCard />));
  expect(container.textContent).toContain("尚未配置模型服务的 API Key");
  expect(container.textContent).toContain("账号即使开启 AI 回复，也不会生成回复");
  expect(button("测试连接").disabled).toBe(true);
  expect(test.mutateAsync).not.toHaveBeenCalled();
});

it("tests the current form only after a click and never implicitly saves it", async () => {
  query.data = { api_key: "saved-masked-key", model: "model-a" };
  act(() => root.render(<AIConfigCard />));
  act(() => setInput("ai-model", "model-b"));
  expect(test.mutateAsync).not.toHaveBeenCalled();
  await act(async () => button("测试连接").click());
  expect(test.mutateAsync).toHaveBeenCalledTimes(1);
  expect(test.mutateAsync).toHaveBeenCalledWith(
    expect.objectContaining({ api_key: "saved-masked-key", model: "model-b" }),
  );
  expect(save.mutateAsync).not.toHaveBeenCalled();
  expect(container.textContent).toContain("连接成功，测试未修改配置");
});

it("shows classified provider failure without losing the user's settings", async () => {
  query.data = { api_key: "saved-masked-key", model: "model-a" };
  test.mutateAsync.mockResolvedValue({
    ok: false,
    category: "authentication",
    message: "密钥无效或没有调用权限",
    elapsed_ms: 3,
  });
  act(() => root.render(<AIConfigCard />));
  await act(async () => button("测试连接").click());
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(
    "密钥无效或没有调用权限",
  );
  expect(container.querySelector<HTMLInputElement>("#ai-api-key")?.value).toBe("saved-masked-key");
  expect(container.querySelector<HTMLInputElement>("#ai-api-key")?.type).toBe("password");
});

it("can test a saved key after its input is cleared to preserve it", async () => {
  query.data = { api_key: "saved-masked-key", model: "model-a" };
  act(() => root.render(<AIConfigCard />));
  act(() => setInput("ai-api-key", ""));
  expect(button("测试连接").disabled).toBe(false);
  await act(async () => button("测试连接").click());
  expect(test.mutateAsync).toHaveBeenCalledWith(expect.objectContaining({ api_key: "" }));
});

it("preserves input and exposes a failed save inline", async () => {
  query.data = { api_key: "saved-masked-key", model: "model-a" };
  save.mutateAsync.mockRejectedValue(new Error("配置保存失败，原配置未更改"));
  act(() => root.render(<AIConfigCard />));
  act(() => setInput("ai-model", "model-b"));
  await act(async () => button("保存").click());
  expect(container.querySelector<HTMLInputElement>("#ai-model")?.value).toBe("model-b");
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("配置保存失败");
});

it("prevents overlapping save and test actions while a request is pending", () => {
  query.data = { api_key: "saved-masked-key" };
  test.isPending = true;
  act(() => root.render(<AIConfigCard />));
  expect(button("正在测试…").disabled).toBe(true);
  expect(button("保存").disabled).toBe(true);
  expect(container.querySelector<HTMLFieldSetElement>("fieldset")?.disabled).toBe(true);
});

it("offers a retry rather than editing an unloaded configuration", () => {
  query.isError = true;
  act(() => root.render(<AIConfigCard />));
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("暂时无法读取 AI 配置");
  act(() => button("重新加载").click());
  expect(query.refetch).toHaveBeenCalledOnce();
  expect(button("保存").disabled).toBe(true);
});
