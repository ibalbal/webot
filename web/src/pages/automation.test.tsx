// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { rulesApi, type Rule } from "@/lib/rules";
import { AutomationPage } from "./automation";
import { automationApi, type Schedule, type Webhook } from "@/lib/automation";

vi.mock("@/hooks/use-bots", () => ({
  useBots: () => ({
    data: [
      { id: "a", display_name: "我的微信", status: "connected" },
      { id: "b", display_name: "备用微信" },
    ],
  }),
}));

function click(label: string) {
  const button = [...document.querySelectorAll("button")].find(
    (b) => b.textContent?.trim() === label,
  );
  expect(button).toBeDefined();
  return act(async () => button!.click());
}

function setValue(selector: string, value: string) {
  const el = document.querySelector<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>(
    selector,
  )!;
  act(() => {
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
    el.dispatchEvent(
      new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }),
    );
  });
}

describe("AutomationPage", () => {
  let container: HTMLDivElement;
  let root: Root;
  let client: QueryClient;
  beforeEach(() => {
    (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => {
    act(() => root.unmount());
    client.clear();
    container.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
  async function render(tab: string) {
    await act(async () =>
      root.render(
        <MemoryRouter initialEntries={["/dashboard/automation?bot=b&tab=" + tab]}>
          <QueryClientProvider client={client}>
            <AutomationPage />
          </QueryClientProvider>
        </MemoryRouter>,
      ),
    );
  }

  it("uses the selected bot and submits only scheduling fields", async () => {
    vi.spyOn(automationApi, "schedules").mockResolvedValue([]);
    const save = vi.spyOn(automationApi, "saveSchedule").mockResolvedValue({} as Schedule);
    await render("schedules");
    await click("新建定时任务");
    setValue("input[placeholder='例如，周报提醒']", "每周通知");
    setValue("textarea", "整理周报");
    setValue("form select:has(option[value=once])", "weekly");
    setValue("form select:has(option[value='6'])", "5");
    await click("保存任务");
    expect(save).toHaveBeenCalledWith(
      "b",
      {
        name: "每周通知",
        content: "整理周报",
        to: "",
        enabled: true,
        date: "",
        time: "09:00",
        weekday: 5,
        frequency: "weekly",
        timezone: "Asia/Kuala_Lumpur",
      },
      undefined,
    );
    expect(document.querySelector("[role=dialog]")).toBeNull();
  });

  it("only displays the webhook secret at creation and never stores it in query data", async () => {
    vi.spyOn(automationApi, "webhooks").mockResolvedValue([]);
    const create = vi
      .spyOn(automationApi, "createWebhook")
      .mockResolvedValue({ secret: "test-private" } as Webhook & { secret: string });
    await render("webhooks");
    await click("新建订阅");
    setValue("input[type=url]", "https://example.com/incoming");
    const options = document.querySelectorAll<HTMLInputElement>("input[type=checkbox]");
    expect(options).toHaveLength(6);
    act(() => options[1].click());
    await click("创建并启用");
    expect(create).toHaveBeenCalledWith("b", "https://example.com/incoming", [
      "message.received",
      "customer.created",
    ]);
    expect(document.body.textContent).toContain("test-private");
    expect(JSON.stringify(client.getQueriesData({}))).not.toContain("test-private");
    await click("我已保存密钥");
    await click("新建订阅");
    expect(document.body.textContent).not.toContain("test-private");
    expect(document.querySelector<HTMLInputElement>("input[type=url]")!.value).toBe("");
  });
  it("simulates the order example without submitting credentials or saving the rule", async () => {
    vi.spyOn(rulesApi, "list").mockResolvedValue([]);
    const save = vi.spyOn(rulesApi, "save").mockResolvedValue({} as Rule);
    const send = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        matched: true,
        target: "reply",
        branch: "then",
        content: "A1038 已发货",
      }),
    });
    vi.stubGlobal("fetch", send);
    await render("rules");
    await click("新建规则");
    await click("订单查询");
    setValue("input[type=url]", "https://example.com/orders");
    setValue("input[type=password]", "private-token");
    await click("模拟测试");
    await click("运行模拟");
    expect(send).toHaveBeenCalledTimes(1);
    const [url, options] = send.mock.calls[0];
    expect(url).toBe("/api/bots/b/rules/preview");
    expect(options.body).not.toContain("private-token");
    const { rule, sample } = JSON.parse(options.body);
    expect(rule).toMatchObject({
      keyword: "查订单",
      operator: "eq",
      field: "data.state",
      value: "shipped",
    });
    expect(rule).not.toHaveProperty("enabled");
    expect(sample).toMatchObject({
      text: "查订单 A1038",
      response: { data: { state: "shipped" } },
    });
    expect(document.body.textContent).toContain("A1038 已发货");
    setValue("textarea", '{"data":{"state":"shipped","tracking":99999999999999999999}}');
    await click("运行模拟");
    expect(send.mock.calls[1][1].body).toContain('"tracking":99999999999999999999');
    setValue("textarea", '{},"extra":{}');
    await click("运行模拟");
    expect(send).toHaveBeenCalledTimes(2);
    expect(document.querySelector("[role=alert]")?.textContent).toContain("有效的 JSON 对象");
    expect(save).not.toHaveBeenCalled();
    await click("返回编辑");
    await click("保存规则");
    expect(save).toHaveBeenCalledWith(
      "b",
      { ...rule, enabled: true, secret: "private-token" },
      undefined,
    );
    expect(JSON.stringify(client.getQueriesData({}))).not.toContain("private-token");
  });

  it("requires a credential decision when changing a saved rule endpoint", async () => {
    const rule: Rule = {
      id: "r1",
      bot_id: "b",
      revision: 3,
      has_secret: true,
      created_at: 1,
      updated_at: 1,
      name: "测试",
      enabled: true,
      priority: 20,
      match: "exact",
      keyword: "test",
      url: "https://example.com/test",
      operator: "success",
      field: "",
      value: "",
      then: { target: "reply", template: "ok" },
      else: { target: "none", template: "" },
      on_error: { target: "none", template: "" },
    };
    client.setQueryData(["automation", "b", "rules"], [rule]);
    vi.spyOn(rulesApi, "list").mockResolvedValue([rule]);
    const save = vi.spyOn(rulesApi, "save").mockResolvedValue(rule);
    await render("rules");
    await click("编辑");
    expect(document.querySelector<HTMLInputElement>("input[type=password]")!.value).toBe("");
    setValue("input[type=url]", "https://example.com/new");
    await click("保存规则");
    expect(save).not.toHaveBeenCalled();
    expect(document.querySelector("[role=alert]")?.textContent).toContain("原令牌");
    const clear = [...document.querySelectorAll("form label")].find(
      (label) => label.textContent?.trim() === "保存时清除原令牌",
    );
    act(() => clear!.querySelector("input")!.click());
    await click("保存规则");
    expect(save).toHaveBeenCalledWith(
      "b",
      expect.objectContaining({ revision: 3, clear_secret: true, url: "https://example.com/new" }),
      "r1",
    );
    expect(save.mock.calls[0][1]).not.toHaveProperty("secret");
    expect(save.mock.calls[0][1]).not.toHaveProperty("has_secret");
  });
});
