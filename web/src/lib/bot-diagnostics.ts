export interface PollHealth {
  state: string;
  started_at: number;
  last_poll_success_at: number;
  last_poll_error_at: number;
  last_poll_error_code?: string;
  consecutive_failures: number;
}

export interface BotDiagnostics {
  observed_at: number;
  status: string;
  poll: PollHealth;
  ai: { enabled: boolean; configured: boolean };
  queues_available: boolean;
  send_jobs?: Record<string, number>;
  callback_jobs?: Record<string, number>;
}

export function pollingLabel(state: string): string {
  return (
    {
      healthy: "轮询正常",
      retrying: "正在自动重试",
      waiting: "等待首次轮询响应",
      session_expired: "会话已失效",
      disconnected: "未连接",
      error: "轮询已停止",
      unavailable: "暂无轮询诊断",
    }[state] ?? "状态待确认"
  );
}

export function pollingErrorLabel(code?: string): string {
  return (
    {
      session_expired: "微信会话已失效，需要重新绑定",
      timeout: "轮询请求超时",
      upstream: "微信接口暂时拒绝请求",
      transport: "网络或接口连接异常",
    }[code ?? ""] ?? "未记录失败"
  );
}
