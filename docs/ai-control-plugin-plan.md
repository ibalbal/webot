# webot AI 控制插件定制方案

方案日期：2026-11-12。实施更新：2026-11-14。状态：服务端插件、电脑端 Agent 和管理页面已实现；本地构建与自动化验证已开展，真实两台电脑、微信和模型账号验收尚未进行。具体证据见[验证记录](ai-control-validation.md)，实际安装步骤见[使用说明](ai-control-usage.md)。

## 0. 实施状态与相对原方案的调整

本文保留原始分阶段设计及验收目标，以下调整是本次代码的实际实现边界；不应把后文的完整验收目标当作已经通过的测试。

- 服务端复用现有 webot，以 builtin App 加专用 Agent WebSocket 接入；未额外部署 Hub，也未修改当前运行实例。
- 服务端用独立 `ai_control_state` SQL CAS 类型化快照替代下文列出的七类实体独立表。SQLite 与 PostgreSQL 均有存储实现和迁移；本次实际数据库验证为 SQLite，PostgreSQL 实连验收尚未进行。首版只按单实例运行。
- Agent 使用身份绑定、权限为 0600 的原子 JSON 日志和独占进程锁，替代最初设想的本地 SQLite。任务意图、事件序号、待确认输出和精确 provider 会话映射持久化，重启不盲目重跑。
- Claude 使用 SDK 中由本 Agent 显式提供的工作区文件工具；关闭原生工具、自动加载的项目设置和插件，不开放 shell 或任意外部 MCP。Codex 使用显式目录权限 profile，并拒绝命令/网络扩权。
- 已实现 `pair`、`workspace add/list`、`doctor` 和 `start`。本版前台运行，不提供自动安装自启动服务的命令；普通 `exec`/`-p` 兼容执行模式也未交付。
- 当前设备凭证保存在仅本用户可读的 0600 配置文件中，未集成操作系统凭据库。微信通知包含开始、审批和最终结果，未加入定时进度推送；网页可查看受控实时输出。
- 管理页面包含配对确认、设备及操作者授权、任务、审批、停止和终态删除。删除任务保留来源去重摘要，不删除现有微信原始消息历史。
- 本机验证环境为 macOS；Linux 电脑端尚未进行独立端到端验收，Windows 仍属后续范围。后续已部署服务端到 3.2，并由 npm 接受 `webot-agent@0.1.0` 的公开发布；分别见[部署回执](ai-control-deployment-3.2.md)及[发布记录](../agent/PUBLISHING.md)。未推送代码、未发送真实微信消息或调用模型完成任务。

## 1. 已确定的部署方式

在现有 webot 中新增「AI 控制」App 插件，在运行 AI 的电脑上安装 `webot-agent`。

```text
你：手机微信 / 电脑微信
          │ 对话、任务、批准或拒绝
          ▼
部署电脑 / NAS / 服务器
  现有 webot
    微信入口 → AI 控制插件 → 设备、会话、任务管理
                             ▲
                             │ HTTPS / WSS，目标电脑主动连接
                             ▼
目标电脑：webot-agent
  本地工作目录、权限策略、执行日志
      ├─ Codex adapter → 本机 Codex app-server
      └─ Claude adapter → Claude Agent SDK 执行环境
```

- 不额外部署一套完整 Hub；现有 webot 是消息入口和设备连接入口。
- 部署电脑和目标电脑可以是同一台，也可以分开。多台目标电脑各自安装 Agent。
- 目标电脑无需公网 IP 或入站端口。webot 地址必须能从目标电脑访问，生产连接使用 HTTPS/WSS；同网可用内网地址，跨网需现有域名或经认证的私网网络。
- AI 的计算、文件访问与命令执行发生在目标电脑。目标电脑休眠或离线时不能执行新任务。
- 账号凭证留在目标电脑；Agent 使用受支持的本地认证配置，具体账号/SDK兼容性在联调时验证。
- 目标平台为 macOS、Linux；本次先完成 macOS 本地验证。Linux 和 Windows 的独立运行验收以发布兼容表为准。

## 2. 插件形态与技术选择

