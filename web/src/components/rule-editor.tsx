import { useRef, useState, type FormEvent, type ReactNode } from "react";
import { ArrowLeft, Play } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { botDisplayName, type Bot } from "@/lib/api";
import {
  ruleConfig,
  rulesApi,
  type Rule,
  type RuleAction,
  type RuleInput,
  type RulePreview,
  type RuleSample,
} from "@/lib/rules";

const labelStyle = "grid min-w-0 gap-1.5 text-sm font-medium";
const selectStyle =
  "h-8 min-w-0 w-full rounded-lg border border-input bg-background px-2 text-sm focus-visible:ring-2 focus-visible:ring-ring";
const hint = "text-[13px] leading-5 text-muted-foreground";
const operators = {
  success: "接口调用成功",
  eq: "等于",
  neq: "不等于",
  contains: "包含",
  gt: "大于",
  lt: "小于",
  exists: "字段存在",
};
const targets = { reply: "回复发信人", owner: "通知号主", none: "不发送" };
const noAction: RuleAction = { target: "none", template: "" };
const defaults: RuleInput = {
  name: "",
  priority: 100,
  match: "prefix",
  keyword: "",
  enabled: true,
  url: "",
  field: "",
  operator: "success",
  value: "",
  then: { target: "reply", template: "" },
  else: noAction,
  on_error: noAction,
};
const orderExample: RuleInput = {
  ...defaults,
  name: "订单查询",
  keyword: "查订单",
  field: "data.state",
  operator: "eq",
  value: "shipped",
  then: {
    target: "reply",
    template: "订单 {{query}} 已发货，运单号为 {{response.data.tracking}}。",
  },
  else: { target: "reply", template: "订单 {{query}} 暂未发货，请稍后再查。" },
  on_error: {
    target: "owner",
    template: "访客 {{sender_id}} 查询订单 {{query}} 时接口异常，请跟进。",
  },
};
const ownerExample: RuleInput = {
  ...defaults,
  name: "转人工提醒",
  keyword: "转人工",
  match: "contains",
  then: { target: "owner", template: "访客 {{sender_id}} 需要人工协助。原消息为「{{text}}」" },
};
const sampleJSON = JSON.stringify({ data: { state: "shipped", tracking: "SF123456" } }, null, 2);

function draftFor(rule?: Rule): RuleInput {
  if (!rule) return defaults;
  return { ...ruleConfig(rule), enabled: rule.enabled, revision: rule.revision };
}

function Step({
  number,
  title,
  control,
  children,
}: {
  number: number;
  title: string;
  control?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <section className="relative space-y-2.5 border-l pl-5 pb-5 last:border-transparent last:pb-0">
      <div className="flex min-h-6 items-center gap-3">
        <span
          aria-hidden
          className="absolute -left-3 flex size-6 items-center justify-center rounded-full bg-primary/15 text-sm font-semibold text-emerald-800 ring-4 ring-background dark:text-emerald-300"
        >
          {number}
        </span>
        <h3 className="text-sm font-semibold">{title}</h3>
        {control}
      </div>
      {children}
    </section>
  );
}

