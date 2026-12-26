# Cross-language AI control verification

This test starts the production Go HTTP/WebSocket handlers with a temporary SQLite
database, and connects two actual TypeScript Agent Runtime/Transport instances.
Only the AI adapters and WeChat notifier are fake. No model, account credentials,
running webot deployment or real WeChat recipient is used.

Build the Agent first, then explicitly enable the test from the repository root:

```sh
cd agent
npm ci
npm run build
cd ..
WEBOT_AI_CROSS_TEST=1 go test ./internal/api -run TestAIControlCrossLanguageRuntime -count=1 -v
```

The explicit switch keeps ordinary Go tests independent of Node and npm packages.
An enabled test fails if the compiled Agent is missing. It takes approximately
30 seconds and requires permission to listen on temporary loopback TCP ports.

The test covers confirmed pairing and one-time credential delivery, real Bearer
WebSocket authentication, two-device isolation, source replay deduplication,
precise provider-session resume, complete Unicode long final output, approval after a
network reconnect without executing twice, old epoch/cross-owner rejection,
confirmed interruption, safe outbox drainage after task-history deletion,
ninth-approval ACK and reliable cancellation for older clients, actual
twenty-second heartbeat response, separate task and notification states, and
credential revocation. The Go review regressions additionally verify late unknown
results receive a new immutable notification revision while identical reports
reuse their receipt.

This does not establish real model authentication, provider OS sandbox behavior,
physical two-machine networking, WeChat delivery, or PostgreSQL compatibility.
Those require the separate deployment/provider acceptance checks.
