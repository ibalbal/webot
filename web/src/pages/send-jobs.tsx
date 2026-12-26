import { Fragment, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, ChevronDown, ChevronUp, ListChecks, RefreshCw } from "lucide-react";
import { api, botDisplayName, type SendJob, type SendJobStatus } from "@/lib/api";
import { jobExplanation, jobStatusLabels } from "@/lib/send-jobs";
import { useBot } from "@/hooks/use-bots";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

function dateTime(ts: number) {
  return ts ? new Date(ts * 1000).toLocaleString("zh-CN", { hour12: false }) : "—";
}

function JobStatusBadge({ job }: { job: SendJob }) {
  return (
    <Badge
      variant="outline"
      className={
        job.status === "failed"
          ? "border-red-600/60 text-red-800 dark:text-red-200"
          : job.status === "unknown"
            ? "border-amber-500/70 text-amber-800 dark:text-amber-200"
            : job.status === "accepted"
              ? "border-emerald-600/50 text-emerald-800 dark:text-emerald-200"
              : ""
      }
    >
      {jobStatusLabels[job.status as SendJobStatus] || job.status}
    </Badge>
  );
}

function JobDetails({ job, id }: { job: SendJob; id: string }) {
  const explanation = jobExplanation(job);
  return (
    <div id={id} className="space-y-4 max-w-4xl min-w-0 whitespace-normal">
      <p className="text-sm font-medium" role={job.status === "unknown" ? "status" : undefined}>
        {explanation}
      </p>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-5 gap-y-2 text-xs">
        <dt className="text-muted-foreground">任务 ID</dt>
        <dd className="font-mono break-all select-all">{job.id}</dd>
        <dt className="text-muted-foreground">最后更新</dt>
        <dd>{dateTime(job.updated_at)}</dd>
        {job.status === "queued" && (
          <>
            <dt className="text-muted-foreground">最迟等待至</dt>
            <dd>{dateTime(job.expires_at)}</dd>
          </>
        )}
        {job.http_status > 0 && (
          <>
            <dt className="text-muted-foreground">接口状态</dt>
            <dd>HTTP {job.http_status}</dd>
          </>
        )}
        {job.result?.client_id && (
          <>
            <dt className="text-muted-foreground">客户端 ID</dt>
            <dd className="font-mono break-all select-all">{job.result.client_id}</dd>
          </>
        )}
        {job.result?.trace_id && (
          <>
            <dt className="text-muted-foreground">追踪 ID</dt>
            <dd className="font-mono break-all select-all">{job.result.trace_id}</dd>
          </>
        )}
      </dl>
      {job.result?.error && (
        <p className="rounded border bg-background p-3 text-xs font-mono break-all whitespace-pre-wrap">
          {job.result.error}
        </p>
      )}
      {job.status === "failed" && (
        <p className="text-xs text-muted-foreground">
          处理失败原因后，请从原业务系统使用新的幂等键提交；此页面不会自动重发。
        </p>
      )}
    </div>
  );
}