function ActionEditor({
  title,
  action,
  optional,
  responseField,
  onChange,
}: {
  title: string;
  action: RuleAction;
  optional?: boolean;
  responseField?: string;
  onChange: (action: RuleAction) => void;
}) {
  const textarea = useRef<HTMLTextAreaElement>(null);
  function insert(variable: string) {
    const input = textarea.current;
    if (!input || !variable) return;
    const { selectionStart: start, selectionEnd: end } = input;
    const template = action.template.slice(0, start) + variable + action.template.slice(end);
    onChange({ ...action, template });
    requestAnimationFrame(() => {
      input.focus();
      input.setSelectionRange(start + variable.length, start + variable.length);
    });
  }
  return (
    <div className="space-y-2">
      <div className="grid min-w-0 grid-cols-[1fr_8rem] items-center gap-2 sm:grid-cols-[8rem_9rem_1fr]">
        <span className="text-sm font-medium">{title}</span>
        <select
          aria-label={title + "的动作"}
          className={selectStyle}
          value={action.target}
          onChange={(e) => onChange({ ...action, target: e.target.value as RuleAction["target"] })}
        >
          {Object.entries(targets).map(
            ([key, value]) =>
              (optional || key !== "none") && (
                <option key={key} value={key}>
                  {value}
                </option>
              ),
          )}
        </select>
        {action.target !== "none" && (
          <select
            className="col-span-2 h-7 min-w-0 max-w-full justify-self-end rounded-md bg-background text-[13px] text-emerald-800 sm:col-span-1 dark:text-emerald-300"
            aria-label={title + "插入变量"}
            value=""
            onChange={(e) => insert(e.target.value)}
          >
            <option value="" disabled>
              插入变量
            </option>
            <option value="{{text}}">消息全文</option>
            <option value="{{query}}">查询内容</option>
            <option value="{{sender_id}}">访客 ID</option>
            {responseField && (
              <option value={"{{response." + responseField + "}}"}>接口字段 {responseField}</option>
            )}
          </select>
        )}
      </div>
      {action.target !== "none" && (
        <Textarea
          required
          ref={textarea}
          aria-label={title + "的消息"}
          rows={2}
          maxLength={4000}
          value={action.template}
          onChange={(e) => onChange({ ...action, template: e.target.value })}
          placeholder={
            action.target === "reply" ? "填写自动回复的消息" : "填写要发到扫码微信的通知"
          }
        />
      )}
    </div>
  );
}

