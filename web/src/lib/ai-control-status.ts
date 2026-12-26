export const aiTaskLabels: Record<string, string> = {
  queued: "排队中",
  dispatched: "等待电脑确认",
  running: "执行中",
  waiting_approval: "等待批准",
  cancel_requested: "停止请求已发送",
  canceled: "已停止",
  succeeded: "已完成",
  failed: "执行失败",
  expired: "已过期",
  unknown: "执行结果未知",
};

export const aiNotificationLabels: Record<string, string> = {
  pending: "等待通知",
  queued: "通知排队中",
  preparing: "准备通知",
  sending: "正在发送通知",
  accepted: "微信接口已接受",
  failed: "通知失败",
  unknown: "通知结果未知",
  "": "尚未通知",
};

export function aiTaskExplanation(status: string): string {
  switch (status) {
    case "unknown":
      return "执行结果尚未确认。请先检查目标电脑和任务记录，系统不会从头重跑。";
    case "cancel_requested":
      return "已请求停止，正在等待执行器确认；当前任务可能仍在运行。";
    case "canceled":
      return "执行器已确认停止；已经完成的文件修改或外部操作不会自动回滚。";
    case "succeeded":
      return "AI 已完成任务。微信通知单独记录，通知失败不会再次执行任务。";
    case "waiting_approval":
      return "AI 正在等待操作批准。请由原操作者在微信中回复带审批号的批准或拒绝指令。";
    case "expired":
      return "任务未在有效期内开始，已过期，不会在电脑重新上线后自动执行。";
    case "queued":
      return "任务已保存，等待同一工作区的在途任务结束。";
    case "dispatched":
      return "任务已下发，尚未收到目标电脑的持久化确认。";
    case "failed":
      return "任务执行失败。查看错误并处理原因后，再明确提交新的任务。";
    default:
      return "任务正在目标电脑上执行。";
  }
}

export function canCancelAITask(status: string): boolean {
  return ["queued", "dispatched", "running", "waiting_approval"].includes(status);
}

export function canDeleteAITask(status: string): boolean {
  return ["succeeded", "failed", "canceled", "expired", "unknown"].includes(status);
}

export function aiNotificationExplanation(status: string): string {
  if (status === "accepted") return "微信接口接受了通知，不代表微信客户端已送达或已读。";
  if (status === "unknown") return "通知发送结果未知。请先核对微信记录，系统不会因此重跑 AI 任务。";
  if (status === "failed") return "微信通知失败；AI 执行结果仍保存在这里，可在微信查询任务状态。";
  return "AI 执行状态与微信通知状态分别记录。";
}

export function aiTime(timestamp: number): string {
  return timestamp ? new Date(timestamp * 1000).toLocaleString("zh-CN", { hour12: false }) : "—";
}

/** Quote local setup examples without allowing a copied value to become shell syntax. */
export function shellQuote(value: string): string {
  return "'" + value.replace(/'/g, "'\\''") + "'";
}

export function connectionTokenTransport(origin: string): {
  server: string;
  transport: "tls" | "private-http";
} {
  const url = new URL(origin);
  if (url.username || url.password || url.pathname !== "/" || url.search || url.hash)
    throw new Error("连接地址必须是站点根地址，不能包含账号、路径或查询参数。");
  if (url.protocol === "https:") return { server: url.origin, transport: "tls" };
  const octets = url.hostname.split(".").map(Number);
  const privateIPv4 =
    /^\d+\.\d+\.\d+\.\d+$/.test(url.hostname) &&
    octets.every((octet) => Number.isInteger(octet) && octet >= 0 && octet <= 255) &&
    (octets[0] === 10 ||
      (octets[0] === 172 && octets[1] >= 16 && octets[1] <= 31) ||
      (octets[0] === 192 && octets[1] === 168));
  const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
  if (url.protocol === "http:" && (privateIPv4 || loopback))
    return { server: url.origin, transport: "private-http" };
  throw new Error("当前地址不能生成连接令牌。请使用 HTTPS，或从可信内网 IP 地址访问此页面。");
}

export function buildConnectCommand(origin: string, code: string, expiresAt: number): string {
  const connection = connectionTokenTransport(origin);
  if (!/^[a-fA-F0-9]{16}$/.test(code) || !Number.isSafeInteger(expiresAt) || expiresAt <= 0)
    throw new Error("连接令牌数据无效，请重新生成。");
  const payload = JSON.stringify({
    v: 1,
    server: connection.server,
    code,
    expires_at: expiresAt,
    transport: connection.transport,
  });
  const encoded = btoa(String.fromCharCode(...new TextEncoder().encode(payload)))
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/, "");
  return `webot-agent connect --token ${shellQuote(`wb1.${encoded}`)}`;
}

export function aiApprovalLabel(
  approval: { status: string; allow: boolean; expires_at: number },
  now = Date.now(),
): string {
  if (approval.status === "resolved") return approval.allow ? "已批准" : "已拒绝";
  if (approval.status === "pending")
    return approval.expires_at * 1000 > now ? "等待决定" : "已过期";
  return (
    {
      approved: "已批准",
      allowed: "已批准",
      denied: "已拒绝",
      rejected: "已拒绝",
      expired: "已过期",
    }[approval.status] || approval.status
  );
}
