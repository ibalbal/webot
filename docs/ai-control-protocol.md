# AI Control protocol v1

Implementation contract, 2026-11-14. JSON uses snake_case. All management endpoints use existing webot cookie session, additionally enforce installation/Bot ownership. All times are Unix seconds.

## HTTP

- `POST /api/ai-control/pairings` body `{installation_id,connection_token?:boolean}` => `{pairing:{id,installation_id,status,expires_at,connection_token,name?,fingerprint?,device_id?},code}` (code only once). `connection_token` defaults to false for legacy clients. Only an authenticated installation/Bot owner can mint either ticket type. When true, possession of this five-minute one-use code is the owner's advance approval to bind one device.
- `GET /api/ai-control/pairings?installation_id=...` => `{pairings:[]}`.
- `DELETE /api/ai-control/pairings/{id}` => `{ok:true}`; removes this connection record and invalidates unused code/claim credentials; an already bound device remains valid.
- `POST /api/ai-control/pairings/{id}/approve` => `{ok:true}`; claimed candidate only.
- `POST /agent/v1/pairings/claim` body `{code,name,fingerprint}` => `{pairing_id,claim_token,expires_at}`. fingerprint is random 32 hex chars generated locally. Approval mode comes exclusively from the persisted owner-created ticket: connection-token tickets become `approved` on claim; legacy tickets become `claimed`. Public callers cannot submit `auto_approve` or `connection_token` here.
- `POST /agent/v1/pairings/complete` body `{pairing_id,claim_token}` => connection-token tickets immediately return `{device_id,device_token}` once; legacy tickets return HTTP202 `{status:"pending"}` until owner approves. Expired/reused => HTTP410. Disabled installations cannot claim or complete tickets. On workspace registration, the owning Bot's verified QR identity receives default access; other contacts never receive implicit access.

Quick-connect CLI token format is `wb1.` plus base64url JSON `{v:1,server,code,expires_at,transport:"tls"|"private-http"}`. The UI packs this owner-created ticket for `webot-agent connect --token ...`; the server does not trust or parse the wrapper to select approval mode. The wrapper is not a long-lived device credential. `private-http` is an explicit trusted-private-network client transport choice; public connections continue to require HTTPS. There is no required SSH tunnel or second browser approval for a connection-token ticket.
- `GET /api/ai-control/devices?installation_id=...` => `{devices:[{id,installation_id,name,status,last_seen,capabilities,workspaces,default_engine?,default_workspace?}]}`. status `online|offline|revoked`.
- `PATCH /api/ai-control/devices/{id}` body `{name,default_engine,default_workspace}` => `{device}`. Name is nonempty, at most80 UTF-8 bytes with no control characters. Preferences must match reported available AI/workspaces; empty preferences mean auto. Changes survive Agent reconnect and cannot modify local paths or raise local policy.
- `DELETE /api/ai-control/devices/{id}` => `{ok:true}`.
- `DELETE /api/ai-control/devices/{id}/record` => `{ok:true}`; hides the computer, revokes its credential, removes grants and requests cancellation of in-flight tasks. Task history remains. Repeated deletion is idempotent; the Bot's actual owner may delete even when the installation is disabled. Deleted entries do not count against the32 visible-computer limit. A bounded tombstone protects history/late events for7 days, with in-flight references retained.
- `GET /api/ai-control/grants?installation_id=...` => `{grants:[{id,installation_id,sender_id,device_id,workspace,policy,owner_default?}]}`. Default grants bind the authenticated QR `ilink_user_id` of this Bot, never the latest/first sender, and follow the locally reported permission ceiling. Existing devices backfill lazily. Without a verified identity no default grant is guessed. Owner-default grants cannot be manually replaced/deleted; revoke the device or disable the installation to stop access.
- `PUT /api/ai-control/grants` body `{installation_id,sender_id,device_id,workspace,policy}` => `{grant:{...}}`; policy `read-only|workspace-write`; device/workspace explicit.
- `DELETE /api/ai-control/grants/{id}` => `{ok:true}`.
- `GET /api/ai-control/tasks?installation_id=...` => `{tasks:[Task]}` newest first max100.
- `GET /api/ai-control/tasks/{id}` => `{task:Task,approvals:[]}`.
- `POST /api/ai-control/tasks/{id}/cancel` => `{ok:true}`.
- `POST /api/ai-control/approvals/{id}/resolve` body `{allow:boolean}` => `{ok:true}` (owner alternative to chat).
- Task DTO `{id,installation_id,device_id,session_id,sender_id,engine,workspace,prompt,status,output,error,created_at,updated_at,notification_status,notification_job_id?}`. Approval `{id,task_id,summary,status,expires_at}`.

