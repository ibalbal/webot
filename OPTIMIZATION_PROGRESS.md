# 按用户指定顺序继续优化

目标：继续按照上轮列出的五项顺序优化。当前五项已取得本轮实际验证，结果包含35小时静默后的明确拒绝，不代表实现永久保活。第二轮定制及最新版本见[定制交付](OPTIMIZATION_ROUND2.md)。

1. **统一发送入口校验：已验证**。`internal/messaging/policy.go`按bot+recipient读取有效入站上下文，并在Manager创建iLink实例时包装实际Provider，覆盖直接Provider调用。MCP和App WS复用HTTP校验；通道HTTP/WS及管理台使用同一策略。测试覆盖默认收件人、较新的其他用户token、伪造token、过期token、DB错误、空消息、媒体上限，以及已连接WS的安装撤销。发送前失败使用ErrSendNotStarted与未知结果区分，允许队列安全等待重试。
2. **补齐出站安全检查：已验证所列范围**。Bridge、Webhook脚本、App/AI媒体、插件下载和MCP导入统一使用safehttp。回调不跟随重定向；下载仅跟随经验证的公网GET重定向，并移除认证头。HTTP响应限量完整读取，拒绝超限和部分响应；日志隐藏签名URL、凭证及回调响应正文。测试涵盖脚本@connect通配符也无法访问私网。管理员配置的AI服务（运行路径由resolveGlobalConfig读取）、OAuth、对象存储、Registry及官方iLink SDK仍按可信配置处理，不宣称完成全部出站审计。
3. **微信实测：本轮验证完成**。用户已确认初次自检“收到一条”；同key立即及重启后重试复用原任务和client_id，无新增出站。短时故障代理连续两次503后SDK自动恢复，已恢复官方直连。2026-11-09在约35.2小时静默后，正常HTTP发送返回409；一次官方SDK旧上下文探测收到HTTP200/ret=-2明确拒绝，没有重试。不能承诺永久保活，也不从单次结果断言精确的官方失效时间。证据在runtime的wechat-verification.json、network-recovery.json和quiet-live-verification.json。
4. **任务管理页面：已完成本轮实现与验证**。用户补充将产品显示名改为`webot`，沿用现有后台样式；上游版权、协议和依赖路径保留。账号详情的“发送任务”入口提供状态筛选、分页、详情和刷新；unknown无重发按钮。所有者隔离的`GET /api/bots/{id}/send-jobs`仅返回元数据，避免加载或外泄排队正文。SQLite11/PG40增加列表索引。最终独立Chrome检查7种页面状态，包括真实accepted任务、浏览器内模拟的排队/准备/发送、未知、失败、空、错误及深色界面；无控制台异常和横向溢出，手机详情已修复裁切。
5. **部署验证：本轮要求已验证**。原生PostgreSQL17.11完整Go测试与`-race`通过，数据库初始化错误不再被测试静默跳过。SQLite/PostgreSQL均通过两个独立进程共享配额及第三进程重启不重置配额的测试；所有受Manager管理的iLink发送在Provider层领取SQL配额，每秒补1次、突发5次。幂等同步请求遇到共享限流安全返回202并排队。真实SQLite快照和PostgreSQL的pg_dump/pg_restore验证数据、任务和配额恢复。迁移锁修正为同连接获取/释放，schema及pgcrypto命名空间问题已修复。灾备快照回滚仍可能丢失外部发送回执，恢复前需隔离未完成任务，详见[部署验证](docs/deployment-verification.md)。这不代表已验证多个完整实例同时轮询同一微信绑定。

本地目标实例是 `http://localhost:19800`；当前运行`local-webot4`，SQLite schema13，修改未推送远端。更新前另存数据库和旧程序；账号、扫码凭证和原任务保留，完整性ok，机器人connected。完整Go测试、完整竞态检测均包含真实PostgreSQL并通过，vet通过。App回调已补齐完整响应读取、错误/持久化诊断脱敏、拒绝执行非2xx响应里的回复；支持20MiB媒体所需的base64响应，整体响应上限32MiB。旧通道测试已按上游删除通道sink后的当前App架构更新，详见部署验证记录。前端修正旧tsconfig把测试生成进dist后重复执行的问题，设置noEmit并保留原产物备份；第二轮后实际源测试为3文件17项通过，不能将先前重复扫描的数量作为新增覆盖。

只读观察器已达到24小时并结束，后续35小时实测也已记录；绑定指纹仅包含bot_id/bot_token/ilink_user_id，不把临时base_url路由变化误判为重绑。已核对旧指纹与备份，保留真实静默起点；旧观察器已停止，续接时仍需检查实际进程和最新采样。服务由runtime_control启动并写入server.log，不能以历史会话号代替存活证据。浏览器QA截图与report.json保留在runtime的ui-qa中；已精确删除临时QA会话并关闭独立Chrome，普通用户会话未改动，临时PostgreSQL测试cluster已停止。原五项的本轮验证已经完成；静默后的结果是拒绝，不是无限发送成功。第二轮已新增AI配置引导/测试、事务保存、持久化回调重试、并发同步、运行诊断和本分支构建流程，验证与限制以OPTIMIZATION_ROUND2.md为准。
