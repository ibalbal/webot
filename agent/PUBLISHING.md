# npm 发布

包名：`webot-agent`，当前版本：`0.4.0`，官方仓库：`https://registry.npmjs.org/`。已经发布的版本不可覆盖。

发布前检查并生成可核对的安装包：

```sh
cd agent
npm ci --ignore-scripts
npm run check
npm test
npm pack
npm whoami --registry=https://registry.npmjs.org/
npm publish ./webot-agent-0.4.0.tgz --access public --registry=https://registry.npmjs.org/
```

`prepublishOnly` 在从目录发布时也会执行类型检查和测试。从 tgz 发布使用的是已打包内容，需先执行上述检查。

`files` 白名单只包含编译后的程序、README 和 MIT 许可证；不包含开发依赖目录、测试、电脑配置、任务日志或设备凭证。不要把凭证写进包或发布命令参数。

发布完成后，在独立 npm prefix 验证官方仓库的包和命令入口，确认成功后再更新后台安装说明：

```sh
npm view webot-agent@0.4.0 version dist.integrity --registry=https://registry.npmjs.org/
npm install -g webot-agent@0.4.0 --registry=https://registry.npmjs.org/
webot-agent --version
webot-agent --help
```

后续修改须使用新的版本号，不能覆盖已发布版本。

## 0.4.0 发布记录

- 当前目录默认工作区，自动复用和发现有效旧凭证；新令牌实际换绑并保留原日志，日常无需 `--state-dir`。已绑定电脑删除为配套服务端更新。
- 微信 JPEG 尾部填充和 MIME/扩展名矛盾不再误拒；HEIC/HEIF、TIFF 和大图生成兼容预览，原件保留。普通文件无类型白名单；路径、大小与完整性边界保留。
- Agent 49 项测试及真实 Go→CLI、Go→Node 附件门禁通过。最终 tgz 隔离安装成功，121 个依赖；从安装后包实际完成 HEIC→JPEG，原件不变且预览394,719字节，版本/帮助无状态目录副作用。
- 新增锁定 `heic-convert@2.1.0`、`sharp@0.35.5`；`ws` 更新到8.23.0，官方 audit 无已知漏洞。测试 HEIC 来自官方 MIT 示例，源与许可在test/fixtures，测试数据不进 npm 包。
- 最终包20文件、47,646字节，SHA-256：`22bb2a156ce85cacd57d7e1a591d8d5370b186dbbe385f44a55a41df0616a3c5`。SHA-512：`sha512-sDa3VzL27npDEhf4uveU+TXfNDlqJ3CTfM02+T+NhmIl1IxyY6CR8PlhFOtZ29kmwDINDjgpEEgS7RudraRViQ==`。
- 账号所有者完成本次 publish 独立认证后，2026-11-15官方 npm 返回 `+ webot-agent@0.4.0`。公开 `latest` 已为0.4.0，公开 tarball SHA-256 与最终测试包一致。
- 使用标准包名 `webot-agent@0.4.0`、全新 npm 缓存及临时 prefix 从官方仓库安装，121 个依赖成功；CLI 版本/帮助、无状态目录副作用、安装后真实 HEIC→JPEG 及原件保留均通过。证据 `/private/tmp/webot-agent-040-public-verification.json`。服务端未部署，用户全局安装及真实电脑状态未修改。

## 0.3.0 发布记录

