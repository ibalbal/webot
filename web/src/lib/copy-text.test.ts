// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { copyText } from "./copy-text";

const clipboardDescriptor = Object.getOwnPropertyDescriptor(navigator, "clipboard");
const execDescriptor = Object.getOwnPropertyDescriptor(document, "execCommand");
afterEach(() => {
  if (clipboardDescriptor) Object.defineProperty(navigator, "clipboard", clipboardDescriptor);
  else Reflect.deleteProperty(navigator, "clipboard");
  if (execDescriptor) Object.defineProperty(document, "execCommand", execDescriptor);
  else Reflect.deleteProperty(document, "execCommand");
  document.body.replaceChildren();
});

it("prefers the Clipboard API when available", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  const fallback = vi.fn();
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  Object.defineProperty(document, "execCommand", { configurable: true, value: fallback });
  expect(await copyText("connection command")).toBe(true);
  expect(writeText).toHaveBeenCalledWith("connection command");
  expect(fallback).not.toHaveBeenCalled();
});

it("copies on HTTP without the Clipboard API and restores focus after cleanup", async () => {
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
  const trigger = document.createElement("button");
  document.body.appendChild(trigger);
  trigger.focus();
  const fallback = vi.fn(() => {
    const textarea = document.querySelector("textarea")!;
    expect(textarea.value).toBe("webot-agent connect --token 'wb1.example'");
    expect(textarea.selectionStart).toBe(0);
    expect(textarea.selectionEnd).toBe(textarea.value.length);
    return true;
  });
  Object.defineProperty(document, "execCommand", { configurable: true, value: fallback });
  expect(await copyText("webot-agent connect --token 'wb1.example'")).toBe(true);
  expect(fallback).toHaveBeenCalledWith("copy");
  expect(document.querySelector("textarea")).toBeNull();
  expect(document.activeElement).toBe(trigger);
});

it("cleans up and reports failure when both copy methods fail", async () => {
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: vi.fn().mockRejectedValue(new Error("denied")) },
  });
  Object.defineProperty(document, "execCommand", {
    configurable: true,
    value: vi.fn(() => {
      throw new Error("denied");
    }),
  });
  expect(await copyText("connection command")).toBe(false);
  expect(document.querySelector("textarea")).toBeNull();
});
