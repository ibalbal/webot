package bot

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/aicontrol"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/sink"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestWebotEnvironmentExclusivelyRoutesRealInboundUntilExit(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u, err := db.CreateUser("chat-owner", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "Bot", "mock", "", json.RawMessage(`{"ilink_user_id":"owner-wx"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = db.UpdateBotAIControlEnabled(b.ID, true); err != nil {
		t.Fatal(err)
	}
	svc, err := aicontrol.New(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	pair, code, err := svc.CreateConnectionPairing(u.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, claim, _, err := svc.Claim(code, "Laptop", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	device, _, _, err := svc.Complete(pair.ID, claim)
	if err != nil {
		t.Fatal(err)
	}
	welcome, err := svc.Attach(device, func(aicontrol.Envelope) bool { return true }, func() {})
	if err != nil {
		t.Fatal(err)
	}
	hello := aicontrol.Envelope{V: 1, Type: "device.hello", EventID: "hello", DeviceID: device, Epoch: welcome.Epoch, Seq: 1, Data: json.RawMessage(`{"capabilities":{"codex":{"available":true,"supports_attachments":true}},"workspaces":[{"alias":"project","policy":"workspace-write"}]}`)}
	if err = svc.Receive(device, welcome.Epoch, hello); err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{}
	ai := &sink.AI{Store: db}
	m := NewManager(db, ai, nil, "")
	ai.BotManager = m
	m.SetAIControlHandler(svc)
	inst := NewInstance(b.ID, p)
	inst.setAIEnabled(true)
	inbound := func(id, text, sender, group string) {
		m.onInbound(inst, provider.InboundMessage{ExternalID: id, Sender: sender, GroupID: group, Items: []provider.MessageItem{{Type: "text", Text: text}}})
	}
	b, err = db.GetBot(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Enter computer environment naturally (normally routed via AI Router -> HandleMessage).
	if err := svc.HandleMessage(b, "owner-wx", "text", "查看我的电脑", "list", 0); err != nil {
		t.Fatal(err)
	}
	if err := svc.HandleMessage(b, "owner-wx", "text", "连接 1", "con", 0); err != nil {
		t.Fatal(err)
	}
	if !svc.ChatRoute(b.ID, "owner-wx", "plain text") {
		t.Fatal("con did not capture conversation")
	}
	inbound("task", "/model", "owner-wx", "")
	tasks, err := svc.Tasks(u.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Prompt != "/model" || tasks[0].DeviceID != device {
		t.Fatalf("plain message not submitted to selected computer: %#v", tasks)
	}
	if p.sentText != "" {
		t.Fatal("captured message also reached normal bot AI")
	}
	inbound("task", "/model", "owner-wx", "")
	tasks, _ = svc.Tasks(u.ID, b.ID)
	if len(tasks) != 1 {
		t.Fatal("source replay duplicated task")
	}
	if svc.ChatRoute(b.ID, "other-wx", "plain") {
		t.Fatal("another sender captured")
	}
	inbound("group", "连接 1", "owner-wx", "group")
	tasks, _ = svc.Tasks(u.ID, b.ID)
	if len(tasks) != 1 {
		t.Fatal("group message submitted a computer task")
	}
	inbound("exit", "退出电脑", "owner-wx", "")
	if svc.ChatRoute(b.ID, "owner-wx", "plain") {
		t.Fatal("exit left route active")
	}
	p.sentText = ""
	inbound("normal", "/model", "owner-wx", "")
	if p.sentText == "" {
		t.Fatal("exit did not restore ordinary bot AI")
	}
	// Media uses the same captured route and the exact stored source, including
	// a caption. No provider CDN URL or AES key is exposed in Agent metadata.
	if err := svc.HandleMessage(b, "owner-wx", "text", "连接 1", "con-again", 0); err != nil {
		t.Fatal(err)
	}
	media := provider.InboundMessage{ExternalID: "1234", Sender: "owner-wx", Items: []provider.MessageItem{
		{Type: "text", Text: "分析这张图"},
		{Type: "image", FileName: "photo.png", Media: &provider.Media{EncryptQueryParam: "private-eqp", AESKey: "private-aes", FileSize: 100}},
	}}
	parsed := m.parseMessage(media)
	source, err := db.SaveMessage(m.buildDBMessage(b.ID, media, parsed))
	if err != nil {
		t.Fatal(err)
	}
	parsed.sourceMessageDBID = source.ID
	if !m.tryDeliverAIControlChat(inst, media, parsed) {
		t.Fatal("image did not stay in selected environment")
	}
	tasks, err = svc.Tasks(u.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 {
		t.Fatalf("expected image task in captured chat: %#v", tasks)
	}
	var imageTask *aicontrol.Task
	for i := range tasks {
		if len(tasks[i].Attachments) > 0 {
			imageTask = &tasks[i]
		}
	}
	if imageTask == nil || imageTask.SourceMessageDBID != source.ID || imageTask.Prompt != "分析这张图" || imageTask.Attachments[0].Name != "photo.png" {
		t.Fatalf("lost caption or trusted source: %#v", imageTask)
	}
	metadata, _ := json.Marshal(imageTask.Attachments)
	if strings.Contains(string(metadata), "private-eqp") || strings.Contains(string(metadata), "private-aes") {
		t.Fatal("media secrets leaked to public attachment metadata")
	}

	// Custom InboundHandler hook intercepts messages cleanly
	intercepted := ""
	m.SetInboundHandler(func(_ context.Context, in InboundContext) bool {
		intercepted = in.Content
		return true
	})
	inbound("hook-1", "hello skill", "owner-wx", "")
	if intercepted != "hello skill" {
		t.Fatalf("expected InboundHandler to intercept message, got %q", intercepted)
	}
}
