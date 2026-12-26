import type {
  NodeType,
  Port,
  WorkflowEdge,
  WorkflowGraph,
  WorkflowNode,
  WorkflowSample,
} from "./workflow";

export interface WorkflowTemplate {
  id: string;
  title: string;
  description: string;
  graph: WorkflowGraph;
  sample: WorkflowSample;
}

function node(
  id: string,
  type: NodeType,
  label: string,
  col: number,
  row: number,
  config: Partial<WorkflowNode> = {},
): WorkflowNode {
  return { id, type, label, x: 32 + col * 304, y: 32 + row * 156, ...config };
}

function link(from: string, to: string, port: Port = "next"): WorkflowEdge {
  return { from, to, port };
}

function sample(
  text: string,
  responses: Record<string, unknown> = {},
  payload?: Record<string, unknown>,
): WorkflowSample {
  return {
    text,
    ...(text && { sender_id: "visitor-01" }),
    response_json: JSON.stringify(responses, null, 2),
    ...(payload && { payload_json: JSON.stringify(payload, null, 2) }),
  };
}

export function blankWorkflow(): WorkflowGraph {
  return {
    name: "新工作流",
    priority: 100,
    nodes: [
      node("start", "message", "收到私聊", 0, 0, { match: "prefix", keyword: "" }),
      node("reply", "reply", "回复访客", 1, 0, { template: "" }),
    ],
    edges: [link("start", "reply")],
  };
}

