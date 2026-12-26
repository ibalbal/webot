import dagre from "@dagrejs/dagre";
import type { NodeType, Port, WorkflowGraph, WorkflowNode } from "@/lib/workflow";

export const nodeSize = { width: 208, height: 88 };
export const triggers: NodeType[] = ["message", "schedule", "webhook"];
export const isTrigger = (type: NodeType) => triggers.includes(type);
export const portLabel: Record<Port, string> = {
  next: "下一步",
  yes: "成立",
  no: "不成立",
  error: "异常",
};

export function ports(type: NodeType): Port[] {
  if (type === "end") return [];
  if (type === "condition") return ["yes", "no"];
  if (["http", "ai", "skill"].includes(type)) return ["next", "error"];
  return ["next"];
}

export function optionalPort(type: NodeType, port: Port) {
  return port === "error" || type === "owner" || type === "reply";
}

export function predecessors(graph: WorkflowGraph, id: string) {
  const visited = new Set<string>();
  const queue = [id];
  while (queue.length) {
    const current = queue.pop()!;
    for (const edge of graph.edges) {
      if (edge.to === current && !visited.has(edge.from)) {
        visited.add(edge.from);
        queue.push(edge.from);
      }
    }
  }
  return visited;
}

export function canConnect(graph: WorkflowGraph, from: string, port: Port, to: string) {
  const source = graph.nodes.find((node) => node.id === from);
  const target = graph.nodes.find((node) => node.id === to);
  return (
    !!source &&
    !!target &&
    source !== target &&
    !isTrigger(target.type) &&
    ports(source.type).includes(port) &&
    !predecessors(graph, from).has(to)
  );
}

// A port chooses exactly one path. Both the draggable handles and the inspector
// use this operation so replacing a wire never leaves a hidden second target.
export function wire(graph: WorkflowGraph, from: string, port: Port, to: string): WorkflowGraph {
  if (to && !canConnect(graph, from, port, to)) return graph;
  const edges = graph.edges.filter((e) => e.from !== from || e.port !== port);
  if (to) edges.push({ from, port, to });
  return { ...graph, edges };
}

export function withoutNode(graph: WorkflowGraph, id: string): WorkflowGraph {
  if (graph.nodes.some((node) => node.id === id && isTrigger(node.type))) return graph;
  return {
    ...graph,
    nodes: graph.nodes.filter((node) => node.id !== id),
    edges: graph.edges.filter((e) => e.from !== id && e.to !== id),
  };
}

export function arrange(graph: WorkflowGraph): WorkflowGraph {
  const layout = new dagre.graphlib.Graph();
  layout.setGraph({ rankdir: "LR", ranksep: 88, nodesep: 50, marginx: 32, marginy: 32 });
  layout.setDefaultEdgeLabel(() => ({}));
  for (const node of graph.nodes) layout.setNode(node.id, { ...nodeSize });
  for (const edge of graph.edges) layout.setEdge(edge.from, edge.to);
  dagre.layout(layout);
  return {
    ...graph,
    nodes: graph.nodes.map((node) => {
      const { x, y } = layout.node(node.id);
      return {
        ...node,
        x: Math.round(x - nodeSize.width / 2),
        y: Math.round(y - nodeSize.height / 2),
      };
    }),
  };
}

// A click appends to a free branch or inserts in a linear path. A canvas drop
// supplies a position and never changes existing connections.
export function appendNode(
  graph: WorkflowGraph,
  node: WorkflowNode,
  selected?: string,
  port?: Port,
): WorkflowGraph {
  if (graph.nodes.length >= 32 || graph.nodes.some((n) => n.id === node.id)) return graph;
  const source = graph.nodes.find((n) => n.id === selected);
  const candidates = source ? [source] : [...graph.nodes].reverse();
  let result = { ...graph, nodes: [...graph.nodes, node] };
  for (const current of candidates) {
    const available = ports(current.type).filter((p) => p !== "error");
    const next =
      port ??
      available.find((p) => !graph.edges.some((e) => e.from === current.id && e.port === p)) ??
      (source && available.length === 1 && node.type !== "end" ? available[0] : undefined);
    if (!next || !canConnect(result, current.id, next, node.id)) continue;
    const previous = graph.edges.find((e) => e.from === current.id && e.port === next)?.to;
    if (previous && node.type === "end") continue;
    result = wire(result, current.id, next, node.id);
    if (previous)
      result = wire(result, node.id, node.type === "condition" ? "yes" : "next", previous);
    break;
  }
  return arrange(result);
}

// Only offer outputs that are present on every incoming route. A failed call
// contributes its earlier context but does not produce its own response.
export function availableOutputs(graph: WorkflowGraph, target: string) {
  const available = new Map<string, Set<string>>();
  const incoming = new Map(graph.nodes.map((node) => [node.id, 0]));
  for (const edge of graph.edges) incoming.set(edge.to, (incoming.get(edge.to) ?? 0) + 1);
  const queue = graph.nodes.filter((node) => isTrigger(node.type)).map((node) => node.id);
  for (const id of queue) {
    if (id === target) break;
    for (const edge of graph.edges) {
      if (edge.from !== id) continue;
      const output = new Set(available.get(id));
      if (edge.port === "next") output.add(id);
      const previous = available.get(edge.to);
      if (previous) {
        for (const key of output) if (!previous.has(key)) output.delete(key);
      }
      available.set(edge.to, output);
      const remaining = (incoming.get(edge.to) ?? 0) - 1;
      incoming.set(edge.to, remaining);
      if (!remaining) queue.push(edge.to);
    }
  }
  return available.get(target) ?? new Set<string>();
}
