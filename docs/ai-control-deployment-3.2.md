# AI 控制插件 3.2 部署回执

此文件为历史部署验收，不代表本轮已部署。当前连接及使用方式见 [使用说明](ai-control-usage.md)，本轮功能验收见 [会话与管理验证](ai-control-chat-validation.md)。

日期：2026-11-14。目标：`root@10.10.3.2`，原有 `webot` Docker 实例。

原生构建及部署脚本已在服务器完成升级。2026-11-14 07:12 UTC 左右进行了独立只读复核：

- 访问地址：`http://10.10.3.2:9800`；容器 `webot` 为 healthy。
- 当前发布源码：`/opt/webot/releases/release-20261114T063921Z-yP8I9X/webot-source`。
- 当前镜像：`sha256:20f4742416ee5bc09336a9f91e71e6451a9fb2d88b87c584c072b160ba1645bc`。
- 原持久数据路径 `/opt/webot/data` 和已有地址配置保留。
- SQLite `quick_check` 返回 `ok`，迁移版本为 14，已注册一个 builtin `ai-control` App 定义。
- 账号 1、Bot 1、通道 1 保留。安装数现为 5（部署前检查为 4），未对安装或授权作数据库写入来冒充用户操作。
- 升级一致性备份：`/opt/webot/releases/release-20261114T063921Z-yP8I9X/webot-source/.deploy/backups/data-20261114T063924Z-3224124.tar.gz`。
- 保留的旧镜像标签：`webot:before-ai-20261114T061717Z`，镜像 ID 前缀 `5cd44ce9d17d`。

最初部署会话在服务器编译期间出现 SSH/HTTP 超时，故最终状态以上述重新连接后的容器、发布指针和数据库实际结果为准，不凭旧终端日志推断成功或失败。

数据库已迁移；若需回退，先停止新 worker，核对在途任务和微信回执，再按匹配备份恢复。不能在 worker 运行时覆盖数据库或并行启动旧版本。

该复核没有发送真实微信消息、执行 AI 模型任务或给电脑 Agent 新增授权。当前地址仍为 HTTP；目标电脑 Agent 需通过可信 HTTPS 入口或 SSH 本地端口转发连接，不接受远端明文 HTTP 地址。
