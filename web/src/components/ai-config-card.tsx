import { useState } from "react";
import { Loader2, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/hooks/use-toast";
import { useAIConfig, useSaveAIConfig, useTestAIConfig } from "@/hooks/use-admin";
import type { AIConnectionTest } from "@/lib/api";

export function AIConfigCard() {
  const { data: aiConfigData, isLoading, isError, refetch } = useAIConfig();
  const [aiConfig, setAIConfig] = useState<any>(null);
  const [testResult, setTestResult] = useState<AIConnectionTest | null>(null);
  const [formError, setFormError] = useState("");
  const saveAIMutation = useSaveAIConfig();
  const testAIMutation = useTestAIConfig();
  const { toast } = useToast();

  // Sync query data into local state for form editing
  const effectiveAIConfig = aiConfig ?? aiConfigData;

  async function handleSaveAI() {
    if (!effectiveAIConfig) return;
    setFormError("");
    try {
      await saveAIMutation.mutateAsync(effectiveAIConfig);
      setAIConfig(null);
      toast({ title: "全局 AI 配置已保存" });
    } catch (e: any) {
      setFormError(e.message || "保存失败，请稍后重试");
      toast({ variant: "destructive", title: "保存失败", description: e.message });
    }
  }

  function updateAIConfig(patch: any) {
    setTestResult(null);
    setFormError("");
    setAIConfig((prev: any) => ({ ...(prev ?? aiConfigData), ...patch }));
  }

  async function handleTestAI() {
    if (!effectiveAIConfig) return;
    setTestResult(null);
    setFormError("");
    try {
      setTestResult(await testAIMutation.mutateAsync(effectiveAIConfig));
    } catch (error: any) {
      setFormError(error.message || "测试未完成，请稍后重试");
    }
  }

  const busy = saveAIMutation.isPending || testAIMutation.isPending;

  return (
    <Card id="ai-config" className="min-w-0 border-border/50 bg-card/50">
      <CardHeader>
        <CardTitle>AI 配置</CardTitle>
        <CardDescription>
          所有账号的默认模型服务。保存后生效，账号仍需开启 AI 回复。
        </CardDescription>
      </CardHeader>
      <CardContent>
        {isLoading ? (
          <p role="status" className="text-sm text-muted-foreground">
            正在读取 AI 配置…
          </p>
        ) : isError ? (
          <div role="alert" className="space-y-2 text-sm">
            <p>暂时无法读取 AI 配置，请重试后再编辑。</p>
            <Button variant="outline" size="sm" onClick={() => refetch()}>
              重新加载
            </Button>
          </div>
        ) : (
          <>
            {!aiConfigData?.api_key && (
              <p
                role="status"
                className="mb-4 rounded-md border border-amber-500/40 bg-amber-500/5 p-3 text-sm text-amber-900 dark:text-amber-200"
              >
                尚未配置模型服务的 API Key。账号即使开启 AI 回复，也不会生成回复；填写后保存即可。
              </p>
            )}
            <fieldset disabled={busy} className="min-w-0 space-y-4">
              <Tabs defaultValue="basic">
                <TabsList className="mb-4">
                  <TabsTrigger value="basic">基础</TabsTrigger>
                  <TabsTrigger value="advanced">高级</TabsTrigger>
                </TabsList>

                <TabsContent value="basic" className="space-y-4 mt-0">
                  <div className="space-y-1.5">
                    <Label
                      htmlFor="ai-base-url"
                      className="text-xs font-bold uppercase text-muted-foreground"
                    >
                      接口地址
                    </Label>
                    <Input
                      id="ai-base-url"
                      placeholder="https://模型服务地址/v1"
                      value={effectiveAIConfig?.base_url || ""}
                      onChange={(e) => updateAIConfig({ base_url: e.target.value })}
                    />
                    <p className="text-xs text-muted-foreground">
                      填写服务商提供的 Base URL，不包含 /chat/completions；留空使用内置默认接口。
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label
                      htmlFor="ai-model"
                      className="text-xs font-bold uppercase text-muted-foreground"
                    >
                      默认模型
                    </Label>
                    <Input
                      id="ai-model"
                      placeholder="填写该平台支持的模型名称"
                      value={effectiveAIConfig?.model || ""}
                      onChange={(e) => updateAIConfig({ model: e.target.value })}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label
                      htmlFor="ai-api-key"
                      className="text-xs font-bold uppercase text-muted-foreground"
                    >
                      API Key
                    </Label>
                    <Input
                      id="ai-api-key"
                      type="password"
                      autoComplete="new-password"
                      value={effectiveAIConfig?.api_key || ""}
                      onChange={(e) => updateAIConfig({ api_key: e.target.value })}
                      placeholder="••••••••"
                    />
                    <p className="text-xs text-muted-foreground">
                      {aiConfigData?.api_key
                        ? "已保存密钥；保留掩码或留空会继续使用原密钥。"
                        : "填写模型服务平台的密钥，直接保存在此处即可。"}
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label
                      htmlFor="ai-system-prompt"
                      className="text-xs font-bold uppercase text-muted-foreground"
                    >
                      系统提示词
                    </Label>
                    <Textarea
                      id="ai-system-prompt"
                      rows={4}
                      value={effectiveAIConfig?.system_prompt || ""}
                      onChange={(e) => updateAIConfig({ system_prompt: e.target.value })}
                      placeholder="设置 AI 的系统角色提示词"
                      className="resize-y text-sm"
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label
                      htmlFor="ai-max-history"
                      className="text-xs font-bold uppercase text-muted-foreground"
                    >
                      历史消息轮数
                    </Label>
                    <Input
                      id="ai-max-history"
                      type="number"
                      min={0}
                      max={200}
                      value={effectiveAIConfig?.max_history || ""}
                      onChange={(e) => updateAIConfig({ max_history: e.target.value })}
                      placeholder="默认 20 轮"
                    />
                    <p className="text-xs text-muted-foreground">
                      AI 对话时携带的历史消息轮数，0 表示不携带历史。
                    </p>
                  </div>
                </TabsContent>

                <TabsContent value="advanced" className="space-y-4 mt-0">
                  <div className="space-y-1.5">
                    <Label className="text-xs font-bold uppercase text-muted-foreground">
                      可用模型列表
                    </Label>
                    {(() => {
                      let models: string[] = [];
                      try {
                        if (effectiveAIConfig?.available_models) {
                          const parsed = JSON.parse(effectiveAIConfig.available_models);
                          if (Array.isArray(parsed))
                            models = parsed.filter((s: unknown) => typeof s === "string");
                        }
                      } catch {}

                      const setModels = (next: string[]) => {
                        setAIConfig((prev: any) => ({
                          ...(prev ?? aiConfigData),
                          available_models: JSON.stringify(next),
                        }));
                      };

                      return (
                        <div className="space-y-2">
                          {models.length > 0 && (
                            <div className="flex flex-wrap gap-1.5">
                              {models.map((m, i) => (
                                <span
                                  key={i}
                                  className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-muted border text-xs font-mono"
                                >
                                  {m}
                                  <button
                                    type="button"
                                    aria-label={`移除模型 ${m}`}
                                    className="ml-0.5 text-muted-foreground hover:text-destructive"
                                    onClick={() => setModels(models.filter((_, j) => j !== i))}
                                  >
                                    ×
                                  </button>
                                </span>
                              ))}
                            </div>
                          )}
                          <Input
                            aria-label="新增可用模型"
                            placeholder="输入模型名称，按回车添加"
                            onKeyDown={(e) => {
                              if (e.key === "Enter") {
                                e.preventDefault();
                                const v = (e.target as HTMLInputElement).value.trim();
                                if (v && !models.includes(v)) {
                                  setModels([...models, v]);
                                  (e.target as HTMLInputElement).value = "";
                                }
                              }
                            }}
                          />
                        </div>
                      );
                    })()}
                  </div>
                  <div className="space-y-1.5">
                    <Label className="text-xs font-bold uppercase text-muted-foreground">
                      自定义 Headers
                    </Label>
                    <p className="text-xs text-muted-foreground">
                      调用 AI 接口时附加的 HTTP 请求头，例如 OpenRouter 归属信息。
                    </p>
                    <div className="space-y-2">
                      {(() => {
                        let entries: [string, string][] = [];
                        try {
                          const raw = effectiveAIConfig?.custom_headers;
                          if (raw) {
                            const parsed = JSON.parse(raw);
                            entries = Array.isArray(parsed) ? parsed : Object.entries(parsed);
                          }
                        } catch {}

                        const sync = (next: [string, string][]) => {
                          updateAIConfig({
                            custom_headers: next.length ? JSON.stringify(next) : "",
                          });
                        };

                        return (
                          <>
                            {entries.map(([key, val], i) => (
                              <div key={i} className="flex gap-2 items-center">
                                <Input
                                  aria-label={`请求头 ${i + 1} 名称`}
                                  className="flex-1"
                                  placeholder="Header Name"
                                  value={key}
                                  onChange={(e) => {
                                    const next = [...entries];
                                    next[i] = [e.target.value, val];
                                    sync(next);
                                  }}
                                />
                                <Input
                                  aria-label={`请求头 ${i + 1} 值`}
                                  className="flex-1"
                                  placeholder="Value"
                                  value={val}
                                  onChange={(e) => {
                                    const next = [...entries];
                                    next[i] = [key, e.target.value];
                                    sync(next);
                                  }}
                                />
                                <Button
                                  aria-label={`删除请求头 ${i + 1}`}
                                  variant="ghost"
                                  size="icon"
                                  className="shrink-0 h-8 w-8 text-muted-foreground hover:text-destructive"
                                  onClick={() => sync(entries.filter((_, j) => j !== i))}
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </Button>
                              </div>
                            ))}
                            <Button
                              variant="outline"
                              size="sm"
                              className="w-full"
                              onClick={() => sync([...entries, ["", ""]])}
                            >
                              <Plus className="h-3.5 w-3.5 mr-1" />
                              添加 Header
                            </Button>
                          </>
                        );
                      })()}
                    </div>
                  </div>
                  <div className="flex items-center justify-between p-3 rounded-xl bg-muted/20 border border-border/50">
                    <div>
                      <p className="text-sm font-medium">隐藏思考过程</p>
                      <p className="text-xs text-muted-foreground">
                        启用后不会将模型的思考内容发送给用户
                      </p>
                    </div>
                    <Switch
                      aria-label="隐藏思考过程"
                      checked={effectiveAIConfig?.hide_thinking === "true"}
                      onCheckedChange={(checked) =>
                        updateAIConfig({ hide_thinking: checked ? "true" : "false" })
                      }
                    />
                  </div>
                  <div className="flex items-center justify-between p-3 rounded-xl bg-muted/20 border border-border/50">
                    <div>
                      <p className="text-sm font-medium">Markdown 转纯文本</p>
                      <p className="text-xs text-muted-foreground">
                        启用后将 AI 回复中的 Markdown 格式转为纯文本
                      </p>
                    </div>
                    <Switch
                      aria-label="Markdown 转纯文本"
                      checked={effectiveAIConfig?.strip_markdown === "true"}
                      onCheckedChange={(checked) =>
                        updateAIConfig({ strip_markdown: checked ? "true" : "false" })
                      }
                    />
                  </div>
                </TabsContent>
              </Tabs>
            </fieldset>
            <p className="mt-4 text-xs text-muted-foreground">
              测试连接会用当前表单发送一次最小模型请求，可能产生少量模型费用；不会发微信消息，也不会保存配置。
            </p>
            {formError && (
              <p role="alert" className="mt-3 break-words text-sm text-red-800 dark:text-red-200">
                {formError}
              </p>
            )}
            {testResult && (
              <p
                role={testResult.ok ? "status" : "alert"}
                className={`mt-3 break-words text-sm ${testResult.ok ? "text-green-800 dark:text-green-200" : "text-red-800 dark:text-red-200"}`}
              >
                {testResult.message}（{testResult.elapsed_ms} ms）
              </p>
            )}
          </>
        )}
      </CardContent>
      <CardFooter className="flex flex-wrap justify-end gap-2">
        <Button
          variant="outline"
          onClick={handleTestAI}
          disabled={
            busy || isLoading || isError || (!effectiveAIConfig?.api_key && !aiConfigData?.api_key)
          }
        >
          {testAIMutation.isPending && (
            <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
          )}
          {testAIMutation.isPending ? "正在测试…" : "测试连接"}
        </Button>
        <Button onClick={handleSaveAI} disabled={busy || isLoading || isError}>
          {saveAIMutation.isPending ? "正在保存…" : "保存"}
        </Button>
      </CardFooter>
    </Card>
  );
}
