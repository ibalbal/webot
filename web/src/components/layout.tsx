import { Outlet, useNavigate, Link, useLocation } from "react-router-dom";
import { useEffect, useState } from "react";
import { useUser } from "@/hooks/use-auth";
import { useBots } from "@/hooks/use-bots";
import { changeSession } from "@/lib/session";
import { useAuthStore } from "@/stores/auth-store";
import iconBlack from "@/assets/icon-black.svg";
import iconWhite from "@/assets/icon-white.svg";
import {
  LogOut,
  Bot,
  Sun,
  Moon,
  ChevronsUpDown,
  Settings2,
  MonitorDot,
  Circle,
  House,
  ShieldAlert,
  X,
  Blocks,
  Workflow,
  Crown,
  LayoutDashboard,
  Users,
} from "lucide-react";
import { api, botDisplayName } from "../lib/api";
import { useTheme } from "../lib/theme";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubItem,
  SidebarMenuSubButton,
  SidebarProvider,
  SidebarRail,
  SidebarSeparator,
  SidebarTrigger,
  useSidebar,
} from "@/components/ui/sidebar";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { Separator } from "@/components/ui/separator";
import { Button } from "@/components/ui/button";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
import * as React from "react";

function SidebarLogo() {
  const { open } = useSidebar();
  const { resolvedTheme } = useTheme();
  const isDark = resolvedTheme === "dark";
  return open ? (
    <span className="flex items-center gap-2.5">
      <img src={isDark ? iconWhite : iconBlack} alt="" className="size-7" />
      <span className="text-xl font-semibold tracking-tight">webot</span>
    </span>
  ) : (
    <img src={isDark ? iconWhite : iconBlack} alt="webot" className="size-7" />
  );
}

const BREADCRUMB_LABELS: Record<string, string> = {
  overview: "概览",
  accounts: "账号管理",
  skills: "技能菜单",
  automation: "自动化",
  customers: "会员与卡密",
  "ai-control": "AI 控制",
  "send-jobs": "发送任务",
  settings: "系统设置",
  profile: "个人资料",
  security: "安全认证",
  ai: "AI 模型",
  admin: "系统管理",
  users: "用户管理",
};

const statusColors: Record<string, string> = {
  connected: "text-green-500 fill-green-500",
  disconnected: "text-muted-foreground fill-muted-foreground",
  error: "text-destructive fill-destructive",
  session_expired: "text-destructive fill-destructive",
};

function LayoutHeader() {
  const location = useLocation();
  const { resolvedTheme, setTheme } = useTheme();

  const rawSegments = location.pathname
    .split("/")
    .filter((s) => Boolean(s) && s !== "dashboard" && s !== "overview");
  const breadcrumbs: { label: string; path: string; isLast: boolean }[] = [];
  for (let i = 0; i < rawSegments.length; i++) {
    const segment = rawSegments[i];
    const path = `/dashboard/${rawSegments.slice(0, i + 1).join("/")}`;
    let label = BREADCRUMB_LABELS[segment] || segment;
    if (segment.length > 20) label = "详情";
    breadcrumbs.push({ label, path, isLast: i === rawSegments.length - 1 });
  }

  return (
    <header className="flex h-16 shrink-0 items-center justify-between gap-2 border-b bg-background/95 backdrop-blur px-6 sticky top-0 z-40">
      <div className="flex items-center gap-4">
        <SidebarTrigger className="-ml-2 h-9 w-9" />
        <Separator orientation="vertical" className="h-4 opacity-50" />
        <Breadcrumb>
          <BreadcrumbList>
            <BreadcrumbItem>
              <BreadcrumbLink asChild>
                <Link
                  to="/dashboard/overview"
                  className="flex items-center text-muted-foreground hover:text-primary transition-colors"
                >
                  <House className="h-3.5 w-3.5" />
                </Link>
              </BreadcrumbLink>
            </BreadcrumbItem>
            {breadcrumbs.length > 0 && <BreadcrumbSeparator className="opacity-30" />}
            {breadcrumbs.map((bc, i) => (
              <React.Fragment key={bc.path}>
                {i > 0 && <BreadcrumbSeparator className="opacity-30" />}
                <BreadcrumbItem>
                  {bc.isLast ? (
                    <BreadcrumbPage className="font-bold text-foreground">
                      {bc.label}
                    </BreadcrumbPage>
                  ) : (
                    <BreadcrumbLink asChild>
                      <Link
                        to={bc.path}
                        className="hover:text-primary transition-colors font-medium"
                      >
                        {bc.label}
                      </Link>
                    </BreadcrumbLink>
                  )}
                </BreadcrumbItem>
              </React.Fragment>
            ))}
          </BreadcrumbList>
        </Breadcrumb>
      </div>

      <TooltipProvider>
        <div className="flex items-center gap-2">
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="icon"
                className="h-9 w-9"
                aria-label="切换外观主题"
                onClick={() => setTheme(resolvedTheme === "dark" ? "light" : "dark")}
              >
                {resolvedTheme === "dark" ? (
                  <Sun className="h-4 w-4" />
                ) : (
                  <Moon className="h-4 w-4" />
                )}
              </Button>
            </TooltipTrigger>
            <TooltipContent>切换外观主题</TooltipContent>
          </Tooltip>
        </div>
      </TooltipProvider>
    </header>
  );
}

