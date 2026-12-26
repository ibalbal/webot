import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import {
  Crown,
  Users,
  Ticket,
  Activity,
  Search,
  RefreshCw,
  Plus,
  Copy,
  Check,
  Trash2,
  Ban,
  Settings2,
  Loader2,
  AlertCircle,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useConfirm } from "@/components/ui/confirm-dialog";
import { useToast } from "@/hooks/use-toast";
import { useBots } from "@/hooks/use-bots";
import {
  useSkills,
  useCustomers,
  useUpdateCustomer,
  useRedemptionCodes,
  useBatchCreateCodes,
  useDeleteRedemptionCode,
  useSkillUsageLogs,
} from "@/hooks/use-skills";
import { botDisplayName } from "@/lib/api";
import { copyText } from "@/lib/copy-text";
import { isCustomerVipActive, type Customer } from "@/lib/skills";

const PAGE_SIZE = 25;

function formatDateTime(ts?: number) {
  if (!ts) return "—";
  return new Date(ts * 1000).toLocaleString("zh-CN", { hour12: false });
}

function formatDateInput(ts?: number) {
  if (!ts) return "";
  const d = new Date(ts * 1000);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function parseDateInputToUnixEndOfDay(dateStr: string): number {
  if (!dateStr.trim()) return 0;
  const parsed = new Date(`${dateStr}T23:59:59`);
  if (Number.isNaN(parsed.getTime())) return 0;
  return Math.floor(parsed.getTime() / 1000);
}

const BILLED_TYPE_LABELS: Record<string, string> = {
  free: "免费额度",
  vip: "VIP 权益",
  points: "积分抵扣",
  owner: "号主免计费",
  none: "未扣费",
};

const USAGE_STATUS_META: Record<string, { label: string; className: string }> = {
  ok: {
    label: "成功",
    className: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  },
  denied: {
    label: "已拦截",
    className: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  },
  error: {
    label: "错误",
    className: "border-destructive/40 bg-destructive/10 text-destructive",
  },
  no_consume: {
    label: "成功(不扣费)",
    className: "border-blue-500/40 bg-blue-500/10 text-blue-700 dark:text-blue-300",
  },
};

export function CustomersPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const tabParam = searchParams.get("tab");
  const activeTab =
    tabParam === "codes" || tabParam === "logs" || tabParam === "customers"
      ? tabParam
      : "customers";

  const { data: bots = [] } = useBots();
  const botNameMap = useMemo(
    () => new Map(bots.map((b) => [b.id, botDisplayName(b)])),
    [bots],
  );

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold tracking-tight">会员与卡密</h1>
        <p className="text-sm text-muted-foreground mt-0.5">
          管理微信访客的 VIP 会员与积分权益、批量生成兑换卡密并审计技能调用流水。
        </p>
      </div>

      <Tabs
        value={activeTab}
        onValueChange={(v) => setSearchParams({ tab: v })}
        className="space-y-5"
      >
        <TabsList className="bg-muted/50 p-1">
          <TabsTrigger value="customers" className="gap-1.5 px-4">
            <Users className="h-3.5 w-3.5" />
            微信访客
          </TabsTrigger>
          <TabsTrigger value="codes" className="gap-1.5 px-4">
            <Ticket className="h-3.5 w-3.5" />
            卡密管理
          </TabsTrigger>
          <TabsTrigger value="logs" className="gap-1.5 px-4">
            <Activity className="h-3.5 w-3.5" />
            调用流水
          </TabsTrigger>
        </TabsList>

        <TabsContent value="customers" className="m-0">
          <CustomersTab bots={bots} botNameMap={botNameMap} />
        </TabsContent>

        <TabsContent value="codes" className="m-0">
          <RedemptionCodesTab bots={bots} botNameMap={botNameMap} />
        </TabsContent>

        <TabsContent value="logs" className="m-0">
          <UsageLogsTab bots={bots} botNameMap={botNameMap} />
        </TabsContent>
      </Tabs>
    </div>
  );
}

// ==================== Tab 1: Customers ====================

