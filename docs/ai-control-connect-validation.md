# AI 控制一条命令连接：实现与验证

本记录保留一条命令连接初版的验收结果。后续已增加本人默认授权、电脑管理与 `/webot` 会话模式，当前行为见 [本轮验收](ai-control-chat-validation.md) 和 [使用说明](ai-control-usage.md)。

验证日期：2026-11-14。此记录覆盖本地代码和本地集成测试；没有部署到 3.2 或其他服务器，没有调用真实 Codex/Claude 模型，也没有发送微信消息。npm 0.2.0 已发布并核对公开安装，详见 [发布记录](../agent/PUBLISHING.md)。

## 使用结果

安装或更新 `webot-agent` 后，从 AI 控制页面生成连接令牌，在目标电脑执行页面提供的 `webot-agent connect --token 'wb1.…'`。Agent 确认本地工作区后完成绑定、保存独立设备凭证并上线。重新启动可直接执行 `webot-agent connect`。连接成功后仍需在页面单独授权微信联系人及工作区，绑定电脑不会自动创建操作授权。

## 后端改动

- `internal/aicontrol/types.go`：配对记录持久化 `connection_token`，兼容旧快照的缺省值 `false`。
- `internal/aicontrol/service.go`：新增 `CreateConnectionPairing`；沿用安装所有者权限校验及 5 分钟一次性配对码。Claim 只根据已持久化的票据类型选择是否直接进入 `approved`，Complete 沿用原有一次性凭据交换和设备 token 哈希存储。
- `internal/api/ai_control_handler.go`：登录态创建接口支持可选 `connection_token: true`；公开 Claim 接口不能提交 `auto_approve` 等未知字段来改变审批策略。
- `internal/builtin/aicontrol/manifest.go`、`docs/ai-control-protocol.md`：更新 npm 安装、一条命令连接及协议说明。
- `internal/aicontrol/connection_pairing_test.go`、`internal/api/ai_control_connection_test.go`：覆盖所有者权限、进程重启后的票据类型、过期和停用、重复使用、明文秘密不落库、旧版人工审批和无隐式操作授权。
- `internal/api/ai_connect_cli_test.go`、`tests/ai-control/connect-cli.mjs`：新增可选真实 Go API → Node CLI 联调，不依赖真实 AI 提供方。

Agent 和页面的配套实现由对应工作项负责；本记录另行对照了两端契约。

## 契约及传输检查

页面 `buildConnectCommand` 与 Agent `parseConnectionToken` 一致：`wb1.` 后为无 padding 的 base64url UTF-8 JSON，五个字段为 `{v:1, server, code, expires_at, transport}`，`transport` 为 `tls` 或 `private-http`，时间戳使用秒。页面创建票据显式发送 `connection_token: true`。后端只处理内部配对码，不把包装中的客户端字段当作审批权限。

Agent 校验版本、字段、16 位十六进制配对码、有效期、origin 和传输类型。HTTPS 对应 `tls`；可信内网 HTTP 对应 `private-http` 并持久化显式的 `allow_private_http`。RFC1918 HTTP 仅接受私有 IPv4 字面地址，不能通过域名或公网地址降级；原有 loopback 开发连接行为保留。后续 WebSocket 再次校验配置，HTTP 请求禁用自动重定向，WebSocket 禁用重定向。旧版 `pair` 没有默认打开私网 HTTP 或自动审批。

独立检查未发现阻塞性契约差异。私网 HTTP 是明文传输，只适用于页面已提示的可信内网；公网仍要求 HTTPS。

## 本地验证证据

Go 命令使用现有临时缓存：`GOMODCACHE=/private/tmp/webot-go-modcache`、`GOCACHE=/private/tmp/webot-go-buildcache`。仅为当前命令移除不可用的代理环境变量，没有修改全局代理配置。需要监听本地端口的测试使用执行环境批准的本地监听权限。

| 检查 | 结果 | 本机日志 |
| --- | --- | --- |
| `go test ./internal/aicontrol ./internal/api ./internal/bot ./internal/builtin/aicontrol -count=1` | 通过 | `/private/tmp/webot-connect-backend-test.log` |
| `go test -race ./internal/aicontrol ./internal/api -run 'Test(ConnectionPairing\|LegacyPairing\|AIControlConnectionTicket)' -count=1` | 通过；macOS 链接器提示不影响结果 | `/private/tmp/webot-connect-backend-race.log` |
| `WEBOT_AI_CROSS_TEST=1 go test ./internal/api -run '^TestAIControlOneCommandConnectCLI$' -count=1 -v` | 通过，专项测试耗时 5.58 秒 | `/private/tmp/webot-connect-cli-cross.log` |
| `go test ./... -count=1` | 所有有测试的包通过 | `/private/tmp/webot-connect-all-go.log` |
| `go vet ./...` | 退出码 0，无诊断 | `/private/tmp/webot-connect-go-vet.log` |
| `git diff --check` | 退出码 0 | 当次命令输出为空 |
| Agent 类型检查与测试 | 21 项通过，包含一次命令连接、取消、重启和目录边界 | Agent 构建与测试输出 |
| 前端类型检查与测试 | 37 项通过（6 个文件） | 前端构建与测试输出 |
| 前端生产构建 | 通过，嵌入资源已更新 | `internal/web/dist` |
| Agent 安装包隔离安装 | 107 个依赖安装成功，版本与帮助正常，无状态目录副作用 | 临时 npm prefix |
| npm 官方公开安装 | `latest=0.2.0`，公开 tarball 哈希一致，按标准包名全新安装与 CLI 检查通过 | `/private/tmp/webot-agent-020-public-verification.json` |

真实 CLI 联调使用临时 SQLite、真实 Go HTTP/WebSocket 和实际构建的 `agent/dist/src/cli.js`。测试将仅返回失败的假 `codex`/`claude` 放在 PATH 前部，阻止探测访问真实提供方配置。它同时验证旧版票据仍先返回 202，所有者批准后才能完成；新版票据无需第二次网页批准即上线。

联调断言结果：`actual-connect-command`、`no-second-browser-approval`、`device-online`、`credential-mode-0600`、`bootstrap-not-logged`、`no-implicit-operator-grant`、`sigint-exit` 全部通过。临时状态与子进程随测试清理。

常规 `go test ./...` 默认跳过真实 Node CLI 专项；重跑该项前需先构建 Agent，并显式设置 `WEBOT_AI_CROSS_TEST=1`。
