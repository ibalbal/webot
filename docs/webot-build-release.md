# 本分支构建与更新

本地二开仍基于OpeniLink Hub，当前修改未推送。上游安装脚本和镜像不包含这些定制修复。以下流程只生成本分支产物，不自动推送镜像、发布Release或替换现有服务。

本机已验证工具版本为Go1.25.5、Node22.12.0、pnpm10.34.5；锁文件声明pnpm10.32.1，CI固定该版本。依赖版本沿用已有锁文件。构建目标为当前原生平台，跨平台含CGO依赖，不能只改GOOS/GOARCH就认为已验证。

```sh
pnpm --dir web install --frozen-lockfile --ignore-scripts
# 配置独立测试库后验证；没有TEST_DATABASE_URL会明确提示跳过PostgreSQL。
TEST_DATABASE_URL='postgres://test_user:example@127.0.0.1:5432/webot_test?sslmode=disable' \
TEST_PG_BIN='/path/to/postgresql/bin' WEBOT_REQUIRE_PG=1 ./scripts/verify-webot.sh
WEBOT_VERSION=local-webot4 ./scripts/build-webot.sh
```

`dist/`包括程序`webot`、原生平台tar包、`BUILDINFO.txt`及`SHA256SUMS`。版本、提交、工作区是否存在未提交修改、构建时间和工具版本写入元数据；`webot version`可核对二进制版本。程序不包含运行中的数据库、媒体、Key或SECRET。

`Verify webot`工作流使用只读仓库权限，在PR、选定分支推送或手动触发时验证前端、Go竞态、SQLite及PostgreSQL16（含同版本pg_dump/pg_restore），并上传7天有效的构建产物；本地原生PostgreSQL17另行实测。工作流配置已加入，未推送远端前不能把它写成远端CI已通过。原有上游Release流程仍保留，本轮没有触发。

## 从本地电脑一键部署到3.2

在本地webot项目目录执行：

```sh
cd /Users/y/GolandProjects/webot
sh scripts/deploy-remote.sh
```

默认SSH目标`root@10.10.3.2:22`，独立远端目录`/opt/webot`，容器`webot`，端口9800。会检查SSH/Docker、排除本地运行数据后打包源码、双端校验SHA256、上传，并在服务器原生架构构建Docker镜像，然后复用deploy.sh备份/更新/检查。宿主机本地只需Python3、SSH/SCP和现有SSH登录权限，不需要本地Docker或Go编译；服务器需Linux、Docker、tar及sha256sum。不会接管原wechatbot-api容器或迁移Redis/账号数据。

首次SSH主机指纹需先由你正常确认，例如先`ssh root@10.10.3.2`；脚本启用StrictHostKeyChecking，不绕过校验。可覆盖连接及位置：

```sh
sh scripts/deploy-remote.sh --host root@10.10.3.2 --port 22 --remote-root /opt/webot --container webot
```