| 部分 | 选择 | 理由 |
| --- | --- | --- |
| 服务端插件 | Go builtin App，slug `ai-control`，默认 handle `ai` | 复用现有安装、Bot归属、消息路由和统一发送策略 |
| 设备连接 | 新增专用 Agent WSS 路由 | 按设备认证，支持一份安装下多台电脑、任务回执和重连 |
| 电脑端 | TypeScript 常驻 Agent，独立安装包 `webot-agent` | 便于接入 Claude SDK，并封装 Codex 子进程协议 |
| Codex | app-server，经本地 stdio 连接 | 使用正式会话、turn、审批及中断接口 |
| Claude | Agent SDK，streaming input | 使用正式输入、权限回调及中断接口 |
| 数据 | 服务端沿用 SQLite/PostgreSQL；Agent 本地持久化任务日志 | 重启可恢复映射，重复投递可识别 |

这里的插件是 webot 的 App 模块，不是 JS Webhook 脚本，也不要求安装 Claude/Codex 内部插件。首版需要随 webot 新版本发布服务端模块；装好后可在应用页启停，电脑端单独更新。

普通 `codex exec` / `claude -p` 若后续增加，只能作为明确标记无双向审批能力的兼容模式；本版未实现该模式。

## 3. 实际使用流程

### 首次安装和绑定

1. 在 webot 的某个 Bot 上安装「AI 控制」，选择允许操作的微信联系人。默认拒绝其他联系人和群聊，不把第一个发消息的人自动当成管理员。
2. 在插件的「电脑」页创建配对申请，生成一次性配对码，有效期5分钟。
3. 在目标电脑安装并运行配对命令，填写 webot 地址、配对码和电脑名称。
4. webot 页面显示新电脑名称与配对指纹；登录用户核对后确认绑定，才发放设备凭证。配对码只能提交一次，失败次数受限。
5. 在目标电脑配置工作区别名，例如 `webot` 对应 `/Users/y/GolandProjects/webot`，选择允许的 AI 和权限上限，然后启动 Agent。
6. 在微信发送 `@ai 电脑`，看到在线电脑、可用 AI 和工作区别名，即可开始任务。

当前已实现的命令如下；本地构建安装方法见使用说明：

```sh
webot-agent pair --server https://你的-webot-地址 --code 一次性配对码 --name 我的Mac
webot-agent workspace add webot /Users/y/GolandProjects/webot
webot-agent doctor
webot-agent start
```

`doctor` 输出配对标识、工作区别名和本地执行器能力探测，不调用模型完成付费任务；它不验证真实登录、账户余额或跨网络任务可用性。本版不提供自启动安装命令，配对也不修改系统启动项。

### 日常对话

```text
我：@ai 使用 我的Mac codex webot
插件：已选择 我的Mac / Codex / webot；创建会话 S12。

我：@ai 检查这个项目启动失败的原因，先不要修改文件
插件：任务 T31 已接收，等待目标电脑确认。
插件：T31 已开始。
AI：……诊断结果……

我：@ai 修复刚才的问题
插件：T32 需要批准操作 A7：修改 src/example.ts。
       回复「@ai 批准 A7」或「@ai 拒绝 A7」，5分钟内有效。
我：@ai 批准 A7
AI：……处理结果……

我：@ai 状态
我：@ai 停止 T32
我：@ai 新会话
```

- `电脑`、`使用 <电脑> <AI> <工作区>`、`状态 [任务号]`、`停止 <任务号>`、`新会话`、`批准 <审批号>`、`拒绝 <审批号>` 使用确定性规则解析。
- 其他 `@ai` 后的文本原样交给选定 AI，不再经过服务端另一个模型解释或改写。
- 首版每次消息显式提及 `@ai`；设备、AI或工作区未选定时给出可选项，不猜测目标。
- 切换 AI、电脑或工作区会切换到对应独立会话；不把 Claude 的 session ID 交给 Codex，也不声称两种 AI 自动共享上下文。
- 同一工作区默认同时只执行一个修改任务；首版保守地串行执行该工作区的所有任务，避免跨会话/跨AI修改冲突。用户连续发的任务进入可见队列，可取消排队任务。
- Agent 不接管用户在另一个终端打开的交互会话，只管理自己创建并保存的会话。

## 4. 首版功能与边界

首版包括：双端配对、一安装多设备、指定工作区别名、Claude/Codex切换、持续对话、新会话、查询状态、停止任务、一次性远程审批、重连恢复、结果回传、设备撤销，以及简单设备/任务管理页。

首版以私聊为验收范围。群聊、鼠标键盘控制、桌面截图、任意终端透传、文件上传下载、自动提交代码、自动部署与跨AI历史迁移留作后续能力。

“通过对话控制 AI”指让 AI 在允许范围内工作，并处理其状态和权限请求；不等同于完整远程桌面。

