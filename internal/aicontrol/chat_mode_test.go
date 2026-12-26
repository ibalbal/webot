package aicontrol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func chatModeEvent(t *testing.T, f *fixture, sender, source, text string) {
	t.Helper()
	b, err := f.db.GetBot(f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.HandleMessage(b, sender, "text", text, source, 0); err != nil {
		t.Fatal(err)
	}
}

func chatState(t *testing.T, f *fixture) *State {
	t.Helper()
	var state *State
	if err := f.s.read(func(st *State) error { state = st; return nil }); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestWebotEnvironmentOnlyEntersExplicitlyAndExitDoesNotCancelTask(t *testing.T) {
	f := setup(t)
	f.connect(t)
	key := selectionKey(f.bot.ID, "wx-alice")
	f.chat(t, "legacy-select", "使用 Mac codex repo")
	if f.s.ChatRoute(f.bot.ID, "wx-alice", "ordinary text") {
		t.Fatal("legacy selection captured ordinary chat")
	}
	if f.s.ChatRoute(f.bot.ID, "wx-alice", "/webot list") {
		t.Fatal("legacy /webot slash command must not bypass AI routing")
	}
	f.chat(t, "list-1", "查看我的电脑")
	f.chat(t, "con-1", "连接 1")
	mode := chatState(t, f).ChatModes[key]
	if mode == nil || mode.BotID != f.bot.ID || mode.SenderID != "wx-alice" {
		t.Fatalf("environment not entered: %#v", mode)
	}
	if !f.s.ChatRoute(f.bot.ID, "wx-alice", "inspect project") {
		t.Fatal("environment route not handled")
	}
	if f.s.ChatRoute(f.bot.ID, "wx-other", "inspect project") {
		t.Fatal("environment leaked to another sender")
	}
	if f.s.ChatRoute("other-bot", "wx-alice", "inspect project") {
		t.Fatal("environment leaked to another bot")
	}
	f.chat(t, "task-1", "inspect project")
	tasks := f.tasks(t)
	if len(tasks) != 1 || tasks[0].SessionID != mode.SessionID || tasks[0].Prompt != "inspect project" {
		t.Fatalf("wrong environment task %#v", tasks)
	}
	f.chat(t, "exit-1", "退出电脑")
	if chatState(t, f).ChatModes[key] != nil {
		t.Fatal("exit did not clear environment")
	}
	if f.s.ChatRoute(f.bot.ID, "wx-alice", "normal bot text") {
		t.Fatal("exit did not release ordinary chat")
	}
	after := f.tasks(t)
	if len(after) != 1 || after[0].Status != tasks[0].Status {
		t.Fatal("exit canceled or created a task")
	}
	// Replayed control messages cannot restore an already exited environment.
	f.chat(t, "con-1", "连接 1")
	if chatState(t, f).ChatModes[key] != nil {
		t.Fatal("replayed con restored exited environment")
	}
}

func addChatDevice(t *testing.T, f *fixture, name string) string {
	t.Helper()
	device, _ := f.pair(t, name)
	welcome, err := f.s.Attach(device, func(Envelope) bool { return true }, func() {})
	if err != nil {
		t.Fatal(err)
	}
	e := frame("device.hello", id("event_"), map[string]any{"capabilities": map[string]Capability{"codex": {Available: true}, "claude": {Available: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "workspace-write"}, {Alias: "other", Policy: "read-only"}}})
	e.DeviceID, e.Epoch, e.Seq = device, welcome.Epoch, 1
	if err = f.s.Receive(device, welcome.Epoch, e); err != nil {
		t.Fatal(err)
	}
	_, err = f.s.PutGrant(f.owner, Grant{BotID: f.bot.ID, SenderID: "wx-alice", DeviceID: device, Workspace: "repo", Policy: "workspace-write"})
	if err != nil {
		t.Fatal(err)
	}
	return device
}

func TestWebotMenuNumbersBindSnapshotAndValidateCurrentAuthority(t *testing.T) {
	f := setup(t)
	f.connect(t)
	key := selectionKey(f.bot.ID, "wx-alice")
	f.chat(t, "list-first", "查看我的电脑")
	newDevice := addChatDevice(t, f, "AAA-new-computer")
	f.chat(t, "con-old-menu", "连接 1")
	st := chatState(t, f)
	session := st.Sessions[st.ChatModes[key].SessionID]
	if session.DeviceID != f.device {
		t.Fatal("number silently shifted to newly sorted computer")
	}
	f.chat(t, "exit-before-revoke", "退出电脑")
	if err := f.s.Revoke(f.owner, f.device); err != nil {
		t.Fatal(err)
	}
	f.chat(t, "con-revoked-number", "连接 1")
	if chatState(t, f).ChatModes[key] != nil {
		t.Fatal("stale number connected revoked device or silently fell back")
	}
	f.chat(t, "list-new", "查看我的电脑")
	if err := f.s.change(func(st *State) error {
		st.Devices[newDevice].DefaultEngine = "claude"
		st.Devices[newDevice].DefaultWorkspace = "repo"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.chat(t, "con-defaults", "连接 1")
	st = chatState(t, f)
	session = st.Sessions[st.ChatModes[key].SessionID]
	if session.DeviceID != newDevice || session.Engine != "claude" || session.Workspace != "repo" {
		t.Fatalf("device defaults ignored: %#v", session)
	}
	f.chat(t, "exit-before-invalid-workspace", "退出电脑")
	f.chat(t, "con-denied-workspace", "连接 1 codex other")
	if chatState(t, f).ChatModes[key] != nil {
		t.Fatal("explicit workspace bypassed sender grant")
	}
}

func TestWebotEnvironmentPersistsAcrossRestartAndCanExitAfterGrantLoss(t *testing.T) {
	f := setup(t)
	f.connect(t)
	f.chat(t, "list-restart", "查看我的电脑")
	f.chat(t, "con-restart", "连接 1")
	oldSession := chatState(t, f).ChatModes[selectionKey(f.bot.ID, "wx-alice")].SessionID
	var err error
	f.s, err = New(f.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !f.s.ChatRoute(f.bot.ID, "wx-alice", "next message") {
		t.Fatal("restart lost conversation route")
	}
	if err = f.s.change(func(st *State) error {
		for id := range st.Grants {
			delete(st.Grants, id)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !f.s.ChatRoute(f.bot.ID, "wx-alice", "do not fall back") {
		t.Fatal("lost grant fell through to normal AI")
	}
	f.chat(t, "message-without-grant", "do not execute")
	if len(f.tasks(t)) != 0 {
		t.Fatal("lost grant still submitted task")
	}
	if chatState(t, f).ChatModes[selectionKey(f.bot.ID, "wx-alice")].SessionID != oldSession {
		t.Fatal("lost grant silently replaced environment")
	}
	f.chat(t, "exit-without-grant", "退出电脑")
	if f.s.ChatRoute(f.bot.ID, "wx-alice", "released") {
		t.Fatal("sender cannot exit after grant removal")
	}
}

func TestWebotMenuExpiryAndUnauthenticatedSender(t *testing.T) {
	f := setup(t)
	f.connect(t)
	base := f.s.now()
	f.chat(t, "expiring-menu", "查看我的电脑")
	f.s.now = func() time.Time { return base.Add((chatMenuLifetime + 1) * time.Second) }
	f.chat(t, "expired-con", "连接 1")
	if chatState(t, f).ChatModes[selectionKey(f.bot.ID, "wx-alice")] != nil {
		t.Fatal("expired menu was accepted")
	}
	before := len(chatState(t, f).Notifications)
	chatModeEvent(t, f, "stranger", "stranger-list", "查看我的电脑")
	if len(chatState(t, f).Notifications) != before {
		t.Fatal("unauthenticated sender received private device list")
	}
	f.s.now = time.Now
	chatModeEvent(t, f, "wx-alice", "natural-list-contract", "查看我的电脑")
	if len(f.tasks(t)) != 0 {
		t.Fatal("list devices became a model task")
	}
}

func TestWebotOwnerDefaultsPermitOwnChatWithoutManualSenderGrant(t *testing.T) {
	f := setup(t)
	f.connect(t)
	bot, err := f.db.GetBot(f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.db.UpdateBotCredentials(bot.ID, bot.ProviderID, json.RawMessage(`{"ilink_user_id":"wx-owner"}`)); err != nil {
		t.Fatal(err)
	}
	chatModeEvent(t, f, "wx-owner", "owner-menu", "查看我的电脑")
	chatModeEvent(t, f, "wx-owner", "owner-con", "连接 1")
	st := chatState(t, f)
	if st.ChatModes[selectionKey(f.bot.ID, "wx-owner")] == nil {
		t.Fatal("bound account owner required manual sender grant")
	}
	last := ""
	for _, n := range st.Notifications {
		if strings.Contains(n.Text, "已连接到") && n.SenderID == "wx-owner" {
			last = n.Text
		}
	}
	if last == "" {
		t.Fatal("owner was not told environment entered")
	}
	// Verify 1-step direct task auto-connects when starting fresh on a single online device.
	chatModeEvent(t, f, "wx-owner", "owner-exit", "退出电脑")
	chatModeEvent(t, f, "wx-owner", "owner-direct-task", "帮我检查项目里的启动报错")
	tasks := f.tasks(t)
	if len(tasks) != 1 || tasks[0].Prompt != "帮我检查项目里的启动报错" {
		t.Fatalf("1-step natural direct task did not auto-connect and run: %#v", tasks)
	}
}
