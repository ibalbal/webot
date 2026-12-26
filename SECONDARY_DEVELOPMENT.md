# 微信消息中台二开基线

用户选择：OpeniLink Hub；日期：2026-11-06。

当前需求已收敛为使用现成的 HTTP API 发送微信消息。优先使用机器人已安装的 Bridge App Token 和 `/bot/v1/message/send`，原项目绑定链接、SDK兼容与自定义回执的迁移暂不作为当前交付范围。

用户已要求产品显示名改为`webot`，沿用现有后台风格。2026-11-07当前运行`local-webot3`：统一发送策略、持久化任务与管理页、SQL跨进程配额、真实PostgreSQL/备份恢复已验证；完整Go测试、完整`-race`与vet通过，前端源测试2文件9项通过。真实微信自检由用户确认收到一条，幂等重试和重启复用通过，真实轮询失败恢复通过；24小时静默后的行为尚待实测。最新状态以[优化进度](OPTIMIZATION_PROGRESS.md)和[部署验证](docs/deployment-verification.md)为准。

最新：2026-11-09已交付local-webot4，第二轮五项定制、真实PG全量竞态、前端17项与浏览器验收通过；35小时静默旧上下文被官方拒绝（ret=-2），不支持永久保活承诺。详见[第二轮记录](OPTIMIZATION_ROUND2.md)及[本分支构建](docs/webot-build-release.md)。

上游：`https://github.com/openilink/openilink-hub`

固定基线：`1df2ebebb69a5099e94b3f254f069aca5e272eed`（上游 v0.1.36）。本地分支：`local/wechatbot-base`。尚未创建 GitHub Fork 或推送远端。

项目源码现已独立迁至 `/Users/y/GolandProjects/webot`；Git历史、分支和全部未提交修改均已保留。

## 本地预览

- 入口：`http://localhost:19800`，仅监听 `127.0.0.1`。
- 第一个注册账号会成为管理员；使用管理台自己的注册/登录流程。
- 独立数据和程序目录：`/Users/y/GolandProjects/wechatbot-api/tmp/openilink-runtime/`，包含 SQLite、媒体、启动配置和随机服务端密钥。勿提交这些文件。
- `OIH_DATA_DIR` 可指定数据目录，避免本地二开实例使用系统默认目录。
- 原 wechatbot-api 项目与原服务器数据尚未迁入这个实例。

## 已完成的基础修复

1. iLink 发送日志以 `has_context` 代替完整 `context_token`。测试覆盖实际协议仍携带上下文、日志不包含上下文和机器人凭证。
2. 持有其他用户所发布 App 的安装凭证时，更新工具只作用于自身安装，不再修改所有安装共享的 App 定义。测试使用两个不同用户和两份安装验证隔离；App 所有者自己的安装仍保留原有全局更新能力。
3. 校验 iLink `sendmessage` 的业务响应：非零 `ret`/`errcode`、异常 JSON、缺少结果和超大响应均报错，不再把 HTTP 200 等同于发送成功。兼容仅返回64位 `message_id` 的成功响应；错误中不回显原始响应或凭证。
4. `/bot/v1/message/send` 按收件人查询最近24小时内的入站上下文，不借用其他联系人或机器人的 token。省略 `to` 时使用扫码账号；无匹配上下文返回409，数据库查询失败返回500。
5. HTTP 请求体上限32 MiB；已声明和流式超限请求均拒绝。请求读取中断不再继续处理部分 JSON。发送入口拒绝多个 JSON 值、空白文本、未知类型和无效媒体。
6. 下载媒体上限20 MiB，超限明确失败，不再静默截断后发送损坏文件；base64 媒体同样检查大小。
7. 安装通知、手动/自动 URL 验证和 App 事件投递默认仅访问公网 HTTP(S) 地址，连接时验证 DNS 结果并直接连接已验证 IP；禁用环境代理与重定向，避免向内网或重定向目标发送安装凭证。安装回调响应上限64 KiB，并移除响应正文日志。可信本地回调测试显式注入测试客户端。
8. 带 Origin 的浏览器请求只接受配置的 `RP_ORIGIN`；无 Origin 的服务端 HTTP API 调用正常使用。消息记录保存解析后的收件人及 client_id；响应增加 `status: "accepted"` 和 `history_saved`，区分上游接受与本地历史落库结果。

## 早期验证记录

以下保留早期各轮结果；其中未配置PostgreSQL、待验证真实送达等描述仅对应当时阶段，最新验证见上文。