## Authenticated attachments (Agent 0.3.0)

`GET /agent/v1/device` is a native Bearer-authenticated, no-store identity lookup returning `{device:{id}}`. It rejects browser Origin/query credentials and does not attach a WebSocket, change the connection epoch, bring a computer online or dispatch work. Agent0.4 uses it to discover a still-valid historical connection for the current project without stealing another running connection. Invalid, revoked or deleted credentials return401.

Each engine advertises `supports_attachments:true` in its capability. An older Agent receives an explicit upgrade notice for media messages rather than a text-only substitute. Existing text tasks remain compatible; absent/null attachments mean none.

- `GET /agent/v1/tasks/{task}/attachments/{id}` uses the device Bearer token, no browser Origin or query token. It requires this device's active task, live installation and matching operator grant. Source bytes come only from that task's stored inbound message and original item index, with Bot/sender/private-message checks. Media URLs, CDN credentials and AES keys remain server-side. Object storage uses an owned Bot key; provider download uses original encrypted transport material and cannot follow a supplied URL.
- Response bytes include actual `Content-Type`, `Content-Length`, safe attachment disposition, `X-Content-SHA256` and `Cache-Control:no-store`. Initial descriptors may have size0 and `application/octet-stream`; the Agent validates actual length/type/hash and imposes its own stream limits.
- `PUT /agent/v1/tasks/{task}/artifacts/{sha256}?name=...&kind=image|file` uploads raw bytes using the same device authentication. It returns `{artifact:{id,name,kind,mime_type,size,sha256,status,job_id?,created_at}}`. A new artifact requires an active task. An identical retry may retrieve an existing terminal task receipt, without resetting failed/unknown state or making another notification.
- The artifact recipient and Bot come from the task, never from an Agent/model parameter. A stable `ai:<task>:artifact:<sha256>` notification key enters the existing durable send queue. Task artifacts each retain their own send status/job ID. Accepted means the interface accepted the file, not proof of client delivery.

Task `attachments` descriptors are `{id,name,kind,mime_type,size,sha256?}`; IDs are stable for their source message/item and differ across messages. Actual download metadata may update the task for display; `submitted_attachments` freezes the first task.submit payload so reconnect/replay cannot change the fingerprint of the same command. The internal stored source ID/index never sends CDN secrets or a local server path to the Agent.

Limits per direction:20MiB/file,8 files/task,40MiB/task. Server media requests share two bounded slots; busy requests return429. Server artifacts and Agent input cache are each bounded at256MiB. Retained tasks protect their files; expired orphan artifacts are collected after7 days, and Agent initialization removes cache directories no longer represented in its pruned journal. Binary bytes stay out of the16MiB state/WS frames.

Input files are isolated from the workspace and credentials. Codex gets explicit read access only to the supplied current/recent-session files and native `localImage` input; Claude gets image/PDF content blocks and bounded UTF-8/Office text extraction. Only permitted workspace regular files, exact downloaded originals with unchanged hashes, or their host-registered exact converted previews may be published. No directory traversal, symlinks, arbitrary recipient or recursive archive execution is allowed. File changes still require the existing local write policy and approval.

Codex's trusted `webot_send_file` dynamic tool is registered when creating a thread; an existing pre-0.3.0 thread must be replaced by an explicit new conversation to obtain it. Claude uses host-owned `workspace.send_file`; its file write/binary write tools retain approval. The transport supports arbitrary file formats, while semantic understanding/creation depends on the model and local tools. Claude native image input is limited to5MiB/image; unsupported binary/audio/video content is not represented as successfully parsed.

Agent0.4 does not reject file receipt by extension or MIME mismatch. Native JPEG selection no longer requires EOI to be the final two bytes; WeChat padding is allowed and original bytes remain unchanged. HEIC/HEIF and TIFF, or images over the native payload limit, are decoded in a bounded Worker and converted to compatible JPEG previews of at most5MiB. The original remains available as a file. Exact preview provenance and checksum associate it with an already authorized original; arbitrary cache files do not gain publish permission. SVG remains a source file and external SVG resources are not loaded. If a format cannot be displayed as a native WeChat image it may be returned as an ordinary file instead of being rejected.