function CustomersTab({
  bots,
  botNameMap,
}: {
  bots: Array<{ id: string; name: string; display_name: string }>;
  botNameMap: Map<string, string>;
}) {
  const [botId, setBotId] = useState("all");
  const [plan, setPlan] = useState("all");
  const [search, setSearch] = useState("");
  const [offset, setOffset] = useState(0);
  const [editing, setEditing] = useState<Customer | null>(null);
  const { toast } = useToast();

  const query = useCustomers({
    bot_id: botId === "all" ? undefined : botId,
    plan: plan === "all" ? undefined : plan,
    q: search.trim() || undefined,
    limit: PAGE_SIZE,
    offset,
  });

  const customers = query.data?.customers || [];
  const total = query.data?.total || 0;

  return (
    <div className="space-y-4">
      <div className="flex flex-col sm:flex-row gap-2.5 items-stretch sm:items-center">
        <div className="relative flex-1">
          <Search className="absolute left-3 top-2.5 h-4 w-4 text-muted-foreground" />
          <Input
            value={search}
            onChange={(e) => {
              setSearch(e.target.value);
              setOffset(0);
            }}
            placeholder="搜索 sender_id 或备注..."
            className="pl-9 h-9"
          />
        </div>
        <Select
          value={botId}
          onValueChange={(v) => {
            setBotId(v);
            setOffset(0);
          }}
        >
          <SelectTrigger className="w-full sm:w-44 h-9">
            <SelectValue placeholder="所属账号" />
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
          value={plan}
          onValueChange={(v) => {
            setPlan(v);
            setOffset(0);
          }}
        >
          <SelectTrigger className="w-full sm:w-36 h-9">
            <SelectValue placeholder="会员等级" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部等级</SelectItem>
            <SelectItem value="vip">VIP 会员</SelectItem>
            <SelectItem value="free">普通用户</SelectItem>
          </SelectContent>
        </Select>
        <Button
          variant="outline"
          size="sm"
          className="h-9"
          onClick={() => void query.refetch()}
          disabled={query.isFetching}
        >
          <RefreshCw className={`h-3.5 w-3.5 mr-1.5 ${query.isFetching ? "animate-spin" : ""}`} />
          刷新
        </Button>
      </div>

      {query.isError ? (
        <div role="alert" className="p-4 rounded-lg border border-destructive/30 bg-destructive/5 text-sm">
          无法加载访客列表：{query.error.message}
        </div>
      ) : query.isLoading ? (
        <Skeleton className="h-64 w-full rounded-xl" />
      ) : customers.length === 0 ? (
        <div className="rounded-xl border border-dashed py-14 text-center space-y-2">
          <Users className="h-8 w-8 mx-auto text-muted-foreground/40" />
          <p className="text-sm font-medium">暂无微信访客记录</p>
          <p className="text-xs text-muted-foreground">
            当微信用户向 Bot 发送消息或触发技能时，系统会自动建立访客档案。
          </p>
        </div>
      ) : (
        <div className="rounded-xl border border-border/60 overflow-x-auto">
          <Table>
            <TableHeader className="bg-muted/30">
              <TableRow>
                <TableHead>微信访客 (sender_id)</TableHead>
                <TableHead>所属账号</TableHead>
                <TableHead>会员状态</TableHead>
                <TableHead className="text-right">积分</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>备注</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {customers.map((c) => {
                const vipActive = isCustomerVipActive(c);
                return (
                  <TableRow key={c.id}>
                    <TableCell>
                      <button
                        type="button"
                        onClick={async () => {
                          await copyText(c.sender_id);
                          toast({ title: "已复制 sender_id" });
                        }}
                        className="inline-flex items-center gap-1.5 font-mono text-xs hover:text-primary max-w-[220px]"
                        title="点击复制 sender_id"
                      >
                        <span className="truncate">{c.sender_id}</span>
                        <Copy className="h-3 w-3 shrink-0 opacity-60" />
                      </button>
                      {c.nickname && (
                        <p className="text-[11px] text-muted-foreground">{c.nickname}</p>
                      )}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {botNameMap.get(c.bot_id) || c.bot_id.slice(0, 8)}
                    </TableCell>
                    <TableCell>
                      <div className="space-y-0.5">
                        {vipActive ? (
                          <Badge className="bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30 gap-1 text-[10px]">
                            <Crown className="h-3 w-3" />
                            VIP
                          </Badge>
                        ) : (
                          <Badge variant="outline" className="text-[10px]">
                            普通
                          </Badge>
                        )}
                        {c.vip_expires_at > 0 && (
                          <p className="text-[11px] text-muted-foreground tabular-nums">
                            {vipActive ? "有效至 " : "已过期 "}
                            {formatDateTime(c.vip_expires_at)}
                          </p>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="text-right font-mono font-semibold tabular-nums">
                      {c.points}
                    </TableCell>
                    <TableCell>
                      {c.blocked ? (
                        <Badge variant="destructive" className="text-[10px] gap-1">
                          <Ban className="h-3 w-3" />
                          已拉黑
                        </Badge>
                      ) : (
                        <Badge variant="secondary" className="text-[10px]">
                          正常
                        </Badge>
                      )}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground max-w-[180px] truncate">
                      {c.remark || "—"}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button
                        variant="outline"
                        size="sm"
                        className="h-7 text-xs gap-1"
                        onClick={() => setEditing(c)}
                      >
                        <Settings2 className="h-3 w-3" />
                        管理权益
                      </Button>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}

      {total > PAGE_SIZE && (
        <div className="flex items-center justify-between text-xs text-muted-foreground">
          <span>
            共 {total} 位访客 · 第 {Math.floor(offset / PAGE_SIZE) + 1} 页
          </span>
          <div className="flex gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={offset === 0}
              onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
            >
              上一页
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={offset + PAGE_SIZE >= total}
              onClick={() => setOffset(offset + PAGE_SIZE)}
            >
              下一页
            </Button>
          </div>
        </div>
      )}

      <EditCustomerDialog
        customer={editing}
        onOpenChange={(open) => {
          if (!open) setEditing(null);
        }}
      />
    </div>
  );
}

export function EditCustomerDialog({
  customer,
  onOpenChange,
}: {
  customer: Customer | null;
  onOpenChange: (open: boolean) => void;
}) {
  const updateCustomer = useUpdateCustomer();
  const { toast } = useToast();

  const [plan, setPlan] = useState("free");
  const [vipDate, setVipDate] = useState("");
  const [points, setPoints] = useState(0);
  const [blocked, setBlocked] = useState(false);
  const [remark, setRemark] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    if (!customer) return;
    setPlan(customer.plan || "free");
    setVipDate(formatDateInput(customer.vip_expires_at));
    setPoints(customer.points || 0);
    setBlocked(Boolean(customer.blocked));
    setRemark(customer.remark || "");
    setError("");
  }, [customer]);

  function addVipDays(days: number) {
    const nowSec = Math.floor(Date.now() / 1000);
    const currentExpiry = parseDateInputToUnixEndOfDay(vipDate);
    const base = currentExpiry > nowSec ? currentExpiry : nowSec;
    const next = base + days * 86400;
    setPlan("vip");
    setVipDate(formatDateInput(next));
  }

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    if (!customer) return;
    setError("");
    const vipExpiresAt = plan === "vip" ? parseDateInputToUnixEndOfDay(vipDate) : 0;
    try {
      await updateCustomer.mutateAsync({
        id: customer.id,
        data: {
          plan,
          vip_expires_at: vipExpiresAt,
          points: Math.max(0, Number(points || 0)),
          blocked,
          remark: remark.trim(),
        },
      });
      toast({ title: "访客权益已更新" });
      onOpenChange(false);
    } catch (err: any) {
      setError(err.message || "更新失败");
    }
  }

  return (
    <Dialog open={!!customer} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>管理访客权益</DialogTitle>
          <DialogDescription className="font-mono text-xs break-all">
            {customer?.sender_id}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSave} className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="cust-plan">会员等级</Label>
              <Select value={plan} onValueChange={setPlan}>
                <SelectTrigger id="cust-plan">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="free">普通用户 (free)</SelectItem>
                  <SelectItem value="vip">VIP 会员 (vip)</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="cust-vip-date">VIP 到期日期</Label>
              <Input
                id="cust-vip-date"
                type="date"
                value={vipDate}
                onChange={(e) => {
                  setVipDate(e.target.value);
                  if (e.target.value) setPlan("vip");
                }}
              />
            </div>
          </div>

          <div className="flex flex-wrap gap-1.5">
            {[7, 30, 90, 365].map((days) => (
              <Button
                key={days}
                type="button"
                variant="outline"
                size="sm"
                className="h-7 text-xs"
                onClick={() => addVipDays(days)}
              >
                +{days} 天 VIP
              </Button>
            ))}
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="h-7 text-xs text-muted-foreground"
              onClick={() => {
                setPlan("free");
                setVipDate("");
              }}
            >
              取消 VIP
            </Button>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="cust-points">积分余额</Label>
            <div className="flex gap-2 items-center flex-wrap">
              <Input
                id="cust-points"
                type="number"
                min={0}
                value={points}
                onChange={(e) => setPoints(Number(e.target.value))}
                className="w-32"
              />
              {[10, 50, 100].map((delta) => (
                <Button
                  key={delta}
                  type="button"
                  variant="outline"
                  size="sm"
                  className="h-8 text-xs"
                  onClick={() => setPoints((p) => p + delta)}
                >
                  +{delta}
                </Button>
              ))}
            </div>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="cust-remark">备注</Label>
            <Input
              id="cust-remark"
              value={remark}
              onChange={(e) => setRemark(e.target.value)}
              placeholder="例如：老客户 / 内测成员"
            />
          </div>

          <div className="flex items-center justify-between p-3 rounded-xl border bg-muted/20">
            <div>
              <p className="text-sm font-medium">拉黑此访客</p>
              <p className="text-xs text-muted-foreground">拉黑后将忽略该访客的所有技能调用。</p>
            </div>
            <Switch checked={blocked} onCheckedChange={setBlocked} />
          </div>

          {error && (
            <div role="alert" className="text-xs text-destructive flex items-center gap-1.5">
              <AlertCircle className="h-3.5 w-3.5" />
              {error}
            </div>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={updateCustomer.isPending}>
              {updateCustomer.isPending && <Loader2 className="h-4 w-4 animate-spin mr-1.5" />}
              保存修改
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ==================== Tab 2: Redemption Codes ====================

function RedemptionCodesTab({
  bots,
  botNameMap,
}: {
  bots: Array<{ id: string; name: string; display_name: string }>;
  botNameMap: Map<string, string>;
}) {
  const [botId, setBotId] = useState("all");
  const [offset, setOffset] = useState(0);
  const [createOpen, setCreateOpen] = useState(false);
  const deleteCode = useDeleteRedemptionCode();
  const { toast } = useToast();
  const { confirm, ConfirmDialog } = useConfirm();

  const query = useRedemptionCodes({
    bot_id: botId === "all" ? undefined : botId,
    limit: PAGE_SIZE,
    offset,
  });

  const codes = query.data?.codes || [];
  const total = query.data?.total || 0;

  return (
    <div className="space-y-4">
      {ConfirmDialog}

      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <Select
            value={botId}
            onValueChange={(v) => {
              setBotId(v);
              setOffset(0);
            }}
          >
            <SelectTrigger className="w-44 h-9">
              <SelectValue placeholder="适用账号" />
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
          <Button
            variant="outline"
            size="sm"
            className="h-9"
            onClick={() => void query.refetch()}
            disabled={query.isFetching}
          >
            <RefreshCw className={`h-3.5 w-3.5 mr-1.5 ${query.isFetching ? "animate-spin" : ""}`} />
            刷新
          </Button>
        </div>
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <Plus className="h-4 w-4 mr-1.5" />
          批量生成卡密
        </Button>
      </div>

      {query.isError ? (
        <div role="alert" className="p-4 rounded-lg border border-destructive/30 bg-destructive/5 text-sm">
          无法加载卡密列表：{query.error.message}
        </div>
      ) : query.isLoading ? (
        <Skeleton className="h-64 w-full rounded-xl" />
      ) : codes.length === 0 ? (
        <div className="rounded-xl border border-dashed py-14 text-center space-y-3">
          <Ticket className="h-8 w-8 mx-auto text-muted-foreground/40" />
          <p className="text-sm font-medium">还没有生成任何卡密</p>
          <p className="text-xs text-muted-foreground">
            批量生成 VIP 天数或积分兑换码，微信访客发送「兑换 卡密」即可自动激活。
          </p>
          <Button size="sm" variant="outline" onClick={() => setCreateOpen(true)}>
            立即生成卡密
          </Button>
        </div>
      ) : (
        <div className="rounded-xl border border-border/60 overflow-x-auto">
          <Table>
            <TableHeader className="bg-muted/30">
              <TableRow>
                <TableHead>卡密</TableHead>
                <TableHead>奖励内容</TableHead>
                <TableHead>适用账号</TableHead>
                <TableHead className="text-right">已用 / 上限</TableHead>
                <TableHead>过期时间</TableHead>
                <TableHead>备注</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {codes.map((item) => {
                const exhausted = item.max_uses > 0 && item.used_count >= item.max_uses;
                const expired = item.expires_at > 0 && item.expires_at * 1000 < Date.now();
                return (
                  <TableRow key={item.id} className={exhausted || expired ? "opacity-60" : ""}>
                    <TableCell>
                      <button
                        type="button"
                        onClick={async () => {
                          await copyText(item.code);
                          toast({ title: "已复制卡密" });
                        }}
                        className="inline-flex items-center gap-1.5 font-mono text-xs font-semibold hover:text-primary"
                      >
                        <span>{item.code}</span>
                        <Copy className="h-3 w-3 opacity-60" />
                      </button>
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant="outline"
                        className={
                          item.reward_type === "vip_days"
                            ? "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300 text-[11px]"
                            : "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 text-[11px]"
                        }
                      >
                        {item.reward_type === "vip_days"
                          ? `VIP +${item.reward_value} 天`
                          : `积分 +${item.reward_value}`}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {item.bot_id ? botNameMap.get(item.bot_id) || item.bot_id.slice(0, 8) : "我的全部机器人"}
                    </TableCell>
                    <TableCell className="text-right font-mono text-xs tabular-nums">
                      {item.used_count} / {item.max_uses || "∞"}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground tabular-nums">
                      {item.expires_at ? formatDateTime(item.expires_at) : "永不过期"}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground max-w-[160px] truncate">
                      {item.note || "—"}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={`删除卡密 ${item.code}`}
                        className="text-muted-foreground hover:text-destructive"
                        onClick={async () => {
                          const ok = await confirm({
                            title: "删除卡密",
                            description: `确定删除卡密 ${item.code}？删除后无法再兑换。`,
                            confirmText: "删除",
                            variant: "destructive",
                          });
                          if (!ok) return;
                          deleteCode.mutate(item.id, {
                            onSuccess: () => toast({ title: "卡密已删除" }),
                            onError: (e: any) =>
                              toast({
                                variant: "destructive",
                                title: "删除失败",
                                description: e.message,
                              }),
                          });
                        }}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}

      {total > PAGE_SIZE && (
        <div className="flex items-center justify-between text-xs text-muted-foreground">
          <span>
            共 {total} 条卡密 · 第 {Math.floor(offset / PAGE_SIZE) + 1} 页
          </span>
          <div className="flex gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={offset === 0}
              onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
            >
              上一页
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={offset + PAGE_SIZE >= total}
              onClick={() => setOffset(offset + PAGE_SIZE)}
            >
              下一页
            </Button>
          </div>
        </div>
      )}

      <BatchCreateCodesDialog open={createOpen} onOpenChange={setCreateOpen} bots={bots} />
    </div>
  );
}

export function BatchCreateCodesDialog({
  open,
  onOpenChange,
  bots,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  bots: Array<{ id: string; name: string; display_name: string }>;
}) {
  const batchCreate = useBatchCreateCodes();
  const { toast } = useToast();

  const [count, setCount] = useState(10);
  const [prefix, setPrefix] = useState("WB-");
  const [botId, setBotId] = useState("all");
  const [rewardType, setRewardType] = useState<"vip_days" | "points">("vip_days");
  const [rewardValue, setRewardValue] = useState(30);
  const [maxUses, setMaxUses] = useState(1);
  const [expiresDate, setExpiresDate] = useState("");
  const [note, setNote] = useState("");
  const [generated, setGenerated] = useState<string[]>([]);
  const [copiedAll, setCopiedAll] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (open) {
      setGenerated([]);
      setCopiedAll(false);
      setError("");
    }
  }, [open]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError("");
    try {
      const codes = await batchCreate.mutateAsync({
        count: Math.min(200, Math.max(1, Number(count || 1))),
        prefix: prefix.trim() || undefined,
        bot_id: botId === "all" ? undefined : botId,
        reward_type: rewardType,
        reward_value: Math.max(1, Number(rewardValue || 1)),
        max_uses: Math.max(1, Number(maxUses || 1)),
        expires_at: expiresDate ? parseDateInputToUnixEndOfDay(expiresDate) : undefined,
        note: note.trim() || undefined,
      });
      const codeStrings = codes.map((c) => (typeof c === "string" ? c : c.code));
      setGenerated(codeStrings);
      toast({ title: `成功生成 ${codeStrings.length} 个卡密` });
    } catch (err: any) {
      setError(err.message || "生成失败");
    }
  }

  async function handleCopyAll() {
    if (!generated.length) return;
    const ok = await copyText(generated.join("\n"));
    if (ok) {
      setCopiedAll(true);
      toast({ title: `已复制全部 ${generated.length} 个卡密` });
      setTimeout(() => setCopiedAll(false), 2000);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>批量生成兑换卡密</DialogTitle>
          <DialogDescription>
            生成后可一键复制全部卡密分发给用户，用户在微信中回复「兑换 卡密」即可生效。
          </DialogDescription>
        </DialogHeader>

        {generated.length > 0 ? (
          <div className="space-y-4">
            <div className="flex items-center justify-between">
              <p className="text-sm font-medium text-emerald-600 dark:text-emerald-400">
                已生成 {generated.length} 个卡密
              </p>
              <Button size="sm" onClick={() => void handleCopyAll()}>
                {copiedAll ? <Check className="h-3.5 w-3.5 mr-1.5" /> : <Copy className="h-3.5 w-3.5 mr-1.5" />}
                {copiedAll ? "已复制全部" : "一键复制全部"}
              </Button>
            </div>
            <Textarea
              readOnly
              rows={Math.min(12, Math.max(4, generated.length))}
              value={generated.join("\n")}
              className="font-mono text-xs"
            />
            <DialogFooter>
              <Button variant="outline" onClick={() => setGenerated([])}>
                继续生成
              </Button>
              <Button onClick={() => onOpenChange(false)}>完成</Button>
            </DialogFooter>
          </div>
        ) : (
          <form onSubmit={handleSubmit} className="space-y-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="code-count">生成数量 (1-200)</Label>
                <Input
                  id="code-count"
                  type="number"
                  min={1}
                  max={200}
                  value={count}
                  onChange={(e) => setCount(Number(e.target.value))}
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="code-prefix">前缀（可选）</Label>
                <Input
                  id="code-prefix"
                  value={prefix}
                  onChange={(e) => setPrefix(e.target.value)}
                  placeholder="例如：VIP-"
                  className="font-mono"
                />
              </div>
            </div>

            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="code-reward-type">奖励类型</Label>
                <Select
                  value={rewardType}
                  onValueChange={(v) => setRewardType(v as "vip_days" | "points")}
                >
                  <SelectTrigger id="code-reward-type">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="vip_days">VIP 会员天数</SelectItem>
                    <SelectItem value="points">积分充值</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="code-reward-value">
                  {rewardType === "vip_days" ? "VIP 天数" : "积分数量"}
                </Label>
                <Input
                  id="code-reward-value"
                  type="number"
                  min={1}
                  value={rewardValue}
                  onChange={(e) => setRewardValue(Number(e.target.value))}
                  required
                />
              </div>
            </div>

            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="code-bot">适用账号</Label>
                <Select value={botId} onValueChange={setBotId}>
                  <SelectTrigger id="code-bot">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">我的全部机器人通用</SelectItem>
                    {bots.map((b) => (
                      <SelectItem key={b.id} value={b.id}>
                        {botDisplayName(b)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="code-max-uses">单码最大兑换次数</Label>
                <Input
                  id="code-max-uses"
                  type="number"
                  min={1}
                  value={maxUses}
                  onChange={(e) => setMaxUses(Number(e.target.value))}
                />
              </div>
            </div>

            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="code-expires">过期日期（留空永不过期）</Label>
                <Input
                  id="code-expires"
                  type="date"
                  value={expiresDate}
                  onChange={(e) => setExpiresDate(e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="code-note">批次备注</Label>
                <Input
                  id="code-note"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  placeholder="例如：月卡活动批次"
                />
              </div>
            </div>

            {error && (
              <div role="alert" className="text-xs text-destructive flex items-center gap-1.5">
                <AlertCircle className="h-3.5 w-3.5" />
                {error}
              </div>
            )}

            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button type="submit" disabled={batchCreate.isPending}>
                {batchCreate.isPending && <Loader2 className="h-4 w-4 animate-spin mr-1.5" />}
                立即生成
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

// ==================== Tab 3: Usage Logs ====================

function UsageLogsTab({
  bots,
  botNameMap,
}: {
  bots: Array<{ id: string; name: string; display_name: string }>;
  botNameMap: Map<string, string>;
}) {
  const { data: skills = [] } = useSkills();
  const skillNameMap = useMemo(() => new Map(skills.map((s) => [s.id, s.name])), [skills]);

  const [botId, setBotId] = useState("all");
  const [skillId, setSkillId] = useState("all");
  const [customerId, setCustomerId] = useState("");
  const [limit, setLimit] = useState(50);

  const query = useSkillUsageLogs({
    bot_id: botId === "all" ? undefined : botId,
    skill_id: skillId === "all" ? undefined : skillId,
    customer_id: customerId.trim() || undefined,
    limit,
  });

  const logs = query.data || [];

  return (
    <div className="space-y-4">
      <div className="flex flex-col sm:flex-row gap-2.5 flex-wrap">
        <Select value={botId} onValueChange={setBotId}>
          <SelectTrigger className="w-full sm:w-40 h-9">
            <SelectValue placeholder="账号" />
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
        <Select value={skillId} onValueChange={setSkillId}>
          <SelectTrigger className="w-full sm:w-44 h-9">
            <SelectValue placeholder="技能" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部技能</SelectItem>
            {skills.map((s) => (
              <SelectItem key={s.id} value={s.id}>
                {s.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Input
          value={customerId}
          onChange={(e) => setCustomerId(e.target.value)}
          placeholder="按访客 ID 筛选..."
          className="h-9 sm:w-52 font-mono text-xs"
        />
        <Select value={String(limit)} onValueChange={(v) => setLimit(Number(v))}>
          <SelectTrigger className="w-full sm:w-28 h-9">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="50">最近 50 条</SelectItem>
            <SelectItem value="100">最近 100 条</SelectItem>
            <SelectItem value="200">最近 200 条</SelectItem>
          </SelectContent>
        </Select>
        <Button
          variant="outline"
          size="sm"
          className="h-9 sm:ml-auto"
          onClick={() => void query.refetch()}
          disabled={query.isFetching}
        >
          <RefreshCw className={`h-3.5 w-3.5 mr-1.5 ${query.isFetching ? "animate-spin" : ""}`} />
          刷新
        </Button>
      </div>

      {query.isError ? (
        <div role="alert" className="p-4 rounded-lg border border-destructive/30 bg-destructive/5 text-sm">
          无法加载调用流水：{query.error.message}
        </div>
      ) : query.isLoading ? (
        <Skeleton className="h-64 w-full rounded-xl" />
      ) : logs.length === 0 ? (
        <div className="rounded-xl border border-dashed py-14 text-center space-y-2">
          <Activity className="h-8 w-8 mx-auto text-muted-foreground/40" />
          <p className="text-sm font-medium">暂无调用流水</p>
          <p className="text-xs text-muted-foreground">微信用户触发技能后，每次执行与计费详情都会记录在这里。</p>
        </div>
      ) : (
        <div className="rounded-xl border border-border/60 overflow-x-auto">
          <Table>
            <TableHeader className="bg-muted/30">
              <TableRow>
                <TableHead>时间</TableHead>
                <TableHead>账号</TableHead>
                <TableHead>访客</TableHead>
                <TableHead>技能 / 触发词</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>计费方式</TableHead>
                <TableHead className="text-right">消耗积分</TableHead>
                <TableHead className="text-right">耗时</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {logs.map((log) => {
                const statusMeta = USAGE_STATUS_META[log.status] || {
                  label: log.status,
                  className: "",
                };
                return (
                  <TableRow key={log.id}>
                    <TableCell className="text-xs text-muted-foreground tabular-nums whitespace-nowrap">
                      {formatDateTime(log.created_at)}
                    </TableCell>
                    <TableCell className="text-xs">
                      {botNameMap.get(log.bot_id) || log.bot_id.slice(0, 8)}
                    </TableCell>
                    <TableCell className="font-mono text-xs max-w-[160px] truncate">
                      {log.sender_id || log.customer_id || "—"}
                    </TableCell>
                    <TableCell>
                      <div className="text-xs font-medium">
                        {log.skill_name || skillNameMap.get(log.skill_id) || log.skill_id}
                      </div>
                      {log.trigger && (
                        <code className="text-[11px] text-muted-foreground font-mono">
                          {log.trigger}
                        </code>
                      )}
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline" className={`text-[10px] ${statusMeta.className}`}>
                        {statusMeta.label}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {BILLED_TYPE_LABELS[log.billed_type || ""] || log.billed_type || "—"}
                    </TableCell>
                    <TableCell className="text-right font-mono text-xs tabular-nums">
                      {log.cost_points > 0 ? `-${log.cost_points}` : "0"}
                    </TableCell>
                    <TableCell className="text-right font-mono text-xs text-muted-foreground tabular-nums">
                      {log.latency_ms} ms
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}
