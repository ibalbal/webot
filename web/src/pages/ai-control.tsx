import { useState, type ComponentProps, type ReactNode } from "react";
import { Link, useParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, ChevronDown, Copy, Monitor, Power, RefreshCw, Terminal } from "lucide-react";
import { botDisplayName, type Bot } from "@/lib/api";
import { copyText } from "@/lib/copy-text";
import {
  aiControlApi,
  type AIApproval,
  type AIConnectTokenResponse,
  type AIConnection,
  type AIDevice,
  type AIDeviceUpdate,
  type AIPolicy,
  type AITask,
} from "@/lib/ai-control";
import {
  connectionTokenTransport,
  aiApprovalLabel,
  aiNotificationExplanation,
  aiNotificationLabels,
  aiTaskExplanation,
  aiTaskLabels,
  aiTime,
  canCancelAITask,
  canDeleteAITask,
  shellQuote,
} from "@/lib/ai-control-status";
import { useBots, useSetBotAIControl } from "@/hooks/use-bots";
import { queryKeys } from "@/lib/query-keys";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

function NativeSelect(props: ComponentProps<"select">) {
  return (
    <select
      {...props}
      className={`h-9 min-w-0 rounded-lg border border-input bg-background px-3 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50 ${props.className || ""}`}
    />
  );
}

export function AgentSetupGuide({ origin }: { origin: string }) {
  let transport: "tls" | "private-http" | undefined;
  let connectionError = "";
  try {
    transport = connectionTokenTransport(origin).transport;
  } catch (error) {
    connectionError = error instanceof Error ? error.message : "连接地址不可用。";
  }
  return (
    <details className="rounded-lg border p-4 text-sm">
      <summary className="cursor-pointer font-medium flex items-center gap-2">
        <Terminal className="size-4" />
        首次使用：安装后用一个令牌连接
        <ChevronDown className="size-4 ml-auto" />
      </summary>
      <div className="pt-4 space-y-4 text-sm max-w-[75ch]">
        <div className="space-y-2">
          <p className="font-medium">安装或更新电脑端 Agent</p>
          <p>
            在运行 AI 的电脑上准备 Node.js 22.12 或更高版本，以及 Codex 或 Claude
            的本地认证配置。请安装 webot-agent 0.4.0 或更高版本：
          </p>
          <pre className="text-xs bg-muted/40 p-3 rounded-lg whitespace-pre-wrap break-words">
            {"npm install -g webot-agent@latest --registry=https://registry.npmjs.org/"}
          </pre>
          <a
            href="https://www.npmjs.com/package/webot-agent"
            target="_blank"
            rel="noreferrer"
            className="underline underline-offset-4"
          >
            查看 npm 官方安装包
          </a>
        </div>
        <div className="space-y-2">
          <p className="font-medium">生成连接令牌，执行一条命令</p>
          <p>
            进入希望 AI
            操作的项目目录，点击上方“生成连接令牌”，把整条连接命令复制到目标电脑执行。按终端提示确认工作区后，Agent
            会自动绑定、保存设备凭证并连接。
          </p>
          <p>默认工作区是执行命令时的当前目录，也可在终端提示中填写其他项目目录。</p>
          <p>令牌 5 分钟有效，只能使用一次。保持这一个 Agent 进程运行即可。</p>
          <p>
            以后重新启动，直接运行 <code>webot-agent connect</code>，无需重新生成令牌。
          </p>
          <p>
            不带令牌的 connect 会复用已保存的连接；使用新的 <code>connect --token</code>
            命令会重新绑定电脑，无需另建状态目录或增加 --state-dir。
          </p>
          {transport === "private-http" && (
            <p>当前使用可信内网直连。请仅在可信局域网使用此地址；公网访问请使用 HTTPS。</p>
          )}
          {connectionError && (
            <p role="alert" className="text-destructive">
              {connectionError}
            </p>
          )}
        </div>
        <div className="space-y-2">
          <p className="font-medium">连接后直接用当前微信账号操作</p>
          <p>
            当前账号扫码绑定的微信会自动获得这台电脑的工作区权限，无需填写自己的 sender ID。
            其他联系人可在下方单独授权。工作区默认只读，保持电脑开机、联网及 Agent 运行。
          </p>
          <pre className="text-xs bg-muted/40 p-3 rounded-lg whitespace-pre-wrap break-words">
            {"查看我的电脑\n连接电脑\n帮我检查电脑项目报错\n退出电脑控制"}
          </pre>
          <p>
            无需记忆斜杠命令，直接在微信中用自然语言表达即可（仅限号主与已授权操作者），AI
            意图路由会自动识别并连接到已绑定的电脑；进入对话后直接发消息即可与电脑 AI 交流，说“退出电脑控制”即可退出。
          </p>
          <p>
            进入环境后可直接发送图片或文件，再说明要处理什么；需要交付成品时，告诉
            AI“把文件发给我”。单个文件最多 20 MiB，每次任务最多 8 个、合计 40
            MiB，任务详情会显示回传状态。
          </p>
        </div>
      </div>
    </details>
  );
}

function ErrorNotice({ title, error, retry }: { title: string; error: Error; retry?: () => void }) {
  return (
    <div
      role="alert"
      className="space-y-2 rounded-lg border border-destructive/40 bg-destructive/5 p-4"
    >
      <p className="font-medium text-sm">{title}</p>
      <p className="text-sm break-words">{error.message}</p>
      {retry && (
        <Button variant="outline" size="sm" onClick={retry}>
          重新加载
        </Button>
      )}
    </div>
  );
}

