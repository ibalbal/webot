# AI 控制：图片与文件双向传输验收

日期：2026-11-15。范围为本地实现、合成数据联调及 Agent 0.3.0 npm 发布；服务端没有部署到 3.2，没有提交真实模型请求，没有发送真实微信。模拟模型验证的是实际输入块和传输行为，不代表真实账号/模型/微信客户端已验收。

## 交付内容

- `/webot` 环境和原有提及入口支持图片、文件、音视频入站，源自已入库的真实消息 ID；恢复未处理消息时继续保持唯一 AI 路由。来源 Bot、微信 sender、群聊/私聊及原 item 索引均核对；不把 URL、CDN 凭据或 AES 密钥发送给 Agent。
- Agent 使用独立鉴权 HTTP 下载，校验实际内容类型、长度与 SHA-256，存到隔离缓存。Codex 使用真正 `localImage` 输入和文件级只读权限；Claude 使用图片/PDF 原生内容块以及 UTF-8/DOCX/XLSX/PPTX/ODF 受控提取。宏、脚本及嵌套压缩包不执行。
- 当前会话的最近附件可继续追问，只按明确文件白名单读取。历史图片不在每个问题里重复上传。未知二进制/音视频支持传输与原样回传，不假称已完成语义解析。
- 模型通过受信文件工具上传允许工作区内的 regular file，或校验未改变的原附件；不能读取 Agent 凭证目录或指定其他收件人。文件修改仍遵循本地写策略及逐次审批，已有文件的发送属于读取操作。
- 回传使用任务+内容哈希幂等、托管文件和持久微信发送队列，报告与图片拥有独立状态。重复提交不重复建发送任务，失败/未知回执不自动归零重发。
- 任务详情展示输入附件、回传文件及回执，明确“接口接受”不等于客户端送达。首次说明更新到 0.3.0，旧 Agent 收到升级提示。

## 容量与兼容

每方向单个文件 20 MiB、每任务 8 个及合计 40 MiB；服务端大文件 HTTP 最多 2 个并发，服务端产物缓存和 Agent 输入缓存各 256 MiB。服务端七天后清理过期孤儿，Agent 初始化随日志保留状态清理不再保留的任务缓存。活动/保留任务文件不会被容量策略擅自删除。

Claude 每张视觉图片最多 5 MiB。旧 Codex 线程不能通过 resume 追加动态工具，升级后需在环境里显式发送“新会话”取得文件回传工具；不会隐式清空对话。新版本兼容无附件/null 的旧任务。首次派发的附件描述冻结，实际下载回填大小/hash不改变同一 task.submit 的重放指纹。

## 验证证据

| 检查 | 结果 | 本机记录 |
| --- | --- | --- |
| Agent 类型检查、测试 | 36 项通过 | `/private/tmp/webot-agent-030-final-tests.log` |
| 全量 Go 测试 | 通过 | `/private/tmp/webot-files-all-go.log` |
| 附件/产物/路由 race | 通过 | `/private/tmp/webot-files-race-final.log` |
| `go vet ./...` | 通过，无诊断 | `/private/tmp/webot-files-vet.log` |
| 实际 Go → Node 文件门禁 | 通过 | `/private/tmp/webot-files-cross-final.log` |
| 前端测试 | 42 项通过，6 个文件 | `/private/tmp/webot-files-frontend-tests.log` |
| 前端 TypeScript / 生产构建 | 通过，嵌入资源已更新 | `/private/tmp/webot-files-frontend-build.log` |
| 最终 tgz 隔离安装 | 107 个依赖安装成功，版本/帮助正确，无状态目录副作用 | `/private/tmp/webot-agent-030-local-final-install.json` |
| npm 官方公开安装 | latest=0.3.0、公开 tarball 哈希一致，标准包名安装与 CLI 检查通过 | `/private/tmp/webot-agent-030-public-verification.json` |
| `git diff --check` | 通过 | 输出为空 |

真实文件门禁调用 `WEBOT_AI_FILES_CROSS_TEST=1 go test ./internal/api -run '^TestAIControlFilesActualNodeRuntime$' -count=1 -v`。它连接真实 Go HTTP/WebSocket、SQLite、对象存储桩与实际编译的 Node Runtime；假 AI 接收 PNG 和文本，生成报告并回传原图，报告并发重复 publish，最终断言仅两份不同媒体的持久发送任务且收件人固定为原 sender。没有启动真实微信发送 worker。还核对了未知初始 MIME 到真实 PNG、真实文档字节、单次执行及 durable outbox 排空。

最终包 `agent/webot-agent-0.3.0.tgz` 共16文件、39,493字节；SHA-256 为 `a0ebb899b73bdad4afc23c718d0271c04b1cdc7d41ac29955cd1e66ee1e2d7c2`。无电脑凭证、测试或 node_modules。npm 已返回发布成功，公开 `latest` 为0.3.0；公开安装核对见 [npm 发布记录](../agent/PUBLISHING.md)。

使用方法见 [使用说明](ai-control-usage.md)，协议见 [附件接口](ai-control-protocol.md)。服务端部署仍由操作者执行现有脚本，保留数据库、数据目录和原密钥。