## 5. 消息和任务的一致性

### 身份与会话

- 服务端从现有微信事件取得真实 `sender.id`，检查 Bot归属、安装启用状态及操作者白名单；不接受提示词里自报的身份。
- 会话唯一范围：`owner_id + installation_id + bot_id + sender_id + device_id + engine + workspace_id`。首版拒绝非空 group；未来群聊启用时必须纳入 group_id。
- 保存准确的 provider session/thread ID，禁止用 `--last` 或 `--continue` 查找不确定的最近会话。
- 对所有支持的入站路径补齐稳定的原始消息标识。以 `installation_id + bot_id + 原始消息ID` 建立入站去重键；当前重新生成的 App event UUID 不能代替原始消息ID。
- 无稳定来源标识的事件不得以普通文本哈希假装可靠去重；首版拒绝执行并返回可诊断错误。

### 任务状态

```text
queued → dispatched → running ↔ waiting_approval → succeeded / failed
   │          │          │
   └──────────┴──────────┴→ cancel_requested → canceled（执行器确认后）

未开始且过期 → expired
已交给执行器但无法确认结果 → unknown
```

- 新任务先落库，再下发；`task.accepted` 必须表示 Agent 已持久化接收，不能把服务端 WS 入队当成电脑已收到。
- Agent 先持久化 task_id，再启动执行；重复 task_id 返回已知状态，不再次执行。
- Agent 启动前写入执行意图。若崩溃发生在提交给模型与记录确认之间，恢复时标记 unknown，核对 provider 会话后再决定；不自动重跑，也不承诺分布式严格 exactly-once。
- 有在途任务时追加消息不会并行送进同一会话。排队、审批、取消都绑定明确任务ID。
- 收到取消请求立即停止后续排队派发；执行中的任务等待 provider 中断确认。超时无法确认时显示“停止未确认”，不写成 canceled。停止不回滚已经完成的修改。

### 断线与超时

- 默认20秒心跳，60秒无响应标记离线；指数退避重连，1秒至30秒并加随机抖动。
- 对已离线电脑不接收新的执行任务，提示用户上线后重新发送；已派发未确认的任务使用同一 task_id 重试，60秒派发有效期届满后过期，避免几小时后意外执行。
- 已确认的在途任务遇网络断开可继续运行，直到本地30分钟任务上限；结果缓存在本地。断网不等于任务已经停止。
- 重新连接先核对任务状态、已确认事件序号和待审批请求，再恢复派发。provider状态无法还原时转 unknown，不从头执行。
- 审批默认5分钟超时拒绝；旧会话或进程重启后无法证明仍有效的审批直接作废，需要执行器重新发起。
- 撤销设备立即阻止新任务并尝试中断在途任务；离线设备无法保证即时中断，本地超时仍生效。重新联网收到认证撤销时终止受管任务。

### 结果与微信通知

- 执行状态与通知状态分别持久化。AI成功但微信通知失败，任务仍是 succeeded，只重试通知，不再执行 AI。
- 本地实时输出可以流式传输；微信只发送开始、必要进展、审批和最终结果。进展最多每15秒一次且默认最多3次，完整日志在 webot 任务页查看。
- 微信统一走现有发送策略及持久化发送服务，保留 trace_id。每条确定的通知使用固定幂等键，例如 `ai:<task_id>:final:1`。
- 微信返回 accepted 只表示接口接受；发送结果 unknown 时沿用现有核对策略，不盲目补发。
- 现有项目已验证静默35小时后的旧上下文可能被微信拒绝。长任务通知失败时保留结果，用户再次发 `@ai 状态 T31` 后查询，不能承诺永久主动推送。

## 6. 本地权限和微信审批

