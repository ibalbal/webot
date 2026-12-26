import { useEffect, useRef, useState } from "react";
import { useParams, useNavigate, Link } from "react-router-dom";
import {
  Trash2,
  Bot as BotIcon,
  Cpu,
  Unplug,
  Sparkles,
  Pencil,
  Check,
  X,
  ListChecks,
  MonitorDot,
  Blocks,
  MessageSquare,
  RefreshCw,
  Copy,
  Save,
} from "lucide-react";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import { botDisplayName } from "../lib/api";
import {
  useBot,
  useBotMessages,
  useAvailableModels,
  useDeleteBot,
  useSetBotAI,
  useSetBotAIModel,
  useSetBotAIControl,
  useUpdateBot,
} from "@/hooks/use-bots";
import { useBotSkills, useMenuPreview, useSetBotSkill, useSkills } from "@/hooks/use-skills";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/hooks/use-toast";
import { useInfo, useUser } from "@/hooks/use-auth";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Label } from "@/components/ui/label";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Input } from "@/components/ui/input";
import { BotDiagnosticsPanel } from "../components/bot-diagnostics-panel";
import { useConfirm } from "@/components/ui/confirm-dialog";
import { copyText } from "@/lib/copy-text";

const DEFAULT_MODEL = "__default__";

const FALLBACK_MODE_LABELS: Record<string, string> = {
  ai_router: "AI 智能路由（自然语言识别技能，推荐）",
  menu: "回复技能菜单",
  ai: "转交 AI 自动回复",
  reply: "回复固定文案",
  silent: "静默忽略（不回复）",
};

const KIND_LABELS: Record<string, string> = {
  builtin: "内置",
  http: "HTTP",
  template: "模板",
};

function formatRelativeTime(ts: number) {
  if (!ts) return "—";
  const diff = Math.floor((Date.now() - ts * 1000) / 1000);
  if (diff < 0) return "刚刚";
  if (diff < 60) return `${diff}秒前`;
  if (diff < 3600) return `${Math.floor(diff / 60)}分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}小时前`;
  return `${Math.floor(diff / 86400)}天前`;
}