## Project connection state (Agent 0.4.0)

The default workspace is the canonical current directory. Normal commands do not require `--state-dir`: project connection indices live in the private Agent root outside the workspace. `connect` reuses the current project's selected credentials; `connect --token ...` actually redeems the new bootstrap credential into an independent generation and atomically selects it. Prior credentials, logs and sessions are retained but never copied into a different device identity. Invalid/expired tickets leave the current selection unchanged. A running Agent/project lock or unresolved in-flight task prevents silent rebind. Writable storage is checked before consuming the ticket; an activation failure after exchange retains the newly saved credential for recovery.

Without an existing selected generation, matching private historical `.webot-agent`/`.webot-agent-*` directories may be discovered with ownership/permissions, canonical-workspace and identity checks, bounded to32 candidates. Valid200 identities matching the saved device ID outrank401/403 rejected candidates; old servers returning404 use a bounded legacy activity-order fallback. An existing active project selection is never silently replaced by another candidate. `start`, `doctor` and workspace commands resolve the same current-project state, with help/version remaining side-effect free. Explicit `--state-dir` remains supported for compatibility.

## WebSocket frames

`GET /agent/v1/connect` Authorization Bearer device_token. No tokens in URL. Server sends `device.welcome` first with generated device_id/epoch. Client frames after that MUST echo these exact fields.

Envelope `{v:1,type,event_id,device_id,epoch,seq,task_id?,session_id?,data:{...}}`. seq is monotonically increasing for durable agent events (persist locally; may replay same event_id/seq after reconnection with current epoch). Server ephemeral welcome/ack/state sync have seq0. event_id must be stable across retry; ACK frames do not receive ACK. Sender responds `event.ack` data `{event_id}` only after durable processing. Both sides accept duplicate event IDs idempotently. Max frame64KiB; split output chunks (at most4000 characters recommended). Server task dispatch stable event_id `submit:<task_id>`; cancel `cancel:<task_id>`; approval resolution `resolve:<approval_id>`.

- server `device.welcome`: data `{protocol_version:1}`; start hello after receiving.
- agent `device.hello`: data `{agent_version,capabilities:{codex:{available,supports_approval},claude:{available,supports_approval}},workspaces:[{alias,policy}]}`. Do not transmit real paths. Local policy cannot be overridden remotely.
- server `state.sync`: data `{tasks:[{id,status}],approvals:[{id,task_id,status,allow?}]}`. Server redispatches current outstanding task.submit/cancel/resolution after hello. Agent does not rerun locally journaled execution intent after crash; reports task.failed with data `{error:"...",unknown:true}` instead.
- server `task.submit`: task_id + session_id; data `{engine,workspace,prompt,policy,provider_session_id?,expires_at,timeout_seconds:1800}`. expires_at only prevents beginning new execution; duplicates already accepted return known state.
- agent `task.accepted`: no data required; only after durable journal.
- agent `task.started`: data `{provider_session_id?}`. Provider ID may also be reported on output/completion.
- agent `output.delta`: data `{text,reset?:boolean,provider_session_id?}`. Untrusted plain text, no side effects. `reset:true` on the first authoritative final-result chunk replaces interim output; following ordered chunks append up to the48KB task cap. Durable event-ID/seq dedup happens before applying reset, so replay cannot erase newer chunks.
- agent `approval.requested`: data `{approval_id,summary}`; approval_id generated by Agent, stable, scoped to that task and engine request. Server stores expiry now+300.
- server `approval.resolve`: task_id, data `{approval_id,allow}`. Agent resolves only still-pending exact provider request. If expired locally deny.
- server `task.cancel`: task_id. Agent ACK only after persisting intent; emit task.canceled only after provider confirms stop; otherwise task.failed `{error,unknown:true}`.
- agent `task.completed`: data `{output,output_truncated?:boolean,provider_session_id?}`. With `output_truncated:true`, output is a bounded preview only and MUST NOT overwrite the authoritative final chunks already stored server side. Without that flag, a nonempty output retains the original complete-result behavior. Optional `output_sha256` is informational.
- agent `task.failed`: data `{error,unknown?:boolean,provider_session_id?}`. Credentials/raw provider error must be sanitized.
- agent `task.canceled`: data `{provider_session_id?}`.
- bidirectional `heartbeat`: no durable ACK; client every20s; server checks enabled install/device each heartbeat and frame. Disconnect after60s no traffic.
- server `protocol.error`: data `{error}` then may close. Authentication401/403 indicates revoked/disabled, Agent must stop managed execution and not reconnect endlessly.