- Go `go test ./...` 通过；未配置 `TEST_DATABASE_URL`，PostgreSQL专项测试按上游规则跳过。
- `go vet ./...` 通过。
- 新增发送、安全和隔离回归测试的 `go test -race` 通过。macOS链接器输出第三方对象文件的 `LC_DYSYMTAB` 警告，未影响测试通过。
- 前端 `pnpm run build` 通过，构建产物嵌入 Go 程序；上游存在主 bundle 超过500KB的构建提示。
- 早期前端测试曾显示12项，后来确认包含编译生成的重复测试；已修正noEmit并隔离旧产物，当前实际源测试为2文件9项通过。
- 本地首页及JS/CSS资源返回200；未登录受保护接口返回401；错误登录返回401及明确错误JSON。
- 后续只读检查确认本实例已有1个用户、1个显示为connected的Bot和1个通道。真实发送送达与长时间静默发送仍需另行验证。
- 2026-11-06已构建并启动修复版 `local-audit1`，仍使用 `http://localhost:19800`。更新前通过 SQLite 在线备份保留数据，并保留旧程序；更新后1个用户、1个Bot、1个通道均保留，Bot状态为connected，数据库 `quick_check` 为ok。
- 修复版运行检查：首页及JS/CSS为200；无凭证发送为401；不可信Origin为403；配置Origin预检为204；声明超大请求体为413。检查没有向微信发送实际消息。
- 2026-11-06已继续升级到 `local-audit2`，本地入口仍为 `http://localhost:19800`。新增同步发送幂等回执、`POST /bot/v1/message/jobs` 排队发送、`GET /bot/v1/message/jobs/{id}` 查询、后台恢复及限流。SQLite从9升级为10，升级前另存数据库与旧程序，既有用户、机器人、通道和安装均保留，数据库完整性为ok，机器人状态为connected。
- 可靠性回归覆盖：同key并发只发送一次、跨安装隔离、重启复用回执、SQLite关闭重开恢复、原schema升级、准备阶段重试、发送结果未知不重试、安装撤销、重绑时固定收件人、容量上限及限流。该轮Go测试、`go vet` 和这些测试的 `-race` 检查通过；当时尚未配置PostgreSQL实测数据库。
- 新版实际接口检查：无凭证排队返回401；已鉴权的超长幂等键在同步/排队入口均返回400；不存在的任务返回404。检查后队列表为空，没有向微信发送测试消息。

## 后续工作

已修复上游 [SSRF报告 #274](https://github.com/openilink/openilink-hub/issues/274) 涉及的安装通知、验证和 App 事件投递入口，并加入回归测试。local-audit3继续覆盖Bridge、Webhook脚本、App/AI媒体、插件下载和MCP导入。默认禁止这些回调访问本机和私网，使用内网回调的部署需要另行设计可信地址白名单；上述修复不代表完成全部出站和租户隔离审计。

已补充可靠性能力：可选 `Idempotency-Key`、SQL持久化发送队列及查询接口、按机器人限流、结果未知与明确拒绝的分类，以及等待任务收尾的关闭流程。详见 [HTTP发送可靠性](docs/http-send-reliability.md)。网络超时发生在微信接受之后时，不自动重试；任务记录为unknown。`accepted` 表示接口接受，不是微信客户端已读或送达回执。

再验证官方 iLink：长时间静默发送、重启恢复、发送错误分类和回执。24小时为沿用上游的本地发送策略，不是微信侧永久有效承诺。参考 Hermes 的省略用户上下文重试属于待验证能力，尚未迁入本分支；不承诺永久保活。local-audit3已统一HTTP、MCP、通道/WS、管理台及内部iLink发送的收件人上下文，进度见[后续优化](OPTIMIZATION_PROGRESS.md)。

如后续明确需要原项目的 App鉴权、用户绑定和SDK契约，再安排迁移。当前优先直接使用 OpeniLink 的 App/Bot API。

## 构建说明

本机工具：Go 1.25.5、Node 22.12.0、pnpm 10.34.5。前端使用上游锁文件安装，禁用安装脚本；本机pnpm版本高于packageManager字段，使用配置参数关闭自动切换版本。未修改上游依赖锁文件。

```sh
cd web
pnpm --config.manage-package-manager-versions=false --config.package-manager-strict=false run build
./node_modules/.bin/vp test run
cd ..
go test ./...
go vet ./...
go build -o oih .
```

启动时通过 `OIH_DATA_DIR`、`DATABASE_URL`、`LISTEN`、`RP_ORIGIN`、`RP_ID` 和 `SECRET` 指定独立运行配置。服务端密钥通过环境传入，避免进入命令行或日志。