// Templates carry synthetic inputs only. The user must supply a real HTTP
// endpoint before publishing, even after a successful offline simulation.
export const workflowTemplates: WorkflowTemplate[] = [
  {
    id: "order",
    title: "订单查询",
    description: "按发货状态回复运单号或等待提示，查询异常时通知号主。",
    graph: {
      name: "订单查询",
      priority: 100,
      nodes: [
        node("start", "message", "收到查订单指令", 0, 1, { match: "prefix", keyword: "查订单" }),
        node("lookup", "http", "查询订单", 1, 1, { url: "", template: "{{query}}" }),
        node("shipped", "condition", "是否已发货", 2, 0.5, {
          field: "nodes.lookup.data.state",
          operator: "eq",
          value: "shipped",
        }),
        node("tracking", "reply", "回复运单号", 3, 0, {
          template: "订单 {{query}} 已发货，运单号为 {{nodes.lookup.data.tracking}}。",
        }),
        node("pending", "reply", "回复等待提示", 3, 1, {
          template: "订单 {{query}} 暂未发货，请稍后再查。",
        }),
        node("alert", "owner", "通知查询异常", 2, 2, {
          template: "访客 {{sender_id}} 查询订单 {{query}} 时接口异常，请跟进。",
        }),
      ],
      edges: [
        link("start", "lookup"),
        link("lookup", "shipped"),
        link("lookup", "alert", "error"),
        link("shipped", "tracking", "yes"),
        link("shipped", "pending", "no"),
      ],
    },
    sample: sample("查订单 A1038", {
      lookup: { data: { state: "shipped", tracking: "SF123456" } },
    }),
  },
  {
    id: "handoff",
    title: "转人工提醒",
    description: "先给访客回复等待提示，再把咨询内容和访客 ID 发给号主。",
    graph: {
      name: "转人工提醒",
      priority: 50,
      nodes: [
        node("start", "message", "访客请求转人工", 0, 0, { match: "contains", keyword: "转人工" }),
        node("ack", "reply", "回复等待提示", 1, 0, { template: "已收到你的转人工请求，请稍候。" }),
        node("notify", "owner", "通知号主跟进", 2, 0, {
          template: "访客 {{sender_id}} 请求人工协助。原消息为「{{text}}」",
        }),
      ],
      edges: [link("start", "ack"), link("ack", "notify")],
    },
    sample: sample("请转人工"),
  },
  {
    id: "triage",
    title: "AI 意图分流",
    description: "识别售后咨询并转交号主，其他咨询收到自助查询指引。",
    graph: {
      name: "AI 意图分流",
      priority: 150,
      nodes: [
        node("start", "message", "收到咨询", 0, 1, { match: "prefix", keyword: "咨询" }),
        node("classify", "ai", "判断咨询意图", 1, 1, {
          template:
            "将下面的访客问题分为售后或其他。退货、换货和退款归入售后。只输出「售后」或「其他」两个字，不含标点。访客问题为「{{query}}」",
        }),
        node("support", "condition", "需要售后处理", 2, 0.5, {
          field: "nodes.classify.value",
          operator: "eq",
          value: "售后",
        }),
        node("ack", "reply", "确认售后请求", 3, 0, {
          template: "已收到你的售后问题，请保留订单号，方便后续核对。",
        }),
        node("notify", "owner", "转交售后问题", 4, 0, {
          template: "访客 {{sender_id}} 需要售后协助。问题为「{{query}}」",
        }),
        node("self", "reply", "发送自助指引", 3, 1, {
          template: "查询发货进度可发送「查订单 订单号」，其他问题可发送「转人工」。",
        }),
        node("fallback", "owner", "转交未分类问题", 2, 2, {
          template: "暂时无法自动分类，请跟进访客 {{sender_id}} 的咨询「{{query}}」。",
        }),
      ],
      edges: [
        link("start", "classify"),
        link("classify", "support"),
        link("classify", "fallback", "error"),
        link("support", "ack", "yes"),
        link("ack", "notify"),
        link("support", "self", "no"),
      ],
    },
    sample: sample("咨询 我买错了尺寸，可以换货吗？", { classify: { value: "售后" } }),
  },
  {
    id: "briefing",
    title: "每日简报",
    description: "每天上午九点查询业务接口，汇总昨日订单和待处理事项。",
    graph: {
      name: "每日简报",
      priority: 100,
      nodes: [
        node("start", "schedule", "每天 09:00", 0, 0.5, {
          at: "09:00",
          timezone: "Asia/Kuala_Lumpur",
        }),
        node("report", "http", "获取昨日数据", 1, 0.5, { url: "", template: "yesterday" }),
        node("summary", "set", "整理简报", 2, 0, {
          template: "昨日订单 {{nodes.report.orders}} 笔，待跟进 {{nodes.report.pending}} 笔。",
        }),
        node("deliver", "owner", "通知号主", 3, 0, { template: "早上好！{{nodes.summary.value}}" }),
        node("error", "owner", "提醒检查接口", 2, 1, {
          template: "今日简报未能生成，请检查报表接口和运行记录。",
        }),
      ],
      edges: [
        link("start", "report"),
        link("report", "summary"),
        link("summary", "deliver"),
        link("report", "error", "error"),
      ],
    },
    sample: sample("", { report: { orders: 26, pending: 3 } }),
  },
  {
    id: "alert",
    title: "Webhook 告警",
    description: "接收监控系统的事件，仅在告警等级为 critical 时通知号主。",
    graph: {
      name: "Webhook 告警",
      priority: 100,
      nodes: [
        node("start", "webhook", "收到监控事件", 0, 0.5),
        node("critical", "condition", "是否严重告警", 1, 0.5, {
          field: "payload.level",
          operator: "eq",
          value: "critical",
        }),
        node("notify", "owner", "发送故障通知", 2, 0, {
          template: "严重告警 · {{payload.service}}\n{{payload.message}}",
        }),
        node("ignore", "end", "忽略普通事件", 2, 1),
      ],
      edges: [
        link("start", "critical"),
        link("critical", "notify", "yes"),
        link("critical", "ignore", "no"),
      ],
    },
    sample: sample(
      "",
      {},
      { level: "critical", service: "订单服务", message: "过去五分钟内错误率超过 5%。" },
    ),
  },
  {
    id: "tracking",
    title: "跨接口查物流",
    description: "用订单号查出运单号，再向物流接口查询最新状态并回复。",
    graph: {
      name: "跨接口查物流",
      priority: 100,
      nodes: [
        node("start", "message", "收到查物流指令", 0, 0, { match: "prefix", keyword: "查物流" }),
        node("order", "http", "获取运单号", 1, 0, { url: "", template: "{{query}}" }),
        node("carrier", "http", "查询物流轨迹", 2, 0, {
          url: "",
          template: "{{nodes.order.tracking}}",
        }),
        node("reply", "reply", "回复物流进度", 3, 0, {
          template: "运单 {{nodes.order.tracking}} 的最新进度为「{{nodes.carrier.status}}」。",
        }),
        node("orderError", "reply", "提示核对订单", 2, 1, {
          template: "暂时无法查询订单，请核对订单号后重试。",
        }),
        node("carrierError", "reply", "改发运单号", 3, 1, {
          template: "暂时无法获取物流进度，你的运单号是 {{nodes.order.tracking}}。",
        }),
      ],
      edges: [
        link("start", "order"),
        link("order", "carrier"),
        link("order", "orderError", "error"),
        link("carrier", "reply"),
        link("carrier", "carrierError", "error"),
      ],
    },
    sample: sample("查物流 A1038", {
      order: { tracking: "SF123456" },
      carrier: { status: "包裹已到达配送站" },
    }),
  },
];
