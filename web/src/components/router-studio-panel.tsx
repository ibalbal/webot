import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import {
  Check,
  Clock,
  Download,
  Loader2,
  Pencil,
  Play,
  RefreshCw,
  Sparkles,
  Trash2,
  X,
  Database,
  AlertCircle,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useConfirm } from "@/components/ui/confirm-dialog";
import { useToast } from "@/hooks/use-toast";
import {
  useDeleteRouterSample,
  useLabelRouterSample,
  useRouterSamples,
  useRouteTest,
} from "@/hooks/use-skills";
import { botDisplayName } from "@/lib/api";
import {
  routerApi,
  type RouteTestResponse,
  type RouterSample,
  type RouterSampleLabelStatus,
  type Skill,
  type SkillPreviewRole,
} from "@/lib/skills";

const PAGE_SIZE = 20;

const ROLE_LABELS: Record<SkillPreviewRole, string> = {
  free: "免费用户",
  vip: "VIP 会员",
  owner: "主人",
};

const QUICK_EXAMPLES = [
  "帮我查一下最近的热门内容",
  "我的会员什么时候到期",
  "查看我的电脑",
  "帮我检查电脑项目报错",
] as const;

const ROUTE_SOURCE_META: Record<string, { label: string; className: string }> = {
  fast_path: {
    label: "快路径",
    className: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  },
  ai_router: {
    label: "AI 路由",
    className: "border-blue-500/40 bg-blue-500/10 text-blue-700 dark:text-blue-300",
  },
  fallback: {
    label: "兜底",
    className: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  },
};

const ACTION_LABELS: Record<string, string> = {
  call_skill: "调用技能 (call_skill)",
  show_menu: "展示菜单 (show_menu)",
  account: "查询账号 (account)",
  redeem: "兑换卡密 (redeem)",
  ai_control: "电脑 AI 控制 (ai_control)",
  chat: "自然对话 (chat)",
  ignore: "忽略 (ignore)",
};

const LABEL_STATUS_META: Record<RouterSampleLabelStatus, { label: string; className: string }> = {
  unreviewed: {
    label: "待标注",
    className: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  },
  verified: {
    label: "已确认",
    className: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  },
  corrected: {
    label: "已纠偏",
    className: "border-blue-500/40 bg-blue-500/10 text-blue-700 dark:text-blue-300",
  },
  rejected: {
    label: "已弃用",
    className: "border-border bg-muted text-muted-foreground",
  },
};

interface CorrectionDraft {
  action: string;
  skill_slug: string;
  query: string;
  code: string;
  reply: string;
}

function parseDecisionDraft(sample: RouterSample): CorrectionDraft {
  const fallback: CorrectionDraft = {
    action: sample.predicted_action || "call_skill",
    skill_slug: sample.predicted_skill_slug || "",
    query: sample.predicted_query || "",
    code: "",
    reply: "",
  };
  const raw = sample.corrected_json?.trim() || sample.predicted_json?.trim();
  if (!raw) return fallback;
  try {
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      return {
        action: String(parsed.action ?? fallback.action),
        skill_slug: String(parsed.skill_slug ?? fallback.skill_slug),
        query: String(parsed.query ?? fallback.query),
        code: String(parsed.code ?? ""),
        reply: String(parsed.reply ?? ""),
      };
    }
  } catch {
    // ignore malformed json and fall back to predicted fields
  }
  return fallback;
}

function parseCorrectionSummary(raw: string): string {
  if (!raw?.trim()) return "";
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return raw;
    const parts: string[] = [];
    if (parsed.action) parts.push(String(parsed.action));
    if (parsed.skill_slug) parts.push(`skill=${parsed.skill_slug}`);
    if (parsed.query) parts.push(`query="${parsed.query}"`);
    if (parsed.code) parts.push(`code=${parsed.code}`);
    if (parsed.reply) parts.push(`reply="${String(parsed.reply).slice(0, 30)}"`);
    return parts.join(" · ");
  } catch {
    return raw;
  }
}

