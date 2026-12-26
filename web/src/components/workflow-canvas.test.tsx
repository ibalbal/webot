// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { WorkflowGraph, WorkflowNode } from "@/lib/workflow";
import {
  appendNode,
  availableOutputs,
  canConnect,
  wire,
  withoutNode,
} from "./workflow-canvas-graph";
import { WorkflowCanvas } from "./workflow-canvas";

function node(id: string, type: WorkflowNode["type"]): WorkflowNode {
  return { id, label: id, type, x: 0, y: 0 };
}
function base(): WorkflowGraph {
  return {
    name: "订单",
    priority: 100,
    nodes: [node("in", "message"), node("api", "http"), node("out", "reply")],
    edges: [
      { from: "in", port: "next", to: "api" },
      { from: "api", port: "next", to: "out" },
    ],
  };
}

describe("workflow graph editing", () => {
  it("inserts a branch, preserves its existing target, lays it out and removes incident wires", () => {
    const graph = base();
    const branched = appendNode(graph, node("isReady", "condition"), "api", "next");
    expect(branched.edges).toContainEqual({ from: "isReady", port: "yes", to: "out" });
    expect(branched.edges).not.toContainEqual({ from: "api", port: "next", to: "out" });
    const expanded = appendNode(branched, node("other", "end"), "isReady", "no");
    expect(expanded.edges).toContainEqual({ from: "isReady", port: "no", to: "other" });
    const pos = new Map(expanded.nodes.map((n) => [n.id, n]));
    expect(pos.get("api")!.x).toBeGreaterThan(pos.get("in")!.x);
    expect(pos.get("out")!.y).not.toBe(pos.get("other")!.y);
    expect(withoutNode(expanded, "isReady").edges).toEqual([graph.edges[0]]);
    expect(withoutNode(expanded, "in")).toBe(expanded);
    expect(graph.nodes).toHaveLength(3);
  });
  it("replaces a single port and rejects loops and invalid sources", () => {
    const graph = base();
    expect(canConnect(graph, "out", "next", "api")).toBe(false);
    expect(canConnect(graph, "out", "next", "in")).toBe(false);
    expect(canConnect(graph, "out", "no", "api")).toBe(false);
    expect(wire(graph, "api", "next", "api")).toBe(graph);
    const rerouted = wire(graph, "in", "next", "out");
    expect(rerouted.edges.filter((e) => e.from === "in")).toEqual([
      { from: "in", port: "next", to: "out" },
    ]);
    expect(wire(rerouted, "in", "next", "").edges).toHaveLength(1);
  });
  it("only offers HTTP outputs after success, including when paths converge", () => {
    const graph = base();
    expect(availableOutputs(graph, "out").has("api")).toBe(true);
    const alt = appendNode(graph, node("fallback", "set"), "api", "error");
    expect(availableOutputs(alt, "fallback").has("api")).toBe(false);
    const merged = wire(alt, "fallback", "next", "out");
    const names = availableOutputs(merged, "out");
    expect(names.has("api")).toBe(false);
    expect(names.has("fallback")).toBe(false);
  });
});

afterEach(() => vi.unstubAllGlobals());
it("edits nodes and branches through native controls without dragging", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  let current = base();
  function Demo() {
    const [graph, setGraph] = useState(current);
    return (
      <WorkflowCanvas
        botId="bot"
        graph={graph}
        onChange={(value) => {
          current = value;
          setGraph(value);
        }}
      />
    );
  }
  function select(label: string, value: string) {
    const el =
      host.querySelector<HTMLSelectElement>('select[aria-label="' + label + '"]') ??
      [...host.querySelectorAll("label")]
        .find((l) => l.firstChild?.textContent === label)
        ?.querySelector("select");
    expect(el).toBeTruthy();
    act(() => {
      el!.value = value;
      el!.dispatchEvent(new Event("change", { bubbles: true }));
    });
  }
  try {
    await act(async () => root.render(<Demo />));
    select("定位并编辑节点", "api");
    select("成功", "+condition");
    const condition = current.nodes.find((n) => n.type === "condition")!;
    expect(current.edges).toContainEqual({ from: condition.id, port: "yes", to: "out" });
    select("不成立", "+owner");
    const owner = current.nodes.find((n) => n.type === "owner")!;
    expect(current.edges).toContainEqual({ from: condition.id, port: "no", to: owner.id });
    select("插入变量", "nodes.api.data.state");
    expect(current.nodes.find((n) => n.id === owner.id)?.template).toBe("{{nodes.api.data.state}}");
    select("定位并编辑节点", "in");
    select("触发方式", "schedule");
    expect(current.nodes[0]).toMatchObject({ type: "schedule", at: "09:00" });
    expect(current.nodes[0]).not.toHaveProperty("match");
    const button = [...host.querySelectorAll("button")].find((el) => el.textContent === "回复访客");
    expect(button?.disabled).toBe(true);
  } finally {
    act(() => root.unmount());
    host.remove();
  }
});