export function SendJobsPage() {
  const { id = "" } = useParams<{ id: string }>();
  const { data: bot, isLoading: botLoading } = useBot(id);
  const [status, setStatus] = useState("all");
  const [cursors, setCursors] = useState([""]);
  const [expanded, setExpanded] = useState<string | null>(null);
  const cursor = cursors[cursors.length - 1];
  const query = useQuery({
    queryKey: ["bots", id, "send-jobs", { status, cursor }],
    queryFn: () => api.listSendJobs(id, status === "all" ? "" : status, cursor),
    enabled: !!id,
    refetchInterval: cursor || expanded ? false : 5_000,
    refetchIntervalInBackground: false,
  });
  const jobs = query.data?.items || [];
  const refresh = () => {
    setExpanded(null);
    if (cursor) setCursors([""]);
    else void query.refetch();
  };

  if (!botLoading && !bot) {
    return (
      <div className="space-y-4">
        <h1 className="text-xl font-semibold">账号不存在或无权访问</h1>
        <Button variant="outline" asChild>
          <Link to="/dashboard/accounts">返回账号列表</Link>
        </Button>
      </div>
    );
  }

  return (
    <div className="space-y-6 min-w-0">
      <div className="flex items-start justify-between gap-4 flex-wrap">
        <div className="space-y-2">
          <Link
            to={`/dashboard/accounts/${id}`}
            className="inline-flex items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground focus-visible:outline-ring"
          >
            <ArrowLeft className="size-3.5" />
            {bot ? botDisplayName(bot) : "返回账号"}
          </Link>
          <h1 className="text-2xl font-semibold tracking-tight">发送任务</h1>
          <p className="text-sm text-muted-foreground max-w-[70ch]">
            查看 HTTP 发送和排队任务的处理结果。任务在等待时无需重复提交。
          </p>
        </div>
        <Button variant="outline" size="sm" onClick={refresh} disabled={query.isFetching}>
          <RefreshCw className={`size-4 ${query.isFetching ? "motion-safe:animate-spin" : ""}`} />
          刷新列表
        </Button>
      </div>

      <div className="flex items-center justify-between gap-3 flex-wrap">
        <div className="flex items-center gap-3">
          <Label htmlFor="send-job-status">任务状态</Label>
          <Select
            value={status}
            onValueChange={(value) => {
              setStatus(value);
              setCursors([""]);
              setExpanded(null);
            }}
          >
            <SelectTrigger id="send-job-status" className="w-40">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部状态</SelectItem>
              {Object.entries(jobStatusLabels).map(([value, text]) => (
                <SelectItem key={value} value={value}>
                  {text}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <p className="text-xs text-muted-foreground" role="status">
          {query.isFetching
            ? "正在更新…"
            : cursor
              ? "历史分页，手动刷新可查看最新任务"
              : expanded
                ? "查看详情时暂停自动更新"
                : "当前页每 5 秒更新"}
        </p>
      </div>

      {query.isError ? (
        <div
          role="alert"
          className="rounded-lg border border-destructive/40 bg-destructive/5 p-5 space-y-3"
        >
          <p className="font-medium">暂时无法加载发送任务</p>
          <p className="text-sm break-words">{query.error.message}</p>
          <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
            重新加载
          </Button>
        </div>
      ) : query.isLoading ? (
        <div aria-label="正在加载任务" className="space-y-3">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-16 w-full" />
          ))}
        </div>
      ) : jobs.length === 0 ? (
        <div className="rounded-lg border border-dashed px-5 py-14 text-center space-y-3">
          <ListChecks className="size-8 mx-auto text-muted-foreground" aria-hidden="true" />
          <h2 className="text-base font-semibold">
            {status === "all" ? "还没有发送任务" : "此状态下没有任务"}
          </h2>
          <p className="text-sm text-muted-foreground max-w-lg mx-auto">
            {status === "all"
              ? "通过带幂等键的 HTTP 发送或排队接口提交消息后，可在这里查看进度与结果。"
              : "可以切换到全部状态，或稍后刷新列表。"}
          </p>
          {status !== "all" && (
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setStatus("all");
                setCursors([""]);
              }}
            >
              查看全部状态
            </Button>
          )}
        </div>
      ) : (
        <>
          <div className="rounded-lg border divide-y md:hidden" aria-busy={query.isFetching}>
            {jobs.map((job) => {
              const open = expanded === job.id;
              return (
                <article key={job.id} className="p-4 space-y-3 min-w-0">
                  <div className="flex items-center justify-between gap-3">
                    <JobStatusBadge job={job} />
                    <time
                      dateTime={new Date(job.created_at * 1000).toISOString()}
                      className="text-xs text-muted-foreground tabular-nums"
                    >
                      {dateTime(job.created_at)}
                    </time>
                  </div>
                  <code className="block text-xs break-all">{job.id}</code>
                  <div className="flex items-center justify-between gap-3">
                    <p className="text-xs text-muted-foreground">已尝试 {job.attempts} 次</p>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-expanded={open}
                      aria-controls={`details-mobile-${job.id}`}
                      aria-label={`${open ? "收起" : "查看"}任务 ${job.id} 的结果`}
                      onClick={() => setExpanded(open ? null : job.id)}
                    >
                      {open ? "收起" : "查看结果"}
                      {open ? (
                        <ChevronUp className="size-3.5" />
                      ) : (
                        <ChevronDown className="size-3.5" />
                      )}
                    </Button>
                  </div>
                  {open && (
                    <div className="border-t pt-4">
                      <JobDetails job={job} id={`details-mobile-${job.id}`} />
                    </div>
                  )}
                </article>
              );
            })}
          </div>
          <div
            className="hidden md:block rounded-lg border overflow-hidden"
            aria-busy={query.isFetching}
          >
            <Table className="min-w-[650px]">
              <TableHeader>
                <TableRow>
                  <TableHead>状态</TableHead>
                  <TableHead>任务 ID</TableHead>
                  <TableHead>创建时间</TableHead>
                  <TableHead className="text-right">尝试</TableHead>
                  <TableHead className="text-right">结果</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {jobs.map((job) => {
                  const open = expanded === job.id;
                  return (
                    <Fragment key={job.id}>
                      <TableRow>
                        <TableCell>
                          <JobStatusBadge job={job} />
                        </TableCell>
                        <TableCell>
                          <code className="text-xs">{job.id.slice(0, 15)}…</code>
                        </TableCell>
                        <TableCell className="text-xs tabular-nums">
                          {dateTime(job.created_at)}
                        </TableCell>
                        <TableCell className="text-right tabular-nums">{job.attempts}</TableCell>
                        <TableCell className="text-right">
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-expanded={open}
                            aria-controls={`details-desktop-${job.id}`}
                            aria-label={`${open ? "收起" : "查看"}任务 ${job.id} 的结果`}
                            onClick={() => setExpanded(open ? null : job.id)}
                          >
                            {open ? "收起" : "查看结果"}
                            {open ? (
                              <ChevronUp className="size-3.5" />
                            ) : (
                              <ChevronDown className="size-3.5" />
                            )}
                          </Button>
                        </TableCell>
                      </TableRow>
                      {open && (
                        <TableRow className="bg-muted/30 hover:bg-muted/30">
                          <TableCell colSpan={5} className="p-5">
                            <JobDetails job={job} id={`details-desktop-${job.id}`} />
                          </TableCell>
                        </TableRow>
                      )}
                    </Fragment>
                  );
                })}
              </TableBody>
            </Table>
          </div>
        </>
      )}

      {!query.isError && (
        <div className="flex items-center justify-between gap-3 flex-wrap text-xs text-muted-foreground">
          <p>第 {cursors.length} 页 · 任务回执至少保留 7 天</p>
          <div className="flex gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={cursors.length === 1 || query.isFetching}
              onClick={() => {
                setCursors((values) => values.slice(0, -1));
                setExpanded(null);
              }}
            >
              上一页
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={!query.data?.next_cursor || query.isFetching}
              onClick={() => {
                if (query.data?.next_cursor)
                  setCursors((values) => [...values, query.data.next_cursor]);
                setExpanded(null);
              }}
            >
              下一页
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
