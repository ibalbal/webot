import { Link } from "react-router-dom";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Bot,
  Blocks,
  Crown,
  Activity,
  Plus,
  ArrowRight,
  MonitorDot,
  Settings2,
  AlertTriangle,
  TrendingUp,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { useOverviewStats } from "@/hooks/use-bots";

const STEPS = [
  {
    step: "01",
    title: "扫码绑定微信账号",
    desc: "连接你的微信 Bot，配置菜单头尾、AI 智能路由与账号开关。",
    link: "/dashboard/accounts",
    icon: Bot,
    color: "text-blue-500",
    bg: "bg-blue-500/10",
  },
  {
    step: "02",
    title: "编排技能与菜单",
    desc: "配置内置、HTTP Webhook 或静态模板技能，支持自然语言路由测试与训练样本导出。",
    link: "/dashboard/skills",
    icon: Blocks,
    color: "text-emerald-500",
    bg: "bg-emerald-500/10",
  },
  {
    step: "03",
    title: "管理会员与卡密",
    desc: "查看微信访客额度与 VIP 状态，批量发放兑换卡密并追踪调用流水。",
    link: "/dashboard/customers",
    icon: Crown,
    color: "text-amber-500",
    bg: "bg-amber-500/10",
  },
] as const;

const QUICK_LINKS = [
  { label: "账号管理", icon: Bot, link: "/dashboard/accounts" },
  { label: "技能菜单", icon: Blocks, link: "/dashboard/skills" },
  { label: "会员与卡密", icon: Crown, link: "/dashboard/customers" },
  { label: "AI 控制", icon: MonitorDot, link: "/dashboard/ai-control" },
  { label: "系统设置", icon: Settings2, link: "/dashboard/settings/profile" },
] as const;