function formatTime(ts: number): string {
  if (!ts) return "—";
  return new Date(ts * 1000).toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

export function RouterStudioPanel({
  bots,
  skills,
  defaultBotId,
}: {
  bots: Array<{ id: string; name: string; display_name: string }>;
  skills: Skill[];
  defaultBotId: string;
}) {
  const { toast } = useToast();
  const { confirm, ConfirmDialog } = useConfirm();

  // ── Simulator state ────────────────────────────────────
  const [simBotId, setSimBotId] = useState(defaultBotId);
  const [simRole, setSimRole] = useState<SkillPreviewRole>("free");
  const [simInput, setSimInput] = useState("");
  const [simResult, setSimResult] = useState<RouteTestResponse | null>(null);
  const [simError, setSimError] = useState("");
  const routeTestMutation = useRouteTest();

  useEffect(() => {
    if (!simBotId && defaultBotId) {
      setSimBotId(defaultBotId);
    }
  }, [defaultBotId, simBotId]);

  const effectiveSimBotId = simBotId || bots[0]?.id || "";

  async function handleRunRouteTest(e: React.FormEvent) {
    e.preventDefault();
    if (!effectiveSimBotId) return;
    const content = simInput.trim();
    if (!content) {
      setSimError("请输入需要测试的自然语言消息。");
      return;
    }
    setSimError("");
    setSimResult(null);
    try {
      const res = await routeTestMutation.mutateAsync({
        botId: effectiveSimBotId,
        payload: { content, role: simRole },
      });
      setSimResult(res);
    } catch (err: any) {
      setSimError(err.message || "路由测试失败，请检查意图路由配置或稍后重试。");
    }
  }

  // ── Training samples state ─────────────────────────────
  const [filterBotId, setFilterBotId] = useState<string>("all");
  const [filterSource, setFilterSource] = useState<string>("all");
  const [filterLabel, setFilterLabel] = useState<string>("all");
  const [offset, setOffset] = useState(0);
  const [onlyGood, setOnlyGood] = useState(true);
  const [includeFastPath, setIncludeFastPath] = useState(true);
  const [correctingSample, setCorrectingSample] = useState<RouterSample | null>(null);

  const queryParams = useMemo(
    () => ({
      bot_id: filterBotId === "all" ? undefined : filterBotId,
      route_source: filterSource === "all" ? undefined : filterSource,
      label_status: filterLabel === "all" ? undefined : filterLabel,
      limit: PAGE_SIZE,
      offset,
    }),
    [filterBotId, filterSource, filterLabel, offset],
  );

  const {
    data: samplesData,
    isLoading: samplesLoading,
    isFetching: samplesFetching,
    isError: samplesError,
    refetch: refetchSamples,
  } = useRouterSamples(queryParams);

  const labelMutation = useLabelRouterSample();
  const deleteMutation = useDeleteRouterSample();

  const samples = samplesData?.samples ?? [];
  const total = samplesData?.total ?? 0;
  const stats = samplesData?.stats ?? {
    total: 0,
    verified: 0,
    corrected: 0,
    unreviewed: 0,
    rejected: 0,
  };

  const botNameMap = useMemo(
    () => new Map(bots.map((b) => [b.id, botDisplayName(b)])),
    [bots],
  );

  const exportHref = routerApi.exportUrl({
    bot_id: filterBotId === "all" ? undefined : filterBotId,
    only_good: onlyGood,
    include_fast_path: includeFastPath,
  });

  function handleQuickLabel(sample: RouterSample, label_status: RouterSampleLabelStatus) {
    labelMutation.mutate(
      { id: sample.id, payload: { label_status } },
      {
        onSuccess: () =>
          toast({
            title:
              label_status === "verified"
                ? "已标记为正确"
                : label_status === "rejected"
                  ? "已标记为弃用"
                  : "标注状态已更新",
          }),
        onError: (err: any) =>
          toast({ variant: "destructive", title: "标注失败", description: err.message }),
      },
    );
  }

  async function handleDeleteSample(sample: RouterSample) {
    const ok = await confirm({
      title: "删除训练样本",
      description: `确定要删除样本「${sample.user_input.slice(0, 40)}」吗？删除后无法恢复。`,
      confirmText: "删除",
      variant: "destructive",
    });
    if (!ok) return;
    deleteMutation.mutate(sample.id, {
      onSuccess: () => toast({ title: "样本已删除" }),
      onError: (err: any) =>
        toast({ variant: "destructive", title: "删除失败", description: err.message }),
    });
  }

  const simSourceMeta = simResult
    ? ROUTE_SOURCE_META[simResult.route_source] || {
        label: simResult.route_source || "未知来源",
        className: "",
      }
    : null;

  return (
    <div className="space-y-6">
      {ConfirmDialog}

      {/* Top Card: Natural Language Route Simulator */}
      <Card className="border-border/60">
        <CardHeader className="pb-4">
          <div className="flex items-start justify-between gap-3 flex-wrap">
            <div>
              <CardTitle className="text-base flex items-center gap-2">
                <Sparkles className="h-4 w-4 text-primary" />
                自然语言路由测试台
              </CardTitle>
              <CardDescription className="text-xs mt-1">
                输入任意微信自然语言消息，实时验证快路径命中与 AI 意图路由决策结果（不扣减客户额度，不向微信发送消息）。
              </CardDescription>
            </div>
            <Button variant="outline" size="sm" asChild>
              <Link to="/dashboard/settings/ai">配置意图路由模型</Link>
            </Button>
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          {bots.length === 0 ? (
            <div className="rounded-xl border border-dashed p-6 text-center space-y-2">
              <p className="text-sm text-muted-foreground">尚未绑定微信账号，无法运行路由测试。</p>
              <Button variant="outline" size="sm" asChild>
                <Link to="/dashboard/accounts">前往绑定账号</Link>
              </Button>
            </div>
          ) : (
            <form onSubmit={handleRunRouteTest} className="space-y-3">
              <div className="grid gap-3 sm:grid-cols-12 items-end">
                <div className="space-y-1.5 sm:col-span-4">
                  <Label htmlFor="route-test-bot" className="text-xs">
                    目标账号
                  </Label>
                  <Select value={effectiveSimBotId} onValueChange={setSimBotId}>
                    <SelectTrigger id="route-test-bot" className="h-9 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {bots.map((b) => (
                        <SelectItem key={b.id} value={b.id}>
                          {botDisplayName(b)}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>

                <div className="space-y-1.5 sm:col-span-3">
                  <Label htmlFor="route-test-role" className="text-xs">
                    模拟身份
                  </Label>
                  <Select value={simRole} onValueChange={(v) => setSimRole(v as SkillPreviewRole)}>
                    <SelectTrigger id="route-test-role" className="h-9 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="free">免费用户 (free)</SelectItem>
                      <SelectItem value="vip">VIP 会员 (vip)</SelectItem>
                      <SelectItem value="owner">主人 (owner)</SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <div className="space-y-1.5 sm:col-span-5">
                  <Label className="text-xs text-muted-foreground">快捷示例</Label>
                  <div className="flex flex-wrap gap-1.5">
                    {QUICK_EXAMPLES.map((example) => (
                      <button
                        key={example}
                        type="button"
                        onClick={() => {
                          setSimInput(example);
                          setSimError("");
                        }}
                        className="text-[11px] px-2 py-1 rounded-md border border-border/60 bg-muted/40 hover:bg-muted text-muted-foreground hover:text-foreground transition-colors"
                      >
                        {example}
                      </button>
                    ))}
                  </div>
                </div>
              </div>

              <div className="flex gap-2">
                <Input
                  id="route-test-input"
                  aria-label="自然语言测试输入"
                  value={simInput}
                  onChange={(e) => {
                    setSimInput(e.target.value);
                    setSimError("");
                  }}
                  placeholder="输入任意自然语言，例如：帮我查一下最近的热门内容 或 我的会员什么时候到期"
                  className="flex-1 h-9"
                />
                <Button type="submit" disabled={routeTestMutation.isPending} className="shrink-0 h-9">
                  {routeTestMutation.isPending ? (
                    <Loader2 className="h-4 w-4 animate-spin mr-1.5" />
                  ) : (
                    <Play className="h-3.5 w-3.5 mr-1.5" />
                  )}
                  测试路由
                </Button>
              </div>
            </form>
          )}

          {simError && (
            <div
              role="alert"
              className="flex items-center gap-2 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive"
            >
              <AlertCircle className="h-4 w-4 shrink-0" />
              <span>{simError}</span>
            </div>
          )}

          {simResult && (
            <div
              role="status"
              className="rounded-xl border bg-muted/20 p-4 space-y-3"
              data-testid="route-test-result"
            >
              <div className="flex items-center gap-2 flex-wrap text-xs">
                <Badge variant="outline" className={simSourceMeta?.className}>
                  命中方式：{simSourceMeta?.label}
                </Badge>
                <Badge variant="secondary" className="font-mono text-[11px]">
                  action: {simResult.action || "—"}
                </Badge>
                {simResult.skill_slug && (
                  <Badge variant="default" className="font-mono text-[11px]">
                    skill: {simResult.skill_slug}
                  </Badge>
                )}
                {typeof simResult.confidence === "number" && simResult.confidence > 0 && (
                  <Badge variant="outline" className="tabular-nums text-[11px]">
                    置信度 {Math.round(simResult.confidence * 100)}%
                  </Badge>
                )}
                {simResult.model && (
                  <span className="text-[11px] font-mono text-muted-foreground">
                    模型：{simResult.model}
                  </span>
                )}
                {typeof simResult.latency_ms === "number" && (
                  <span className="inline-flex items-center gap-1 text-muted-foreground tabular-nums ml-auto">
                    <Clock className="h-3 w-3" />
                    {simResult.latency_ms} ms
                  </span>
                )}
              </div>

              {(simResult.query || simResult.code) && (
                <div className="grid gap-2 sm:grid-cols-2 text-xs">
                  {simResult.query && (
                    <div className="rounded-lg border bg-background px-3 py-2">
                      <span className="text-muted-foreground mr-1.5">提取参数 (query):</span>
                      <code className="font-mono text-foreground">{simResult.query}</code>
                    </div>
                  )}
                  {simResult.code && (
                    <div className="rounded-lg border bg-background px-3 py-2">
                      <span className="text-muted-foreground mr-1.5">提取卡密 (code):</span>
                      <code className="font-mono text-foreground">{simResult.code}</code>
                    </div>
                  )}
                </div>
              )}

              {simResult.error && (
                <div
                  role="alert"
                  className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs font-mono text-destructive break-all"
                >
                  {simResult.error}
                </div>
              )}

              <div className="space-y-1">
                <p className="text-[11px] font-medium text-muted-foreground">
                  回复预览（{ROLE_LABELS[simRole]}）
                </p>
                <pre className="rounded-lg border bg-background p-3 text-xs leading-relaxed whitespace-pre-wrap break-words font-sans max-h-56 overflow-y-auto">
                  {simResult.reply || "（无直接回复文本；命中后将交由对应技能执行）"}
                </pre>
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      {/* Bottom Card: Training Samples Dataset */}
      <Card className="border-border/60">
        <CardHeader className="pb-4 space-y-4">
          <div className="flex items-start justify-between gap-4 flex-wrap">
            <div>
              <CardTitle className="text-base flex items-center gap-2">
                <Database className="h-4 w-4 text-primary" />
                路由训练样本库
              </CardTitle>
              <CardDescription className="text-xs mt-1">
                为后期自训小模型做准备：自动沉淀自然语言路由决策，支持快捷确认、人工纠偏并一键导出微调数据集。
              </CardDescription>
            </div>

            <div className="flex items-center gap-3 flex-wrap">
              <div className="flex items-center gap-2 text-xs">
                <Switch
                  id="export-only-good"
                  aria-label="仅导出高质量样本"
                  checked={onlyGood}
                  onCheckedChange={setOnlyGood}
                />
                <Label htmlFor="export-only-good" className="text-xs cursor-pointer">
                  仅导出高质量样本
                </Label>
              </div>
              <div className="flex items-center gap-2 text-xs">
                <Switch
                  id="export-include-fast-path"
                  aria-label="包含快路径样本"
                  checked={includeFastPath}
                  onCheckedChange={setIncludeFastPath}
                />
                <Label htmlFor="export-include-fast-path" className="text-xs cursor-pointer">
                  包含快路径样本
                </Label>
              </div>
              <Button size="sm" asChild>
                <a href={exportHref} download="router-samples.jsonl">
                  <Download className="h-3.5 w-3.5 mr-1.5" />
                  导出微调数据集 (.jsonl)
                </a>
              </Button>
            </div>
          </div>

          {/* Stats Badges */}
          <div className="flex items-center gap-2 flex-wrap">
            <Badge variant="secondary" className="text-xs tabular-nums px-2.5 py-1">
              总样本数：{stats.total}
            </Badge>
            <Badge
              variant="outline"
              className={`text-xs tabular-nums px-2.5 py-1 ${LABEL_STATUS_META.verified.className}`}
            >
              已确认：{stats.verified}
            </Badge>
            <Badge
              variant="outline"
              className={`text-xs tabular-nums px-2.5 py-1 ${LABEL_STATUS_META.corrected.className}`}
            >
              已纠偏：{stats.corrected}
            </Badge>
            <Badge
              variant="outline"
              className={`text-xs tabular-nums px-2.5 py-1 ${LABEL_STATUS_META.unreviewed.className}`}
            >
              待标注：{stats.unreviewed}
            </Badge>
            <Badge
              variant="outline"
              className={`text-xs tabular-nums px-2.5 py-1 ${LABEL_STATUS_META.rejected.className}`}
            >
              已弃用：{stats.rejected}
            </Badge>
          </div>

          {/* Filter Bar */}
          <div className="flex flex-wrap items-center gap-2.5">
            <Select
              value={filterBotId}
              onValueChange={(v) => {
                setFilterBotId(v);
                setOffset(0);
              }}
            >
              <SelectTrigger aria-label="按账号筛选" className="w-44 h-8 text-xs">
                <SelectValue placeholder="全部账号" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">全部账号</SelectItem>
                {bots.map((b) => (
                  <SelectItem key={b.id} value={b.id}>
                    {botDisplayName(b)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>

            <Select
              value={filterSource}
              onValueChange={(v) => {
                setFilterSource(v);
                setOffset(0);
              }}
            >
              <SelectTrigger aria-label="按来源筛选" className="w-36 h-8 text-xs">
                <SelectValue placeholder="全部来源" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">全部来源</SelectItem>
                <SelectItem value="ai_router">AI 路由</SelectItem>
                <SelectItem value="fast_path">快路径</SelectItem>
                <SelectItem value="fallback">兜底</SelectItem>
              </SelectContent>
            </Select>

            <Select
              value={filterLabel}
              onValueChange={(v) => {
                setFilterLabel(v);
                setOffset(0);
              }}
            >
              <SelectTrigger aria-label="按标注状态筛选" className="w-36 h-8 text-xs">
                <SelectValue placeholder="全部状态" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">全部标注状态</SelectItem>
                <SelectItem value="unreviewed">待标注</SelectItem>
                <SelectItem value="verified">已确认</SelectItem>
                <SelectItem value="corrected">已纠偏</SelectItem>
                <SelectItem value="rejected">已弃用</SelectItem>
              </SelectContent>
            </Select>

            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-8 text-xs ml-auto"
              onClick={() => void refetchSamples()}
              disabled={samplesFetching}
            >
              <RefreshCw className={`h-3.5 w-3.5 mr-1 ${samplesFetching ? "animate-spin" : ""}`} />
              刷新
            </Button>
          </div>
        </CardHeader>

        <CardContent className="pt-0 space-y-4">
          {samplesError && (
            <div
              role="alert"
              className="flex items-center justify-between gap-3 p-3.5 rounded-lg border border-destructive/30 bg-destructive/5 text-xs"
            >
              <span>无法加载路由训练样本，请稍后重试。</span>
              <Button size="sm" variant="outline" onClick={() => void refetchSamples()}>
                重试
              </Button>
            </div>
          )}

          {samplesLoading ? (
            <div className="space-y-2.5">
              {[1, 2, 3].map((i) => (
                <Skeleton key={i} className="h-14 w-full rounded-lg" />
              ))}
            </div>
          ) : samples.length === 0 ? (
            <div className="rounded-xl border border-dashed py-12 px-6 text-center space-y-2">
              <Database className="h-8 w-8 mx-auto text-muted-foreground/40" />
              <p className="text-sm font-medium">暂无路由训练样本</p>
              <p className="text-xs text-muted-foreground max-w-md mx-auto">
                当微信账号开启「AI 智能路由」并处理用户自然语言消息时，系统会自动记录样本到此列表中。
              </p>
            </div>
          ) : (
            <div className="rounded-xl border overflow-hidden">
              <Table>
                <TableHeader>
                  <TableRow className="bg-muted/30">
                    <TableHead className="min-w-[200px] text-xs">用户原话</TableHead>
                    <TableHead className="w-[110px] text-xs">路由方式</TableHead>
                    <TableHead className="min-w-[180px] text-xs">预测动作 / 技能 / 参数</TableHead>
                    <TableHead className="w-[100px] text-xs">执行 / 耗时</TableHead>
                    <TableHead className="w-[90px] text-xs">标注状态</TableHead>
                    <TableHead className="w-[156px] text-right text-xs">快捷操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {samples.map((sample) => {
                    const sourceMeta = ROUTE_SOURCE_META[sample.route_source] || {
                      label: sample.route_source || "未知",
                      className: "",
                    };
                    const labelMeta =
                      LABEL_STATUS_META[sample.label_status] || LABEL_STATUS_META.unreviewed;
                    const correctedSummary = parseCorrectionSummary(sample.corrected_json);

                    return (
                      <TableRow key={sample.id}>
                        <TableCell className="align-top py-3">
                          <p className="text-xs font-medium break-words leading-relaxed">
                            {sample.user_input}
                          </p>
                          <p className="text-[11px] text-muted-foreground mt-1 flex items-center gap-1.5 flex-wrap">
                            <span>{botNameMap.get(sample.bot_id) || sample.bot_id}</span>
                            {sample.sender_id && (
                              <>
                                <span>·</span>
                                <span className="font-mono">{sample.sender_id.slice(0, 12)}</span>
                              </>
                            )}
                            <span>·</span>
                            <span className="tabular-nums">{formatTime(sample.created_at)}</span>
                          </p>
                        </TableCell>
                        <TableCell className="align-top py-3">
                          <div className="space-y-1">
                            <Badge variant="outline" className={`text-[10px] ${sourceMeta.className}`}>
                              {sourceMeta.label}
                            </Badge>
                            {sample.model_name && (
                              <p className="text-[10px] font-mono text-muted-foreground truncate max-w-[100px]">
                                {sample.model_name}
                              </p>
                            )}
                            {sample.confidence > 0 && (
                              <p className="text-[10px] text-muted-foreground tabular-nums">
                                置信度 {Math.round(sample.confidence * 100)}%
                              </p>
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="align-top py-3">
                          <div className="space-y-1 text-xs">
                            <div className="flex items-center gap-1.5 flex-wrap">
                              <code className="px-1.5 py-0.5 rounded bg-muted font-mono text-[11px]">
                                {sample.predicted_action || "—"}
                              </code>
                              {sample.predicted_skill_slug && (
                                <Badge variant="secondary" className="font-mono text-[10px]">
                                  {sample.predicted_skill_slug}
                                </Badge>
                              )}
                            </div>
                            {sample.predicted_query && (
                              <p className="text-[11px] text-muted-foreground break-words">
                                参数：{sample.predicted_query}
                              </p>
                            )}
                            {sample.label_status === "corrected" && correctedSummary && (
                              <p className="text-[11px] text-blue-700 dark:text-blue-300 bg-blue-500/10 rounded px-1.5 py-0.5 break-words font-mono">
                                纠偏：{correctedSummary}
                              </p>
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="align-top py-3">
                          <div className="space-y-1 text-xs">
                            <Badge
                              variant={sample.execution_status === "ok" ? "secondary" : "outline"}
                              className="text-[10px]"
                            >
                              {sample.execution_status || "—"}
                            </Badge>
                            <p className="text-[11px] text-muted-foreground tabular-nums">
                              {sample.latency_ms} ms
                            </p>
                          </div>
                        </TableCell>
                        <TableCell className="align-top py-3">
                          <Badge variant="outline" className={`text-[10px] ${labelMeta.className}`}>
                            {labelMeta.label}
                          </Badge>
                        </TableCell>
                        <TableCell className="align-top py-3 text-right">
                          <div className="inline-flex items-center justify-end gap-1">
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label="确认正确"
                              title="确认正确"
                              className="h-7 w-7 text-emerald-600 hover:text-emerald-700 hover:bg-emerald-500/10"
                              disabled={labelMutation.isPending}
                              onClick={() => handleQuickLabel(sample, "verified")}
                            >
                              <Check className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label="纠偏"
                              title="纠偏"
                              className="h-7 w-7 text-blue-600 hover:text-blue-700 hover:bg-blue-500/10"
                              disabled={labelMutation.isPending}
                              onClick={() => setCorrectingSample(sample)}
                            >
                              <Pencil className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label="弃用"
                              title="弃用"
                              className="h-7 w-7 text-amber-600 hover:text-amber-700 hover:bg-amber-500/10"
                              disabled={labelMutation.isPending}
                              onClick={() => handleQuickLabel(sample, "rejected")}
                            >
                              <X className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label="删除样本"
                              title="删除"
                              className="h-7 w-7 text-muted-foreground hover:text-destructive"
                              disabled={deleteMutation.isPending}
                              onClick={() => void handleDeleteSample(sample)}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}

          {total > PAGE_SIZE && (
            <div className="flex items-center justify-between text-xs text-muted-foreground pt-1">
              <span className="tabular-nums">
                显示第 {offset + 1} - {Math.min(offset + PAGE_SIZE, total)} 条，共 {total} 条
              </span>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="h-7 text-xs"
                  disabled={offset === 0}
                  onClick={() => setOffset((o) => Math.max(0, o - PAGE_SIZE))}
                >
                  上一页
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="h-7 text-xs"
                  disabled={offset + PAGE_SIZE >= total}
                  onClick={() => setOffset((o) => o + PAGE_SIZE)}
                >
                  下一页
                </Button>
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      {/* Correction Dialog */}
      <RouterSampleCorrectionDialog
        sample={correctingSample}
        skills={skills}
        onOpenChange={(open) => {
          if (!open) setCorrectingSample(null);
        }}
      />
    </div>
  );
}

export function RouterSampleCorrectionDialog({
  sample,
  skills,
  onOpenChange,
}: {
  sample: RouterSample | null;
  skills: Skill[];
  onOpenChange: (open: boolean) => void;
}) {
  const labelMutation = useLabelRouterSample();
  const { toast } = useToast();
  const [draft, setDraft] = useState<CorrectionDraft>({
    action: "call_skill",
    skill_slug: "",
    query: "",
    code: "",
    reply: "",
  });
  const [error, setError] = useState("");

  useEffect(() => {
    if (!sample) return;
    setDraft(parseDecisionDraft(sample));
    setError("");
  }, [sample]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!sample) return;
    setError("");

    const action = draft.action.trim();
    if (!action) {
      setError("请选择或填写正确的动作 (action)。");
      return;
    }
    if (action === "call_skill" && !draft.skill_slug.trim()) {
      setError("当动作为 call_skill 时，请填写目标技能标识 (skill_slug)。");
      return;
    }

    const payloadObj: Record<string, string> = { action };
    if (draft.skill_slug.trim()) payloadObj.skill_slug = draft.skill_slug.trim();
    if (draft.query.trim()) payloadObj.query = draft.query.trim();
    if (draft.code.trim()) payloadObj.code = draft.code.trim();
    if (draft.reply.trim()) payloadObj.reply = draft.reply.trim();

    try {
      await labelMutation.mutateAsync({
        id: sample.id,
        payload: {
          label_status: "corrected",
          corrected_json: JSON.stringify(payloadObj),
        },
      });
      toast({ title: "样本纠偏已保存" });
      onOpenChange(false);
    } catch (err: any) {
      setError(err.message || "保存纠偏失败");
    }
  }

  return (
    <Dialog open={!!sample} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Pencil className="h-4 w-4 text-primary" />
            纠偏路由样本 #{sample?.id}
          </DialogTitle>
          <DialogDescription>
            修正正确的意图动作与提取参数，保存后将作为高质量微调数据导出。
          </DialogDescription>
        </DialogHeader>

        {sample && (
          <form onSubmit={handleSubmit} className="space-y-4">
            <div className="rounded-lg border bg-muted/30 p-3 space-y-1">
              <p className="text-[11px] font-medium text-muted-foreground">用户原话</p>
              <p className="text-xs break-words">{sample.user_input}</p>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="corr-action">正确动作（action）*</Label>
              <Select
                value={draft.action}
                onValueChange={(v) => setDraft((p) => ({ ...p, action: v }))}
              >
                <SelectTrigger id="corr-action">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Object.entries(ACTION_LABELS).map(([key, label]) => (
                    <SelectItem key={key} value={key}>
                      {label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="corr-skill-slug">目标技能（skill_slug）</Label>
              <Input
                id="corr-skill-slug"
                value={draft.skill_slug}
                onChange={(e) => setDraft((p) => ({ ...p, skill_slug: e.target.value }))}
                placeholder="例如：weather / search / ai_control"
                className="font-mono text-xs"
              />
              {skills.length > 0 && (
                <div className="flex flex-wrap gap-1 pt-0.5">
                  {skills.slice(0, 12).map((s) => {
                    const slug = s.slug || s.id;
                    return (
                      <button
                        key={s.id}
                        type="button"
                        onClick={() =>
                          setDraft((p) => ({
                            ...p,
                            action: "call_skill",
                            skill_slug: slug,
                          }))
                        }
                        className="text-[10px] px-1.5 py-0.5 rounded border border-border/60 bg-muted/40 hover:bg-muted text-muted-foreground hover:text-foreground font-mono"
                      >
                        {s.name} ({slug})
                      </button>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="corr-query">提取参数（query）</Label>
                <Input
                  id="corr-query"
                  value={draft.query}
                  onChange={(e) => setDraft((p) => ({ ...p, query: e.target.value }))}
                  placeholder="提取出的核心查询词"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="corr-code">卡密（code，可选）</Label>
                <Input
                  id="corr-code"
                  value={draft.code}
                  onChange={(e) => setDraft((p) => ({ ...p, code: e.target.value }))}
                  placeholder="例如：VIP-XXXX"
                  className="font-mono text-xs"
                />
              </div>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="corr-reply">直接回复文案（reply，可选）</Label>
              <Textarea
                id="corr-reply"
                rows={3}
                value={draft.reply}
                onChange={(e) => setDraft((p) => ({ ...p, reply: e.target.value }))}
                placeholder="当动作为 chat 或需要指定回复时填写"
              />
            </div>

            {error && (
              <div
                role="alert"
                className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive"
              >
                {error}
              </div>
            )}

            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button type="submit" disabled={labelMutation.isPending}>
                {labelMutation.isPending && <Loader2 className="h-4 w-4 animate-spin mr-1.5" />}
                保存纠偏
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
