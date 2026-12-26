import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import {
  Blocks,
  LayoutTemplate,
  Plus,
  Search,
  Play,
  Pencil,
  Trash2,
  RefreshCw,
  Copy,
  Check,
  Eye,
  EyeOff,
  Globe,
  FileText,
  Cpu,
  Lock,
  Crown,
  Users,
  Sparkles,
  AlertCircle,
  Loader2,
  Clock,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useConfirm } from "@/components/ui/confirm-dialog";
import { useAuthStore } from "@/stores/auth-store";
import { SkillTemplates } from "@/components/skill-templates";
import { HttpSendSkill } from "@/components/http-send-skill";
import { RouterStudioPanel } from "@/components/router-studio-panel";
import { useToast } from "@/hooks/use-toast";
import { useBots } from "@/hooks/use-bots";
import {
  useSkills,
  useCreateSkill,
  useUpdateSkill,
  useDeleteSkill,
  useTestSkill,
  useBotSkills,
  useSetBotSkill,
  useMenuPreview,
} from "@/hooks/use-skills";
import { botDisplayName } from "@/lib/api";
import { copyText } from "@/lib/copy-text";
import {
  formatExtraConfig,
  formatTriggerLabel,
  parseExtraConfigJson,
  type Skill,
  type SkillAccessLevel,
  type SkillInput,
  type SkillKind,
  type SkillPreviewRole,
  type SkillTestResponse,
  type SkillTrigger,
  type SkillTriggerMode,
} from "@/lib/skills";

const KIND_META: Record<SkillKind, { label: string; icon: typeof Globe; className: string }> = {
  builtin: {
    label: "内置",
    icon: Cpu,
    className: "border-blue-500/30 bg-blue-500/10 text-blue-600 dark:text-blue-400",
  },
  http: {
    label: "HTTP 接口",
    icon: Globe,
    className: "border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
  },
  template: {
    label: "静态模板",
    icon: FileText,
    className: "border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-400",
  },
};

const ACCESS_META: Record<
  SkillAccessLevel,
  { label: string; icon: typeof Users; className: string }
> = {
  all: { label: "所有用户", icon: Users, className: "" },
  vip: {
    label: "仅 VIP",
    icon: Crown,
    className: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  },
  owner: {
    label: "仅号主",
    icon: Lock,
    className: "border-rose-500/40 bg-rose-500/10 text-rose-700 dark:text-rose-300",
  },
};

const TRIGGER_MODE_LABELS: Record<SkillTriggerMode, string> = {
  slash: "斜杠命令 (/cmd)",
  exact: "精确匹配",
  prefix: "前缀匹配",
  regex: "正则匹配",
};

const ROLE_LABELS: Record<SkillPreviewRole, string> = {
  free: "普通用户",
  vip: "VIP 会员",
  owner: "号主",
};

function emptySkillDraft(): SkillInput {
  return {
    name: "",
    category: "常用工具",
    description: "",
    usage_hint: "",
    kind: "http",
    builtin_key: "",
    triggers: [{ mode: "prefix", pattern: "" }],
    endpoint_url: "",
    secret: "",
    timeout_sec: 15,
    allow_private_net: false,
    extra_config: {},
    template_body: "",
    access_level: "all",
    daily_free_limit: 5,
    vip_daily_limit: 0,
    cost_points: 0,
    deny_reply: "",
    sort_order: 100,
    enabled: true,
    show_in_menu: true,
  };
}