export function RuleEditor({
  bot,
  initial,
  startTesting = false,
  onClose,
  onSaved,
}: {
  bot: Bot;
  initial?: Rule;
  startTesting?: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [draft, setDraft] = useState(() => draftFor(initial));
  const [http, setHttp] = useState(Boolean(initial?.url));
  const [testing, setTesting] = useState(startTesting);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [sample, setSample] = useState(startTesting ? (initial?.keyword ?? "") : "");
  const [sender, setSender] = useState("visitor-01");
  const [json, setJSON] = useState("{}");
  const [failed, setFailed] = useState(false);
  const [preview, setPreview] = useState<RulePreview>();
  const conditional = http && draft.operator !== "success";
  const needsValue = conditional && draft.operator !== "exists";
  const changedURL = initial?.has_secret && (!http || draft.url.trim() !== initial.url);
  const needsConfirmation = changedURL && !draft.secret?.trim() && !draft.clear_secret;
  const responseField = http ? (conditional && draft.field.trim()) || "reply" : undefined;
  const notify = [draft.then, conditional && draft.else, http && draft.on_error].some(
    (a) => a && a.target === "owner",
  );

  function resetResult() {
    setError("");
    setPreview(undefined);
  }
  function update(patch: Partial<RuleInput>) {
    resetResult();
    setDraft((d) => ({ ...d, ...patch }));
  }
  function useExample(order: boolean) {
    resetResult();
    setHttp(order);
    setDraft(order ? orderExample : ownerExample);
    setSample(order ? "查订单 A1038" : "请帮我转人工");
    setJSON(order ? sampleJSON : "{}");
    setFailed(false);
  }
  function inputForSave(): RuleInput {
    const input: RuleInput = {
      ...draft,
      name: draft.name.trim(),
      keyword: draft.keyword.trim(),
      url: http ? draft.url.trim() : "",
      operator: http ? draft.operator : "success",
      field: conditional ? draft.field.trim() : "",
      value: needsValue ? draft.value : "",
      else: conditional && draft.else.target !== "none" ? draft.else : noAction,
      on_error: http && draft.on_error.target !== "none" ? draft.on_error : noAction,
    };
    if (!http || !input.secret?.trim() || input.clear_secret) delete input.secret;
    if (!input.clear_secret) delete input.clear_secret;
    return input;
  }
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    resetResult();
    setBusy(true);
    try {
      const input = inputForSave();
      if (testing) {
        const data: RuleSample = { text: sample, sender_id: sender.trim() };
        if (http && failed) data.failed = true;
        else if (http) data.responseJSON = json;
        // A sample can be tested before the user has an endpoint. Neither the
        // placeholder address nor credentials are ever persisted by preview.
        if (http && !input.url) input.url = "https://example.invalid/preview";
        delete input.secret;
        delete input.clear_secret;
        setPreview(await rulesApi.preview(bot.id, input, data));
        return;
      }
      if (http && !input.url) throw new Error("请填写公网 HTTPS 地址。");
      if (needsConfirmation) throw new Error("变更接口前，请重新填写令牌或勾选清除原令牌。");
      await rulesApi.save(bot.id, input, initial?.id);
      onSaved();
      onClose();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }

  function showTest(test: boolean) {
    resetResult();
    if (test && !sample) setSample(draft.keyword);
    setTesting(test);
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent className="grid max-h-[92dvh] w-[calc(100%-1rem)] grid-cols-1 grid-rows-[auto_minmax(0,1fr)_auto] gap-0 overflow-hidden rounded-xl p-0 sm:max-w-2xl">
        <DialogHeader className="border-b px-4 py-4 pr-12 text-left sm:px-6 sm:pr-12">
          <DialogTitle>{testing ? "模拟测试" : initial ? "编辑规则" : "新建规则"}</DialogTitle>
          <DialogDescription className="break-words">
            {testing
              ? "仅用样例验证当前规则，不会调用外部接口、发送微信或保存配置。"
              : botDisplayName(bot) + " · 私聊文字只执行首条匹配的规则，优先级数字越小越先执行。"}
          </DialogDescription>
        </DialogHeader>
        <form
          id="rule-form"
          key={testing ? "test" : "edit"}
          onSubmit={submit}
          className="min-w-0 overflow-y-auto overscroll-contain px-4 py-4 sm:px-6"
        >
          <fieldset disabled={busy} className="min-w-0 space-y-4">
            {testing ? (
              <>
                <div className="grid gap-3 sm:grid-cols-[2fr_1fr]">
                  <label className={labelStyle}>
                    模拟私聊消息
                    <Input
                      autoFocus
                      required
                      value={sample}
                      onChange={(e) => {
                        setSample(e.target.value);
                        resetResult();
                      }}
                    />
                  </label>
                  <label className={labelStyle}>
                    模拟访客 ID
                    <Input
                      required
                      value={sender}
                      onChange={(e) => {
                        setSender(e.target.value);
                        resetResult();
                      }}
                    />
                  </label>
                </div>
                {http && (
                  <>
                    <label className="flex items-center gap-2 text-sm">
                      <input
                        type="checkbox"
                        className="accent-primary"
                        checked={failed}
                        onChange={(e) => {
                          setFailed(e.target.checked);
                          resetResult();
                        }}
                      />
                      模拟接口异常
                    </label>
                    {!failed && (
                      <label className={labelStyle}>
                        模拟响应（JSON 对象）
                        <Textarea
                          required
                          spellCheck={false}
                          rows={5}
                          className="font-mono text-sm"
                          value={json}
                          onChange={(e) => {
                            setJSON(e.target.value);
                            resetResult();
                          }}
                        />
                      </label>
                    )}
                  </>
                )}
                {preview && (
                  <div role="status" className="space-y-2 rounded-lg bg-muted/60 p-3 text-sm">
                    <p className="font-medium">
                      {preview.matched
                        ? (preview.branch === "error"
                            ? "接口异常"
                            : preview.branch === "else"
                              ? "条件不成立"
                              : conditional
                                ? "条件成立"
                                : "触发成功") +
                          " · " +
                          (preview.target ? targets[preview.target] : "")
                        : "未匹配规则"}
                    </p>
                    {preview.reason && <p className="break-words">{preview.reason}</p>}
                    {preview.content && (
                      <p className="break-words whitespace-pre-wrap">{preview.content}</p>
                    )}
                  </div>
                )}
              </>
            ) : (
              <>
                {!initial && (
                  <div className="flex flex-wrap items-center gap-2">
                    <span className={hint}>填入示例</span>
                    <Button
                      variant="outline"
                      size="sm"
                      type="button"
                      onClick={() => useExample(true)}
                    >
                      订单查询
                    </Button>
                    <Button
                      variant="outline"
                      size="sm"
                      type="button"
                      onClick={() => useExample(false)}
                    >
                      转人工提醒
                    </Button>
                  </div>
                )}
                <div className="grid grid-cols-[minmax(0,1fr)_6.5rem] gap-3">
                  <label className={labelStyle}>
                    规则名称
                    <Input
                      required
                      maxLength={80}
                      placeholder="例如，订单查询"
                      value={draft.name}
                      onChange={(e) => update({ name: e.target.value })}
                    />
                  </label>
                  <label className={labelStyle}>
                    优先级
                    <Input
                      required
                      type="number"
                      min={0}
                      max={999}
                      step={1}
                      value={Number.isNaN(draft.priority) ? "" : draft.priority}
                      onChange={(e) => update({ priority: e.target.valueAsNumber })}
                    />
                  </label>
                </div>
                <div className="ml-3">
                  <Step number={1} title="收到私聊消息">
                    <div className="grid grid-cols-[7rem_minmax(0,1fr)] gap-2">
                      <select
                        className={selectStyle}
                        aria-label="匹配方式"
                        value={draft.match}
                        onChange={(e) => update({ match: e.target.value as RuleInput["match"] })}
                      >
                        <option value="prefix">开头是</option>
                        <option value="exact">完全等于</option>
                        <option value="contains">包含</option>
                      </select>
                      <Input
                        aria-label="关键词"
                        required
                        maxLength={100}
                        placeholder="输入关键词"
                        value={draft.keyword}
                        onChange={(e) => update({ keyword: e.target.value })}
                      />
                    </div>
                    <p className={hint}>
                      {draft.match === "prefix"
                        ? "去掉开头的关键词后，剩余文字作为查询内容。"
                        : "整条消息作为查询内容。"}
                      匹配区分大小写。
                    </p>
                  </Step>
                  <Step
                    number={2}
                    title="调用接口"
                    control={
                      <Switch
                        aria-label="调用接口"
                        checked={http}
                        onCheckedChange={(checked) => {
                          setHttp(checked);
                          update({ secret: "", clear_secret: false });
                        }}
                      />
                    }
                  >
                    {http ? (
                      <>
                        <p className={hint}>
                          将私聊原文、查询内容和访客 ID 通过 POST 发到你的服务。请只使用可信的公网
                          HTTPS 地址。
                        </p>
                        <div className="grid min-w-0 gap-3 sm:grid-cols-[3fr_2fr]">
                          <label className={labelStyle}>
                            接口地址
                            <Input
                              required
                              type="url"
                              maxLength={2048}
                              autoComplete="off"
                              placeholder="https://api.example.com/orders"
                              value={draft.url}
                              onChange={(e) => update({ url: e.target.value, secret: "" })}
                            />
                          </label>
                          <label className={labelStyle}>
                            Bearer 令牌（选填）
                            <Input
                              type="password"
                              autoComplete="new-password"
                              disabled={draft.clear_secret}
                              placeholder={
                                initial?.has_secret ? "已配置，留空保留" : "仅填令牌内容"
                              }
                              value={draft.secret ?? ""}
                              onChange={(e) => update({ secret: e.target.value })}
                            />
                          </label>
                        </div>
                        <details className={hint}>
                          <summary className="cursor-pointer">请求和响应格式</summary>
                          <p className="mt-1 break-words">
                            请求为 JSON 对象，包含
                            run_id、rule_id、bot_id、message_id、sender_id、text 和 query。请在 8
                            秒内返回 2xx 和 JSON 对象，失败时走异常分支。
                          </p>
                          <p>业务查询请在服务端核验访客是否有权查看对应数据。</p>
                        </details>
                      </>
                    ) : (
                      <p className={hint}>匹配后直接回复或通知，无需外部服务。</p>
                    )}
                    {initial?.has_secret && (
                      <label className="flex items-center gap-2 text-sm">
                        <input
                          className="accent-primary"
                          type="checkbox"
                          checked={!!draft.clear_secret}
                          onChange={(e) => update({ clear_secret: e.target.checked, secret: "" })}
                        />
                        保存时清除原令牌
                      </label>
                    )}
                    {needsConfirmation && (
                      <p className="text-[13px] text-destructive">
                        {http
                          ? "接口地址已变更，请重新填写令牌或清除原令牌。"
                          : "关闭调用前，请勾选清除原令牌。"}
                      </p>
                    )}
                  </Step>
                  {http && (
                    <Step number={3} title="判断接口结果">
                      <div className="grid min-w-0 gap-2 sm:grid-cols-[10rem_minmax(0,1fr)_minmax(0,1fr)]">
                        <select
                          className={selectStyle}
                          aria-label="判断方式"
                          value={draft.operator}
                          onChange={(e) =>
                            update({ operator: e.target.value as RuleInput["operator"] })
                          }
                        >
                          {Object.entries(operators).map(([op, label]) => (
                            <option value={op} key={op}>
                              {label}
                            </option>
                          ))}
                        </select>
                        {conditional && (
                          <Input
                            aria-label="响应字段"
                            required
                            placeholder="字段，如 data.state"
                            value={draft.field}
                            onChange={(e) => update({ field: e.target.value })}
                          />
                        )}
                        {needsValue && (
                          <Input
                            aria-label="比较值"
                            required
                            placeholder="值，如 shipped"
                            value={draft.value}
                            onChange={(e) => update({ value: e.target.value })}
                          />
                        )}
                      </div>
                      {conditional && (
                        <p className={hint}>
                          用英文句点访问嵌套字段，例如 data.state。字段缺失时条件不成立。
                        </p>
                      )}
                    </Step>
                  )}
                  <Step number={http ? 4 : 3} title="回复或通知">
                    <ActionEditor
                      title={conditional ? "条件成立时" : http ? "调用成功时" : "匹配后"}
                      action={draft.then}
                      responseField={responseField}
                      onChange={(then) => update({ then })}
                    />
                    {conditional && (
                      <ActionEditor
                        title="条件不成立时"
                        optional
                        action={draft.else}
                        responseField={responseField}
                        onChange={(otherwise) => update({ else: otherwise })}
                      />
                    )}
                    {http && (
                      <ActionEditor
                        title="接口异常时"
                        optional
                        action={draft.on_error}
                        onChange={(on_error) => update({ on_error })}
                      />
                    )}
                    {http && (
                      <p className={hint}>
                        可用 <code className="break-all">{"{{response.data.state}}"}</code>{" "}
                        引用实际返回的字段。异常分支不能引用响应。
                      </p>
                    )}
                    {notify && (
                      <p className={hint}>
                        通知将发送到扫码绑定的微信。请确认号主有权查看通知内容，且已在最近 24
                        小时内给机器人发过消息。
                      </p>
                    )}
                  </Step>
                </div>
                {initial && (
                  <p className={hint}>保存修改会取消旧规则尚未执行的任务，已发出的请求无法撤回。</p>
                )}
              </>
            )}
          </fieldset>
        </form>
        <div className="space-y-2 border-t px-4 py-3 sm:px-6">
          {error && (
            <p role="alert" className="break-words text-sm text-destructive">
              {error}
            </p>
          )}
          <div className="flex flex-wrap items-center justify-between gap-2">
            {testing ? (
              <Button
                variant="outline"
                type="button"
                disabled={busy}
                onClick={() => showTest(false)}
              >
                <ArrowLeft />
                返回编辑
              </Button>
            ) : (
              <div className="flex items-center gap-2 text-sm">
                <Switch
                  id="rule-enabled"
                  disabled={busy}
                  checked={draft.enabled}
                  onCheckedChange={(enabled) => update({ enabled })}
                />
                <label htmlFor="rule-enabled">保存后启用</label>
              </div>
            )}
            <div className="ml-auto flex items-center gap-2">
              {!testing && (
                <Button
                  variant="outline"
                  type="button"
                  disabled={busy}
                  onClick={() => showTest(true)}
                >
                  <Play />
                  模拟测试
                </Button>
              )}
              <Button type="submit" form="rule-form" disabled={busy}>
                {testing ? (busy ? "测试中…" : "运行模拟") : busy ? "保存中…" : "保存规则"}
              </Button>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
