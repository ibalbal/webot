# 部署验证与恢复

2026-11-07，本地`local-webot3`；上游基线`1df2ebe`，产品显示名`webot`。测试没有连接生产PostgreSQL，也没有复制真实机器人到第二个运行实例。

## 已执行的验证

- 原生PostgreSQL 17.11：独立临时cluster，仅监听回环地址。使用官方Postgres.app发行包，校验发布方SHA256和代码签名。所有测试使用随机schema，清理只删除自己创建的schema/恢复数据库。
- `TEST_DATABASE_URL`与`TEST_PG_BIN`已实际配置，`go test ./... -count=1`和`go test -race ./... -count=1`通过，`go vet ./...`通过。未配置的真实AI供应商和S3/MinIO专项仍为可选测试；模拟AI工具、App HTTP与WS集成测试已执行。
- SQLite及PostgreSQL：两个独立测试进程，各并发申请8次，共享同一机器人的5次配额；补充速度在该用例中冻结以检验总量。第三个新进程获得0次，验证重启不重置预算。另有数据库时钟补充和不同机器人隔离测试。
- PostgreSQL迁移锁由同一个连接获取和释放，检查各工作进程启动后没有将迁移锁留在连接池。旧schema探测限定当前schema；pgcrypto可位于其他schema，无需把public加入应用search_path。
- SQLite通过`VACUUM INTO`创建快照并打开恢复副本；PostgreSQL通过真实`pg_dump --format=custom`与`pg_restore`恢复到新建的临时数据库。校验机器人显示名、消息/上下文、任务正文和状态、共享配额。快照中的sending租约过期后成为unknown，不能自动重发；queued正文仍保留。
- 本地真实SQLite更新前另存在线备份和旧程序，schema11升级至12；用户1、机器人1、通道1、App5、安装5、消息5、发送任务1均保留，`quick_check=ok`。
- 真实官方iLink轮询：仅为本地绑定机器人临时切换回环故障代理，连续两次503后SDK自动重试成功，收到带同步游标的官方响应；已恢复原始官方直连。未发送额外微信消息或修改系统网络。
- 前端源测试2个文件9项通过；独立Chrome检查真实accepted任务，以及浏览器内模拟的queued/preparing/sending/failed/unknown、空态和错误态。桌面、390px手机和深色模式无横向溢出，无控制台异常。模拟数据未写入数据库。

两个进程的SQL预算验证不等于已验证多个完整实例同时轮询同一微信机器人。正式多实例部署还需要明确每个机器人的轮询归属和故障接管；目前保持单实例运行真实绑定。

## 重现数据库测试

仅将`TEST_DATABASE_URL`指向可用于自动化测试的数据库。测试创建随机schema及pgcrypto扩展，恢复演练还需该测试角色有创建数据库权限；明确配置的数据库连接或迁移失败会使测试失败，不再静默跳过。

```sh
export TEST_DATABASE_URL='postgres://test_user:example@127.0.0.1:5432/webot_test?sslmode=disable'
export TEST_PG_BIN='/path/to/postgresql/bin'
go test ./... -count=1 -timeout=180s
go test -race ./... -count=1 -timeout=180s
go vet ./...
```

未设置`TEST_DATABASE_URL`时PostgreSQL测试按说明跳过。设置`TEST_PG_BIN`后恢复测试使用其`pg_dump`和`pg_restore`，不要将真实密码放进命令参数或提交到仓库。

旧集成测试的11处失败曾断言上游已在`e973021`（#65）删除的通道自动投递。已删除9个针对移除行为的整项测试，另2项保留插件注册/安装配置断言，移除旧运行链路断言；由当前App签名回调、HTTP与WS独立投递、PostgreSQL下提及路由（包括U+2005及大小写）测试验证现有产品。没有重新启用旧通道sink。图片工具集成断言也已对齐当前直接返回图片、只调用一次模型的路径。

## 备份与恢复边界

备份需同时保存数据库、媒体目录和原`SECRET`，并限制目录/文件权限。SQLite运行时使用在线备份API或`VACUUM INTO`，不能只复制活跃的`.db`而漏掉WAL。PostgreSQL使用匹配服务端版本的`pg_dump`，先恢复到新库并检查，再切换服务。

普通进程重启会沿用最新数据库回执；恢复较旧快照则无法知道备份之后哪些通知已被微信接受。恢复副本尚未启动worker时，应把快照中所有未完成任务隔离为unknown，保存旧副本供核对，确认微信历史后再决定是否创建新业务通知。SQLite隔离语句如下，PostgreSQL将`unixepoch()`替换为`CAST(EXTRACT(EPOCH FROM clock_timestamp()) AS BIGINT)`：

```sql
UPDATE send_jobs
SET status='unknown', owner='', lease_until=0, payload='{}', http_status=503,
    response='{"ok":false,"status":"unknown","error":"database restored; verify WeChat history before resending"}',
    updated_at=unixepoch()
WHERE status IN ('queued','preparing','sending');
```

自动化恢复用例验证的是备份快照数据及状态机，没有证明微信侧端到端恰好一次。

## 后续实际验证结果

2026-11-09已完成约35.2小时静默后的验证：本地正常发送返回409；仅一次官方SDK旧上下文请求收到HTTP200、ret=-2明确拒绝，没有自动重试。早先“收到一条”的用户确认及相同幂等键/重启复用仍有效。不能据此承诺永久保活，也不从单次请求推断精确的官方失效阈值。证据在runtime的quiet-live-verification.json。

第二轮现已运行local-webot4，SQLite schema13/PG42；完整真实PG竞态与事务/回调恢复测试、17项前端测试、原生构建及部署后浏览器验收通过。AI平台Key尚未配置，真实AI调用未验证。详情见[第二轮记录](../OPTIMIZATION_ROUND2.md)。