Task states queued/dispatched/running/waiting_approval/cancel_requested/succeeded/failed/canceled/expired/unknown. Only terminal provider events decide success/canceled. If no matching local workspace or incompatible engine/policy, fail with explanatory error before invoking AI. Server serializes all tasks for same device+workspace. Offline devices do not accept new tasks. Source routing is explicit @ai or a previously entered /webot environment; generic subscriptions remain ignored. The verified Bot owner has default sender/device/workspace access; other senders need explicit grants.

## Private chat environment

`/webot list` records a15-minute numbered snapshot of authorized, non-revoked devices. `/webot con <number> [codex|claude] [workspace]` selects that exact device and a durable AI session; defaults are the device preferences, otherwise available Codex before Claude and `project` before other authorized workspace aliases. Offline/revoked/unauthorized choices cannot activate a new target. Reordering or renaming devices cannot redirect a number from a previously displayed list.

After con, normal private text is routed exclusively to this AI control installation, bypassing the normal Bot AI and other App fanout. Routing is isolated by Bot and sender and survives server restart. Group messages do not enter this mode. `/webot exit` clears the environment; ordinary delivery resumes on the next message. Exit does not cancel running tasks. Invalid/revoked environments do not fall back to another AI automatically. Existing @handle commands remain compatible, including within an environment. Source message-ID receipts deduplicate commands and tasks.

The manager's typing indicator remains visible for at least1.5 seconds after the latest message starts, with nonblocking delayed cancellation. Overlapping delivery shares the indicator; an older completion cannot cancel a newer message. A25-second inactivity safety timer still bounds stuck delivery.

## Implemented storage and safety limits

This first implementation targets one webot process. Instead of seven independently
migrated entity tables, the service stores the typed entities in an independent
`ai_control_state` SQL row with optimistic version CAS. SQLite/PostgreSQL use the
same repository contract. Network effects happen only after a successful commit.
This is an implementation adjustment to the design plan, not support for clustered
execution. The state is capped at16MiB,1000 retained tasks,48KB task output and7 days
of terminal history. Admission reserves768KiB per in-flight task and leaves a4MiB
metadata budget; at most8 tasks can be in flight. Each task has at most8 approvals,
with2000-byte summaries. Capacity rejects new work rather than evicting active work.

Each device retains fingerprints for its latest64 durable events. Older sequences
already covered by the persisted device high-water mark receive a no-op ACK; they
never execute again. Recent event-ID reuse with a changed payload is rejected.
Every server frame has a nonempty event_id. Heartbeat receives heartbeat (seq0),
not a durable ACK. WebSocket close1008 indicates a rejected protocol/authorization.

Additional management endpoint: `DELETE /api/ai-control/tasks/{id}` returns
`{ok:true}` for terminal tasks only; running deletion returns409. Source inbox
receipts remain until the7-day retention window even after task deletion.

A deterministic chat prefix `只读 ` lowers that task's policy to read-only. Ordinary
natural-language phrasing does not change configured permission limits. The UI
must display the actual installation handle; new installations without an explicit
handle prefer `ai` and fall back to `ai-control` if occupied.

Unknown results remain queryable and are never automatically rerun. A later
validated terminal provider event can resolve an unknown result. Local confirmed
interrupts may report task.canceled even without a preceding remote cancel request.

Terminal notification receipts use immutable revision keys `ai:<task_id>:final:<n>`.
Task notification fields always refer to the latest revision. Repeated identical
unknown reports reuse their receipt; a changed definitive result creates a new
revision instead of overwriting or resetting an already accepted unknown notice.

The current Agent limits permission callbacks locally to eight per task. For an
older or incompatible client that nevertheless submits a ninth durable approval,
the server commits/ACKs the event and requests reliable task cancellation, which
denies its outstanding permission callback. It does not accept the operation or
poison the client's outbox with a permanently unacknowledgeable capacity error.

An authenticated device may safely drain supported late task events after that
task's history has been deleted or expired: the server durably advances its event
receipt and ACKs without recreating any task. A record for an existing task owned
by another device is still rejected. Unknown event types and missing task IDs are
protocol errors, not silently accepted operations.