- 双向图片/文件传输、真实视觉/PDF输入、受控文档提取及文件回传；旧 Codex 会话需显式新会话注册发送工具，详见 README。
- Agent 类型检查及 36 项测试通过；真实 Go HTTP/WebSocket → Node Runtime 图片/文本接收、报告/原图回传与发送幂等门禁通过，没有提交真实模型请求或发送真实微信。
- 最终包 16 个文件，39,493 字节。SHA-256：`a0ebb899b73bdad4afc23c718d0271c04b1cdc7d41ac29955cd1e66ee1e2d7c2`。
- SHA-512：`sha512-8BdAWC5UOp8/EUoT0Q8WCSxb2rC4cQ3egUvySeLSpd2SKRlVzTKpT2avn3ybfwjEwz0LqFtbswR2260yTwAa0w==`。
- 包清单及 README 与已测源码核对通过，无测试、电脑凭证、状态目录或开发依赖目录。服务端未部署。
- 最终 tgz 已在全新临时 prefix 安装，107 个依赖成功，版本输出 `0.3.0`，帮助包含连接命令，查询不创建状态目录；证据 `/private/tmp/webot-agent-030-local-final-install.json`。首次发布时旧登录返回401，原网页授权流程失效；账号所有者重新完成有效 CLI 授权和本次 publish 独立双重认证后继续。
- 2026-11-15，维护者账号 `ibalbal` 的官方 npm CLI 返回 `+ webot-agent@0.3.0`。处理完成后，公开元数据的 `latest` 已指向 `0.3.0`，SHA-512 与上述最终测试包一致。
- 官方规范 tarball 下载后的 SHA-256 与最终包一致。随后按标准包名 `webot-agent@0.3.0` 从官方仓库安装到全新临时 prefix，107 个依赖安装成功；版本与连接帮助正常，无状态目录副作用。证据 `/private/tmp/webot-agent-030-public-verification.json`。未修改用户全局安装、设备配置或运行中的服务器。

## 0.2.0 发布记录

- 新增一条命令的连接令牌流程与明确的私网 HTTP 选项；支持已绑定后无令牌重新连接，保留原配对命令。
- 类型检查及 21 项 Agent 测试通过，覆盖真实本机 HTTP/WebSocket 与假 AI；没有调用模型或真实微信。
- 最终安装包包含 14 个文件，SHA-256 为 `bcbbe46ef88662430e57ce698b4dcad98876239a495a9cff57aa03a49fe01121`；临时 prefix 隔离安装成功，`--version` 输出 `0.2.0`，帮助和版本查询均不创建状态目录。
- npm 账号所有者完成本次设备认证后，官方 CLI 已返回 `+ webot-agent@0.2.0`（2026-11-14）。官方公开元数据的 `latest` 已指向 `0.2.0`，SHA-512 完整性与本地测试包一致。
- 已从官方规范 tarball 地址下载并核对上述 SHA-256，再以标准包名 `webot-agent@0.2.0` 安装到全新临时 npm prefix；107 个依赖安装成功，版本输出 `0.2.0`，帮助包含 `connect --token`，查询未创建状态目录。证据：`/private/tmp/webot-agent-020-public-verification.json`。未改动用户全局安装或 Agent 凭证，服务端未部署。

## 2026-11-14 发布准备记录

- 已移除 `private` 标记，配置官方公共仓库，补齐 MIT 许可证与发布前检查。
- 类型检查和 16 项 Agent 测试通过，正式安装包已重新生成并检查文件清单。
- npm CLI 已登录 `ibalbal`。第一次正式发布被官方仓库以 HTTP 403 拒绝，账号所有者随后完成了双重认证配置和本次发布的设备认证。
- npm 已返回 `+ webot-agent@0.1.0`，公开仓库已可读取，`latest` 指向 `0.1.0`，公开包的 SHA-512 完整性与已测试安装包一致。
- 最初官方分发地址的 404 缓存已过期；已从规范 tarball 地址下载并验证哈希。随后按标准包名 `webot-agent@0.1.0` 从官方仓库安装到临时 npm prefix，107 个依赖安装成功，全局 bin 输出正常帮助。未改动用户实际全局安装或现有 Agent 状态。
- 包页面：<https://www.npmjs.com/package/webot-agent>。

官方说明：[发布所需双重认证](https://docs.npmjs.com/requiring-2fa-for-package-publishing-and-settings-modification/)。
