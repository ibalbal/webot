import type { SendJob, SendJobStatus } from "./api";

export const jobStatusLabels: Record<SendJobStatus, string> = {
  queued: "排队中",
  preparing: "准备中",
  sending: "发送中",
  accepted: "接口已接受",
  failed: "失败",
  unknown: "结果未知",
};

export function jobExplanation(job: SendJob): string {
  if (job.status === "unknown") return "发送结果尚未确认。请先核对微信记录，系统不会自动重发。";
  if (job.status === "accepted") {
    return job.result?.history_saved === false
      ? "微信接口已接受，本地消息记录保存失败。请勿因此重复发送。"
      : "微信接口已接受此消息；这不等同于客户端已送达或已读。";
  }
  if (job.status === "preparing") return "正在检查连接、收件人上下文或准备媒体。";
  if (job.status === "sending") return "已开始调用微信接口，请等待结果。";
  const error = job.result?.error || "";
  if (error.includes("fresh context") || error.includes("需要先收到用户消息"))
    return "等待收件人先向机器人发送微信消息。";
  if (
    error.includes("not connected") ||
    error.includes("Bot 未连接") ||
    error.includes("manager unavailable")
  )
    return "等待机器人恢复连接。";
  if (error.includes("rate exceeded")) return "等待可用的发送额度。";
  if (error.includes("disabled") || error.includes("scope revoked"))
    return "应用已停用或发送权限已撤销，请检查应用授权。";
  if (error.includes("expired")) return "任务或机器人授权已过期，请核对授权及任务时间。";
  if (job.status === "queued")
    return error ? "准备阶段暂时失败，稍后会再检查。" : "任务已保存，等待执行。";
  return error || "发送失败，请检查任务详情。";
}