function ConfirmAction({
  label,
  confirmation,
  disabled,
  onConfirm,
}: {
  label: string;
  confirmation: string;
  disabled: boolean;
  onConfirm: () => void;
}) {
  const [confirming, setConfirming] = useState(false);
  if (!confirming) {
    return (
      <Button variant="outline" size="sm" disabled={disabled} onClick={() => setConfirming(true)}>
        {label}
      </Button>
    );
  }
  return (
    <div className="flex items-center gap-2 flex-wrap" role="group" aria-label={confirmation}>
      <span className="text-xs max-w-[48ch]">{confirmation}</span>
      <Button
        variant="destructive"
        size="sm"
        disabled={disabled}
        onClick={() => {
          setConfirming(false);
          onConfirm();
        }}
      >
        确认{label}
      </Button>
      <Button variant="ghost" size="sm" disabled={disabled} onClick={() => setConfirming(false)}>
        返回
      </Button>
    </div>
  );
}

function SectionHeading({
  title,
  children,
  action,
}: {
  title: string;
  children: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="flex justify-between items-start flex-wrap gap-3">
      <div className="space-y-1">
        <h2 className="text-base font-semibold">{title}</h2>
        <p className="text-sm text-muted-foreground max-w-[70ch]">{children}</p>
      </div>
      {action}
    </div>
  );
}

const connectionLabels: Record<string, string> = {
  pending: "等待电脑连接",
  created: "等待电脑连接",
  claimed: "等待核对并批准",
  approved: "正在绑定电脑",
  completed: "已连接",
  consumed: "已连接",
  expired: "已过期",
};
const deviceLabels: Record<string, string> = { online: "在线", offline: "离线", revoked: "已撤销" };
const policyLabels: Record<AIPolicy, string> = {
  "read-only": "只读",
  "workspace-write": "允许工作区修改",
};

export function AITaskStatus({ status }: { status: string }) {
  const warning = ["unknown", "cancel_requested", "waiting_approval"].includes(status);
  return (
    <Badge
      variant="outline"
      className={
        warning
          ? "border-amber-600/60 text-amber-900 dark:text-amber-200"
          : status === "failed"
            ? "border-destructive/50 text-destructive"
            : ""
      }
    >
      {aiTaskLabels[status] || status}
    </Badge>
  );
}

