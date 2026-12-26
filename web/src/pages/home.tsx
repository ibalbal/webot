import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { Button } from "../components/ui/button";
import { Card } from "../components/ui/card";
import { HexagonBackground } from "../components/ui/hexagon-background";
import { cn } from "../lib/utils";
import { Bot, Blocks, Crown, MonitorDot, Sparkles } from "lucide-react";
import { useUser } from "@/hooks/use-auth";

const features = [
  { icon: Bot, title: "多账号托管", desc: "扫码绑定多个微信 Bot，独立配置菜单头尾、兜底策略与 AI 回复" },
  {
    icon: Blocks,
    title: "可视化技能菜单",
    desc: "统一编排内置技能、HTTP Webhook 与静态模板，支持关键词/斜杠/正则触发与在线模拟测试",
  },
  {
    icon: Crown,
    title: "会员、积分与卡密",
    desc: "内置访客额度控制、VIP 到期管理、批量卡密生成兑换与调用流水审计",
  },
  {
    icon: MonitorDot,
    title: "远程 AI 控制",
    desc: "直接通过微信远程驱动本机 Claude Code 或 Codex，支持只读/写入权限隔离与操作审批",
  },
  {
    icon: Sparkles,
    title: "全局 AI 对话",
    desc: "支持 OpenAI 兼容模型服务，按账号独立开关与模型切换，作为未命中技能时的智能兜底",
  },
];

export function HomePage() {
  const [isScrolled, setIsScrolled] = useState(false);
  const { data: user, isLoading } = useUser();
  const loggedIn = isLoading ? null : !!user;

  useEffect(() => {
    const updateScrollState = () => {
      setIsScrolled(window.scrollY > 32);
    };

    updateScrollState();
    window.addEventListener("scroll", updateScrollState, { passive: true });

    return () => window.removeEventListener("scroll", updateScrollState);
  }, []);

  return (
    <div className="relative isolate flex min-h-screen flex-col overflow-x-hidden bg-background">
      <HexagonBackground className="opacity-90" hexagonSize={84} hexagonMargin={5} />

      <div
        className={cn(
          "absolute inset-x-0 top-0 h-[34rem] bg-[radial-gradient(circle_at_top,rgba(255,255,255,0.18),transparent_42%),radial-gradient(circle_at_50%_12%,rgba(255,255,255,0.08),transparent_50%)] transition-opacity duration-500",
          isScrolled ? "opacity-40" : "opacity-100",
        )}
      />
      <div className="absolute inset-0 bg-[linear-gradient(to_bottom,rgba(0,0,0,0.04),transparent_20%,transparent_80%,rgba(0,0,0,0.18))]" />

      <header className="sticky top-0 z-20 px-6 py-4 sm:px-8 lg:px-12">
        <div
          className={cn(
            "mx-auto flex max-w-7xl items-center justify-between rounded-full px-4 sm:px-5 transition-all duration-300",
            isScrolled
              ? "border border-white/8 bg-[linear-gradient(to_bottom,rgba(10,10,10,0.76),rgba(18,18,18,0.56))] py-2.5 shadow-[0_14px_44px_rgba(0,0,0,0.34)] backdrop-blur-xl"
              : "border border-white/5 bg-[linear-gradient(to_bottom,rgba(255,255,255,0.05),rgba(255,255,255,0.015))] py-3 shadow-[0_10px_30px_rgba(0,0,0,0.16)] backdrop-blur-md",
          )}
        >
          <span className="text-base font-semibold tracking-tight">webot</span>
          <div className="flex items-center gap-3">
            {loggedIn ? (
              <Link to="/dashboard">
                <Button size="sm" className="px-3 text-sm">
                  进入控制台
                </Button>
              </Link>
            ) : (
              <Link to="/login">
                <Button size="sm" className="px-3 text-sm">
                  登录
                </Button>
              </Link>
            )}
          </div>
        </div>
        <div
          className={cn(
            "mx-auto mt-3 h-px max-w-6xl bg-gradient-to-r from-transparent to-transparent transition-all duration-300",
            isScrolled ? "via-white/16 opacity-100" : "via-white/10 opacity-70",
          )}
        />
      </header>

      <main className="relative z-10 flex-1 space-y-8 pb-20 sm:space-y-10 sm:pb-24">
        {/* Hero */}
        <section className="mx-auto max-w-3xl px-6 py-20 text-center sm:px-8 sm:py-24 lg:py-28">
          <h1 className="text-4xl font-bold tracking-tight sm:text-5xl">webot Skill Hub</h1>
          <p className="mt-5 text-base leading-8 text-muted-foreground sm:text-lg">
            轻量级微信 Bot 技能中心与远程 AI 控制平台。扫码接入微信，编排技能菜单、管理会员卡密，并随时指挥本机 AI 助手。
          </p>
          <div className="mt-8 flex justify-center gap-4 sm:mt-10">
            <Link to={loggedIn ? "/dashboard" : "/login"}>
              <Button size="lg" className="px-6 text-sm">
                {loggedIn ? "进入控制台" : "开始使用"}
              </Button>
            </Link>
          </div>
        </section>

        {/* Features */}
        <section className="mx-auto max-w-6xl px-6 sm:px-8">
          <div className="grid grid-cols-1 gap-5 sm:grid-cols-2 sm:gap-6 lg:grid-cols-3">
            {features.map((f) => (
              <Card
                key={f.title}
                className="rounded-2xl border border-white/8 bg-card/75 p-6 backdrop-blur-sm sm:p-7 space-y-4"
              >
                <div className="flex items-center gap-3">
                  <f.icon className="h-5 w-5 text-primary" />
                  <h3 className="text-base font-semibold tracking-tight">{f.title}</h3>
                </div>
                <p className="text-sm leading-7 text-muted-foreground">{f.desc}</p>
              </Card>
            ))}
          </div>
        </section>
      </main>

      <footer className="relative z-10 border-t border-white/8 px-6 py-6 text-center text-sm text-muted-foreground sm:px-8">
        webot v2 · 微信技能与 AI 控制控制台
      </footer>
    </div>
  );
}
