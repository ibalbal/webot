import { useState } from "react";
import { Loader2, Sparkles, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Badge } from "@/components/ui/badge";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { useConfirm } from "@/components/ui/confirm-dialog";
import { useToast } from "@/hooks/use-toast";
import {
  useRouterConfig,
  useSaveRouterConfig,
  useTestRouterConfig,
  useDeleteRouterConfig,
} from "@/hooks/use-admin";
import type { AIConnectionTest, RouterConfig, RouterConfigInput } from "@/lib/api";

const ROUTER_PRESETS = [
  {
    label: "通义千问 DashScope",
    base_url: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    model: "qwen-turbo",
  },
  {
    label: "智谱 GLM",
    base_url: "https://open.bigmodel.cn/api/paas/v4",
    model: "glm-4-flash",
  },
  {
    label: "DeepSeek",
    base_url: "https://api.deepseek.com/v1",
    model: "deepseek-chat",
  },
  {
    label: "本地 Ollama",
    base_url: "http://127.0.0.1:11434/v1",
    model: "qwen2.5:7b",
  },
] as const;

const TEST_CATEGORY_LABELS: Record<AIConnectionTest["category"], string> = {
  success: "连接正常",
  authentication: "鉴权失败",
  model: "模型不可用",
  timeout: "请求超时",
  network: "网络错误",
  upstream: "上游异常",
  response: "响应格式异常",
};

const DEFAULT_ROUTER_CONFIG: RouterConfig = {
  enabled: false,
  configured: false,
  base_url: "",
  api_key: "",
  has_api_key: false,
  model: "",
  timeout_ms: 5000,
  system_prompt: "",
};