- 权限取服务端操作者权限、目标电脑本地策略和当前任务限制的交集。微信对话可以缩小权限，不能提高本地设置的上限。
- 默认只读；本地管理员可为指定工作区启用“允许修改，敏感操作询问”。命令执行必须使用经过验收的 provider沙箱/受限执行配置；Claude 的工具审批本身不当作 OS 沙箱。
- 工作区别名由目标电脑本地配置。远端只能引用别名，不能提交任意路径、CLI参数、环境变量或可执行文件路径。检查 canonical path、符号链接和越界访问；固定 cwd 本身不是权限隔离。
- 生产默认禁用无人值守的权限绕过模式。自动允许列表只覆盖本地明确授予的操作；不是每个工具调用都会出现审批回调。
- 审批绑定安装、操作者、设备、会话、任务、provider请求ID与操作摘要；仅原始授权操作者可决定，一次生效，过期拒绝。
- 不把一句泛化的“同意”用于批准多个请求；批准内容发生变化必须重新请求。首版不提供“永久允许全部”。
- AI输出、项目文件、模型工具调用都不能修改设备绑定、操作者白名单或审批状态。
- 设备持有独立凭证，不持有 Bot管理员密码或永久 App Token。凭证本地存系统凭据库，暂不支持时使用仅当前用户可读的文件；服务端只存令牌摘要，并支持轮换和撤销。
- 启动AI子进程时移除桥接设备令牌等非必要环境变量；本地模型认证仍仅留在目标电脑。
- 日志不记录配对码、令牌或完整凭证。任务内容与结果作为受权限控制的业务数据，默认保留7天，可手动删除；来源消息仍遵循现有消息历史保留策略，不虚称删除任务就删除所有原始消息。

## 7. 拟新增接口与协议

以下是原定的 webot 接口设计；本次已实现这些核心接口，并增加授权管理、审批决策及终态任务删除。准确路由与字段见[协议说明](ai-control-protocol.md)，这些都不是厂商 API。

| 接口 | 鉴权与用途 |
| --- | --- |
| `POST /api/ai-control/pairings` | webot登录态；为有权管理的安装创建配对码 |
| `POST /agent/v1/pairings/claim` | 一次性配对码；登记设备候选及指纹，尚不能执行 |
| `POST /api/ai-control/pairings/{id}/approve` | webot登录态；确认设备及操作者范围 |
| `POST /agent/v1/pairings/complete` | claim返回的短期领取凭证；完成后领取一次性展示的设备令牌 |
| `GET /agent/v1/connect` | 设备Bearer令牌；升级WSS，令牌不放URL |
| `GET /api/ai-control/devices` | 登录态；仅返回自身授权设备与工作区别名 |
| `DELETE /api/ai-control/devices/{id}` | 登录态；撤销自身设备并发起取消 |
| `GET /api/ai-control/tasks` | 登录态；按自身安装筛选任务 |
| `GET /api/ai-control/tasks/{id}` | 登录态；任务详情、受控输出及通知状态 |
| `POST /api/ai-control/tasks/{id}/cancel` | 登录态且有任务操作权；与聊天取消共用服务层 |

配对相关接口都限流；claim和complete凭证同样短期有效且只存摘要。所有管理接口还需检查安装/Bot归属，不能只校验“已经登录”。

WSS握手包含 `protocol_version / agent_version / capabilities / workspace_aliases / connection_epoch`；能力由本地探测产生，界面据此显示可用/不可用。

事件族：

```text
服务端 → Agent：task.submit / task.cancel / approval.resolve / state.sync / event.ack
Agent → 服务端：device.hello / task.accepted / task.started / output.delta
                 approval.requested / task.completed / task.failed / task.canceled
                 state.snapshot / event.ack
双向：heartbeat / protocol.error
```

每条业务事件有协议版本、event_id、device_id、connection_epoch、递增seq；任务事件额外含 task_id/session_id，审批含 approval_id。只有落库成功后才能回复持久化 ACK，ACK不再触发ACK。重复事件幂等处理；帧默认上限64 KiB，长输出分片并在最终事件附完整内容哈希。

每个设备只允许一个有效连接epoch。旧连接发来的启动/审批/完成事件必须核对epoch和任务归属；重连后通过状态核对接续旧任务，不能让两个执行器同时领取同一任务。

首版服务端按现有单实例部署验收；多副本运行前需补齐设备连接路由、跨实例通知和执行租约测试，不能只靠进程内连接表宣称支持集群。

## 8. 数据与代码落点

服务端新增独立存储接口，不把AI任务塞入现有消息发送队列：

| 数据 | 关键内容 |
| --- | --- |
| `ai_pairings` | 安装归属、配对码摘要、领取凭证摘要、候选设备、公钥/随机指纹、有效期、状态 |
| `ai_devices` | 所有者、安装、名称、设备令牌摘要、能力、工作区别名、在线时间、撤销状态、连接epoch |
| `ai_operator_grants` | 安装、真实sender、设备/工作区范围、权限上限 |
| `ai_sessions` | 完整会话范围、provider ID、工作区、权限策略版本 |
| `ai_tasks` | 来源消息去重键、会话、固定目标、提示词、状态、派发期限、超时、结果、通知回执 |
| `ai_task_events` | 任务事件、序号、事件去重键、输出片段与消费确认 |
| `ai_approvals` | provider请求映射、固定操作摘要、授权操作者、状态、有效期、决策版本 |

