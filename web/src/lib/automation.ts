import { request, type SendJobStatus } from "./api";

export const frequencies = {
  once: "仅一次",
  daily: "每天",
  weekdays: "周一至周五",
  weekly: "每周",
};
export const week = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];
export interface ScheduleInput {
  name: string;
  content: string;
  to: string;
  frequency: keyof typeof frequencies;
  date: string;
  weekday: number;
  time: string;
  timezone: string;
  enabled: boolean;
}
export interface Schedule extends ScheduleInput {
  id: string;
  bot_id: string;
  next_run_at: number;
  last_run_at: number;
  last_status: SendJobStatus | "skipped" | "";
  last_job_id: string;
  last_error: string;
}
export const eventLabels = {
  "message.received": "收到私聊消息",
  "customer.created": "新访客",
  "bot.offline": "机器人离线",
  "send.accepted": "微信接口已接受",
  "send.failed": "发送失败",
  "send.unknown": "发送结果未知",
};
export type EventName = keyof typeof eventLabels;
export interface Webhook {
  id: string;
  bot_id: string;
  url: string;
  enabled: boolean;
  events: EventName[];
  created_at: number;
}
export interface Delivery {
  id: string;
  event_id: string;
  event: EventName;
  status: "pending" | "sending" | "delivered" | "failed" | "cancelled";
  attempts: number;
  http_status: number;
  created_at: number;
  updated_at: number;
  next_attempt_at: number;
}

const path = (bot: string, kind: "webhooks" | "schedules", id?: string) =>
  `/api/bots/${encodeURIComponent(bot)}/${kind}${id ? "/" + encodeURIComponent(id) : ""}`;
async function list<T>(url: string) {
  const data = await request<{ items: T[] | null }>(url, { cache: "no-store" });
  return data.items ?? [];
}

export const automationApi = {
  schedules: (bot: string) => list<Schedule>(path(bot, "schedules")),
  saveSchedule: (bot: string, input: ScheduleInput, id?: string) =>
    request<Schedule>(path(bot, "schedules", id), {
      method: id ? "PUT" : "POST",
      body: JSON.stringify(input),
    }),
  webhooks: (bot: string) => list<Webhook>(path(bot, "webhooks")),
  createWebhook: (bot: string, url: string, events: EventName[]) =>
    request<Webhook & { secret: string }>(path(bot, "webhooks"), {
      method: "POST",
      body: JSON.stringify({ url, events }),
    }),
  deliveries: (bot: string, id: string) =>
    list<Delivery>(path(bot, "webhooks", id) + "/deliveries"),
  toggle: (bot: string, kind: "webhooks" | "schedules", id: string, enabled: boolean) =>
    request(path(bot, kind, id), {
      method: kind === "webhooks" ? "PUT" : "PATCH",
      body: JSON.stringify({ enabled }),
    }),
  remove: (bot: string, kind: "webhooks" | "schedules", id: string) =>
    request(path(bot, kind, id), { method: "DELETE" }),
};

export function dateLabel(seconds: number, timeZone?: string): string {
  if (!seconds) return "—";
  try {
    return new Intl.DateTimeFormat("zh-CN", {
      timeZone,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    }).format(seconds * 1000);
  } catch (error) {
    if (!(error instanceof RangeError) || !timeZone || timeZone === "UTC") throw error;
    return dateLabel(seconds, "UTC") + " UTC";
  }
}
