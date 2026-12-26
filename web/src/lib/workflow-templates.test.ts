import { expect, it } from "vitest";
import { blankWorkflow, workflowTemplates } from "./workflow-templates";

it("uses independent drafts and requires a message trigger choice before publication", () => {
  const left = blankWorkflow();
  const right = blankWorkflow();
  left.nodes[0].keyword = "私有关键词";
  left.edges.length = 0;
  expect(right.nodes[0]).toMatchObject({ type: "message", match: "prefix", keyword: "" });
  expect(right.edges).toEqual([{ from: right.nodes[0].id, port: "next", to: right.nodes[1].id }]);
  expect(right.nodes[1]).toMatchObject({ type: "reply", template: "" });
});

it("offers a unique template for each supported scenario", () => {
  expect(workflowTemplates.map((t) => t.id)).toEqual(
    expect.arrayContaining(["order", "handoff", "triage", "briefing", "alert", "tracking"]),
  );
  expect(new Set(workflowTemplates.map((t) => t.id)).size).toBe(workflowTemplates.length);
});

it.each(workflowTemplates)(
  "includes a connected, credential-free graph with usable samples for $title",
  ({ graph, sample }) => {
    const { nodes, edges } = graph;
    const triggers = nodes.filter((n) => ["message", "schedule", "webhook"].includes(n.type));
    expect(triggers).toHaveLength(1);
    const trigger = triggers[0];
    if (trigger.type === "message") expect(sample.text).toContain(trigger.keyword);
    if (trigger.type === "webhook")
      expect(JSON.parse(sample.payload_json!)).toHaveProperty("level", "critical");
    const byID = new Map(nodes.map((n) => [n.id, n]));
    expect(byID.size).toBe(nodes.length);
    const seen = new Set<string>();
    function visit(id: string, path: string[]) {
      expect(path).not.toContain(id);
      expect(byID.has(id)).toBe(true);
      seen.add(id);
      const children = edges.filter((e) => e.from === id);
      expect(new Set(children.map((e) => e.port)).size).toBe(children.length);
      for (const e of children) visit(e.to, [...path, id]);
    }
    visit(trigger.id, []);
    expect(seen.size).toBe(nodes.length);
    const mocks = JSON.parse(sample.response_json);
    for (const n of nodes) {
      expect(n).not.toHaveProperty("secret");
      if (n.type === "http") expect(n.url).toBe("");
      if (["http", "skill", "ai"].includes(n.type)) expect(mocks[n.id]).toBeTypeOf("object");
      if (n.type === "condition")
        expect(
          edges
            .filter((e) => e.from === n.id)
            .map((e) => e.port)
            .sort(),
        ).toEqual(["no", "yes"]);
      for (const other of nodes) {
        if (n.id !== other.id)
          expect(Math.abs(n.x - other.x) >= 298 || Math.abs(n.y - other.y) >= 148).toBe(true);
      }
    }
  },
);

it("passes the first HTTP result into the second request and exposes a safe fallback", () => {
  const { graph, sample } = workflowTemplates.find((t) => t.id === "tracking")!;
  const carrier = graph.nodes.find((n) => n.id === "carrier")!;
  expect(carrier.template).toBe("{{nodes.order.tracking}}");
  expect(JSON.parse(sample.response_json).order.tracking).toBe("SF123456");
  const fallback = graph.edges.find((e) => e.from === carrier.id && e.port === "error");
  const template = graph.nodes.find((n) => n.id === fallback?.to)?.template;
  expect(template).toContain("{{nodes.order.tracking}}");
  expect(template).not.toContain("nodes.carrier");
});
