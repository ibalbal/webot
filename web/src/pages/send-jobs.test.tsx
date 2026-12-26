// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, afterEach, expect, it, vi } from "vitest";
import { SendJobsPage } from "./send-jobs";

let queryState: any;
vi.mock("react-router-dom", () => ({
  useParams: () => ({ id: "bot-1" }),
  Link: ({ to, children, ...props }: any) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}));
vi.mock("@/hooks/use-bots", () => ({
  useBot: () => ({ data: { id: "bot-1", name: "My Bot" }, isLoading: false }),
}));
vi.mock("@tanstack/react-query", () => ({ useQuery: () => queryState }));

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  queryState = {
    data: { items: [], next_cursor: "" },
    isLoading: false,
    isFetching: false,
    isError: false,
    refetch: vi.fn(),
  };
});
afterEach(() => {
  act(() => root.unmount());
  container.remove();
});

it("explains why ordinary historical messages are absent from an empty task list", () => {
  act(() => root.render(<SendJobsPage />));
  expect(container.textContent).toContain("还没有发送任务");
  expect(container.textContent).toContain("带幂等键");
});

it("keeps an unknown result explicit and provides no blind resend action", () => {
  queryState.data.items = [
    {
      id: "sj_unknown",
      status: "unknown",
      attempts: 1,
      http_status: 502,
      result: { error: "upstream timeout" },
      created_at: 1700000000,
      updated_at: 1700000000,
    },
  ];
  act(() => root.render(<SendJobsPage />));
  expect(container.textContent).toContain("结果未知");
  const details = [...container.querySelectorAll("button")].find((button) =>
    button.textContent?.includes("查看结果"),
  );
  act(() => details?.click());
  expect(container.textContent).toContain("请先核对微信记录");
  expect(container.textContent).toContain("系统不会自动重发");
  expect(
    [...container.querySelectorAll("button")].some((button) =>
      /重发|重试/.test(button.textContent || ""),
    ),
  ).toBe(false);
});

it("renders a recoverable query error rather than an empty success state", () => {
  queryState.isError = true;
  queryState.error = new Error("temporarily unavailable");
  act(() => root.render(<SendJobsPage />));
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("暂时无法加载发送任务");
  const retry = [...container.querySelectorAll("button")].find(
    (button) => button.textContent === "重新加载",
  );
  act(() => retry?.click());
  expect(queryState.refetch).toHaveBeenCalledOnce();
});
