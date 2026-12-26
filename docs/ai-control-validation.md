# AI 控制插件验证记录

日期：2026-11-14。本记录区分代码实现、本地自动化验证与真实环境验收。

## 已实现的范围

现有 webot 内的 builtin App、一次性双端配对、独立设备凭证、专用多设备 WebSocket、操作者/工作区授权、会话与任务管理、一次性审批、停止、来源去重、断线状态恢复、统一发送队列通知，以及管理页面已经落盘。电脑端包含 TypeScript CLI、持久化日志、Codex app-server 和 Claude SDK 适配。

实际实现调整见[方案第 0 节](ai-control-plugin-plan.md)。服务端为单实例 CAS SQL 快照，电脑端为原子 JSON 日志；Claude 只开放本 Agent 提供的工作区文件工具，Codex 不接受扩权审批。没有任意终端透传、远程桌面或自动部署能力。

## 已执行的独立 Go 检查

使用仓库锁定依赖；为避开本机不可用的代理，下载/检查命令仅对自身进程移除了代理环境变量，并使用临时 Go 缓存，没有修改全局配置。测试使用临时数据库与本机模拟服务，不连接真实微信或模型。

```sh
go test ./...
go test -race ./internal/aicontrol ./internal/api ./internal/bot ./internal/store/sqlite
go vet ./...
go build -o /private/tmp/webot-ai-control .
```

以上命令在本轮独立检查中均以退出码 0 完成。竞态检查输出了本机已有的 `LC_DYSYMTAB` 链接器警告，未导致检查失败。构建生成的二进制未启动，当前运行实例未被替换。

本机测试日志：

- `/private/tmp/webot-ai-final-go-test.log`
- `/private/tmp/webot-ai-final-race.log`
- `/private/tmp/webot-ai-final-vet.log`
- `/private/tmp/webot-ai-final-build.log`

覆盖的新增行为包括：配对所有者隔离与一次性领取、令牌摘要存储、显式私聊路由、缺失来源标识拒绝、并发来源去重、提交失败不派发、连接 epoch 隔离、精确会话恢复、审批一次性及过期、取消确认、撤销授权后的终态上报、通知状态独立、容量预留、终态删除保留去重摘要、SQLite 升级及重开、SQL CAS 并发写入。

## 前端验证

前端 Agent 报告并留存：类型检查通过，全量 5 个测试文件 29 项通过，生产构建通过；构建保留既有的大 bundle 提示。新增 AI 控制测试覆盖未安装/停用/加载失败、执行 unknown 与通知 accepted 的区分、停止二次确认、具体审批 ID/过期/已决策状态、请求字段与 URL 编码、终态删除。

已查看独立 fixture 的桌面与 390px 容器截图，长审批、长输出和空状态未出现横向溢出。截图不代表已登录真实实例完成浏览器联调；临时 fixture 与预览进程均已清理。

- `/private/tmp/webot-ai-desktop.png`
- `/private/tmp/webot-ai-mobile-task.png`
- `/private/tmp/webot-ai-mobile-empty.png`

## 电脑端与真实 CLI 的本地验证

电脑端专项检查报告：`npm run check` 通过，`npm test` 的 16 项测试通过，包含真实回环 WebSocket、持久化去重、审批/取消、身份绑定、重启 unknown、工作区路径限制、长 Unicode 最终结果以及第九次审批不进入不可确认 outbox。测试中的模型执行器为假的实现。

`node agent/scripts/verify-codex-profile.mjs` 在独立临时 `CODEX_HOME` 中运行，没有提交模型 turn。它验证了本机真实 Codex 的以下行为：

- read-only 与 workspace-write 两种生产目录 profile 的 OS 沙箱 canary 通过。
- 工作区允许读取，临时目录外部文件、非临时目录外部文件、配置目录及逃逸符号链接 canary 被拒绝；只在 workspace-write 下允许写入工作区，工作区外写入被拒绝。
- 生产连接先枚举配置并禁用外部 MCP/apps，合成 MCP 的启动 marker 未被创建。
- 无模型 turn 的 `thread/start` 返回正确 active permission profile、cwd 与审批宿主。

这验证的是本机版本和合成路径，不是任意系统/升级版本的安全认证。真实 provider 的 `thread/resume` 尚未验证：未执行过 turn 的空 thread 没有持久化 rollout，脚本明确报告 `no rollout found`；没有为此调用付费模型。精确会话恢复的应用层行为由下面的跨语言假模型测试覆盖。

本机基线：Node.js 22.12.0、Codex 0.162.1、Claude CLI 2.1.267、Claude Agent SDK 0.3.325。实际账号、Claude SDK 认证兼容性及模型服务可用性仍需目标电脑验收。

## 真实双端、假模型的跨语言集成

执行了实际 Go HTTP/WebSocket handler、SQLite 数据库及两个实际 TypeScript Runtime/Transport 实例；只替换模型适配器和微信通知器。

```sh
WEBOT_AI_CROSS_TEST=1 go test ./internal/api -run TestAIControlCrossLanguageRuntime -count=1 -v
```

