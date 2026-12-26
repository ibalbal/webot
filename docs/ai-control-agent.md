# 电脑端 Agent 实施说明

实现位于 `agent/`，构建和使用说明见 [Agent README](../agent/README.md)，双端协议见 [AI控制协议](ai-control-protocol.md)。

## 已实现

- TypeScript CLI：0.2.0 新增 `connect --token ...`，一次命令内确认工作区、绑定并运行；后续 `connect` 不带令牌复用保存配置。旧 pair、workspace add/list、doctor、start 保持兼容。
- HTTPS/WSS主动连接、双端配对、设备Bearer凭证、epoch、64 KiB帧限额、心跳、带抖动退避重连、持久outbox与ACK。
- 0700状态目录/0600文件、fsync与原子rename、进程锁、server+device日志身份绑定、重配隔离。
- 稳定task ID去重、执行前日志、重启unknown、同工作区串行、路径/符号链接校验、重叠别名拒绝、默认只读。
- Codex app-server正式会话/turn、精确resume、命名受限profile及审批/中断处理；Claude SDK streaming input和自有受控文件工具。
- 有界输出、终态预留、审批超时/次数上限、取消确认、结果回传与最终输出分片。
- 连接令牌为严格 `wb1.base64url` 格式，只携带协议版本、服务器地址、一次性 code、有效期和传输方式，不接受工作区、环境变量或命令字段。五分钟票据由有权用户在 webot 创建；Agent 工作区确认成功后才消费票据。
- HTTPS 为默认；显式 `private-http` 仅接受 RFC1918 IPv4 literal 或回环地址，保存 `allow_private_http` 并由 HTTP/WS 入口共同校验，不自动对所有 HTTP 或内网域名放行。可信内网无需用户手动 SSH 转发。
- 0.3.0 增加受认证 HTTP 附件下载及文件回传，二进制不放进 WebSocket 或任务 JSON 日志。隔离附件、大小与 SHA-256 校验、工作区及当前会话原件精确白名单、固定任务收件人和幂等发送；支持 Codex 图片视觉与受信文件发送工具、Claude 图片/PDF及有界 Office 文档提取与受审批二进制写入。
- 0.4.0 默认当前项目目录、自动管理并发现有效旧凭证；显式新令牌创建独立连接并原子切换，旧身份日志保留。不同身份不重放旧任务，不再要求普通用户手动换状态目录。微信 JPEG 不因末尾填充/MIME 矛盾被拒，HEIC/HEIF、TIFF 和大图提供隔离转码预览，原件保留；通用文件传输不按类型白名单拒收。

## 与原方案的实现调整

电脑端使用有界原子JSON状态日志代替SQLite：单进程独占锁、全部更新串行、文件和目录fsync、原子替换；不将原子文件误称数据库事务。服务器身份不同的日志不能重放。

首版不自动安装自启动服务。Claude的文件能力由可信in-process SDK工具提供，内置工具为空；不开放shell、外部MCP或自动加载项目hooks。Codex的命令/网络扩权请求直接拒绝，远程批准不能提高本地权限上限。

连接始终在一个前台进程中维持，不执行用户的 SSH、系统服务安装或后台常驻命令。工作区由目标电脑本地确认；已绑定服务器不能通过新令牌改绑，旧 alias 目录也不能被 connect 静默替换。

## 验证边界

测试与具体通过结果在本轮交付记录中汇总。没有调用真实模型任务、真实微信或用户工作区，没有验证真实账号订阅/SDK登录兼容。版本基线：本机Codex0.162.1、Claude CLI2.1.267，依赖SDK0.3.325（锁文件固定）；CLI与SDK版本不同不构成真实账户联调通过。