Agent本地独立保存任务接收/执行意图、provider映射、工作区策略和待确认事件。SQLite/PostgreSQL迁移须成对编写，迁移编号以实施时最新编号分配，避免覆盖当前未提交迁移。

本次新增代码的主要落点：

```text
internal/builtin/aicontrol/       manifest、事件handler
internal/aicontrol/              配对、设备、会话、任务、审批服务
internal/api/ai_control_*.go     管理接口、配对接口、Agent WSS
internal/store/ai_control.go     独立存储接口与模型
internal/store/sqlite/           SQLite实现及迁移
internal/store/postgres/         PostgreSQL实现及迁移
agent/                          TypeScript CLI、连接、日志、adapters
web/src/pages/                  现有布局内的设备/任务页面
```

需要接入 `main.go` 的注册及启动依赖、`internal/api/router.go` 路由和 `internal/bot/app_dispatch.go` 的插件专属投递边界。其它未提交工作保持原样。

## 9. Phase 0：已完成的证据发现及实施前复核

### 仓库中确认的接口

| 来源 | 可复制模式 / 已确认限制 |
| --- | --- |
| `internal/builtin/registry.go:12`、`:37`、`:60` | `Handler.HandleEvent`、`Register`、`SeedApps`；用于新增App |
| `internal/builtin/runner/manifest.go:9` | App清单和安装说明；仓库没有Runner本地执行器源码 |
| `internal/bot/app_dispatch.go:74` | 现有`@handle`路由、真实sender和group字段；提及路径需补齐原始message_id |
| `internal/bot/app_dispatch.go:117` | WS、builtin handler、Webhook实际独立投递；新App必须只经handler进任务服务 |
| `internal/app/wshub.go:13`、`:147` | 当前按安装单连接；只处理ping/send，无法直接支撑多设备任务协议 |
| `internal/api/bot_api_ws.go:72` | WS发送复用统一发送路径；可参考适配方法，不能视作任务ACK |
| `internal/store/send_job.go:12`、`internal/api/send_jobs.go:81` | 持久化发送和幂等回执；复制claim/receipt思路，AI任务另建模型 |
| `docs/http-send-reliability.md`、`SECONDARY_DEVELOPMENT.md` | accepted/unknown边界、上下文限制及现有部署约束 |

注意：`docs/app-development.md` 描述的投递fallback顺序与当前三渠道独立投递实现不同。实现以源码为准，为`ai-control`禁止原始App WS和Webhook旁路投递，不全局改变其它App行为。

### 厂商允许接口与版本基线