最终专项通过，耗时 21.15 秒，8 次假模型执行，覆盖 15 项契约：双端确认及一次性配对领取、Bearer WebSocket、两设备隔离、来源去重、精确会话 ID、完整长 Unicode 输出、重连后的审批、旧 epoch 拒绝、跨所有者拒绝、确认停止、删除历史后的晚到事件确认、第九次审批兼容处理、真实心跳响应、通知分离以及凭证撤销。日志为 `/private/tmp/webot-ai-cross-language-final.log`，运行说明见 [tests/ai-control/README.md](../tests/ai-control/README.md)。

## 独立审查及修复回归

实际扫描和代码核对未发现本版使用权限绕过选项、任意 shell 透传、`--last`/`--continue` 会话选择或将未提交任务推送给设备的执行路径。Codex 的普通受限命令执行与远程扩权审批是两回事；本版拒绝后者，Claude 不开放 shell。

独立审查发现的恢复边界已经修正，并分别通过定向竞态回归：

- unknown 的晚到确定结果使用新的不可变通知修订号；同一 unknown 重报复用原回执，不把已接受通知重置成永久 pending，成功后清除旧错误。
- 最终结果以有序完整输出分片为准，短完成预览不截断长结果；正常与晚到 unknown 两条路径均验证。
- 每任务最多八次审批；新 Agent 在本地拒绝第九次，旧客户端的超额请求也会被安全确认并请求停止，不会毒化持久化 outbox。
- 全局最多 4,000 条审批记录，接收新任务时为既有在途任务的剩余审批和新任务的八次审批预留槽位；全局达限时旧客户端也能确认事件并完成取消，不会在容量满后卡住设备。
- 任务手动删除或七天保留期清理后的晚到事件可以安全确认并丢弃，不误将有效设备判为撤销，也不恢复已删除历史；现存跨设备任务仍拒绝。

最终定向命令为 `go test -race ./internal/aicontrol -run 'Test(GlobalApproval|FinalOutput|Late|NinthApproval)' -count=1 -v`，五项测试及其子项通过，退出码 0。最终日志为 `/private/tmp/webot-ai-final-capacity-race.log`；较早的独立复核日志为 `/private/tmp/webot-ai-final-review-race.log` 和 `/private/tmp/webot-ai-final-ninth-race.log`。这些修复后已重新构建 `/private/tmp/webot-ai-control`，未启动或替换现有实例。

## 构建产物

电脑端通过本地 `npm pack` 生成 `agent/webot-agent-0.1.0.tgz`，隔离临时 npm prefix 的本地包全局安装及 bin 帮助入口已通过，安装后的 Codex/runtime 文件与当前构建一致。后续 npm 发布状态记录在下面；未安装到用户实际全局 prefix。

- 最初本地安装验证包：21,145 字节，SHA-256 为 `9ef9c154db1abc3c112cf2b6430d02baed5ac9ec0ab329a2942963c2183dba38`。
- npm 发布时已加入许可证和公共发布元数据并重新打包：21,958 字节，SHA-256 为 `592c64827e774f4f49adf61a16d66d1903e0879ebde727c179288485a4f169ac`。类型检查及 16 项 Agent 测试重新通过；账号所有者完成 2FA 配置与本次设备认证后，已成功公开发布 `webot-agent@0.1.0`。官方仓库版本可读且 SHA-512 完整性与本地包一致。详见 [发布记录](../agent/PUBLISHING.md)。
- 安装验证使用 `/private/tmp/webot-agent-install-check`，并使用已有临时 npm 缓存离线安装，没有修改用户实际 prefix。
- npm 发布后，已核对规范公开 tarball 的完整性，并按标准包名从官方仓库安装到新的临时 prefix，命令入口输出正常帮助；首次分发的短期 404 缓存已恢复。没有改动用户实际全局 prefix。

## 后续服务端部署

已部署到 `10.10.3.2` 并只读核验容器 healthy、SQLite 完整性为 ok、迁移版本为 14 和 AI 控制 App 注册。具体发布目录、镜像与备份位置见[3.2 部署回执](ai-control-deployment-3.2.md)。此项部署不等同于真实微信或模型任务验收。

## 尚未进行的真实环境验收

- 未用真实微信及模型账户执行任务或发送消息；模拟通知 accepted 不等于微信客户端送达。
- 未在两台实体电脑及真实跨网络环境完成配对、任务、审批、停止、恢复与回传验收。
- 本机没有已配置的独立 PostgreSQL 测试数据库，`TEST_DATABASE_URL` 未设置。PostgreSQL 包的普通 Go 测试通过不能记为真实数据库专项通过。
- Linux、Windows 及多副本服务端没有完成独立运行验收。
- `doctor` 的本地能力探测不代表账户余额、模型权限、登录或外网服务已经可用。

代码与本地测试完成后，首次上线仍按[使用说明](ai-control-usage.md)在隔离临时项目完成真实账户验收，再用于正常项目。