function SecurityBanner() {
  const [dismissed, setDismissed] = useState(false);
  if (dismissed) return null;
  return (
    <div className="flex items-center gap-3 px-6 py-2.5 bg-amber-500/10 border-b border-amber-500/20 text-sm">
      <ShieldAlert className="h-4 w-4 text-amber-500 shrink-0" />
      <span className="text-amber-700 dark:text-amber-400">
        您的账号尚未设置密码或绑定通行密钥，登出后可能无法再次登录。
        <Link
          to="/dashboard/settings/security"
          className="underline font-medium ml-1 hover:no-underline"
        >
          前往设置
        </Link>
      </span>
      <button
        onClick={() => setDismissed(true)}
        className="ml-auto text-amber-500/60 hover:text-amber-500"
        aria-label="关闭提醒"
      >
        <X className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

export function Layout() {
  const navigate = useNavigate();
  const location = useLocation();
  const { data: user, isError } = useUser();
  const { data: bots = [] } = useBots();
  const [version, setVersion] = useState("");

  useEffect(() => {
    if (isError) navigate("/login", { replace: true });
  }, [isError, navigate]);

  useEffect(() => {
    api
      .info()
      .then((data) => setVersion(data.version || ""))
      .catch(() => {});
  }, []);

  if (!user) return null;

  const isAdmin = user.role === "admin" || user.role === "superadmin";
  const isActive = (path: string) => location.pathname.startsWith(path);

  return (
    <SidebarProvider>
      <Sidebar variant="inset" collapsible="icon" className="border-r-0 shadow-none">
        <SidebarHeader className="h-16 justify-center">
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton size="lg" asChild>
                <Link to="/dashboard/overview">
                  <SidebarLogo />
                </Link>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarHeader>

        <SidebarContent>
          {/* 1. 概览 */}
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    asChild
                    isActive={location.pathname === "/dashboard/overview"}
                    tooltip="概览"
                  >
                    <Link to="/dashboard/overview">
                      <LayoutDashboard />
                      <span>概览</span>
                    </Link>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          {/* 2. 账号管理 */}
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    asChild
                    isActive={isActive("/dashboard/accounts")}
                    tooltip="账号管理"
                  >
                    <Link to="/dashboard/accounts">
                      <Bot />
                      <span>账号管理</span>
                    </Link>
                  </SidebarMenuButton>
                  <SidebarMenuSub>
                    <SidebarMenuSubItem>
                      <SidebarMenuSubButton
                        asChild
                        size="sm"
                        isActive={location.pathname === "/dashboard/accounts"}
                      >
                        <Link to="/dashboard/accounts">全部账号</Link>
                      </SidebarMenuSubButton>
                    </SidebarMenuSubItem>
                    {bots.map((b) => (
                      <SidebarMenuSubItem key={b.id}>
                        <SidebarMenuSubButton
                          asChild
                          size="sm"
                          isActive={isActive(`/dashboard/accounts/${b.id}`)}
                        >
                          <Link to={`/dashboard/accounts/${b.id}`}>
                            <Circle
                              className={`size-2 ${statusColors[b.status] || "text-muted-foreground"}`}
                            />
                            <span className="truncate">{botDisplayName(b)}</span>
                          </Link>
                        </SidebarMenuSubButton>
                      </SidebarMenuSubItem>
                    ))}
                  </SidebarMenuSub>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          {/* 3. 技能菜单 */}
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    asChild
                    isActive={isActive("/dashboard/skills")}
                    tooltip="技能菜单"
                  >
                    <Link to="/dashboard/skills">
                      <Blocks />
                      <span>技能菜单</span>
                    </Link>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton asChild isActive={isActive("/dashboard/automation")} tooltip="自动化">
                    <Link to="/dashboard/automation">
                      <Workflow />
                      <span>自动化</span>
                    </Link>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          {/* 4. 会员与卡密 */}
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    asChild
                    isActive={isActive("/dashboard/customers")}
                    tooltip="会员与卡密"
                  >
                    <Link to="/dashboard/customers">
                      <Crown />
                      <span>会员与卡密</span>
                    </Link>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          {/* 5. AI 控制 */}
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    asChild
                    isActive={isActive("/dashboard/ai-control")}
                    tooltip="AI 控制"
                  >
                    <Link to="/dashboard/ai-control">
                      <MonitorDot />
                      <span>AI 控制</span>
                    </Link>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>

        <SidebarFooter>
          <SidebarMenu>
            {/* 6. 系统设置 + 管理员用户管理 */}
            {isAdmin && (
              <SidebarMenuItem>
                <SidebarMenuButton
                  asChild
                  isActive={isActive("/dashboard/admin/users")}
                  tooltip="用户管理"
                >
                  <Link to="/dashboard/admin/users">
                    <Users />
                    <span>用户管理</span>
                  </Link>
                </SidebarMenuButton>
              </SidebarMenuItem>
            )}
            <SidebarMenuItem>
              <SidebarMenuButton
                asChild
                isActive={isActive("/dashboard/settings")}
                tooltip="系统设置"
              >
                <Link to="/dashboard/settings/profile">
                  <Settings2 />
                  <span>系统设置</span>
                </Link>
              </SidebarMenuButton>
            </SidebarMenuItem>
            <SidebarSeparator className="mx-0" />
            <SidebarMenuItem>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <SidebarMenuButton
                    size="lg"
                    className="data-[state=open]:bg-sidebar-accent data-[state=open]:text-sidebar-accent-foreground"
                  >
                    <Avatar className="h-8 w-8 rounded-lg shadow-sm border border-border/50">
                      <AvatarFallback className="rounded-lg bg-primary/10 text-primary font-bold text-xs">
                        {user.username.charAt(0).toUpperCase()}
                      </AvatarFallback>
                    </Avatar>
                    <div className="grid flex-1 text-left text-sm leading-tight ml-1">
                      <span className="truncate font-semibold">{user.username}</span>
                      <span className="truncate text-[10px] text-muted-foreground font-medium uppercase">
                        {user.role}
                      </span>
                    </div>
                    <ChevronsUpDown className="ml-auto size-4 opacity-50" />
                  </SidebarMenuButton>
                </DropdownMenuTrigger>
                <DropdownMenuContent
                  className="w-(--radix-dropdown-menu-trigger-width) min-w-56 rounded-xl shadow-2xl"
                  side="top"
                  align="end"
                  sideOffset={8}
                >
                  <DropdownMenuItem
                    onClick={async () => {
                      try {
                        await useAuthStore.getState().logout();
                      } finally {
                        changeSession("/login");
                      }
                    }}
                    className="cursor-pointer font-medium text-destructive focus:bg-destructive/10 focus:text-destructive"
                  >
                    <LogOut className="mr-2 h-4 w-4" />
                    退出登录
                  </DropdownMenuItem>
                  {version && (
                    <>
                      <DropdownMenuSeparator />
                      <DropdownMenuLabel className="text-[10px] text-muted-foreground text-center font-normal">
                        {/^\d/.test(version) ? `v${version}` : version}
                      </DropdownMenuLabel>
                    </>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarFooter>
        <SidebarRail />
      </Sidebar>

      <SidebarInset className="flex flex-col bg-background/50 rounded-tl-2xl overflow-hidden">
        <LayoutHeader />

        {user && !user.has_password && !user.has_passkey && <SecurityBanner />}

        <main className="flex-1 overflow-y-auto overflow-x-hidden [&:has([data-full-page])]:overflow-hidden">
          <div className="h-full mx-auto w-full max-w-[1400px] p-6 lg:p-8 animate-in fade-in slide-in-from-bottom-2 duration-500 [&:has([data-full-page])]:p-0 [&:has([data-full-page])]:max-w-none">
            <Outlet />
          </div>
        </main>
      </SidebarInset>
    </SidebarProvider>
  );
}