- Codex：按[官方 App Server 文档](https://learn.chatgpt.com/docs/app-server)复制stdio初始化流程和`thread/start`、`thread/resume`、`turn/start`、`turn/interrupt`，处理命令/文件审批请求；等待turn的终态判断取消。
- Claude：按[TypeScript SDK reference](https://code.claude.com/docs/en/agent-sdk/typescript)和[权限配置](https://code.claude.com/docs/en/agent-sdk/permissions)复制`query()`、streaming input、`canUseTool`和`Query.interrupt()`；已被本地规则放行的调用不一定触发询问回调。
- CLI兼容模式依据[Codex非交互文档](https://learn.chatgpt.com/docs/non-interactive-mode)、[Claude程序化执行文档](https://code.claude.com/docs/en/headless)，不自行猜测CLI参数或审批协议。
- 初次只读帮助核实：Codex `0.162.1`、Claude Code `2.1.267`。本次已锁定并编译 Agent SDK 依赖；真实模型联调尚未进行，具体本地探测证据见验证记录。
- 官方最新文档可能领先本机版本；例如Claude待审批初始化恢复字段要求更新版本。本方案的应用层事件补发不代表provider内待审批状态必然可恢复。
- 实施前固定CLI/SDK版本和锁文件，生成/核对Codex协议schema，完成SDK类型检查和无模型初始化握手；探测不支持的能力就明确禁用，不静默启用绕过权限选项。

## 10. 分阶段实施与验收

### Phase 1：插件注册、双端配对与设备连接

- 实现：从`registry.go`和Runner manifest复制注册模式；新增专属handler、配对流程、设备存储和WSS握手。先用假的本地执行器，不调用模型。
- 参考：Phase 0仓库表；读`wshub.go`的读写分离模式，但设备认证及连接表独立实现。
- 验收：两台不同网络的电脑通过可达webot地址连接；同一安装两设备共存；配对码过期/重复领取、跨账号绑定、设备撤销、旧epoch和超大帧均有验证。
- 防错：设备不使用App Token；不能继承现有每安装单连接设计；新插件禁止三渠道重复执行。

### Phase 2：Codex纵向闭环

- 实现：从官方stdio示例复制初始化；先打通选工作区、创建/恢复thread、单turn、输出、明确终态；再接审批和interrupt。入站消息先落库去重。
- 参考：官方App Server文档的初始化、Threads、Turns、Approvals章节；当前源码`app_dispatch.go`的显式提及构造。
- 验收：假app-server协议测试覆盖乱序响应、拒绝审批、重复结果、RPC成功但turn未停止；隔离临时工作区完成一次真实只读任务及一次受审批的可逆修改任务。
- 防错：不向公网暴露app-server；不把进程输出末尾文本当成功；不使用“最近会话”；不读写用户正在使用的交互thread。

### Phase 3：Claude适配与统一能力

- 实现：从SDK streaming input和permission回调示例复制会话、输入、输出、审批、interrupt，再映射到同一Agent接口；CLI模式单独标记能力。
- 参考：官方SDK reference、Streaming Input、Configure permissions；先核对锁定版本的真实类型。
- 验收：Claude单独完成与Phase 2相同的会话、审批、取消用例；切换AI不会串会话；缺少支持的认证、SDK版本不兼容或审批恢复不可用时给出明确诊断。
- 防错：CLI与SDK权限枚举不混用；Agent自己维护队列，不能假设interrupt会清空所有排队输入；不承诺任意订阅账号都能直接用于SDK。

### Phase 4：持久化恢复与微信通知

- 实现：独立AI任务/事件表、Agent本地日志、双向ACK、重连对账、派发过期、结果通知幂等。复制现有发送服务和claim模式，不改写其状态语义。
- 参考：`internal/store/send_job.go`、`internal/api/send_jobs.go`、`docs/http-send-reliability.md`；provider恢复依据两家官方会话接口。
- 验收：在下发前后、Agent写日志前后、模型启动前后、最终结果上传前后分别断网/杀进程；不会盲目重执行。模拟通知accepted/failed/unknown，AI执行次数均不因通知重试增加。
- 防错：不承诺严格exactly-once；无确认的运行结果保持unknown；不把微信发送队列当AI执行队列。

### Phase 5：安装引导、管理页面与发布包

- 实现：沿用现有后台布局增加插件引导、设备列表、操作者授权、会话和任务详情；打包Agent安装、doctor和显式自启动命令。
- 参考：现有应用安装流程和任务查询页；UI以本文状态机为准，运行与通知分开显示。
- 验收：无源码知识的操作者可在两台电脑完成安装配对、选工作区、微信发任务及撤销。未登录/跨账号不能查看设备、正文和输出；路径与凭证不出现在公开错误或日志。
- 防错：安装引导不得暗示npm包已经发布；兼容能力未探测通过前不显示可用；服务端升级保留现有账号/Bot/安装数据。

### Phase 6：最终验证与交付

- 核对所有provider调用与锁定版本官方schema/类型一致；检查不存在权限绕过、任意路径/参数透传或重复投递旁路。
- 对新增Go服务、API和SQLite/PostgreSQL存储执行有意义的单测/集成测试；关键并发和隔离运行`-race`。执行仓库现有Go检查及相关前端检查。
- Agent执行类型检查、adapter契约测试、进程退出/取消测试及重连故障测试。测试使用假的provider，真实AI只在单独临时目录进行必要联调。
- 两台实体电脑通过微信走完整验收：配对→只读任务→继续对话→审批修改→停止→断线恢复→结果查询→撤销。
- 交付服务端构建、Agent安装包、版本兼容表、升级/回退步骤和已知限制。真实微信/模型验证需实际账户环境；不能用单测通过替代端到端验收。

## 11. 完成标准

当用户能够在微信中指定一台目标电脑及本地工作区，让Claude或Codex执行任务、持续追问、处理审批和停止任务，并且断线/重启不会盲目重复执行，插件才算首版完成。

本次已形成可构建的实现、自动化测试和使用文档。真实两台电脑及账户验收仍是首次上线步骤；未改动当前运行服务、公开发布插件或向微信发送真实消息。
