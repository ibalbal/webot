import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { RefreshCw } from "lucide-react";
import { api } from "@/lib/api";
import { pollingErrorLabel, pollingLabel } from "@/lib/bot-diagnostics";
import { Button } from "@/components/ui/button";

function timestamp(value?: number): string {
  return value ? new Date(value * 1000).toLocaleString() : "尚未记录";
}

export function BotDiagnosticsPanel({ botId }: { botId: string }) {
  const query = useQuery({
    queryKey: ["bots", "diagnostics", botId],
    queryFn: () => api.botDiagnostics(botId),
    refetchInterval: 15_000,
    retry: 1,
  });
  const data = query.data;
  const sends = data?.send_jobs ?? {};
  const waitingSends = (sends.queued ?? 0) + (sends.preparing ?? 0) + (sends.sending ?? 0);

  return (
    <section
      className="rounded-xl border p-4 sm:p-5 space-y-4"
      aria-labelledby="bot-diagnostics-title"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 id="bot-diagnostics-title" className="font-semibold">
            运行诊断
          </h2>
          <p className="text-sm text-muted-foreground">
            每 15 秒更新；轮询记录在服务重启后重新累积。
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          onClick={() => query.refetch()}
          disabled={query.isFetching}
        >
          <RefreshCw
            className={
              query.isFetching
                ? "h-3.5 w-3.5 animate-spin motion-reduce:animate-none"
                : "h-3.5 w-3.5"
            }
          />
          {query.isFetching ? "更新中" : "更新诊断"}
        </Button>
      </div>
      {query.isLoading ? (
        <p role="status" className="text-sm text-muted-foreground">
          正在读取运行状态…
        </p>
      ) : query.isError ? (
        <p role="alert" className="text-sm text-destructive">
          暂时无法读取诊断，请稍后更新。
        </p>
      ) : data ? (
        <dl className="grid gap-x-8 gap-y-4 text-sm md:grid-cols-3">
          <div className="space-y-1 min-w-0">
            <dt className="text-muted-foreground">微信轮询</dt>
            <dd className="font-medium break-words">{pollingLabel(data.poll.state)}</dd>
            <dd className="text-muted-foreground break-words">
              最近成功：{timestamp(data.poll.last_poll_success_at)}
            </dd>
            {data.poll.last_poll_error_at > 0 && (
              <dd className="text-muted-foreground break-words">
                最近失败：{timestamp(data.poll.last_poll_error_at)} ·{" "}
                {pollingErrorLabel(data.poll.last_poll_error_code)}
                {data.poll.consecutive_failures > 0
                  ? `（连续 ${data.poll.consecutive_failures} 次）`
                  : "（已恢复）"}
              </dd>
            )}
          </div>
          <div className="space-y-1 min-w-0">
            <dt className="text-muted-foreground">AI 回复</dt>
            <dd className="font-medium">
              {!data.ai.enabled
                ? "已关闭"
                : data.ai.configured
                  ? "已开启 · 已配置模型密钥"
                  : "已开启 · 等待配置模型密钥"}
            </dd>
            {data.ai.enabled && !data.ai.configured && (
              <dd className="text-muted-foreground">
                需要管理员在{" "}
                <Link className="underline underline-offset-4" to="/dashboard/settings/ai">
                  系统设置
                </Link>{" "}
                中配置模型服务。
              </dd>
            )}
          </div>
          <div className="space-y-1 min-w-0">
            <dt className="text-muted-foreground">发送任务</dt>
            <dd>
              {data.queues_available
                ? `待处理 ${waitingSends} · 失败 ${sends.failed ?? 0} · 结果未知 ${sends.unknown ?? 0}`
                : "当前存储不提供任务统计"}
            </dd>
            <dd>
              <Link
                className="font-medium underline underline-offset-4"
                to={`/dashboard/accounts/${botId}/send-jobs`}
              >
                查看发送任务
              </Link>
            </dd>
          </div>
        </dl>
      ) : null}
    </section>
  );
}