部署脚本默认 `DEPLOY_BASE_REGISTRY=auto`：先检查 AWS ECR 的 [Docker Official Images](https://gallery.ecr.aws/docker/) 副本 `public.ecr.aws/docker/library`，再检查 Docker 官方直连 `registry-1.docker.io/library`。逐个检查锁定的 Node/Go/Debian 标签，每次最多15秒，全部成功才选择该仓库。服务器需 coreutils 的 `timeout`。检查失败保存在 `.deploy/registry-check.log`；两处均不可达时，在构建或停服前退出。这只验证镜像清单访问，后续层下载、apt/pnpm/Go 依赖网络仍需服务器实际验证。不修改服务器 Docker 全局配置、不重启 Docker。显式仓库配置优先，不会自动替换。需要强制自动选源时运行 `sh scripts/deploy-remote.sh --base-registry auto`，也可以指定已验证的仓库前缀：

```sh
sh scripts/deploy-remote.sh --base-registry registry.example.com/library
```

此参数仅用于本次构建；长期配置请在服务器 `/opt/webot/.env.docker` 加入 `DEPLOY_BASE_REGISTRY=registry.example.com/library`。仓库前缀不含 `https://`，脚本不会自动切换到未知第三方站点。构建输出实时显示并保存在当次源码目录 `.deploy/build.log`；镜像构建失败会保留原服务，明确报告构建阶段，不再提示不存在的启动日志。脚本兼容 macOS Bash 3.2 的 UTF-8 错误提示。

首次仅服务器回环9800监听，通过脚本输出的隧道访问，避免与本机19800测试实例冲突：

```sh
ssh -L 19801:127.0.0.1:9800 root@10.10.3.2
# 电脑浏览器打开 http://localhost:19801
```

服务器永久配置在`/opt/webot/.env.docker`，首次RP_ORIGIN配合上述localhost:19801访问；已有配置保留，原相对数据路径相对配置所在目录解释。若改为域名或内网IP直连，同时配置实际RP_ORIGIN/RP_ID、端口绑定及反向代理；脚本不擅自修改防火墙。

源码版本在`/opt/webot/releases`，`current-release`记录成功版本。固定数据目录、密钥和一致性备份遵循下节规则。失败时保留上传目录、源版本、备份和失败日志路径。远端代码构建可能需要数分钟；不会自动调用AI或给微信发测试消息。

该流程已用本地SSH/SCP/Docker替身测试上传、原生构建调用、持久挂载、失败边界、源码隐私、镜像源覆盖和 UTF-8 Bash 失败回报。2026-11-11 尝试从当前环境 SSH 连接 3.2 超时，尚未在该服务器验证本次修复或实际部署。

## 一键Docker部署（服务器/NAS）

对应旧项目的入口现已补齐。在这份源码根目录运行即可，宿主机只需Docker，不需Go、Node或pnpm：

```sh
sh deploy.sh          # 构建本目录源码并后台启动
sh deploy.sh status  # 查看状态
sh deploy.sh logs    # 查看日志
sh deploy.sh down    # 停止并移除服务，保留data
```

首次自动生成`.env.docker`，默认容器/镜像webot、端口9800，仅映射127.0.0.1。服务器访问方式是SSH隧道或HTTPS反向代理；RP_ORIGIN/RP_ID须与浏览器实际访问地址一致。有域名时先`sh deploy.sh init`，编辑配置再执行部署。例如：

```text
DEPLOY_IMAGE=webot:local
DEPLOY_CONTAINER=webot
DEPLOY_BIND=127.0.0.1
DEPLOY_PORT=9800
DEPLOY_DATA=./data
RP_ORIGIN=https://bot.example.com
RP_ID=bot.example.com
```

配置是字面量NAME=value，不写shell引号或命令。data挂载到容器/data，自动生成并沿用固定密钥；不要删除data或单独更换SECRET。容器随Docker重启恢复，日志限大小。旧wechatbot-api的容器和Redis数据不属于此脚本的管理范围。

升级先构建新镜像；构建失败保留原服务。替换时检查脚本管理标签及原数据挂载，停止旧worker后备份整个data（含SQLite/WAL和密钥），再启动新容器，避免同时轮询。备份保存在.deploy/backups、权限受限。启动检查失败会停止新容器，保留旧容器、数据与失败日志；由于数据库可能已经迁移，不自动还原旧快照或并行重启旧worker，需核对消息回执后恢复。启动健康只验证HTTP服务就绪，不代表微信送达或AI连通。

脚本已通过状态化Docker替身测试，覆盖首次部署、升级顺序、数据备份、失败保留、容器归属/挂载边界、锁和配置不执行。当前本机未安装Docker，尚未在真实Docker引擎构建/启动；CI已增加镜像构建和空库启动检查，远端执行结果需实际运行后确认。

## 新服务器首次部署（Linux、SQLite）

上传本次修改后的整个项目目录 `/Users/y/GolandProjects/webot` 到服务器，例如 `/opt/webot`。尚未推送到自己的仓库，因此重新clone上游不会得到这些修改。源码上传时可排除`.git`、`web/node_modules`、`dist`、`.env*`和`data`；构建脚本支持没有Git元数据的源码，版本提交字段会显示source-tree。不要上传本地测试runtime或凭证。

服务器需安装Go1.25或更高、Node22.12或更高的22版本、pnpm10、C/C++编译工具及openssl。下面的构建命令会生成服务器自身架构的程序：

```sh
cd /opt/webot
pnpm --dir web --config.manage-package-manager-versions=false --config.package-manager-strict=false install --frozen-lockfile --ignore-scripts
WEBOT_VERSION=webot4 ./scripts/build-webot.sh
./scripts/run-webot.sh
```

启动脚本默认仅监听127.0.0.1:9800，数据库、媒体及随机服务密钥保存在`data/`中。首次生成密钥，重启沿用；已有数据库没有密钥时要求提供原SECRET，避免误换密钥。data目录0700、密钥文件0600，已加入gitignore。脚本在前台运行，终端退出会停止；正式运行使用进程管理器。

临时验收可从自己的电脑建立SSH隧道，然后访问`http://localhost:9800`：

```sh
ssh -L 9800:127.0.0.1:9800 user@服务器IP
```

有域名时，在项目根目录创建`.env.production`（受信任的shell环境文件，权限0600），将示例域名改成实际域名：

```sh
LISTEN='127.0.0.1:9800'
RP_ORIGIN='https://bot.example.com'
RP_ID='bot.example.com'
RP_NAME='webot'
OIH_DATA_DIR='/var/lib/webot'
```

运行用户需有该数据目录的写权限；配置文件会由run-webot.sh自动加载。反向代理将这个域名的HTTPS请求转到127.0.0.1:9800，外部地址、RP_ORIGIN与RP_ID应对应同一域名。模型Key在后台AI配置中填写。

Linux长期运行可使用下列systemd服务模板；先创建独立的webot系统用户，将项目和数据目录权限交给它，再将模板保存为`/etc/systemd/system/webot.service`：

```ini
[Unit]
Description=webot
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=webot
WorkingDirectory=/opt/webot
ExecStart=/opt/webot/scripts/run-webot.sh
Restart=on-failure
RestartSec=5
UMask=0077
TimeoutStopSec=40

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now webot
sudo journalctl -u webot -f
```

验证脚本verify-webot.sh不是启动脚本；已有本机19800实例无需再次启动。新脚本已用独立临时SQLite、随机回环端口验证首次启动、重启保留密钥及拒绝不匹配密钥，没有启动真实微信绑定。Linux服务器和systemd模板仍需在目标机器验收。

## 本地/单实例更新

1. 核对产物SHA256和`version`，确认编译目标符合运行机器。
2. 暂停新发送，等待正在发送的任务结束；保存数据库一致性快照、媒体和原SECRET，备份当前程序及配置。
3. 优雅停止当前进程，替换程序；保持原RP_ID、RP_ORIGIN、SECRET、数据库和媒体路径，避免账号/通行密钥失效。
4. 启动并检查版本、数据库完整性及schema、原账号数据、机器人轮询诊断、队列状态。更新检查不自动发送微信消息或调用付费模型。

启动失败时先保留失败现场。只替换旧程序不保证能读取新schema；需要数据库回退时，先停止服务再恢复对应快照，并按[部署验证](deployment-verification.md#备份与恢复边界)隔离未完成任务，核对微信历史，避免旧快照把已发送的通知重新排队。不要在worker运行时直接覆盖数据库文件。

生产发布仍需选择托管位置、域名/HTTPS、服务进程管理与备份保留策略；本轮本地更新不会擅自发布到外网。

### 2026-11-11 仓库连接超时

本地 `build.log` 显示显式官方域名解析后连接443超时，尚未进入应用编译；不能仅凭该日志断言是DNS污染。原加速站403与官方直连超时是两条不同网络路径。现提供自动选源并在服务器验证具体标签；当前环境 SSH 到3.2超时，尚未证明 ECR 在3.2可达。若两个官方来源均失败，需修复服务器DNS/出网，或使用能获取这些镜像的仓库/离线导入方案。

## 技能归属与密钥迁移

SQLite 迁移 3 至 7 依次增加发送令牌、技能归属、事件订阅、定时任务和[自动化规则](automation-rules.md)。迁移 8 至 10 增加[工作流与消息调试](workflows.md)，并兼容旧版 SQLite 只读检查。首次启动会执行尚未应用的迁移。升级前先按上文备份数据库、配置和媒体。迁移 4 会重建技能表，禁止直接退回共享表结构。需要回退时请停服并恢复升级前的一致性快照，核对快照之后可能已经发送的通知。

- 原库没有记录技能创建人。旧自定义技能和原全局兑换码各保留一份，交给最早创建的管理员（含超级管理员）。没有管理员且只有一个账号时归该账号。多人且没有管理员时保留在库中，默认不可见，待维护者核实归属。机器人专属码随原机器人归属。
- 两个系统内置技能继续共享，只有管理员能更改其公共配置。旧的机器人技能覆盖设置只保留本账号技能和公共内置技能。登录不同账号复核菜单，把需要的技能重新建在正确账号下。不同账号可使用同一个技能标识。
- HTTP 技能密钥存入后，查询仅返回 `has_secret`。编辑时留空保留原值，填写新值替换，勾选清除才删除。变更接口地址时必须重填或明确清除已有密钥，历史自定义请求头也会移除。升级后请轮换曾被旧接口明文返回的密钥。
- HTTP 技能执行时沿用原协议，将共享密钥放入 `X-Webot-Secret` 并附带签名。仅使用可信的 HTTPS 服务，不要在 URL 或扩展配置中存放凭据。事件订阅使用独立的签名密钥，回调只带签名。机器人发送令牌只保存哈希与末尾标识。
- 迁移 7 增加规则、执行记录和发送队列的授权检查。升级不会自动创建或启用规则。恢复备份后，开启服务前先检查近期待执行的规则和发送任务，并用运行 ID 核对接收端记录，避免重复处理。
- 迁移 8 新增工作流、发布版本、运行记录和节点发送回执。数据库在入队和发送时校验授权，防止同一条私聊同时触发工作流与简单规则。现有规则继续保留，升级不会自动发布工作流。回退前请按运行 ID、节点 ID 和发送任务 ID 核对业务接口与微信记录，避免重复处理。
- 迁移 9 新增私聊路由记录表 `message_debug` 和入站消息索引。路由表只保存处理方式、状态、说明、耗时与能否重放，原文沿用已有消息表。升级前的私聊可能显示「暂无路由记录」，不会为历史消息补执行工作流。
- 迁移 10 用 `json_extract` 重建工作流入队触发器，使 SQLite 3.26 等旧版只读工具能解析数据库结构。原有工作流、消息和回执保持不变。
- 隔离由服务端鉴权和数据库归属约束实现。工作流入站 Webhook 令牌仅保存哈希。技能共享密钥、订阅签名密钥、规则和工作流 HTTP 节点的出站 Bearer 令牌需要在运行时读取，数据库中保存可读取的值。工作流草稿与线上版本分开保存出站令牌，版本历史不包含令牌值。限制数据目录和备份的访问权限。

升级后，在 SQLite 的 `goose_db_version` 中确认迁移 8、9 和 10 已应用。登录后台核对原机器人与规则，在 **自动化 → 工作流** 打开「跨接口查物流」并运行模拟，确认能从两次模拟响应生成回复。再打开 **自动化 → 消息调试** 检查列表能否加载。以上检查无需发布工作流、调用外部接口或发送微信。
