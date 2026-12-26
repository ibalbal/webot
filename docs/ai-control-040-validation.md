# AI 控制 0.4：简化连接、电脑删除及图片兼容

日期：2026-11-15。服务端未部署；未调用真实 AI 模型或发送真实微信。测试使用合成数据和许可图片；真实微信失败附件仅检查了已有本机日志及格式前缀，未复制进测试或发布包。

## 结果

- 默认工作区为当前目录。`webot-agent connect` 自动复用该项目的有效凭证；`connect --token ...` 实际兑换新令牌、创建独立记录并原子切换，旧凭证和日志保留。不需要手动创建 `.new`、`.v03` 等目录或增加状态目录参数。
- 有效的历史自定义目录可按当前项目自动发现；只读 `/agent/v1/device` 核验身份，不抢占 WebSocket 或触发任务。旧服务器按受限的历史活动顺序兼容回退，已有明确项目选择不会静默改变。失效凭证、运行锁与在途任务均给出具体处理提示。
- 新令牌过期/拒绝/本地不可写不覆盖旧连接；取得新凭证后若切换索引失败，新凭证仍保留可恢复。旧模型会话及旧任务不跨设备身份搬运。`start`、`doctor`、工作区命令解析同一项目状态，帮助和版本查询无创建副作用。
- 已绑定电脑可删除，在线/离线/已撤销均有独立确认入口。删除原子撤销凭证、移除授权、请求停止任务、隐藏电脑，保留历史。旧撤销接口兼容；七天墓碑清理保留在途引用，删除不占32台电脑额度。
- 用户 iPhone 图片实际为 JPEG，失败原因是旧代码要求 EOI 恰好处于最后两字节，误拒微信尾部填充。现在普通 JPEG 原样进入模型视觉，MIME/名称仅作提示；传输不因文件类型白名单拒绝。
- HEIC/HEIF 自带 JS/WASM 解码，TIFF/大图使用打包依赖转换到模型可读 JPEG，不需要系统转换命令。转换在有时间/内存边界的 Worker 中运行，原文件保留；预览进入现有256MiB缓存并仅授予精确文件权限。已授权原件关联的注册预览也可回传，不能借此读取其他缓存或凭证文件。SVG 保留为源文件，不加载外部资源。
- 不能原生显示的微信图片格式可作为通用文件发送。单文件20MiB、每任务每方向8个/40MiB、SHA-256和路径权限约束不变。

## 验证

| 检查 | 结果 | 本机证据 |
| --- | --- | --- |
| Agent 类型检查与全量测试 | 49/49通过 | `/private/tmp/webot-agent-040-tests.log` |
| 真实 Go→Node CLI 绑定门禁 | 通过，profile resolver读取真实凭证 | `/private/tmp/webot-connect-cli-040.log` |
| 真实 Go→Node 文件往返 | 图片/文档读取、报告/原图回传及幂等通过 | `/private/tmp/webot-040-files-cross.log` |
| 全量 Go 回归 | 通过 | `/private/tmp/webot-040-final-go.log` |
| 删除/身份/文件 API race | 通过 | `/private/tmp/webot-040-final-race.log` |
| `go vet ./...` | 通过 | `/private/tmp/webot-040-final-vet.log` |
| 前端测试、TypeScript及生产构建 | 47项通过，嵌入资源更新 | 前端测试和构建输出 |
| npm tgz 隔离安装与图片转换 | 121依赖，0.4.0 CLI正确；实际 HEIC→JPEG通过，原件保持不变 | `/private/tmp/webot-agent-040-local-verification.json` |
| npm 官方公开安装 | latest=0.4.0、哈希一致；标准包名及全新缓存安装，CLI与HEIC转换均通过 | `/private/tmp/webot-agent-040-public-verification.json` |
| `git diff --check` | 通过 | 输出为空 |

连接测试覆盖 cwd 隔离、新令牌实际换绑、旧会话不搬运、过期/服务器拒绝/不可写/索引写失败、运行锁与在途、默认旧凭证撤销但v03有效的发现、身份不匹配拒绝、旧服务404兼容、失效提示、合法父路径别名重启。

图片测试覆盖带微信尾部填充的真实 JPEG、矛盾 MIME/扩展名、官方真实 HEIC、TIFF、大于5MiB图片、原件保留、模型实际视觉输入、预览精确 ACL 以及预览回传与篡改/冒充拒绝。真实 HEIC 取自官方 libheif 示例固定commit，MIT许可与哈希见 `agent/test/fixtures/README.md`，不包含用户照片。

最终包 `agent/webot-agent-0.4.0.tgz` 共20文件、47,646字节；SHA-256：`22bb2a156ce85cacd57d7e1a591d8d5370b186dbbe385f44a55a41df0616a3c5`。不包含状态目录、凭证、node_modules或测试图片。npm 已返回发布成功，公开 latest=0.4.0，实际公开安装与HEIC转换核对通过，见 [发布记录](../agent/PUBLISHING.md)。

使用方法见 [说明](ai-control-usage.md)，接口与连接索引契约见 [协议](ai-control-protocol.md)。服务端仍由操作者部署，保留原数据库、数据目录和密钥。