export function BotDetailPage() {
  const { id = "" } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const { toast } = useToast();
  const { confirm, ConfirmDialog } = useConfirm();

  const { data: bot, isLoading: loading } = useBot(id);
  const { data: availableModels = [] } = useAvailableModels();
  const { data: serverInfo } = useInfo();
  const { data: currentUser } = useUser();

  const updateBotMutation = useUpdateBot();
  const deleteBotMutation = useDeleteBot();
  const setAIMutation = useSetBotAI();
  const setAIModelMutation = useSetBotAIModel();
  const setAIControlMutation = useSetBotAIControl();

  const [isDeleting, setIsDeleting] = useState(false);
  const [editingDisplayName, setEditingDisplayName] = useState(false);
  const [displayNameDraft, setDisplayNameDraft] = useState("");
  const deleteInFlightRef = useRef(false);

  const handleDeleteBot = async () => {
    if (!bot || deleteInFlightRef.current) return;

    const finishDelete = () => {
      deleteInFlightRef.current = false;
      setIsDeleting(false);
    };

    deleteInFlightRef.current = true;
    setIsDeleting(true);

    try {
      const ok = await confirm({
        title: "删除确认",
        description: "确定要删除此账号？相关的技能响应和 AI 控制将停止工作。",
        confirmText: "删除",
        variant: "destructive",
      });
      if (!ok) {
        finishDelete();
        return;
      }

      deleteBotMutation.mutate(bot.id, {
        onSuccess: () => {
          toast({ title: "已删除账号" });
          navigate("/dashboard/accounts");
        },
        onError: (err) => {
          toast({ variant: "destructive", title: "删除失败", description: err.message });
        },
        onSettled: finishDelete,
      });
    } catch {
      finishDelete();
    }
  };

  const handleAutoRenewalChange = (hours: number) => {
    if (!bot) return;
    updateBotMutation.mutate(
      { id: bot.id, data: { reminder_hours: hours } },
      {
        onSuccess: () => toast({ title: "已保存" }),
        onError: (e) =>
          toast({ variant: "destructive", title: "保存失败", description: e.message }),
      },
    );
  };

  if (loading) {
    return (
      <div className="space-y-6">
        <Skeleton className="h-20 w-full rounded-3xl" />
        <Skeleton className="h-96 w-full rounded-3xl" />
      </div>
    );
  }

  if (!bot) {
    return (
      <div className="py-20 text-center space-y-4">
        <Unplug className="h-12 w-12 mx-auto opacity-20" />
        <p className="font-bold">未找到账号</p>
        <Button variant="link" asChild>
          <Link to="/dashboard/accounts">返回列表</Link>
        </Button>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-6 h-full">
      {ConfirmDialog}

      {/* Entity Banner */}
      <div className="flex flex-col md:flex-row md:items-start justify-between gap-6">
        <div className="flex items-center gap-4">
          <div className="h-14 w-14 rounded-2xl bg-primary/10 flex items-center justify-center text-primary border border-primary/20 shrink-0">
            <BotIcon className="h-7 w-7" />
          </div>
          <div className="space-y-1">
            <div className="flex items-center gap-2 flex-wrap">
              {editingDisplayName ? (
                <form
                  className="flex items-center gap-1.5"
                  onSubmit={(e) => {
                    e.preventDefault();
                    updateBotMutation.mutate(
                      { id: bot.id, data: { display_name: displayNameDraft } },
                      {
                        onSuccess: () => {
                          toast({ title: "已保存" });
                          setEditingDisplayName(false);
                        },
                        onError: (err) =>
                          toast({
                            variant: "destructive",
                            title: "保存失败",
                            description: err.message,
                          }),
                      },
                    );
                  }}
                >
                  <Input
                    autoFocus
                    className="h-8 w-48 text-lg font-bold"
                    value={displayNameDraft}
                    onChange={(e) => setDisplayNameDraft(e.target.value)}
                    placeholder={bot.name}
                  />
                  <Button type="submit" variant="ghost" size="icon-sm">
                    <Check className="h-4 w-4" />
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    onClick={() => setEditingDisplayName(false)}
                  >
                    <X className="h-4 w-4" />
                  </Button>
                </form>
              ) : (
                <div className="flex items-center gap-1.5 group/name">
                  <h1 className="text-2xl font-bold tracking-tight">{botDisplayName(bot)}</h1>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    className="opacity-0 group-hover/name:opacity-100 transition-opacity"
                    onClick={() => {
                      setDisplayNameDraft(bot.display_name || "");
                      setEditingDisplayName(true);
                    }}
                  >
                    <Pencil className="h-3.5 w-3.5" />
                  </Button>
                </div>
              )}
              <Badge variant={bot.status === "connected" ? "default" : "destructive"}>
                {bot.status === "connected"
                  ? "运行中"
                  : bot.status === "session_expired"
                    ? "授权过期"
                    : "离线"}
              </Badge>
              {bot.can_send === false ? (
                <Badge variant="outline" className="text-orange-600 border-orange-300">
                  不可发送
                </Badge>
              ) : null}
            </div>
            <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <Cpu className="h-3 w-3" />
              <span className="capitalize">{bot.provider}</span>
              <span className="opacity-40">·</span>
              <span className="font-mono">{bot.id.slice(0, 12)}…</span>
            </div>
            {bot.send_disabled_reason ? (
              <p className="text-xs text-orange-600">{bot.send_disabled_reason}</p>
            ) : null}
          </div>
        </div>

        {/* Actions */}
        <div className="flex items-center gap-2 flex-wrap shrink-0">
          <Button variant="outline" size="sm" asChild>
            <Link to={`/dashboard/accounts/${id}/ai-control`}>
              <MonitorDot className="h-3.5 w-3.5" />
              AI 控制
            </Link>
          </Button>
          <Button variant="outline" size="sm" asChild>
            <Link to={`/dashboard/accounts/${id}/send-jobs`}>
              <ListChecks className="h-3.5 w-3.5" />
              发送任务
            </Link>
          </Button>

          <Separator orientation="vertical" className="h-6 mx-1" />

          {/* AI Control quick toggle */}
          <div className="flex items-center gap-1.5">
            <Label
              htmlFor={`ai-control-toggle-${id}`}
              className="text-xs text-muted-foreground flex items-center gap-1.5 cursor-pointer"
            >
              <MonitorDot className="h-3.5 w-3.5 text-primary" />
              AI 控制开关
            </Label>
            <Switch
              id={`ai-control-toggle-${id}`}
              checked={bot.ai_control_enabled || false}
              disabled={setAIControlMutation.isPending}
              onCheckedChange={(enabled) => {
                setAIControlMutation.mutate(
                  { botId: id, enabled },
                  {
                    onSuccess: () =>
                      toast({ title: enabled ? "AI 控制已开启" : "AI 控制已关闭" }),
                    onError: (err) =>
                      toast({
                        variant: "destructive",
                        title: "操作失败",
                        description: err.message,
                      }),
                  },
                );
              }}
            />
          </div>

          <Separator orientation="vertical" className="h-6 mx-1" />

          {/* AI reply toggle */}
          <div className="flex items-center gap-1.5">
            <Label
              htmlFor={`ai-toggle-${id}`}
              className="text-xs text-muted-foreground flex items-center gap-1.5 cursor-pointer"
            >
              <Sparkles className="h-3.5 w-3.5 text-primary" />
              AI 回复
            </Label>
            <Switch
              id={`ai-toggle-${id}`}
              checked={bot.ai_enabled || false}
              onCheckedChange={(enabled) => {
                setAIMutation.mutate(
                  { botId: id, enabled },
                  {
                    onSuccess: () =>
                      toast({
                        title: enabled
                          ? serverInfo?.ai === false
                            ? "AI 开关已开启，模型服务尚未配置"
                            : "AI 回复已开启"
                          : "AI 回复已关闭",
                      }),
                    onError: (err) =>
                      toast({
                        variant: "destructive",
                        title: "操作失败",
                        description: err.message,
                      }),
                  },
                );
              }}
            />
          </div>

          {bot.ai_enabled && serverInfo?.ai === false && (
            <p role="status" className="w-full text-sm text-amber-900 dark:text-amber-200">
              AI 回复暂不可用：尚未配置模型服务的 API Key。
              {currentUser?.role === "admin" || currentUser?.role === "superadmin" ? (
                <Link
                  to="/dashboard/settings/ai"
                  className="ml-1 underline underline-offset-4"
                >
                  前往 AI 配置
                </Link>
              ) : (
                "请联系管理员完成配置。"
              )}
            </p>
          )}

          {bot.ai_enabled && availableModels.length > 0 && (
            <div className="flex items-center gap-1.5">
              <Label className="text-xs font-bold uppercase text-muted-foreground">模型</Label>
              <Select
                value={bot.ai_model || DEFAULT_MODEL}
                onValueChange={(val) => {
                  const model = val === DEFAULT_MODEL ? "" : val;
                  setAIModelMutation.mutate(
                    { botId: id, model },
                    {
                      onSuccess: () =>
                        toast({ title: model ? `已切换到模型：${model}` : "已恢复全局默认模型" }),
                      onError: (err) =>
                        toast({
                          variant: "destructive",
                          title: "操作失败",
                          description: err.message,
                        }),
                    },
                  );
                }}
              >
                <SelectTrigger className="h-7 text-xs w-48">
                  <SelectValue placeholder="使用全局默认" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={DEFAULT_MODEL}>使用全局默认</SelectItem>
                  {availableModels.filter(Boolean).map((m) => (
                    <SelectItem key={m} value={m}>
                      {m}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          )}

          <Separator orientation="vertical" className="h-6 mx-1" />

          {/* Expiry reminder */}
          <div className="flex items-center gap-1.5">
            <span className="text-xs text-muted-foreground">到期提醒</span>
            <Select
              value={String(bot.reminder_hours || 0)}
              onValueChange={(v) => handleAutoRenewalChange(Number(v))}
            >
              <SelectTrigger className="h-7 w-28 text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="0">关闭提醒</SelectItem>
                <SelectItem value="23">到期前 1 小时提醒</SelectItem>
                <SelectItem value="22">到期前 2 小时提醒</SelectItem>
              </SelectContent>
            </Select>
            {bot.reminder_hours > 0 && (
              <Tooltip>
                <TooltipTrigger asChild>
                  <span className="text-[10px] text-muted-foreground/60 cursor-help">
                    {bot.last_reminded_at
                      ? `上次 ${formatRelativeTime(bot.last_reminded_at)}`
                      : "尚未提醒"}
                  </span>
                </TooltipTrigger>
                <TooltipContent side="bottom" className="text-xs space-y-1">
                  <p>微信 24 小时窗口目前不能静默自动续期，系统会在到期前提醒你回一条消息。</p>
                  <p>
                    上次消息：
                    {bot.last_msg_at ? new Date(bot.last_msg_at * 1000).toLocaleString() : "无"}
                  </p>
                  <p>
                    上次提醒：
                    {bot.last_reminded_at
                      ? new Date(bot.last_reminded_at * 1000).toLocaleString()
                      : "无"}
                  </p>
                </TooltipContent>
              </Tooltip>
            )}
          </div>

          <Separator orientation="vertical" className="h-6 mx-1" />

          <Button variant="outline" size="sm" asChild>
            <Link to="/dashboard/accounts">返回列表</Link>
          </Button>
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="destructive"
                size="icon-sm"
                aria-label="删除账号"
                disabled={isDeleting}
                onClick={() => void handleDeleteBot()}
              >
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </TooltipTrigger>
            <TooltipContent>删除账号</TooltipContent>
          </Tooltip>
        </div>
      </div>

      <BotDiagnosticsPanel botId={id} />

      <Tabs defaultValue="menu" className="space-y-4">
        <TabsList>
          <TabsTrigger value="menu">菜单与兜底设置</TabsTrigger>
          <TabsTrigger value="skills">
            <Blocks className="h-3.5 w-3.5 mr-1.5" />
            本账号技能
          </TabsTrigger>
          <TabsTrigger value="messages">
            <MessageSquare className="h-3.5 w-3.5 mr-1.5" />
            最近消息
          </TabsTrigger>
        </TabsList>

        <TabsContent value="menu" className="m-0">
          <BotMenuFallbackCard bot={bot} />
        </TabsContent>

        <TabsContent value="skills" className="m-0">
          <BotSkillsSection botId={bot.id} />
        </TabsContent>

        <TabsContent value="messages" className="m-0">
          <BotMessagesSection botId={bot.id} />
        </TabsContent>
      </Tabs>
    </div>
  );
}

function BotMenuFallbackCard({ bot }: { bot: NonNullable<ReturnType<typeof useBot>["data"]> }) {
  const updateBotMutation = useUpdateBot();
  const { data: preview, refetch: refetchPreview, isFetching } = useMenuPreview(bot.id, "free");
  const { toast } = useToast();

  const [menuHeader, setMenuHeader] = useState(bot.menu_header ?? "");
  const [menuFooter, setMenuFooter] = useState(bot.menu_footer ?? "");
  const [fallbackMode, setFallbackMode] = useState(bot.fallback_mode || "menu");
  const [fallbackReply, setFallbackReply] = useState(bot.fallback_reply ?? "");

  useEffect(() => {
    setMenuHeader(bot.menu_header ?? "");
    setMenuFooter(bot.menu_footer ?? "");
    setFallbackMode(bot.fallback_mode || "menu");
    setFallbackReply(bot.fallback_reply ?? "");
  }, [bot.id, bot.menu_header, bot.menu_footer, bot.fallback_mode, bot.fallback_reply]);

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    updateBotMutation.mutate(
      {
        id: bot.id,
        data: {
          menu_header: menuHeader,
          menu_footer: menuFooter,
          fallback_mode: fallbackMode,
          fallback_reply: fallbackReply,
        },
      },
      {
        onSuccess: () => {
          toast({ title: "菜单与兜底配置已保存" });
          void refetchPreview();
        },
        onError: (err) =>
          toast({ variant: "destructive", title: "保存失败", description: err.message }),
      },
    );
  };

  return (
    <div className="grid gap-6 lg:grid-cols-5">
      <Card className="lg:col-span-3 border-border/50">
        <CardHeader>
          <CardTitle className="text-base">菜单文案与未命中兜底策略</CardTitle>
          <CardDescription>
            自定义微信用户触发「菜单」时的顶部/底部文案，以及消息未命中任何技能时的默认处理方式。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={handleSave} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="menu-header">菜单顶部文案（menu_header）</Label>
              <Textarea
                id="menu-header"
                rows={3}
                value={menuHeader}
                onChange={(e) => setMenuHeader(e.target.value)}
                placeholder="例如：欢迎使用智能助手，回复对应指令即可使用以下功能："
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="menu-footer">菜单底部文案（menu_footer）</Label>
              <Textarea
                id="menu-footer"
                rows={2}
                value={menuFooter}
                onChange={(e) => setMenuFooter(e.target.value)}
                placeholder="例如：回复「兑换 卡密」可激活会员或积分，有问题请联系管理员。"
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="fallback-mode">未命中技能兜底模式（fallback_mode）</Label>
              <Select value={fallbackMode} onValueChange={setFallbackMode}>
                <SelectTrigger id="fallback-mode">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Object.entries(FALLBACK_MODE_LABELS).map(([k, label]) => (
                    <SelectItem key={k} value={k}>
                      {label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <p className="text-xs text-muted-foreground">
                选择「AI 智能路由」后，用户直接说自然语言即可自动匹配技能并提取参数，并自动沉淀微调训练数据。
              </p>
            </div>

            {fallbackMode === "reply" && (
              <div className="space-y-1.5">
                <Label htmlFor="fallback-reply">固定兜底回复内容（fallback_reply）</Label>
                <Textarea
                  id="fallback-reply"
                  rows={3}
                  value={fallbackReply}
                  onChange={(e) => setFallbackReply(e.target.value)}
                  placeholder="例如：暂未识别该指令，请回复「菜单」查看支持的功能列表。"
                />
              </div>
            )}

            <div className="flex justify-end pt-2">
              <Button type="submit" disabled={updateBotMutation.isPending}>
                <Save className="h-4 w-4 mr-1.5" />
                {updateBotMutation.isPending ? "保存中…" : "保存配置"}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>

      <Card className="lg:col-span-2 border-border/50">
        <CardHeader className="pb-3 flex flex-row items-center justify-between space-y-0">
          <div>
            <CardTitle className="text-base">菜单实时预览</CardTitle>
            <CardDescription className="text-xs">普通用户视角</CardDescription>
          </div>
          <Button
            variant="ghost"
            size="icon-sm"
            onClick={() => void refetchPreview()}
            disabled={isFetching}
            aria-label="刷新菜单预览"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${isFetching ? "animate-spin" : ""}`} />
          </Button>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="rounded-2xl bg-muted/40 border p-4">
            <pre className="text-xs leading-relaxed whitespace-pre-wrap break-words font-sans">
              {preview?.menu || "保存配置或前往「技能菜单」启用技能后可查看实时菜单预览。"}
            </pre>
          </div>
          <Button variant="outline" size="sm" className="w-full" asChild>
            <Link to="/dashboard/skills">前往技能菜单切换角色预览</Link>
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}

function BotSkillsSection({ botId }: { botId: string }) {
  const { data: globalSkills = [], isLoading: skillsLoading } = useSkills();
  const { data: botSkills = [], isLoading: bindingsLoading } = useBotSkills(botId);
  const setBotSkillMutation = useSetBotSkill();
  const { toast } = useToast();

  const bindingMap = new Map(botSkills.map((b) => [b.skill_id, b]));

  if (skillsLoading || bindingsLoading) {
    return <Skeleton className="h-48 w-full rounded-xl" />;
  }

  return (
    <Card className="border-border/50">
      <CardHeader className="flex flex-row items-center justify-between gap-4 space-y-0">
        <div>
          <CardTitle className="text-base">本账号技能开关</CardTitle>
          <CardDescription>
            选择当前微信账号启用的技能，更改会立即同步到微信文本菜单。
          </CardDescription>
        </div>
        <Button variant="outline" size="sm" asChild>
          <Link to="/dashboard/skills">管理全部技能</Link>
        </Button>
      </CardHeader>
      <CardContent>
        {globalSkills.length === 0 ? (
          <div className="text-center py-12 border border-dashed rounded-xl space-y-3">
            <Blocks className="h-8 w-8 mx-auto text-muted-foreground/40" />
            <p className="text-sm text-muted-foreground">尚未创建任何技能</p>
            <Button variant="outline" size="sm" asChild>
              <Link to="/dashboard/skills">前往技能菜单新建</Link>
            </Button>
          </div>
        ) : (
          <div className="divide-y rounded-xl border">
            {globalSkills.map((skill) => {
              const binding = bindingMap.get(skill.id);
              const enabledOnBot = binding ? binding.enabled : skill.enabled;
              return (
                <div
                  key={skill.id}
                  className="flex items-center justify-between gap-4 px-4 py-3.5"
                >
                  <div className="min-w-0 space-y-0.5">
                    <div className="flex items-center gap-2 flex-wrap">
                      <span className="font-medium text-sm">{skill.name}</span>
                      <Badge variant="outline" className="text-[10px]">
                        {KIND_LABELS[skill.kind] || skill.kind}
                      </Badge>
                      <Badge variant="secondary" className="text-[10px]">
                        {skill.category}
                      </Badge>
                      {!skill.enabled && (
                        <Badge variant="outline" className="text-[10px] text-muted-foreground">
                          技能已停用
                        </Badge>
                      )}
                    </div>
                    <p className="text-xs text-muted-foreground line-clamp-1">
                      {skill.description || skill.usage_hint || "暂无说明"}
                    </p>
                  </div>
                  <Switch
                    aria-label={`切换技能 ${skill.name}`}
                    checked={enabledOnBot}
                    disabled={!skill.enabled || setBotSkillMutation.isPending}
                    onCheckedChange={(checked) => {
                      setBotSkillMutation.mutate(
                        { botId, skillId: skill.id, enabled: checked },
                        {
                          onSuccess: () =>
                            toast({
                              title: checked
                                ? `已为此账号启用「${skill.name}」`
                                : `已为此账号关闭「${skill.name}」`,
                            }),
                          onError: (err) =>
                            toast({
                              variant: "destructive",
                              title: "操作失败",
                              description: err.message,
                            }),
                        },
                      );
                    }}
                  />
                </div>
              );
            })}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

type RecentMessage = {
  id?: string | number;
  direction?: string;
  from_user_id?: string;
  to_user_id?: string;
  created_at?: number;
  item_list?: { type?: string; text?: string; file_name?: string }[];
  // Older records use flat fields.
  sender_id?: string;
  from_user?: string;
  peer_id?: string;
  is_self?: boolean;
  timestamp?: number;
  content?: string;
  text?: string;
  msg_type?: string;
};

const mediaLabels: Record<string, string> = {
  image: "图片",
  video: "视频",
  voice: "语音",
  file: "文件",
};

function recentMessageText(msg: RecentMessage) {
  if (Array.isArray(msg.item_list) && msg.item_list.length) {
    return msg.item_list
      .map((item) => item?.text || item?.file_name || `[${mediaLabels[item?.type ?? ""] || "媒体消息"}]`)
      .join("\n");
  }
  return msg.content || msg.text || `[${msg.msg_type || "媒体消息"}]`;
}

function BotMessagesSection({ botId }: { botId: string }) {
  const { data, isLoading, isFetching, refetch } = useBotMessages(botId, 30);
  const { toast } = useToast();
  const messages = data?.messages || [];

  return (
    <Card className="border-border/50">
      <CardHeader className="flex flex-row items-center justify-between gap-4 space-y-0">
        <div>
          <CardTitle className="text-base">最近消息记录</CardTitle>
          <CardDescription>
            展示最近 30 条收发消息。复制收到消息的 sender_id，可用作 HTTP API 的 to 参数，也可用于会员管理或 AI 控制授权。
          </CardDescription>
        </div>
        <Button variant="outline" size="sm" onClick={() => void refetch()} disabled={isFetching}>
          <RefreshCw className={`h-3.5 w-3.5 mr-1.5 ${isFetching ? "animate-spin" : ""}`} />
          刷新
        </Button>
      </CardHeader>
      <CardContent>
        {isLoading ? (
          <Skeleton className="h-48 w-full rounded-xl" />
        ) : messages.length === 0 ? (
          <div className="text-center py-12 border border-dashed rounded-xl text-sm text-muted-foreground">
            暂无消息记录
          </div>
        ) : (
          <div className="divide-y rounded-xl border max-h-[480px] overflow-y-auto">
            {messages.map((msg: RecentMessage) => {
              const isOut = msg.direction === "outbound" || msg.direction === "out" || msg.is_self;
              const peer = isOut
                ? msg.to_user_id || msg.peer_id
                : msg.from_user_id || msg.sender_id || msg.from_user || msg.peer_id;
              const ts = msg.created_at || msg.timestamp;
              return (
                <div key={msg.id || `${ts}-${peer}`} className="p-3.5 space-y-1.5 text-sm">
                  <div className="flex items-center justify-between gap-2 flex-wrap text-xs">
                    <div className="flex items-center gap-2 min-w-0">
                      <Badge variant={isOut ? "secondary" : "outline"} className="text-[10px]">
                        {isOut ? "发出" : "收到"}
                      </Badge>
                      {peer && (
                        <span className="font-mono text-muted-foreground break-all select-all">
                          {peer}
                        </span>
                      )}
                      {peer && !isOut && (
                        <button
                          type="button"
                          onClick={async () => {
                            const copied = await copyText(peer);
                            toast(
                              copied
                                ? { title: "已复制 sender_id" }
                                : {
                                    variant: "destructive",
                                    title: "复制失败",
                                    description: "请手动选中消息旁的 sender_id 并复制。",
                                  },
                            );
                          }}
                          className="shrink-0 p-1 text-muted-foreground hover:text-foreground"
                          aria-label={`复制 sender_id ${peer}`}
                          title="点击复制 sender_id"
                        >
                          <Copy className="h-3.5 w-3.5" />
                        </button>
                      )}
                    </div>
                    <span className="text-muted-foreground tabular-nums">
                      {ts ? new Date(ts * 1000).toLocaleString("zh-CN", { hour12: false }) : "—"}
                    </span>
                  </div>
                  <p className="text-sm whitespace-pre-wrap break-words">
                    {recentMessageText(msg)}
                  </p>
                </div>
              );
            })}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