export function DashboardOverviewPage() {
  const { data: stats, isLoading: loading, isError, refetch } = useOverviewStats();

  if (loading) {
    return (
      <div className="space-y-6">
        <div className="flex justify-between items-center">
          <Skeleton className="h-8 w-48" />
          <div className="flex gap-2">
            <Skeleton className="h-9 w-24" />
            <Skeleton className="h-9 w-24" />
          </div>
        </div>
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-4">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-28 w-full" />
          ))}
        </div>
        <div className="grid gap-6 lg:grid-cols-7">
          <Skeleton className="h-64 lg:col-span-4" />
          <Skeleton className="h-64 lg:col-span-3" />
        </div>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div className="flex items-start justify-between gap-4 flex-wrap">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">概览</h1>
          <p className="text-sm text-muted-foreground mt-0.5">
            查看微信账号状态、技能启用情况与今日调用统计。
          </p>
        </div>
        <div className="flex items-center gap-2 shrink-0">
          <Button variant="outline" size="sm" className="h-9 px-4 font-medium" asChild>
            <Link to="/dashboard/skills">技能菜单</Link>
          </Button>
          <Button size="sm" className="h-9 px-4 gap-1.5 font-medium shadow-sm" asChild>
            <Link to="/dashboard/accounts">
              <Plus className="h-3.5 w-3.5" /> 添加账号
            </Link>
          </Button>
        </div>
      </div>

      {isError && (
        <div
          role="alert"
          className="flex items-center justify-between gap-3 p-4 rounded-lg border border-destructive/30 bg-destructive/5 text-sm"
        >
          <span>暂时无法读取概览统计，请稍后重试。</span>
          <Button size="sm" variant="outline" onClick={() => void refetch()}>
            重试
          </Button>
        </div>
      )}

      <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-4">
        {[
          {
            label: "在线账号",
            value: stats?.bots_online ?? 0,
            sub: `共 ${stats?.bots_total ?? 0} 个`,
            icon: Bot,
            color: "text-blue-500",
            bg: "bg-blue-500/10",
            badge: (stats?.bots_online ?? 0) > 0 ? "在线" : null,
            link: "/dashboard/accounts",
          },
          {
            label: "已启用技能",
            value: stats?.skills_enabled ?? 0,
            sub: "全局技能库",
            icon: Blocks,
            color: "text-emerald-500",
            bg: "bg-emerald-500/10",
            badge: null,
            link: "/dashboard/skills",
          },
          {
            label: "微信访客",
            value: stats?.customers_total ?? 0,
            sub: `VIP ${stats?.customers_vip ?? 0} 人`,
            icon: Crown,
            color: "text-amber-500",
            bg: "bg-amber-500/10",
            badge: (stats?.customers_vip ?? 0) > 0 ? `VIP ${stats?.customers_vip}` : null,
            link: "/dashboard/customers",
          },
          {
            label: "今日技能调用",
            value: stats?.today_calls ?? 0,
            sub: `拦截 ${stats?.today_denied ?? 0} 次`,
            icon: Activity,
            color: "text-violet-500",
            bg: "bg-violet-500/10",
            badge: null,
            link: "/dashboard/customers?tab=logs",
          },
        ].map((m) => (
          <Card
            key={m.label}
            className="border-border/50 bg-card/50 hover:bg-card transition-colors"
          >
            <Link to={m.link} className="block">
              <CardContent className="p-5">
                <div className="flex items-start justify-between mb-3">
                  <div
                    className={`h-8 w-8 rounded-lg ${m.bg} flex items-center justify-center ${m.color}`}
                  >
                    <m.icon className="h-4 w-4" />
                  </div>
                  {m.badge ? (
                    <Badge
                      variant="outline"
                      className="text-[10px] h-5 px-1.5 text-emerald-600 border-emerald-200 bg-emerald-50 dark:bg-emerald-950/30 dark:border-emerald-800 dark:text-emerald-400"
                    >
                      {m.badge}
                    </Badge>
                  ) : null}
                </div>
                <div className="space-y-0.5">
                  <div className="text-2xl font-bold tabular-nums">{m.value.toLocaleString()}</div>
                  <div className="flex items-baseline gap-1.5">
                    <p className="text-xs font-semibold text-foreground/80">{m.label}</p>
                    <span className="text-[10px] text-muted-foreground">{m.sub}</span>
                  </div>
                </div>
              </CardContent>
            </Link>
          </Card>
        ))}
      </div>

      {!isError && (stats?.bots_online ?? 0) === 0 ? (
        <div className="flex items-center gap-3 p-4 rounded-lg border border-destructive/20 bg-destructive/5">
          <AlertTriangle className="h-4 w-4 text-destructive shrink-0" />
          <div className="flex-1 min-w-0">
            <p className="text-sm font-medium text-destructive">暂无在线账号</p>
            <p className="text-xs text-destructive/70 mt-0.5">
              还没有在线的微信账号，请前往账号管理扫码绑定或重连。
            </p>
          </div>
          <Button size="sm" variant="destructive" className="shrink-0 h-8 px-3 text-xs" asChild>
            <Link to="/dashboard/accounts">立即添加</Link>
          </Button>
        </div>
      ) : null}

      <div className="grid gap-6 lg:grid-cols-7">
        <Card className="lg:col-span-4 border-border/50">
          <CardHeader className="pb-3">
            <div className="flex items-center justify-between">
              <div>
                <CardTitle className="text-base font-semibold">快速开始</CardTitle>
                <CardDescription className="text-xs mt-0.5">三步搭建你的微信技能中心</CardDescription>
              </div>
              <div className="h-8 w-8 rounded-lg bg-primary/10 flex items-center justify-center text-primary">
                <TrendingUp className="h-4 w-4" />
              </div>
            </div>
          </CardHeader>
          <CardContent className="p-0">
            <div className="divide-y divide-border/50">
              {STEPS.map((item) => (
                <Link
                  key={item.step}
                  to={item.link}
                  className="flex items-center gap-4 px-6 py-4 hover:bg-muted/40 transition-colors group"
                >
                  <span className="text-xs font-bold tabular-nums text-muted-foreground/30 group-hover:text-muted-foreground/60 transition-colors w-5 shrink-0">
                    {item.step}
                  </span>
                  <div
                    className={`h-9 w-9 rounded-lg ${item.bg} flex items-center justify-center shrink-0 transition-colors`}
                  >
                    <item.icon className={`h-4 w-4 ${item.color}`} />
                  </div>
                  <div className="flex-1 min-w-0">
                    <h4 className="text-sm font-semibold group-hover:text-primary transition-colors">
                      {item.title}
                    </h4>
                    <p className="text-xs text-muted-foreground mt-0.5">{item.desc}</p>
                  </div>
                  <ArrowRight className="h-4 w-4 text-muted-foreground/30 group-hover:text-primary group-hover:translate-x-0.5 transition-all shrink-0" />
                </Link>
              ))}
            </div>
          </CardContent>
        </Card>

        <div className="lg:col-span-3 space-y-4">
          <Card className="border-border/50">
            <CardHeader className="pb-3">
              <CardTitle className="text-base font-semibold">快捷入口</CardTitle>
              <CardDescription className="text-xs">常用模块直达</CardDescription>
            </CardHeader>
            <CardContent className="grid grid-cols-2 gap-2 pt-0">
              {QUICK_LINKS.map((item) => (
                <Button
                  key={item.link}
                  variant="outline"
                  className="h-auto flex-col gap-2 py-4 justify-start items-center"
                  asChild
                >
                  <Link to={item.link}>
                    <item.icon className="h-5 w-5 text-muted-foreground" />
                    <span className="text-xs font-medium">{item.label}</span>
                  </Link>
                </Button>
              ))}
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  );
}