export function AITaskDetail({
  task,
  approvals,
  busy,
  onCancel,
  onResolve,
  onDelete,
}: {
  task: AITask;
  approvals: AIApproval[];
  busy: boolean;
  onCancel: () => void;
  onResolve: (id: string, allow: boolean) => void;
  onDelete?: () => void;
}) {
  return (
    <section aria-label={`任务 ${task.id} 的详情`} className="space-y-5 min-w-0 border-t pt-5">
      <div className="flex justify-between gap-3 flex-wrap items-center">
        <div className="flex items-center gap-3 flex-wrap">
          <AITaskStatus status={task.status} />
          <code className="text-xs break-all select-all">{task.id}</code>
        </div>
        {canCancelAITask(task.status) && (
          <ConfirmAction
            label="停止任务"
            confirmation="请求停止此任务？已经完成的修改不会回滚。"
            disabled={busy}
            onConfirm={onCancel}
          />
        )}
        {onDelete && canDeleteAITask(task.status) && (
          <ConfirmAction
            label="删除任务记录"
            confirmation="删除任务正文、结果与审批记录？来源去重摘要仍保留 7 天，原始微信消息不受影响。"
            disabled={busy}
            onConfirm={onDelete}
          />
        )}
      </div>
      <p className="text-sm max-w-[75ch]" role="status">
        {aiTaskExplanation(task.status)}
      </p>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-5 gap-y-2 text-xs">
        <dt className="text-muted-foreground">AI / 工作区</dt>
        <dd className="break-all">
          {task.engine} / {task.workspace}
        </dd>
        <dt className="text-muted-foreground">电脑</dt>
        <dd className="font-mono break-all">{task.device_id}</dd>
        <dt className="text-muted-foreground">微信操作者</dt>
        <dd className="font-mono break-all">{task.sender_id}</dd>
        <dt className="text-muted-foreground">会话</dt>
        <dd className="font-mono break-all">{task.session_id}</dd>
        <dt className="text-muted-foreground">最后更新</dt>
        <dd>{aiTime(task.updated_at)}</dd>
        <dt className="text-muted-foreground">微信通知</dt>
        <dd>
          {aiNotificationLabels[task.notification_status] || task.notification_status || "尚未通知"}
        </dd>
      </dl>
      <p className="text-sm text-muted-foreground max-w-[75ch]">
        {aiNotificationExplanation(task.notification_status)}
      </p>
      {approvals.length > 0 && (
        <div className="space-y-3">
          <h3 className="text-sm font-semibold">操作审批</h3>
          {approvals.map((approval) => {
            const pending =
              approval.status === "pending" &&
              approval.expires_at * 1000 > Date.now() &&
              task.status === "waiting_approval";
            return (
              <div key={approval.id} className="rounded-lg border p-4 space-y-3">
                <div className="flex justify-between gap-3 flex-wrap">
                  <code className="text-xs break-all">{approval.id}</code>
                  <span className="text-xs">
                    {aiApprovalLabel(approval)} · 截止 {aiTime(approval.expires_at)}
                  </span>
                </div>
                <pre className="text-sm font-sans whitespace-pre-wrap break-words max-h-60 overflow-auto">
                  {approval.summary}
                </pre>
                {pending && (
                  <div className="flex gap-2 flex-wrap items-center">
                    <ConfirmAction
                      label="批准一次"
                      confirmation="仅批准上方这一个操作？"
                      disabled={busy}
                      onConfirm={() => onResolve(approval.id, true)}
                    />
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={busy}
                      onClick={() => onResolve(approval.id, false)}
                    >
                      拒绝
                    </Button>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
      <div className="space-y-2">
        <h3 className="text-sm font-semibold">原始任务</h3>
        <p className="text-sm whitespace-pre-wrap break-words">{task.prompt}</p>
      </div>
      {!!task.attachments?.length && (
        <div className="space-y-2">
          <h3 className="text-sm font-semibold">微信附件</h3>
          <ul className="divide-y rounded-lg border text-sm">
            {task.attachments.map((file) => (
              <li key={file.id} className="p-3 flex justify-between gap-3 flex-wrap">
                <span className="min-w-0 break-all">{file.name}</span>
                <span className="text-xs text-muted-foreground">
                  {file.size > 0 ? `${(file.size / 1024).toFixed(1)} KiB` : "大小待下载"}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {!!task.artifacts?.length && (
        <div className="space-y-2">
          <h3 className="text-sm font-semibold">回传文件</h3>
          <ul className="divide-y rounded-lg border text-sm">
            {task.artifacts.map((file) => (
              <li key={file.id} className="p-3 flex justify-between gap-3 flex-wrap">
                <span className="min-w-0 break-all">{file.name}</span>
                <span className="text-xs">
                  {(file.size / 1024).toFixed(1)} KiB ·{" "}
                  {aiNotificationLabels[file.status || "pending"] || file.status}
                </span>
              </li>
            ))}
          </ul>
          <p className="text-xs text-muted-foreground">
            文件回执单独记录。接口已接受不代表微信客户端已送达；结果未知时先核对微信，避免重复发送。
          </p>
        </div>
      )}
      {task.error && (
        <div role="alert" className="space-y-1">
          <h3 className="text-sm font-semibold">执行错误</h3>
          <p className="text-sm whitespace-pre-wrap break-words">{task.error}</p>
        </div>
      )}
      <div className="space-y-2">
        <h3 className="text-sm font-semibold">AI 输出</h3>
        <pre
          className="text-xs leading-relaxed whitespace-pre-wrap break-words bg-muted/40 rounded-lg p-4 max-h-[32rem] overflow-auto"
          tabIndex={0}
        >
          {task.output || "尚无输出。任务开始后会在这里更新。"}
        </pre>
        <p className="text-xs text-muted-foreground">
          输出以纯文本显示；过长内容可能按服务端限额截断。
        </p>
      </div>
    </section>
  );
}

export function PairingList({
  pairings,
  busy,
  approve,
  remove,
}: {
  pairings: AIConnection[];
  busy: boolean;
  approve: (id: string) => void;
  remove: (id: string) => void;
}) {
  if (!pairings.length) {
    return (
      <p className="text-sm text-muted-foreground py-3">
        还没有电脑连接记录。生成连接令牌后，在运行 AI 的电脑上执行连接命令。
      </p>
    );
  }
  return (
    <div className="divide-y rounded-lg border">
      {pairings.map((pairing) => {
        const expired =
          pairing.expires_at * 1000 <= Date.now() &&
          !["completed", "consumed"].includes(pairing.status);
        return (
          <article key={pairing.id} className="p-4 space-y-3 min-w-0">
            <div className="flex justify-between gap-3 flex-wrap">
              <div>
                <p className="text-sm font-medium">{pairing.name || "电脑连接令牌"}</p>
                <p className="text-xs text-muted-foreground mt-1">
                  {expired ? "已过期" : connectionLabels[pairing.status] || pairing.status} · 有效至{" "}
                  {aiTime(pairing.expires_at)}
                </p>
              </div>
              <div className="flex gap-2 flex-wrap items-start">
                {!pairing.connection_token && pairing.status === "claimed" && !expired && (
                  <ConfirmAction
                    label="绑定电脑"
                    confirmation="已与目标电脑核对名称及下方指纹？"
                    disabled={busy}
                    onConfirm={() => approve(pairing.id)}
                  />
                )}
                <ConfirmAction
                  label="删除连接记录"
                  confirmation="删除此记录？尚未使用的连接令牌会失效，已绑定电脑不受影响。"
                  disabled={busy}
                  onConfirm={() => remove(pairing.id)}
                />
              </div>
            </div>
            {!pairing.connection_token && pairing.fingerprint && (
              <div className="text-xs space-y-1">
                <p className="font-medium">配对指纹 · 请与目标电脑显示的内容核对</p>
                <code className="break-all select-all block">{pairing.fingerprint}</code>
              </div>
            )}
          </article>
        );
      })}
    </div>
  );
}

export function DeviceList({
  devices,
  busy,
  revoke,
  remove,
  save,
}: {
  devices: AIDevice[];
  busy: boolean;
  revoke: (id: string) => void;
  remove: (id: string) => void;
  save: (id: string, update: AIDeviceUpdate) => Promise<boolean>;
}) {
  const [editing, setEditing] = useState("");
  if (!devices.length) {
    return (
      <div className="border border-dashed rounded-lg px-5 py-9 text-center space-y-2">
        <Monitor className="size-7 mx-auto text-muted-foreground" aria-hidden="true" />
        <p className="text-sm font-medium">还没有绑定电脑</p>
        <p className="text-sm text-muted-foreground">
          在目标电脑执行生成的连接命令后，电脑会显示在这里。
        </p>
      </div>
    );
  }
  return (
    <div className="divide-y rounded-lg border">
      {devices.map((device) => (
        <article
          key={device.id}
          className="p-4 flex flex-col md:flex-row md:justify-between gap-4 min-w-0"
        >
          <div className="space-y-3 min-w-0">
            <div className="flex items-center gap-2 flex-wrap">
              <p className="font-medium text-sm break-all">{device.name}</p>
              <Badge variant="outline">{deviceLabels[device.status] || device.status}</Badge>
            </div>
            <p className="text-xs text-muted-foreground break-all">
              {device.id} · 最近连接 {aiTime(device.last_seen)}
            </p>
            <div className="flex gap-x-5 gap-y-2 flex-wrap text-xs">
              {["codex", "claude"].map((engine) => {
                const capability = device.capabilities?.[engine];
                return (
                  <span key={engine}>
                    {engine === "codex" ? "Codex" : "Claude"}：
                    {capability?.available
                      ? capability.supports_approval
                        ? "可用 · 支持审批"
                        : "可用 · 无远程审批"
                      : "不可用"}
                  </span>
                );
              })}
            </div>
            <p className="text-xs break-words">
              工作区：
              {device.workspaces?.length
                ? device.workspaces
                    .map(
                      (workspace) =>
                        `${workspace.alias}（${policyLabels[workspace.policy] || workspace.policy}）`,
                    )
                    .join("、")
                : "未上报；请在电脑端配置并启动 Agent"}
            </p>
            <p className="text-xs text-muted-foreground break-words">
              默认 AI：{device.default_engine || "自动选择可用 AI"} · 默认工作区：
              {device.default_workspace || "自动选择工作区"}
            </p>
            {editing === device.id && device.status !== "revoked" && (
              <DeviceEditor
                device={device}
                busy={busy}
                cancel={() => setEditing("")}
                save={async (update) => {
                  if (await save(device.id, update)) setEditing("");
                }}
              />
            )}
          </div>
          <div className="shrink-0 flex gap-2 flex-wrap items-start">
            {device.status !== "revoked" && editing !== device.id && (
              <Button
                variant="outline"
                size="sm"
                disabled={busy}
                onClick={() => setEditing(device.id)}
              >
                编辑信息
              </Button>
            )}
            {device.status !== "revoked" && (
              <ConfirmAction
                label="撤销电脑"
                confirmation="永久撤销此电脑的连接凭证？记录仍会保留。仅暂停 Agent 可在电脑端按 Ctrl+C。"
                disabled={busy}
                onConfirm={() => revoke(device.id)}
              />
            )}
            <ConfirmAction
              label="删除电脑"
              confirmation="从列表删除此电脑并使连接凭证失效？任务历史会保留；在途任务会请求停止，离线电脑无法即时停止。重新连接需要新令牌。"
              disabled={busy}
              onConfirm={() => remove(device.id)}
            />
          </div>
        </article>
      ))}
    </div>
  );
}

function DeviceEditor({
  device,
  busy,
  cancel,
  save,
}: {
  device: AIDevice;
  busy: boolean;
  cancel: () => void;
  save: (update: AIDeviceUpdate) => Promise<void>;
}) {
  const [name, setName] = useState(device.name);
  const [engine, setEngine] = useState<AIDeviceUpdate["default_engine"]>(
    device.default_engine || "",
  );
  const [workspace, setWorkspace] = useState(device.default_workspace || "");
  const [error, setError] = useState("");
  const prefix = `ai-device-${device.id}`;
  return (
    <form
      className="border-t pt-4 space-y-4"
      aria-label={`编辑电脑 ${device.name}`}
      onSubmit={(event) => {
        event.preventDefault();
        if (!name.trim() || new TextEncoder().encode(name.trim()).length > 80) {
          setError("电脑名称不能为空，且最多 80 字节。");
          return;
        }
        setError("");
        void save({ name: name.trim(), default_engine: engine, default_workspace: workspace });
      }}
    >
      <div className="grid gap-4 sm:grid-cols-3">
        <div className="space-y-2">
          <Label htmlFor={`${prefix}-name`}>电脑名称</Label>
          <Input
            id={`${prefix}-name`}
            value={name}
            disabled={busy}
            onChange={(event) => setName(event.target.value)}
            required
            autoComplete="off"
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${prefix}-engine`}>默认 AI</Label>
          <NativeSelect
            id={`${prefix}-engine`}
            className="w-full"
            value={engine}
            disabled={busy}
            onChange={(event) => setEngine(event.target.value as AIDeviceUpdate["default_engine"])}
          >
            <option value="">自动选择</option>
            {(["codex", "claude"] as const).map((item) => (
              <option key={item} value={item} disabled={!device.capabilities?.[item]?.available}>
                {item === "codex" ? "Codex" : "Claude"}
                {!device.capabilities?.[item]?.available ? "（不可用）" : ""}
              </option>
            ))}
          </NativeSelect>
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${prefix}-workspace`}>默认工作区</Label>
          <NativeSelect
            id={`${prefix}-workspace`}
            className="w-full"
            value={workspace}
            disabled={busy}
            onChange={(event) => setWorkspace(event.target.value)}
          >
            <option value="">自动选择</option>
            {device.workspaces?.map((item) => (
              <option key={item.alias} value={item.alias}>
                {item.alias}
              </option>
            ))}
          </NativeSelect>
        </div>
      </div>
      <p className="text-xs text-muted-foreground">
        此处修改名称和聊天默认目标。项目路径与文件修改权限仍由电脑端配置。
      </p>
      {error && (
        <p role="alert" className="text-xs text-destructive">
          {error}
        </p>
      )}
      <div className="flex gap-2">
        <Button type="submit" size="sm" disabled={busy}>
          {busy ? "正在保存…" : "保存电脑信息"}
        </Button>
        <Button type="button" variant="outline" size="sm" disabled={busy} onClick={cancel}>
          取消编辑
        </Button>
      </div>
    </form>
  );
}

function resolveConnectCommand(created: AIConnectTokenResponse): string {
  if (created.command) return created.command;
  return `webot-agent connect --token ${shellQuote(created.token)}`;
}

function BotAIControlPanel({ bot }: { bot: Bot }) {
  const queryClient = useQueryClient();
  const [busy, setBusy] = useState("");
  const [notice, setNotice] = useState("");
  const [actionError, setActionError] = useState<Error | null>(null);
  const [created, setCreated] = useState<AIConnectTokenResponse | null>(null);
  const [copied, setCopied] = useState(false);
  const [selectedTask, setSelectedTask] = useState("");
  const [sender, setSender] = useState("");
  const [deviceId, setDeviceId] = useState("");
  const [workspace, setWorkspace] = useState("");
  const [policy, setPolicy] = useState<AIPolicy>("read-only");

  let connectionError = "";
  try {
    connectionTokenTransport(window.location.origin);
  } catch (error) {
    connectionError = error instanceof Error ? error.message : "连接地址不可用。";
  }

  const key = queryKeys.aiControl.overview(bot.id);
  const query = useQuery({
    queryKey: key,
    queryFn: async () => {
      const overview = await aiControlApi.overview(bot.id);
      return {
        connections: overview.connections || [],
        devices: overview.devices || [],
        grants: overview.grants || [],
        sessions: overview.sessions || [],
        tasks: overview.tasks || [],
      };
    },
    refetchInterval: 5000,
  });

  const detail = useQuery({
    queryKey: queryKeys.aiControl.task(bot.id, selectedTask),
    queryFn: () => aiControlApi.task(selectedTask),
    enabled: !!selectedTask,
    refetchInterval: selectedTask ? 3000 : false,
  });

  const devices = query.data?.devices || [];
  const selectedDevice = devices.find(
    (device) => device.id === deviceId && device.status !== "revoked",
  );
  const selectedWorkspace = selectedDevice?.workspaces?.find((entry) => entry.alias === workspace);
  const refresh = () => queryClient.invalidateQueries({ queryKey: key });

  async function perform(name: string, action: () => Promise<unknown>, success: string) {
    if (busy) return false;
    setBusy(name);
    setActionError(null);
    setNotice("");
    try {
      await action();
      setNotice(success);
      await refresh();
      return true;
    } catch (error) {
      setActionError(error instanceof Error ? error : new Error("操作失败，请刷新后核对状态。"));
      return false;
    } finally {
      setBusy("");
    }
  }

  async function copyCommand() {
    if (!created) return;
    try {
      const ok = await copyText(resolveConnectCommand(created));
      if (!ok) throw new Error("copy failed");
      setActionError(null);
      setCopied(true);
    } catch {
      setCopied(false);
      setActionError(new Error("无法写入剪贴板，请选中连接命令后手动复制。"));
    }
  }

  const showCreatedToken = created && created.expires_at * 1000 > Date.now();

  return (
    <div className="space-y-5 min-w-0">
      <div className="flex justify-between gap-3 flex-wrap items-center">
        <p className="text-sm text-muted-foreground">
          微信自然语言直控（仅限已授权操作者） · 每 5 秒更新
        </p>
        <Button
          variant="outline"
          size="sm"
          disabled={query.isFetching || !!busy}
          onClick={() => void refresh()}
        >
          <RefreshCw className={query.isFetching ? "motion-safe:animate-spin" : ""} />
          刷新
        </Button>
      </div>
      {notice && (
        <p role="status" className="text-sm rounded-lg border px-4 py-3">
          {notice}
        </p>
      )}
      {actionError && <ErrorNotice title="操作未完成，请核对后重试" error={actionError} />}
      {query.isError ? (
        <ErrorNotice
          title="暂时无法加载 AI 控制信息"
          error={query.error}
          retry={() => void refresh()}
        />
      ) : query.isLoading ? (
        <div aria-label="正在加载 AI 控制信息" className="space-y-3">
          <Skeleton className="h-32" />
          <Skeleton className="h-48" />
        </div>
      ) : (
        <Tabs defaultValue="devices">
          <TabsList>
            <TabsTrigger value="devices">电脑与授权</TabsTrigger>
            <TabsTrigger value="tasks">
              任务记录{query.data?.tasks.length ? `（${query.data.tasks.length}）` : ""}
            </TabsTrigger>
          </TabsList>

          <TabsContent value="devices" className="space-y-8 pt-4 min-w-0">
            <section className="space-y-4" aria-label="电脑连接">
              <SectionHeading
                title="连接运行 AI 的电脑"
                action={
                  <Button
                    disabled={!!busy || !!connectionError}
                    onClick={() =>
                      void perform(
                        "connect-token",
                        async () => {
                          setCreated(await aiControlApi.createConnectToken(bot.id));
                          setCopied(false);
                        },
                        "连接令牌已生成。在目标电脑执行整条命令，按提示确认工作区后会自动上线。",
                      )
                    }
                  >
                    {busy === "connect-token" ? "正在生成…" : "生成连接令牌"}
                  </Button>
                }
              >
                目标电脑使用一次性连接令牌自动绑定到当前微信账号。令牌仅展示一次，5 分钟有效。
              </SectionHeading>
              {connectionError && (
                <p role="alert" className="text-sm text-destructive">
                  {connectionError}
                </p>
              )}
              <AgentSetupGuide origin={window.location.origin} />
              {showCreatedToken && (
                <div className="rounded-lg border p-4 space-y-3">
                  <p className="text-sm font-medium">
                    在目标电脑执行 · 有效至 {aiTime(created.expires_at)}
                  </p>
                  <p className="text-xs text-muted-foreground">
                    在目标电脑的项目目录中执行，按提示确认工作区即可连接。请勿将连接令牌发给其他人。
                  </p>
                  <p className="text-xs text-muted-foreground">
                    需要 webot-agent 0.4.0+；已安装旧版请先运行：
                    <code className="block break-all mt-1">
                      npm install -g webot-agent@latest --registry=https://registry.npmjs.org/
                    </code>
                  </p>
                  <pre
                    className="text-xs rounded bg-muted/40 p-3 whitespace-pre-wrap break-all select-all"
                    tabIndex={0}
                  >
                    {resolveConnectCommand(created)}
                  </pre>
                  <Button variant="outline" size="sm" onClick={() => void copyCommand()}>
                    {copied ? <Check /> : <Copy />}
                    {copied ? "已复制" : "复制命令"}
                  </Button>
                </div>
              )}
              <PairingList
                pairings={query.data?.connections || []}
                busy={!!busy}
                approve={(id) =>
                  void perform(
                    `approve:${id}`,
                    () => aiControlApi.approveConnection(id),
                    "已批准绑定。电脑上线后会自动关联当前账号的微信。",
                  )
                }
                remove={(id) =>
                  void perform(
                    `connection-delete:${id}`,
                    async () => {
                      await aiControlApi.deleteConnection(id);
                      if (created?.connection_id === id) setCreated(null);
                    },
                    "连接记录已删除，已绑定电脑不受影响。",
                  )
                }
              />
            </section>

            <section className="space-y-4" aria-label="已绑定电脑">
              <SectionHeading title="已绑定电脑">
                能力与工作区别名由目标电脑上报，网页不能提高本地权限上限。
              </SectionHeading>
              <DeviceList
                devices={devices}
                busy={!!busy}
                save={(id, update) =>
                  perform(
                    `device-update:${id}`,
                    () => aiControlApi.updateDevice(id, update),
                    "电脑信息已保存。下次连接电脑将使用新的默认 AI 和工作区。",
                  )
                }
                revoke={(id) =>
                  void perform(
                    `revoke:${id}`,
                    () => aiControlApi.revokeDevice(id),
                    "电脑已撤销，新任务将被拒绝。在途任务的停止仍需电脑端确认。",
                  )
                }
                remove={(id) =>
                  void perform(
                    `device-delete:${id}`,
                    () => aiControlApi.deleteDevice(id),
                    "电脑已删除，连接凭证已失效。任务历史已保留，重新绑定请生成新令牌。",
                  )
                }
              />
            </section>

            <section className="space-y-4" aria-label="微信操作者授权">
              <SectionHeading title="微信操作者授权">
                当前账号扫码绑定的微信默认可操作已连接电脑，无需手动授权自己。
                下方可添加其他联系人；权限受电脑端上限限制，仅接收私聊。
              </SectionHeading>
              <form
                className="grid gap-4 rounded-lg border p-4 sm:grid-cols-2 lg:grid-cols-4"
                onSubmit={(event) => {
                  event.preventDefault();
                  if (!sender.trim() || !selectedDevice || !selectedWorkspace) return;
                  void perform(
                    "grant",
                    async () => {
                      await aiControlApi.saveGrant({
                        bot_id: bot.id,
                        sender_id: sender.trim(),
                        device_id: deviceId,
                        workspace,
                        policy,
                      });
                      setSender("");
                    },
                    "操作者授权已保存。授权用户在微信中直接说“查看我的电脑”即可查看并连接可用电脑。",
                  );
                }}
              >
                <div className="space-y-2">
                  <Label htmlFor="ai-grant-sender">微信操作者 ID</Label>
                  <Input
                    id="ai-grant-sender"
                    value={sender}
                    onChange={(event) => setSender(event.target.value)}
                    autoComplete="off"
                    maxLength={256}
                    placeholder="复制真实 sender ID"
                    disabled={!!busy}
                    required
                  />
                  <p className="text-xs text-muted-foreground">
                    可从「账号详情 &gt; 最近消息」或「会员与卡密」中复制真实 sender ID，不填写昵称。
                  </p>
                </div>
                <div className="space-y-2">
                  <Label htmlFor="ai-grant-device">目标电脑</Label>
                  <NativeSelect
                    id="ai-grant-device"
                    className="w-full"
                    value={deviceId}
                    disabled={!!busy}
                    required
                    onChange={(event) => {
                      setDeviceId(event.target.value);
                      setWorkspace("");
                      setPolicy("read-only");
                    }}
                  >
                    <option value="">请选择电脑</option>
                    {devices
                      .filter((device) => device.status !== "revoked")
                      .map((device) => (
                        <option key={device.id} value={device.id}>
                          {device.name}
                        </option>
                      ))}
                  </NativeSelect>
                </div>
                <div className="space-y-2">
                  <Label htmlFor="ai-grant-workspace">工作区别名</Label>
                  <NativeSelect
                    id="ai-grant-workspace"
                    className="w-full"
                    value={workspace}
                    disabled={!!busy || !selectedDevice}
                    required
                    onChange={(event) => {
                      setWorkspace(event.target.value);
                      setPolicy("read-only");
                    }}
                  >
                    <option value="">请选择工作区</option>
                    {selectedDevice?.workspaces?.map((entry) => (
                      <option key={entry.alias} value={entry.alias}>
                        {entry.alias}
                      </option>
                    ))}
                  </NativeSelect>
                </div>
                <div className="space-y-2">
                  <Label htmlFor="ai-grant-policy">授权上限</Label>
                  <NativeSelect
                    id="ai-grant-policy"
                    className="w-full"
                    value={policy}
                    disabled={!!busy}
                    onChange={(event) => setPolicy(event.target.value as AIPolicy)}
                  >
                    <option value="read-only">只读</option>
                    <option
                      value="workspace-write"
                      disabled={selectedWorkspace?.policy !== "workspace-write"}
                    >
                      允许工作区修改
                    </option>
                  </NativeSelect>
                  {selectedWorkspace?.policy === "read-only" && (
                    <p className="text-xs text-muted-foreground">
                      此工作区在电脑端为只读。需要修改时，先停止 Agent，再运行
                      <code className="block break-all mt-1">
                        webot-agent connect --policy workspace-write
                      </code>
                      使用原状态目录和工作区别名重新连接后刷新；自定义状态目录需保留 --state-dir。
                    </p>
                  )}
                </div>
                <div className="sm:col-span-2 lg:col-span-4">
                  <Button type="submit" disabled={!!busy || !sender.trim() || !selectedWorkspace}>
                    {busy === "grant" ? "正在保存…" : "保存授权"}
                  </Button>
                </div>
              </form>
              {query.data?.grants.length ? (
                <div className="divide-y rounded-lg border">
                  {query.data.grants.map((grant) => (
                    <article key={grant.id} className="p-4 flex justify-between gap-3 flex-wrap">
                      <div className="space-y-1 min-w-0">
                        <div className="flex items-center gap-2 flex-wrap">
                          <p className="text-sm font-mono break-all">{grant.sender_id}</p>
                          {grant.owner_default && <Badge variant="outline">本人默认授权</Badge>}
                        </div>
                        <p className="text-xs text-muted-foreground break-all">
                          {devices.find((device) => device.id === grant.device_id)?.name ||
                            grant.device_id}{" "}
                          / {grant.workspace} · {policyLabels[grant.policy]}
                        </p>
                      </div>
                      {grant.owner_default ? (
                        <p className="text-xs text-muted-foreground">
                          随当前账号绑定与电脑本地权限同步
                        </p>
                      ) : (
                        <ConfirmAction
                          label="移除授权"
                          confirmation="撤销此联系人的这项访问权限？"
                          disabled={!!busy}
                          onConfirm={() =>
                            void perform(
                              `grant-delete:${grant.id}`,
                              () => aiControlApi.deleteGrant(grant.id),
                              "授权已移除。后续操作将重新检查权限。",
                            )
                          }
                        />
                      )}
                    </article>
                  ))}
                </div>
              ) : (
                <p className="text-sm text-muted-foreground">
                  电脑上线后会关联当前账号的扫码微信。若账号缺少扫码身份，请先完成微信绑定；其他联系人可在上方添加。
                </p>
              )}
            </section>

            <section className="border-t pt-5 space-y-3">
              <h2 className="text-base font-semibold">在微信用自然语言开始对话</h2>
              <pre className="text-xs leading-relaxed rounded-lg bg-muted/40 p-4 whitespace-pre-wrap break-words">
                {"查看我的电脑\n连接电脑\n帮我检查电脑项目报错\n继续解释刚才的问题\n退出电脑控制"}
              </pre>
              <p className="text-sm text-muted-foreground max-w-[75ch]">
                直接在微信中说“查看我的电脑”或“连接电脑”，AI 意图路由会自动路由到 AI
                控制（严格限制仅号主与已授权操作者可用）。进入后，普通消息会直接发送给该电脑的默认 AI
                和工作区，直到说“退出电脑控制”。退出聊天环境不会停止已经提交的任务。
              </p>
              <p className="text-sm text-muted-foreground max-w-[75ch]">
                在任务前加“只读”可将本次任务限制为只读。Claude 使用受控文件工具；Codex
                受本机沙箱限制，扩权请求会被拒绝。
              </p>
            </section>
          </TabsContent>

          <TabsContent value="tasks" className="space-y-5 pt-4 min-w-0">
            <SectionHeading title="任务记录">
              显示最近最多 100 条任务。执行结果与微信通知分别记录，不提供盲目重跑操作。
            </SectionHeading>
            {!query.data?.tasks.length ? (
              <div className="rounded-lg border border-dashed p-8 text-center space-y-2">
                <p className="font-medium text-sm">还没有 AI 任务</p>
                <p className="text-sm text-muted-foreground">
                  连接电脑并授权后，在微信中直接说“查看我的电脑”或“帮我检查电脑项目报错”即可开始对话。
                </p>
              </div>
            ) : (
              <div className="rounded-lg border divide-y">
                {query.data.tasks.map((task) => (
                  <article key={task.id} className="p-4 min-w-0">
                    <div className="flex justify-between items-start flex-wrap gap-3">
                      <div className="space-y-2 min-w-0 flex-1">
                        <div className="flex gap-3 items-center flex-wrap">
                          <AITaskStatus status={task.status} />
                          <time className="text-xs text-muted-foreground">
                            {aiTime(task.created_at)}
                          </time>
                        </div>
                        <p className="text-sm line-clamp-2 break-words">{task.prompt}</p>
                        <p className="text-xs text-muted-foreground break-all">
                          {task.engine} / {task.workspace} ·{" "}
                          {devices.find((device) => device.id === task.device_id)?.name ||
                            task.device_id}{" "}
                          ·{" "}
                          {aiNotificationLabels[task.notification_status] ||
                            task.notification_status ||
                            "尚未通知"}
                        </p>
                      </div>
                      <Button
                        variant="outline"
                        size="sm"
                        aria-expanded={selectedTask === task.id}
                        onClick={() => setSelectedTask(selectedTask === task.id ? "" : task.id)}
                      >
                        {selectedTask === task.id ? "收起详情" : "查看详情"}
                      </Button>
                    </div>
                    {selectedTask === task.id && (
                      <div className="mt-4">
                        {detail.isError ? (
                          <ErrorNotice
                            title="无法加载任务详情"
                            error={detail.error}
                            retry={() => void detail.refetch()}
                          />
                        ) : detail.isLoading || !detail.data ? (
                          <Skeleton className="h-36" aria-label="正在加载任务详情" />
                        ) : (
                          <AITaskDetail
                            task={detail.data.task}
                            approvals={detail.data.approvals || []}
                            busy={!!busy}
                            onCancel={() =>
                              void perform(
                                `cancel:${task.id}`,
                                () => aiControlApi.cancelTask(task.id),
                                "停止请求已记录，请等待执行器确认。",
                              )
                            }
                            onResolve={(id, allow) =>
                              void perform(
                                `resolve:${id}`,
                                () => aiControlApi.resolveApproval(id, allow),
                                allow ? "已批准此次操作。" : "已拒绝此次操作。",
                              )
                            }
                            onDelete={() =>
                              void perform(
                                `delete:${task.id}`,
                                async () => {
                                  await aiControlApi.deleteTask(task.id);
                                  setSelectedTask("");
                                },
                                "任务记录已删除；来源去重摘要仍按保留期保存。",
                              )
                            }
                          />
                        )}
                      </div>
                    )}
                  </article>
                ))}
              </div>
            )}
          </TabsContent>
        </Tabs>
      )}
    </div>
  );
}

export function AIControlPage() {
  const { id: routeBotId } = useParams<{ id: string }>();
  const bots = useBots();
  const setAIControl = useSetBotAIControl();
  const [chosenBotId, setChosenBotId] = useState("");
  const [toggleError, setToggleError] = useState<Error | null>(null);

  const botId = routeBotId || chosenBotId || bots.data?.[0]?.id || "";
  const selectedBot = bots.data?.find((b) => b.id === botId) || null;
  const isEnabled = selectedBot?.ai_control_enabled !== false && Boolean(selectedBot?.ai_control_enabled);

  async function handleToggleAIControl(enabled: boolean) {
    if (!selectedBot) return;
    setToggleError(null);
    try {
      await setAIControl.mutateAsync({ botId: selectedBot.id, enabled });
    } catch (err) {
      setToggleError(err instanceof Error ? err : new Error("切换 AI 控制开关失败"));
    }
  }

  return (
    <div className="space-y-6 min-w-0">
      <header className="space-y-2">
        <h1 className="text-2xl font-semibold tracking-tight">AI 控制</h1>
        <p className="text-sm text-muted-foreground max-w-[75ch]">
          直接绑定到微信账号，通过微信指挥目标电脑上的 Claude Code 或 Codex 工作。先开启账号的 AI 控制，再生成令牌连接电脑。
        </p>
      </header>

      {bots.isError ? (
        <ErrorNotice
          title="无法加载微信账号"
          error={bots.error}
          retry={() => void bots.refetch()}
        />
      ) : bots.isLoading ? (
        <Skeleton className="h-12" aria-label="正在加载微信账号" />
      ) : !bots.data?.length ? (
        <div className="border rounded-lg p-6 space-y-3">
          <p className="text-sm">先绑定一个微信账号，再开启 AI 控制。</p>
          <Button asChild variant="outline">
            <Link to="/dashboard/accounts">前往账号管理</Link>
          </Button>
        </div>
      ) : (
        <>
          <div className="flex items-end justify-between gap-4 flex-wrap">
            <div className="flex items-end gap-4 flex-wrap">
              <div className="space-y-2">
                <Label htmlFor="ai-bot">微信账号</Label>
                <NativeSelect
                  id="ai-bot"
                  value={botId}
                  onChange={(event) => {
                    setChosenBotId(event.target.value);
                    setToggleError(null);
                  }}
                  disabled={!!routeBotId}
                  className="block min-w-52 max-w-full"
                >
                  {bots.data.map((bot) => (
                    <option key={bot.id} value={bot.id}>
                      {botDisplayName(bot)}
                    </option>
                  ))}
                </NativeSelect>
              </div>
              {selectedBot && (
                <div className="flex items-center gap-2.5 h-9 px-3 rounded-lg border bg-card">
                  <Label htmlFor="ai-control-enabled" className="text-xs font-medium cursor-pointer">
                    启用 AI 控制
                  </Label>
                  <Switch
                    id="ai-control-enabled"
                    checked={isEnabled}
                    disabled={setAIControl.isPending}
                    onCheckedChange={(checked) => void handleToggleAIControl(checked)}
                  />
                </div>
              )}
              <Button variant="ghost" asChild>
                <Link to={`/dashboard/accounts/${botId}`}>账号详情</Link>
              </Button>
            </div>
          </div>

          {toggleError && <ErrorNotice title="无法更新 AI 控制开关" error={toggleError} />}

          {selectedBot && !isEnabled ? (
            <div className="rounded-xl border border-dashed p-8 space-y-4">
              <div className="h-11 w-11 rounded-2xl bg-primary/10 text-primary flex items-center justify-center">
                <Power className="size-5" aria-hidden="true" />
              </div>
              <div className="space-y-1.5">
                <h2 className="font-semibold text-base">
                  「{botDisplayName(selectedBot)}」尚未开启 AI 控制
                </h2>
                <p className="text-sm text-muted-foreground max-w-[70ch]">
                  开启后即可在此生成连接令牌，将电脑端 webot-agent 绑定到此微信账号，并在微信中直接用自然语言远程驱动
                  Claude Code 或 Codex（仅限号主与已授权操作者）。
                </p>
              </div>
              <Button
                disabled={setAIControl.isPending}
                onClick={() => void handleToggleAIControl(true)}
              >
                {setAIControl.isPending ? "正在开启…" : "立即开启 AI 控制"}
              </Button>
            </div>
          ) : selectedBot ? (
            <BotAIControlPanel key={selectedBot.id} bot={selectedBot} />
          ) : null}
        </>
      )}
    </div>
  );
}