export function SkillsPage() {
  const { data: skills = [], isLoading, isError, refetch } = useSkills();
  const { data: bots = [] } = useBots();
  const updateSkill = useUpdateSkill();
  const deleteSkill = useDeleteSkill();
  const { toast } = useToast();
  const { confirm, ConfirmDialog } = useConfirm();

  const [search, setSearch] = useState("");
  const [kindFilter, setKindFilter] = useState<string>("all");
  const [categoryFilter, setCategoryFilter] = useState<string>("all");
  const [selectedBotId, setSelectedBotId] = useState<string>("");

  const [preset, setPreset] = useState<Partial<SkillInput>>();
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingSkill, setEditingSkill] = useState<Skill | null>(null);
  const [testingSkill, setTestingSkill] = useState<Skill | null>(null);
  const [activeTab, setActiveTab] = useState<string>("library");

  const activeBotId = selectedBotId || bots[0]?.id || "";

  const categories = useMemo(() => {
    const set = new Set<string>(["基础功能"]);
    for (const s of skills) {
      if (s.category) set.add(s.category);
    }
    return [...set];
  }, [skills]);

  // Outbound API access is a permanent operator skill. Keep it out of inbound
  // routing, visitor menus, per-call billing, and editable webhook configuration.
  const showSendSkill =
    (kindFilter === "all" || kindFilter === "builtin") &&
    (categoryFilter === "all" || categoryFilter === "基础功能") &&
    "http api 发送消息 微信通知 机器人 推送 令牌 token 基础功能".includes(search.trim().toLowerCase());

  const filteredSkills = useMemo(() => {
    const q = search.trim().toLowerCase();
    return [...skills]
      .sort((a, b) => a.sort_order - b.sort_order || a.name.localeCompare(b.name))
      .filter((s) => {
        if (kindFilter !== "all" && s.kind !== kindFilter) return false;
        if (categoryFilter !== "all" && s.category !== categoryFilter) return false;
        if (!q) return true;
        return (
          s.name.toLowerCase().includes(q) ||
          s.description.toLowerCase().includes(q) ||
          s.category.toLowerCase().includes(q) ||
          s.usage_hint.toLowerCase().includes(q) ||
          s.triggers.some((t) => t.pattern.toLowerCase().includes(q))
        );
      });
  }, [skills, search, kindFilter, categoryFilter]);

  function openCreate() {
    setPreset(undefined);
    setEditingSkill(null);
    setEditorOpen(true);
  }

  function openEdit(skill: Skill) {
    setPreset(undefined);
    setEditingSkill(skill);
    setEditorOpen(true);
  }

  async function handleDelete(skill: Skill) {
    const ok = await confirm({
      title: `删除技能「${skill.name}」`,
      description: "删除后你的所有机器人都将移除该技能配置，历史调用流水会保留。",
      confirmText: "删除",
      variant: "destructive",
    });
    if (!ok) return;
    deleteSkill.mutate(skill.id, {
      onSuccess: () => toast({ title: "技能已删除" }),
      onError: (e: any) =>
        toast({ variant: "destructive", title: "删除失败", description: e.message }),
    });
  }

  function handleQuickToggle(skill: Skill, enabled: boolean) {
    updateSkill.mutate(
      { id: skill.id, input: { ...skill, enabled } },
      {
        onSuccess: () =>
          toast({ title: enabled ? `已启用「${skill.name}」` : `已停用「${skill.name}」` }),
        onError: (e: any) =>
          toast({ variant: "destructive", title: "更新失败", description: e.message }),
      },
    );
  }

  return (
    <div className="space-y-6">
      {ConfirmDialog}

      {/* Header */}
      <div className="flex items-start justify-between gap-4 flex-wrap">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">技能菜单</h1>
          <p className="text-sm text-muted-foreground mt-0.5">
            接入微信消息发送 API，从模板创建技能，为每个机器人配置菜单和触发规则。
          </p>
        </div>
        {activeTab === "library" && (
          <div className="flex items-center gap-2 shrink-0">
            <Button variant="outline" size="sm" onClick={() => void refetch()}>
              <RefreshCw className="h-3.5 w-3.5 mr-1.5" />
              刷新
            </Button>
            <Button size="sm" onClick={openCreate}>
              <Plus className="h-4 w-4 mr-1.5" />
              新建技能
            </Button>
          </div>
        )}
      </div>

      <Tabs value={activeTab} onValueChange={setActiveTab} className="space-y-6">
        <TabsList className="h-auto max-w-full flex-wrap justify-start bg-muted/50 p-1">
          <TabsTrigger value="library" className="px-4 gap-1.5">
            <Blocks className="h-3.5 w-3.5" />
            技能库与菜单
          </TabsTrigger>
          <TabsTrigger value="templates" className="px-4 gap-1.5">
            <LayoutTemplate className="size-3.5" />
            技能模板库
          </TabsTrigger>
          <TabsTrigger value="router" className="px-4 gap-1.5">
            <Sparkles className="h-3.5 w-3.5" />
            自然语言路由测试 &amp; 训练数据
          </TabsTrigger>
        </TabsList>

        <TabsContent value="library" className="m-0 space-y-6">
          {isError && (
            <div
              role="alert"
              className="flex items-center justify-between gap-3 p-4 rounded-lg border border-destructive/30 bg-destructive/5 text-sm"
            >
              <span>无法加载技能列表，请稍后重试。</span>
              <Button size="sm" variant="outline" onClick={() => void refetch()}>
                重试
              </Button>
            </div>
          )}

          <div className="grid gap-6 lg:grid-cols-12 items-start">
        {/* Main Column: Global Skills List */}
        <div className="lg:col-span-8 space-y-4 min-w-0">
          {/* Filters */}
          <div className="flex flex-col sm:flex-row gap-2.5">
            <div className="relative flex-1">
              <Search className="absolute left-3 top-2.5 h-4 w-4 text-muted-foreground" />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="搜索技能名称、触发词或分类..."
                className="pl-9 h-9"
              />
            </div>
            <Select value={kindFilter} onValueChange={setKindFilter}>
              <SelectTrigger className="w-full sm:w-36 h-9">
                <SelectValue placeholder="类型" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">全部类型</SelectItem>
                <SelectItem value="builtin">内置技能</SelectItem>
                <SelectItem value="http">HTTP 接口</SelectItem>
                <SelectItem value="template">静态模板</SelectItem>
              </SelectContent>
            </Select>
            <Select value={categoryFilter} onValueChange={setCategoryFilter}>
              <SelectTrigger className="w-full sm:w-36 h-9">
                <SelectValue placeholder="分类" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">全部分类</SelectItem>
                {categories.map((cat) => (
                  <SelectItem key={cat} value={cat}>
                    {cat}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          {showSendSkill && <HttpSendSkill bots={bots} defaultBotId={activeBotId} />}

          {isLoading ? (
            <div className="space-y-3">
              {[1, 2, 3].map((i) => (
                <Skeleton key={i} className="h-32 w-full rounded-xl" />
              ))}
            </div>
          ) : filteredSkills.length === 0 && showSendSkill ? null : filteredSkills.length === 0 ? (
            <div className="rounded-2xl border-2 border-dashed py-16 px-6 text-center space-y-3 bg-muted/5">
              <Blocks className="h-10 w-10 mx-auto text-muted-foreground/40" />
              <h3 className="text-base font-semibold">
                {skills.length === 0 ? "还没有创建自定义技能" : "没有匹配的技能"}
              </h3>
              <p className="text-xs text-muted-foreground max-w-md mx-auto">
                {skills.length === 0
                  ? "你可以接入 HTTP Webhook 接口，或创建静态文本模板技能，快速构建微信菜单服务。"
                  : "尝试调整搜索词或筛选条件。"}
              </p>
              {skills.length === 0 && (
                <Button size="sm" onClick={openCreate}>
                  <Plus className="h-4 w-4 mr-1.5" />
                  创建第一个技能
                </Button>
              )}
            </div>
          ) : (
            <div className="space-y-3">
              {filteredSkills.map((skill) => {
                const kindMeta = KIND_META[skill.kind] || KIND_META.http;
                const accessMeta = ACCESS_META[skill.access_level] || ACCESS_META.all;
                const KindIcon = kindMeta.icon;
                const AccessIcon = accessMeta.icon;
                return (
                  <Card
                    key={skill.id}
                    className={`border-border/60 transition-all ${
                      skill.enabled ? "bg-card/80 hover:border-primary/30" : "bg-muted/20 opacity-75"
                    }`}
                  >
                    <CardContent className="p-4 sm:p-5 space-y-3">
                      <div className="flex items-start justify-between gap-3">
                        <div className="min-w-0 space-y-1">
                          <div className="flex items-center gap-2 flex-wrap">
                            <h3 className="font-semibold text-base leading-tight">{skill.name}</h3>
                            <Badge variant="outline" className={`text-[10px] gap-1 ${kindMeta.className}`}>
                              <KindIcon className="h-3 w-3" />
                              {kindMeta.label}
                            </Badge>
                            <Badge variant="secondary" className="text-[10px]">
                              {skill.category}
                            </Badge>
                            <Badge variant="outline" className={`text-[10px] gap-1 ${accessMeta.className}`}>
                              <AccessIcon className="h-3 w-3" />
                              {accessMeta.label}
                            </Badge>
                            {!skill.show_in_menu && (
                              <Badge variant="outline" className="text-[10px] text-muted-foreground">
                                菜单隐藏
                              </Badge>
                            )}
                          </div>
                          {skill.description && (
                            <p className="text-xs text-muted-foreground line-clamp-2">
                              {skill.description}
                            </p>
                          )}
                        </div>
                        <div className="flex items-center gap-2 shrink-0">
                          <Switch
                            aria-label={`启用技能 ${skill.name}`}
                            disabled={skill.can_edit === false}
                            checked={skill.enabled}
                            onCheckedChange={(checked) => handleQuickToggle(skill, checked)}
                          />
                        </div>
                      </div>

                      {/* Triggers & Quota Row */}
                      <div className="flex flex-wrap items-center gap-1.5 text-xs">
                        {skill.triggers.length > 0 ? (
                          skill.triggers.map((t, idx) => (
                            <code
                              key={`${t.mode}-${t.pattern}-${idx}`}
                              className="px-2 py-0.5 rounded-md bg-muted border border-border/60 font-mono text-[11px]"
                            >
                              {formatTriggerLabel(t)}
                            </code>
                          ))
                        ) : (
                          <span className="text-muted-foreground/70">未配置触发词</span>
                        )}
                        {skill.usage_hint && (
                          <span className="text-muted-foreground ml-1">· 用法：{skill.usage_hint}</span>
                        )}
                      </div>

                      {/* Footer Meta & Actions */}
                      <div className="pt-2.5 border-t border-border/40 flex items-center justify-between gap-3 flex-wrap">
                        <div className="flex items-center gap-3 flex-wrap text-[11px] text-muted-foreground tabular-nums">
                          <span>
                            免费额度：{skill.daily_free_limit > 0 ? `${skill.daily_free_limit} 次/日` : "不限/按积分"}
                          </span>
                          <span>
                            VIP 额度：{skill.vip_daily_limit > 0 ? `${skill.vip_daily_limit} 次/日` : "不限"}
                          </span>
                          <span>
                            积分消耗：{skill.cost_points > 0 ? `${skill.cost_points} 积分/次` : "0"}
                          </span>
                          <span>排序：{skill.sort_order}</span>
                        </div>
                        <div className="flex items-center gap-1.5">
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-7 px-2.5 text-xs gap-1"
                            onClick={() => setTestingSkill(skill)}
                          >
                            <Play className="h-3 w-3 text-primary" />
                            在线测试
                          </Button>
                          {skill.can_edit !== false && <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 px-2 text-xs gap-1"
                            onClick={() => openEdit(skill)}
                          >
                            <Pencil className="h-3 w-3" />
                            编辑
                          </Button>}
                          {skill.can_edit !== false && skill.kind !== "builtin" && (
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              aria-label={`删除技能 ${skill.name}`}
                              className="h-7 w-7 text-muted-foreground hover:text-destructive"
                              onClick={() => void handleDelete(skill)}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          )}
                        </div>
                      </div>
                    </CardContent>
                  </Card>
                );
              })}
            </div>
          )}
        </div>

        {/* Right Sticky Panel: Bot Binding & WeChat Menu Preview */}
        <div className="lg:col-span-4 space-y-4 lg:sticky lg:top-20">
          <BotMenuAndBindingPanel
            bots={bots}
            skills={skills}
            botId={activeBotId}
            onSelectBot={setSelectedBotId}
          />
        </div>
      </div>
        </TabsContent>

        <TabsContent value="templates" className="m-0">
          <SkillTemplates skills={skills} onUse={(draft) => {
            setEditingSkill(null);
            setPreset(draft);
            setEditorOpen(true);
          }} />
        </TabsContent>
        <TabsContent value="router" className="m-0">
          <RouterStudioPanel bots={bots} skills={skills} defaultBotId={activeBotId} />
        </TabsContent>
      </Tabs>

      {/* Create / Edit Dialog */}
      <SkillFormDialog
        open={editorOpen}
        skill={editingSkill}
        preset={preset}
        onCreated={() => {
          setActiveTab("library");
          setSearch("");
          setCategoryFilter("all");
          setKindFilter("all");
        }}
        onOpenChange={setEditorOpen}
      />

      {/* Online Simulator Dialog */}
      <SkillSimulatorDialog
        skill={testingSkill}
        onOpenChange={(open) => {
          if (!open) setTestingSkill(null);
        }}
      />
    </div>
  );
}

function BotMenuAndBindingPanel({
  bots,
  skills,
  botId,
  onSelectBot,
}: {
  bots: Array<{ id: string; name: string; display_name: string }>;
  skills: Skill[];
  botId: string;
  onSelectBot: (id: string) => void;
}) {
  const [role, setRole] = useState<SkillPreviewRole>("free");
  const [copied, setCopied] = useState(false);
  const { toast } = useToast();

  const { data: preview, isLoading: previewLoading, isFetching, refetch } = useMenuPreview(
    botId,
    role,
  );
  const { data: botSkills = [] } = useBotSkills(botId);
  const setBotSkill = useSetBotSkill();

  const bindingMap = new Map(botSkills.map((b) => [b.skill_id, b]));

  async function handleCopyMenu() {
    if (!preview?.menu) return;
    const ok = await copyText(preview.menu);
    if (ok) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    }
  }

  return (
    <Card className="border-border/60">
      <CardHeader className="pb-3 space-y-3">
        <div className="flex items-center justify-between gap-2">
          <div>
            <CardTitle className="text-base">微信菜单预览与绑定</CardTitle>
            <CardDescription className="text-xs">
              按角色查看微信端收到的真实文本菜单
            </CardDescription>
          </div>
          {botId && (
            <Button
              variant="ghost"
              size="icon-sm"
              onClick={() => void refetch()}
              disabled={isFetching}
              aria-label="刷新预览"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${isFetching ? "animate-spin" : ""}`} />
            </Button>
          )}
        </div>

        {bots.length === 0 ? (
          <div className="rounded-lg border border-dashed p-4 text-center space-y-2">
            <p className="text-xs text-muted-foreground">尚未绑定微信账号</p>
            <Button variant="outline" size="sm" asChild>
              <Link to="/dashboard/accounts">去绑定账号</Link>
            </Button>
          </div>
        ) : (
          <div className="space-y-1.5">
            <Label htmlFor="menu-preview-bot" className="text-xs text-muted-foreground">
              选择预览账号
            </Label>
            <Select value={botId} onValueChange={onSelectBot}>
              <SelectTrigger id="menu-preview-bot" className="h-9 text-xs">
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
        )}
      </CardHeader>

      {botId && (
        <CardContent className="pt-0 space-y-4">
          <Tabs defaultValue="preview" className="space-y-3">
            <TabsList className="grid grid-cols-2 w-full">
              <TabsTrigger value="preview" className="text-xs">
                菜单预览
              </TabsTrigger>
              <TabsTrigger value="bindings" className="text-xs">
                账号开关（{skills.length}）
              </TabsTrigger>
            </TabsList>

            <TabsContent value="preview" className="m-0 space-y-3">
              <div className="flex items-center gap-1.5">
                {(["free", "vip", "owner"] as const).map((r) => (
                  <Button
                    key={r}
                    type="button"
                    size="sm"
                    variant={role === r ? "default" : "outline"}
                    className="h-7 px-2.5 text-xs flex-1"
                    onClick={() => setRole(r)}
                  >
                    {ROLE_LABELS[r]}
                  </Button>
                ))}
              </div>

              <div className="rounded-2xl border bg-emerald-500/[0.04] dark:bg-emerald-500/[0.06] p-4 space-y-2">
                <div className="flex items-center justify-between text-[11px] text-muted-foreground">
                  <span className="flex items-center gap-1">
                    <Sparkles className="h-3 w-3 text-primary" />
                    微信回复效果（{ROLE_LABELS[role]}）
                  </span>
                  <button
                    type="button"
                    onClick={() => void handleCopyMenu()}
                    className="inline-flex items-center gap-1 hover:text-foreground"
                  >
                    {copied ? <Check className="h-3 w-3 text-primary" /> : <Copy className="h-3 w-3" />}
                    {copied ? "已复制" : "复制"}
                  </button>
                </div>
                {previewLoading ? (
                  <Skeleton className="h-36 w-full" />
                ) : (
                  <pre className="text-xs leading-relaxed whitespace-pre-wrap break-words font-sans text-foreground min-h-[120px]">
                    {preview?.menu || "当前角色下暂无可展示的菜单项。"}
                  </pre>
                )}
              </div>
            </TabsContent>

            <TabsContent value="bindings" className="m-0 space-y-2">
              {skills.length === 0 ? (
                <p className="text-xs text-muted-foreground text-center py-6">暂无可用技能</p>
              ) : (
                <div className="divide-y rounded-xl border max-h-[380px] overflow-y-auto">
                  {skills.map((skill) => {
                    const binding = bindingMap.get(skill.id);
                    const checked = binding ? binding.enabled : skill.enabled;
                    return (
                      <div
                        key={skill.id}
                        className="flex items-center justify-between gap-2 px-3 py-2.5 text-xs"
                      >
                        <div className="min-w-0">
                          <p className="font-medium truncate">{skill.name}</p>
                          <p className="text-[11px] text-muted-foreground truncate">
                            {skill.category} · {ACCESS_META[skill.access_level]?.label}
                          </p>
                        </div>
                        <Switch
                          aria-label={`绑定 ${skill.name}`}
                          checked={checked}
                          disabled={!skill.enabled || setBotSkill.isPending}
                          onCheckedChange={(enabled) => {
                            setBotSkill.mutate(
                              { botId, skillId: skill.id, enabled },
                              {
                                onError: (e: any) =>
                                  toast({
                                    variant: "destructive",
                                    title: "更新绑定失败",
                                    description: e.message,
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
            </TabsContent>
          </Tabs>
        </CardContent>
      )}
    </Card>
  );
}

export function SkillFormDialog({
  open,
  skill,
  preset,
  onCreated,
  onOpenChange,
}: {
  open: boolean;
  preset?: Partial<SkillInput>;
  onCreated?: () => void;
  skill: Skill | null;
  onOpenChange: (open: boolean) => void;
}) {
  const role = useAuthStore((s) => s.user?.role);
  const admin = role === "admin" || role === "superadmin";
  const createSkill = useCreateSkill();
  const updateSkill = useUpdateSkill();
  const { toast } = useToast();

  const [draft, setDraft] = useState<SkillInput>(emptySkillDraft());
  const [extraConfigText, setExtraConfigText] = useState("");
  const [showSecret, setShowSecret] = useState(false);
  const [formError, setFormError] = useState("");

  useEffect(() => {
    if (!open) {
      setDraft(emptySkillDraft());
      setExtraConfigText("");
      return;
    }
    setFormError("");
    setShowSecret(false);
    if (skill) {
      setDraft({
        name: skill.name,
        slug: skill.slug,
        category: skill.category,
        description: skill.description,
        usage_hint: skill.usage_hint,
        kind: skill.kind,
        builtin_key: skill.builtin_key || "",
        triggers:
          skill.triggers.length > 0 ? skill.triggers : [{ mode: "prefix", pattern: "" }],
        endpoint_url: skill.endpoint_url || "",
        secret: "",
        timeout_sec: skill.timeout_sec ?? 15,
        allow_private_net: Boolean(skill.allow_private_net),
        extra_config: skill.extra_config ?? {},
        template_body: skill.template_body || "",
        access_level: skill.access_level,
        daily_free_limit: skill.daily_free_limit,
        vip_daily_limit: skill.vip_daily_limit,
        cost_points: skill.cost_points,
        deny_reply: skill.deny_reply || "",
        sort_order: skill.sort_order,
        enabled: skill.enabled,
        show_in_menu: skill.show_in_menu,
      });
      setExtraConfigText(formatExtraConfig(skill.extra_config));
    } else {
      setDraft({ ...emptySkillDraft(), ...preset });
      setExtraConfigText(formatExtraConfig(preset?.extra_config));
    }
  }, [open, skill, preset]);

  const parsedExtra = useMemo(() => parseExtraConfigJson(extraConfigText), [extraConfigText]);
  const saving = createSkill.isPending || updateSkill.isPending;

  function updateTrigger(index: number, patch: Partial<SkillTrigger>) {
    setDraft((prev) => {
      const next = [...prev.triggers];
      next[index] = { ...next[index], ...patch };
      return { ...prev, triggers: next };
    });
  }

  function addTrigger() {
    setDraft((prev) => ({
      ...prev,
      triggers: [...prev.triggers, { mode: "exact", pattern: "" }],
    }));
  }

  function removeTrigger(index: number) {
    setDraft((prev) => ({
      ...prev,
      triggers: prev.triggers.filter((_, i) => i !== index),
    }));
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setFormError("");

    if (!draft.name.trim()) {
      setFormError("请填写技能名称。");
      return;
    }
    const cleanTriggers = draft.triggers
      .map((t) => ({ mode: t.mode, pattern: t.pattern.trim() }))
      .filter((t) => t.pattern.length > 0);
    if (cleanTriggers.length === 0 && draft.kind !== "builtin") {
      setFormError("请至少配置一条触发规则。");
      return;
    }
    if (draft.kind === "http") {
      if (!draft.endpoint_url?.trim()) {
        setFormError("HTTP 类型技能必须填写接口 URL。");
        return;
      }
      if (skill?.has_secret && draft.endpoint_url.trim() !== skill.endpoint_url && !draft.secret?.trim() && !draft.clear_secret) {
        setFormError("更换接口地址时，请填写新密钥或明确清除原密钥。");
        return;
      }
      if (parsedExtra.error) {
        setFormError(parsedExtra.error);
        return;
      }
    }
    if (draft.kind === "template" && !draft.template_body?.trim()) {
      setFormError("静态模板类型技能必须填写回复模板内容。");
      return;
    }

    const payload: SkillInput = {
      ...draft,
      name: draft.name.trim(),
      category: draft.category.trim() || "通用",
      description: draft.description.trim(),
      usage_hint: draft.usage_hint.trim(),
      triggers: cleanTriggers,
      extra_config: draft.kind === "http" ? parsedExtra.value : {},
      timeout_sec: Math.max(1, Number(draft.timeout_sec || 15)),
      daily_free_limit: Math.max(0, Number(draft.daily_free_limit || 0)),
      vip_daily_limit: Math.max(0, Number(draft.vip_daily_limit || 0)),
      cost_points: Math.max(0, Number(draft.cost_points || 0)),
      sort_order: Number(draft.sort_order || 100),
    };

    try {
      if (skill) {
        await updateSkill.mutateAsync({ id: skill.id, input: payload });
        toast({ title: "技能已更新" });
      } else {
        await createSkill.mutateAsync(payload);
        toast({ title: "技能已创建" });
        onCreated?.();
      }
      onOpenChange(false);
    } catch (err: any) {
      setFormError(err.message || "保存失败");
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="w-[calc(100%-2rem)] grid-cols-1 rounded-xl sm:max-w-2xl max-h-[90dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{skill ? `编辑技能：${skill.name}` : preset ? `使用模板 · ${preset.name}` : "新建技能"}</DialogTitle>
          <DialogDescription>
            {skill?.kind === "builtin" ? "内置技能的修改影响所有账号。只想对单个机器人生效时，请使用账号开关。" :
              preset?.kind === "http" ? "请在执行配置中填写自己的接口地址。服务收到 POST 请求后需返回包含 reply 字段的 JSON。" :
              "该技能仅供你的机器人使用。保存前可在执行配置中调整回复内容。"}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="space-y-5">
          <Tabs defaultValue={preset && preset.triggers?.[0]?.pattern ? "exec" : "basic"} className="space-y-4">
            <TabsList className="grid grid-cols-3 w-full">
              <TabsTrigger value="basic">基础与触发</TabsTrigger>
              <TabsTrigger value="exec">执行配置</TabsTrigger>
              <TabsTrigger value="quota">权限与计费</TabsTrigger>
            </TabsList>

            {/* Tab 1: Basic & Triggers */}
            <TabsContent value="basic" className="m-0 space-y-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor="skill-name">技能名称 *</Label>
                  <Input
                    id="skill-name"
                    value={draft.name}
                    onChange={(e) => setDraft((p) => ({ ...p, name: e.target.value }))}
                    placeholder="例如：天气查询 / 翻译助手"
                    required
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="skill-category">分类</Label>
                  <Input
                    id="skill-category"
                    value={draft.category}
                    onChange={(e) => setDraft((p) => ({ ...p, category: e.target.value }))}
                    placeholder="例如：常用工具 / 会员服务"
                  />
                </div>
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="skill-desc">简短描述</Label>
                <Input
                  id="skill-desc"
                  value={draft.description}
                  onChange={(e) => setDraft((p) => ({ ...p, description: e.target.value }))}
                  placeholder="一句话说明该技能的作用"
                />
              </div>

              <div className="grid gap-4 sm:grid-cols-3">
                <div className="space-y-1.5 sm:col-span-2">
                  <Label htmlFor="skill-usage">菜单用法提示（usage_hint）</Label>
                  <Input
                    id="skill-usage"
                    value={draft.usage_hint}
                    onChange={(e) => setDraft((p) => ({ ...p, usage_hint: e.target.value }))}
                    placeholder="例如：发送「查询 关键词」或 /search 关键词"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="skill-sort">排序权重</Label>
                  <Input
                    id="skill-sort"
                    type="number"
                    value={draft.sort_order}
                    onChange={(e) =>
                      setDraft((p) => ({ ...p, sort_order: Number(e.target.value) }))
                    }
                  />
                </div>
              </div>

              {/* Triggers */}
              <div className="space-y-2">
                <div className="flex items-center justify-between">
                  <Label>触发规则 *</Label>
                  <Button type="button" variant="outline" size="sm" className="h-7 text-xs" onClick={addTrigger}>
                    <Plus className="h-3 w-3 mr-1" />
                    添加规则
                  </Button>
                </div>
                <div className="space-y-2">
                  {draft.triggers.map((t, idx) => (
                    <div key={idx} className="flex gap-2 items-center">
                      <Select
                        value={t.mode}
                        onValueChange={(v) => updateTrigger(idx, { mode: v as SkillTriggerMode })}
                      >
                        <SelectTrigger className="w-40 h-9 text-xs">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {Object.entries(TRIGGER_MODE_LABELS).map(([mode, label]) => (
                            <SelectItem key={mode} value={mode}>
                              {label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <Input
                        value={t.pattern}
                        onChange={(e) => updateTrigger(idx, { pattern: e.target.value })}
                        placeholder={
                          t.mode === "slash"
                            ? "例如：search"
                            : t.mode === "regex"
                              ? "例如：^查询\\s+(.+)$"
                              : "例如：查询 / 搜索 / 翻译"
                        }
                        className="flex-1 h-9 font-mono text-xs"
                      />
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        disabled={draft.triggers.length <= 1}
                        onClick={() => removeTrigger(idx)}
                        aria-label="删除触发规则"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  ))}
                </div>
              </div>

              <div className="grid gap-3 sm:grid-cols-2">
                <div className="flex items-center justify-between p-3 rounded-xl border bg-muted/20">
                  <div>
                    <p className="text-sm font-medium">启用技能</p>
                    <p className="text-[11px] text-muted-foreground">关闭后所有已绑定的机器人都将停用此技能</p>
                  </div>
                  <Switch
                    checked={draft.enabled}
                    onCheckedChange={(checked) => setDraft((p) => ({ ...p, enabled: checked }))}
                  />
                </div>
                <div className="flex items-center justify-between p-3 rounded-xl border bg-muted/20">
                  <div>
                    <p className="text-sm font-medium">在菜单中展示</p>
                    <p className="text-[11px] text-muted-foreground">隐藏后仍可通过指令触发</p>
                  </div>
                  <Switch
                    checked={draft.show_in_menu}
                    onCheckedChange={(checked) =>
                      setDraft((p) => ({ ...p, show_in_menu: checked }))
                    }
                  />
                </div>
              </div>
            </TabsContent>

            {/* Tab 2: Execution Config */}
            <TabsContent value="exec" className="m-0 space-y-4">
              <div className="space-y-1.5">
                <Label htmlFor="skill-kind">执行类型</Label>
                <Select
                  value={draft.kind}
                  disabled={skill?.kind === "builtin"}
                  onValueChange={(v) => setDraft((p) => ({ ...p, kind: v as SkillKind }))}
                >
                  <SelectTrigger id="skill-kind">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="http">HTTP 接口（Webhook 调用外部服务）</SelectItem>
                    <SelectItem value="template">静态模板（直接渲染文案回复）</SelectItem>
                    <SelectItem value="builtin">内置技能（系统内置处理逻辑）</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              {draft.kind === "http" && (
                <div className="space-y-4">
                  <div className="space-y-1.5">
                    <Label htmlFor="skill-endpoint">HTTP 接口 URL *</Label>
                    <Input
                      id="skill-endpoint"
                      value={draft.endpoint_url || ""}
                      onChange={(e) => setDraft((p) => ({ ...p, endpoint_url: e.target.value }))}
                      placeholder="https://api.example.com/v1/skill"
                      className="font-mono text-xs"
                    />
                  </div>

                  <div className="grid gap-4 sm:grid-cols-3">
                    <div className="space-y-1.5 sm:col-span-2">
                      <Label htmlFor="skill-secret">签名密钥（可选）</Label>
                      <div className="relative">
                        <Input
                          id="skill-secret"
                          type={showSecret ? "text" : "password"}
                          value={draft.secret || ""}
                          onChange={(e) => setDraft((p) => ({ ...p, secret: e.target.value }))}
                          autoComplete="new-password"
                          disabled={draft.clear_secret}
                          placeholder={skill?.has_secret ? "已配置，留空保留现有密钥" : "可选，填写服务端共享密钥"}
                          className="pr-9 font-mono text-xs"
                        />
                        <button
                          type="button"
                          onClick={() => setShowSecret((s) => !s)}
                          className="absolute right-2.5 top-2.5 text-muted-foreground hover:text-foreground"
                          aria-label={showSecret ? "隐藏密钥" : "显示密钥"}
                        >
                          {showSecret ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                        </button>
                      </div>
                      {skill?.has_secret && <label className="flex items-center gap-2 text-sm">
                        <input type="checkbox" checked={draft.clear_secret ?? false} onChange={(e) => setDraft((p) => ({...p, secret: "", clear_secret: e.target.checked}))} />
                        保存时清除原密钥
                      </label>}
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="skill-timeout">超时时间（秒）</Label>
                      <Input
                        id="skill-timeout"
                        type="number"
                        min={1}
                        max={30}
                        value={draft.timeout_sec ?? 15}
                        onChange={(e) =>
                          setDraft((p) => ({ ...p, timeout_sec: Number(e.target.value) }))
                        }
                      />
                    </div>
                  </div>

                  <p className="text-xs leading-5 text-muted-foreground">
                    配置密钥后，请求会携带 X-Webot-Secret 和签名，请使用可信的 HTTPS 地址。不要将密钥写入 URL 或扩展配置。
                  </p>
                  {admin && <div className="flex items-center justify-between p-3 rounded-xl border bg-muted/20">
                    <div>
                      <p className="text-sm font-medium">允许访问内网地址</p>
                      <p className="text-xs text-muted-foreground">
                        默认仅访问公网。仅为你信任的本机或局域网服务开启。
                      </p>
                    </div>
                    <Switch
                      checked={Boolean(draft.allow_private_net)}
                      onCheckedChange={(checked) =>
                        setDraft((p) => ({ ...p, allow_private_net: checked }))
                      }
                    />
                  </div>}

                  <div className="space-y-1.5">
                    <Label htmlFor="skill-extra-config">自定义扩展配置（JSON）</Label>
                    <Textarea
                      id="skill-extra-config"
                      rows={4}
                      value={extraConfigText}
                      onChange={(e) => setExtraConfigText(e.target.value)}
                      placeholder={'{"max_results": 5, "lang": "zh-CN"}'}
                      className="font-mono text-xs"
                    />
                    {parsedExtra.error ? (
                      <p className="text-xs text-destructive flex items-center gap-1">
                        <AlertCircle className="h-3 w-3" />
                        {parsedExtra.error}
                      </p>
                    ) : (
                      <p className="text-xs text-muted-foreground">
                        调用 HTTP 接口时会随请求体一并传给下游服务。
                      </p>
                    )}
                  </div>
                </div>
              )}

              {draft.kind === "template" && (
                <div className="space-y-1.5">
                  <Label htmlFor="skill-template">回复模板正文（template_body）*</Label>
                  <Textarea
                    id="skill-template"
                    rows={6}
                    value={draft.template_body || ""}
                    onChange={(e) => setDraft((p) => ({ ...p, template_body: e.target.value }))}
                    placeholder="填写直接返回给微信用户的文本内容，可使用变量如 {{query}}、{{points}}、{{plan}}"
                  />
                </div>
              )}

              {draft.kind === "builtin" && (
                <div className="space-y-1.5">
                  <Label htmlFor="skill-builtin-key">内置标识（builtin_key）</Label>
                  <Input
                    id="skill-builtin-key"
                    value={draft.builtin_key || ""}
                    disabled={!!skill}
                    onChange={(e) => setDraft((p) => ({ ...p, builtin_key: e.target.value }))}
                    placeholder="例如：menu / account / redeem / ai_control"
                    className="font-mono text-xs"
                  />
                  <p className="text-xs text-muted-foreground">
                    内置技能由系统直接执行，你仍可调整名称、触发词、分类、菜单显示与权限设置。
                  </p>
                </div>
              )}
            </TabsContent>

            {/* Tab 3: Access & Billing */}
            <TabsContent value="quota" className="m-0 space-y-4">
              <div className="space-y-1.5">
                <Label htmlFor="skill-access">访问权限（access_level）</Label>
                <Select
                  value={draft.access_level}
                  onValueChange={(v) =>
                    setDraft((p) => ({ ...p, access_level: v as SkillAccessLevel }))
                  }
                >
                  <SelectTrigger id="skill-access">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">所有用户（all）</SelectItem>
                    <SelectItem value="vip">仅 VIP 会员（vip）</SelectItem>
                    <SelectItem value="owner">仅号主本人（owner）</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className="grid gap-4 sm:grid-cols-3">
                <div className="space-y-1.5">
                  <Label htmlFor="skill-free-limit">普通用户每日免费次数</Label>
                  <Input
                    id="skill-free-limit"
                    type="number"
                    min={0}
                    value={draft.daily_free_limit}
                    onChange={(e) =>
                      setDraft((p) => ({ ...p, daily_free_limit: Number(e.target.value) }))
                    }
                  />
                  <p className="text-[11px] text-muted-foreground">0 表示不限或仅按积分计费</p>
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="skill-vip-limit">VIP 每日次数上限</Label>
                  <Input
                    id="skill-vip-limit"
                    type="number"
                    min={0}
                    value={draft.vip_daily_limit}
                    onChange={(e) =>
                      setDraft((p) => ({ ...p, vip_daily_limit: Number(e.target.value) }))
                    }
                  />
                  <p className="text-[11px] text-muted-foreground">0 表示 VIP 不限次</p>
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="skill-cost-points">超额/单次消耗积分</Label>
                  <Input
                    id="skill-cost-points"
                    type="number"
                    min={0}
                    value={draft.cost_points}
                    onChange={(e) =>
                      setDraft((p) => ({ ...p, cost_points: Number(e.target.value) }))
                    }
                  />
                  <p className="text-[11px] text-muted-foreground">0 表示不扣积分</p>
                </div>
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="skill-deny-reply">无权限 / 额度不足时的回复文案</Label>
                <Textarea
                  id="skill-deny-reply"
                  rows={3}
                  value={draft.deny_reply}
                  onChange={(e) => setDraft((p) => ({ ...p, deny_reply: e.target.value }))}
                  placeholder="例如：今日免费次数已用完，回复「兑换 卡密」可升级 VIP 或充值积分。"
                />
              </div>
            </TabsContent>
          </Tabs>

          {formError && (
            <div
              role="alert"
              className="flex items-center gap-2 p-3 rounded-lg bg-destructive/10 border border-destructive/20 text-xs text-destructive"
            >
              <AlertCircle className="h-4 w-4 shrink-0" />
              <span>{formError}</span>
            </div>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={saving}>
              {saving && <Loader2 className="h-4 w-4 animate-spin mr-1.5" />}
              {skill ? "保存修改" : "创建技能"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function SkillSimulatorDialog({
  skill,
  onOpenChange,
}: {
  skill: Skill | null;
  onOpenChange: (open: boolean) => void;
}) {
  const testSkill = useTestSkill();
  const [role, setRole] = useState<SkillPreviewRole>("free");
  const [points, setPoints] = useState<number>(20);
  const [trigger, setTrigger] = useState<string>("");
  const [query, setQuery] = useState<string>("");
  const [result, setResult] = useState<SkillTestResponse | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!skill) return;
    setRole("free");
    setPoints(20);
    setTrigger(skill.triggers[0]?.pattern || "");
    setQuery("");
    setResult(null);
    setError("");
  }, [skill]);

  async function handleRunTest(e: React.FormEvent) {
    e.preventDefault();
    if (!skill) return;
    setError("");
    setResult(null);
    try {
      const res = await testSkill.mutateAsync({
        id: skill.id,
        payload: {
          query: query.trim(),
          trigger: trigger.trim() || undefined,
          is_owner: role === "owner",
          is_vip: role === "vip" || role === "owner",
          points: Math.max(0, Number(points || 0)),
        },
      });
      setResult(res);
    } catch (err: any) {
      setError(err.message || "测试调用失败");
    }
  }

  return (
    <Dialog open={!!skill} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Play className="h-4 w-4 text-primary" />
            在线测试：{skill?.name}
          </DialogTitle>
          <DialogDescription>
            模拟不同身份的微信用户触发该技能，查看真实回复文案、扣费判定（consume）与响应耗时。
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleRunTest} className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="space-y-1.5">
              <Label htmlFor="sim-role">模拟角色</Label>
              <Select value={role} onValueChange={(v) => setRole(v as SkillPreviewRole)}>
                <SelectTrigger id="sim-role">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="free">普通用户（Free）</SelectItem>
                  <SelectItem value="vip">VIP 会员（VIP）</SelectItem>
                  <SelectItem value="owner">号主本人（Owner）</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="sim-points">模拟积分余额</Label>
              <Input
                id="sim-points"
                type="number"
                min={0}
                value={points}
                onChange={(e) => setPoints(Number(e.target.value))}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="sim-trigger">触发词（可选）</Label>
              <Input
                id="sim-trigger"
                value={trigger}
                onChange={(e) => setTrigger(e.target.value)}
                placeholder="例如：查询"
                className="font-mono text-xs"
              />
            </div>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="sim-query">模拟输入参数（query）</Label>
            <div className="flex gap-2">
              <Input
                id="sim-query"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="例如：北京今日天气 / hello world"
                className="flex-1"
              />
              <Button type="submit" disabled={testSkill.isPending}>
                {testSkill.isPending ? (
                  <Loader2 className="h-4 w-4 animate-spin mr-1.5" />
                ) : (
                  <Play className="h-3.5 w-3.5 mr-1.5" />
                )}
                发送测试
              </Button>
            </div>
          </div>
        </form>

        {error && (
          <div
            role="alert"
            className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive"
          >
            {error}
          </div>
        )}

        {result && (
          <div className="space-y-3 pt-2 border-t">
            <div className="flex items-center gap-2 flex-wrap text-xs">
              <Badge
                variant={result.status === "ok" ? "default" : "destructive"}
                className="text-[11px]"
              >
                状态：{result.status}
              </Badge>
              <Badge
                variant="outline"
                className={
                  result.consume
                    ? "border-amber-500/40 text-amber-700 dark:text-amber-300"
                    : "border-emerald-500/40 text-emerald-700 dark:text-emerald-300"
                }
              >
                {result.consume ? "扣减额度/积分 (consume=true)" : "不扣减 (consume=false)"}
              </Badge>
              <span className="inline-flex items-center gap-1 text-muted-foreground tabular-nums ml-auto">
                <Clock className="h-3 w-3" />
                {result.latency_ms} ms
              </span>
            </div>

            {result.error && (
              <div
                role="alert"
                className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs font-mono text-destructive break-all"
              >
                {result.error}
              </div>
            )}

            <div className="space-y-1">
              <p className="text-xs font-medium text-muted-foreground">微信回复内容</p>
              <pre className="rounded-xl border bg-muted/30 p-3.5 text-xs leading-relaxed whitespace-pre-wrap break-words font-sans max-h-64 overflow-y-auto">
                {result.reply || "（空回复）"}
              </pre>
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