export function RouterConfigCard() {
  const { data: routerConfigData, isLoading, isError, refetch } = useRouterConfig();
  const [draft, setDraft] = useState<RouterConfig | null>(null);
  const [testResult, setTestResult] = useState<AIConnectionTest | null>(null);
  const [formError, setFormError] = useState("");

  const saveMutation = useSaveRouterConfig();
  const testMutation = useTestRouterConfig();
  const deleteMutation = useDeleteRouterConfig();
  const { toast } = useToast();
  const { confirm, ConfirmDialog } = useConfirm();

  const baseConfig: RouterConfig = {
    ...DEFAULT_ROUTER_CONFIG,
    ...routerConfigData,
    timeout_ms: routerConfigData?.timeout_ms || 5000,
  };
  const effectiveConfig = draft ?? baseConfig;

  function updateConfig(patch: Partial<RouterConfig>) {
    setTestResult(null);
    setFormError("");
    setDraft((prev) => ({ ...(prev ?? baseConfig), ...patch }));
  }

  function buildPayload(cfg: RouterConfig): RouterConfigInput {
    const parsedTimeout = Number(cfg.timeout_ms);
    return {
      enabled: Boolean(cfg.enabled),
      base_url: cfg.base_url?.trim() || "",
      api_key: cfg.api_key ?? "",
      model: cfg.model?.trim() || "",
      timeout_ms: Number.isFinite(parsedTimeout) && parsedTimeout > 0 ? parsedTimeout : 5000,
      system_prompt: cfg.system_prompt ?? "",
    };
  }

  async function handleSave() {
    setFormError("");
    try {
      await saveMutation.mutateAsync(buildPayload(effectiveConfig));
      setDraft(null);
      toast({ title: "AI 意图路由配置已保存" });
    } catch (e: any) {
      setFormError(e.message || "保存失败，请稍后重试");
      toast({ variant: "destructive", title: "保存失败", description: e.message });
    }
  }

  async function handleTest() {
    setTestResult(null);
    setFormError("");
    try {
      setTestResult(await testMutation.mutateAsync(buildPayload(effectiveConfig)));
    } catch (error: any) {
      setFormError(error.message || "测试未完成，请稍后重试");
    }
  }

  async function handleDelete() {
    const ok = await confirm({
      title: "清除 AI 意图路由配置",
      description: "清除后将关闭意图路由小模型配置并删除已保存的密钥，可在需要时重新填写。",
      confirmText: "清除配置",
      variant: "destructive",
    });
    if (!ok) return;
    setFormError("");
    setTestResult(null);
    try {
      await deleteMutation.mutateAsync();
      setDraft(null);
      toast({ title: "AI 意图路由配置已清除" });
    } catch (e: any) {
      setFormError(e.message || "清除失败，请稍后重试");
      toast({ variant: "destructive", title: "清除失败", description: e.message });
    }
  }

  const busy = saveMutation.isPending || testMutation.isPending || deleteMutation.isPending;
  const hasSavedKey = Boolean(routerConfigData?.has_api_key || routerConfigData?.api_key);
  const canTest = Boolean(
    effectiveConfig.base_url?.trim() ||
      effectiveConfig.api_key?.trim() ||
      hasSavedKey ||
      effectiveConfig.model?.trim(),
  );
  const canDelete = Boolean(
    routerConfigData?.configured ||
      routerConfigData?.base_url ||
      routerConfigData?.model ||
      hasSavedKey ||
      routerConfigData?.enabled,
  );

  return (
    <Card id="router-config" className="min-w-0 border-border/50 bg-card/50">
      {ConfirmDialog}
      <CardHeader>
        <div className="flex items-start justify-between gap-3 flex-wrap">
          <div className="space-y-1">
            <CardTitle className="flex items-center gap-2">
              <Sparkles className="h-4 w-4 text-primary" />
              AI 意图路由小模型
            </CardTitle>
            <CardDescription>
              将用户的自然语言消息快速识别为技能调用、参数提取或系统操作；推荐使用低延迟高性价比小模型或本地
              Ollama。
            </CardDescription>
          </div>
          {!isLoading && !isError && (
            <Badge
              variant={routerConfigData?.enabled && routerConfigData?.configured ? "default" : "secondary"}
              className="text-[11px] shrink-0"
            >
              {routerConfigData?.enabled
                ? routerConfigData?.configured
                  ? "已启用"
                  : "已开启（待完善）"
                : "未启用"}
            </Badge>
          )}
        </div>
      </CardHeader>
      <CardContent>
        {isLoading ? (
          <p role="status" className="text-sm text-muted-foreground">
            正在读取意图路由配置…
          </p>
        ) : isError ? (
          <div role="alert" className="space-y-2 text-sm">
            <p>暂时无法读取意图路由配置，请重试后再编辑。</p>
            <Button variant="outline" size="sm" onClick={() => refetch()}>
              重新加载
            </Button>
          </div>
        ) : (
          <>
            {effectiveConfig.enabled && !effectiveConfig.base_url?.trim() && !effectiveConfig.model?.trim() && (
              <p
                role="status"
                className="mb-4 rounded-md border border-amber-500/40 bg-amber-500/5 p-3 text-sm text-amber-900 dark:text-amber-200"
              >
                尚未填写接口地址或模型名称。请先选择常用服务商或填写本地 Ollama 地址后再保存。
              </p>
            )}
            <fieldset disabled={busy} className="min-w-0 space-y-4">
              <div className="flex items-center justify-between p-3 rounded-xl bg-muted/20 border border-border/50">
                <div>
                  <p className="text-sm font-medium">启用 AI 意图路由小模型</p>
                  <p className="text-xs text-muted-foreground">
                    开启后，将 Bot 的兜底模式设为「AI 智能路由」即可识别自然语言并自动沉淀训练样本。
                  </p>
                </div>
                <Switch
                  id="router-enabled"
                  aria-label="启用 AI 意图路由小模型"
                  checked={Boolean(effectiveConfig.enabled)}
                  onCheckedChange={(checked) => updateConfig({ enabled: checked })}
                />
              </div>

              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2 flex-wrap">
                  <Label
                    htmlFor="router-base-url"
                    className="text-xs font-bold uppercase text-muted-foreground"
                  >
                    接口地址
                  </Label>
                  <div className="flex flex-wrap gap-1.5">
                    {ROUTER_PRESETS.map((preset) => (
                      <button
                        key={preset.label}
                        type="button"
                        onClick={() =>
                          updateConfig({
                            base_url: preset.base_url,
                            model: effectiveConfig.model?.trim() ? effectiveConfig.model : preset.model,
                          })
                        }
                        className="text-[11px] px-2 py-0.5 rounded-md border border-border/60 bg-muted/40 hover:bg-muted text-muted-foreground hover:text-foreground transition-colors"
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>
                </div>
                <Input
                  id="router-base-url"
                  placeholder="https://dashscope.aliyuncs.com/compatible-mode/v1 或 http://127.0.0.1:11434/v1"
                  value={effectiveConfig.base_url || ""}
                  onChange={(e) => updateConfig({ base_url: e.target.value })}
                />
                <p className="text-xs text-muted-foreground">
                  填写 OpenAI 兼容的 Base URL（不含 /chat/completions），可点击上方快捷填充通义千问、智谱
                  GLM、DeepSeek 或本地 Ollama。
                </p>
              </div>

              <div className="grid gap-4 sm:grid-cols-3">
                <div className="space-y-1.5 sm:col-span-2">
                  <Label
                    htmlFor="router-model"
                    className="text-xs font-bold uppercase text-muted-foreground"
                  >
                    模型名称
                  </Label>
                  <Input
                    id="router-model"
                    placeholder="例如：qwen-turbo / glm-4-flash / qwen2.5:7b"
                    value={effectiveConfig.model || ""}
                    onChange={(e) => updateConfig({ model: e.target.value })}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label
                    htmlFor="router-timeout-ms"
                    className="text-xs font-bold uppercase text-muted-foreground"
                  >
                    超时毫秒
                  </Label>
                  <Input
                    id="router-timeout-ms"
                    type="number"
                    min={500}
                    max={60000}
                    step={500}
                    value={effectiveConfig.timeout_ms ?? 5000}
                    onChange={(e) => updateConfig({ timeout_ms: Number(e.target.value) })}
                    placeholder="5000"
                  />
                </div>
              </div>

              <div className="space-y-1.5">
                <Label
                  htmlFor="router-api-key"
                  className="text-xs font-bold uppercase text-muted-foreground"
                >
                  API Key
                </Label>
                <Input
                  id="router-api-key"
                  type="password"
                  autoComplete="new-password"
                  value={effectiveConfig.api_key || ""}
                  onChange={(e) => updateConfig({ api_key: e.target.value })}
                  placeholder={hasSavedKey ? "••••••••" : "本地 Ollama 可留空"}
                />
                <p className="text-xs text-muted-foreground">
                  {hasSavedKey
                    ? "已保存密钥；保留掩码或留空会继续使用原密钥。"
                    : "填写模型服务平台密钥；使用本地 Ollama 等免鉴权接口时可留空。"}
                </p>
              </div>

              <div className="space-y-1.5">
                <Label
                  htmlFor="router-system-prompt"
                  className="text-xs font-bold uppercase text-muted-foreground"
                >
                  附加人设 / 回复风格提示词（可选）
                </Label>
                <Textarea
                  id="router-system-prompt"
                  rows={3}
                  value={effectiveConfig.system_prompt || ""}
                  onChange={(e) => updateConfig({ system_prompt: e.target.value })}
                  placeholder="例如：回复语气友好简洁；当用户闲聊时，适当引导其体验可用技能。"
                  className="resize-y text-sm"
                />
              </div>
            </fieldset>

            <p className="mt-4 text-xs text-muted-foreground">
              测试连接会使用当前表单发送一次最小路由模型探测，不会修改已保存配置，也不会向微信发消息。
            </p>

            {formError && (
              <p role="alert" className="mt-3 break-words text-sm text-red-800 dark:text-red-200">
                {formError}
              </p>
            )}

            {testResult && (
              <p
                role={testResult.ok ? "status" : "alert"}
                className={`mt-3 break-words text-sm ${
                  testResult.ok
                    ? "text-green-800 dark:text-green-200"
                    : "text-red-800 dark:text-red-200"
                }`}
              >
                [{TEST_CATEGORY_LABELS[testResult.category] || testResult.category}]{" "}
                {testResult.message}（{testResult.elapsed_ms} ms）
              </p>
            )}
          </>
        )}
      </CardContent>
      <CardFooter className="flex flex-wrap justify-between gap-2">
        <Button
          type="button"
          variant="ghost"
          className="text-destructive hover:text-destructive"
          onClick={() => void handleDelete()}
          disabled={busy || isLoading || isError || !canDelete}
        >
          <Trash2 className="h-4 w-4 mr-1.5" />
          {deleteMutation.isPending ? "正在清除…" : "清除配置"}
        </Button>
        <div className="flex flex-wrap gap-2">
          <Button
            type="button"
            variant="outline"
            onClick={() => void handleTest()}
            disabled={busy || isLoading || isError || !canTest}
          >
            {testMutation.isPending && (
              <Loader2 className="h-4 w-4 animate-spin mr-1.5" aria-hidden="true" />
            )}
            {testMutation.isPending ? "正在测试…" : "测试连接"}
          </Button>
          <Button type="button" onClick={() => void handleSave()} disabled={busy || isLoading || isError}>
            {saveMutation.isPending ? "正在保存…" : "保存配置"}
          </Button>
        </div>
      </CardFooter>
    </Card>
  );
}
