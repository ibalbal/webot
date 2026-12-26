package aicontrol

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

func sourceAttachmentEvent(t *testing.T, f *fixture, source int64, external, sender string) {
	t.Helper()
	b, err := f.db.GetBot(f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.HandleMessage(b, sender, "image", "", external, source); err != nil {
		t.Fatal(err)
	}
}

func storeAttachmentMessage(t *testing.T, f *fixture, external int64, sender string, items []provider.MessageItem) int64 {
	t.Helper()
	body, _ := json.Marshal(items)
	result, err := f.db.SaveMessage(&store.Message{BotID: f.bot.ID, Direction: "inbound", MessageID: &external, FromUserID: sender, ItemList: body, MediaKeys: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	return result.ID
}

func TestAttachmentsUseVerifiedInboundSourceAndNeverExposeTransportSecrets(t *testing.T) {
	f := setup(t)
	f.connect(t)
	f.event(t, "device.hello", "", map[string]any{"capabilities": map[string]Capability{"codex": {Available: true, SupportsAttachments: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "workspace-write"}}})
	f.chat(t, "select-attachments", "使用 Mac codex repo")
	source := storeAttachmentMessage(t, f, 1201, "wx-alice", []provider.MessageItem{{Type: "text", Text: "caption"}, {Type: "image", FileName: "../../photo.png", Media: &provider.Media{EncryptQueryParam: "secret-eqp", AESKey: "secret-aes", URL: "https://private.example/image", FileSize: 4}}})
	sourceAttachmentEvent(t, f, source, "1201", "wx-alice")
	tasks := f.tasks(t)
	wantID := "a" + strconv.FormatInt(source, 10) + "_2"
	if len(tasks) != 1 || len(tasks[0].Attachments) != 1 || tasks[0].Attachments[0].ID != wantID || tasks[0].Attachments[0].Name != "photo.png" {
		t.Fatalf("attachment task %#v", tasks)
	}
	_, state, err := f.db.LoadAIControlState()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-eqp", "secret-aes", "private.example"} {
		if strings.Contains(string(state), secret) {
			t.Fatal("transport secret stored in AI state")
		}
	}
	f.s.flush(f.device)
	var firstSubmission []byte
	for _, frame := range f.frames {
		if frame.Type == "task.submit" {
			firstSubmission = append([]byte{}, frame.Data...)
			if strings.Contains(string(frame.Data), "source_message_db_id") || strings.Contains(string(frame.Data), "attachment_sources") || strings.Contains(string(frame.Data), "secret-") {
				t.Fatal("source material exposed in submission")
			}
		}
	}
	task, a, message, item, err := f.s.TaskAttachment(f.device, tasks[0].ID, wantID)
	if err != nil || task.ID != tasks[0].ID || a.Kind != "image" || message.ID != source || item.Media.AESKey != "secret-aes" {
		t.Fatalf("authorized download source %v", err)
	}
	if _, _, _, _, err = f.s.TaskAttachment("other-device", task.ID, wantID); !errors.Is(err, ErrDenied) {
		t.Fatalf("cross device: %v", err)
	}
	if err = f.s.RecordAttachmentDownload(f.device, task.ID, wantID, strings.Repeat("a", 64), 4); err != nil {
		t.Fatal(err)
	}
	f.s.flush(f.device)
	var replaySubmission []byte
	for _, frame := range f.frames {
		if frame.Type == "task.submit" {
			replaySubmission = frame.Data
		}
	}
	if string(firstSubmission) != string(replaySubmission) {
		t.Fatal("download metadata changed immutable submission fingerprint")
	}
	if err = f.s.RecordAttachmentDownload(f.device, task.ID, wantID, strings.Repeat("b", 64), 4); !errors.Is(err, ErrConflict) {
		t.Fatal("changed attachment bytes accepted")
	}
	if err = f.s.change(func(st *State) error {
		for id := range st.Grants {
			delete(st.Grants, id)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err = f.s.TaskAttachment(f.device, task.ID, wantID); !errors.Is(err, ErrDenied) {
		t.Fatal("revoked workspace downloaded attachment")
	}
}

func TestAttachmentsRejectMismatchedSourcesLegacyAgentAndOversize(t *testing.T) {
	f := setup(t)
	f.connect(t)
	f.chat(t, "select-legacy", "使用 Mac codex repo")
	source := storeAttachmentMessage(t, f, 1202, "wx-alice", []provider.MessageItem{{Type: "image", Media: &provider.Media{EncryptQueryParam: "x", AESKey: "y", FileSize: 4}}})
	sourceAttachmentEvent(t, f, source, "1202", "wx-alice")
	if len(f.tasks(t)) != 0 {
		t.Fatal("legacy agent got unreadable attachment task")
	}
	f.event(t, "device.hello", "", map[string]any{"capabilities": map[string]Capability{"codex": {Available: true, SupportsAttachments: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "workspace-write"}}})
	sourceAttachmentEvent(t, f, source, "different-external-id", "wx-alice")
	if len(f.tasks(t)) != 0 {
		t.Fatal("source external ID mismatch accepted")
	}
	other := storeAttachmentMessage(t, f, 1203, "someone-else", []provider.MessageItem{{Type: "image", Media: &provider.Media{EncryptQueryParam: "x", AESKey: "y", FileSize: 4}}})
	sourceAttachmentEvent(t, f, other, "1203", "wx-alice")
	if len(f.tasks(t)) != 0 {
		t.Fatal("another sender's attachment accepted")
	}
	large := storeAttachmentMessage(t, f, 1204, "wx-alice", []provider.MessageItem{{Type: "file", Media: &provider.Media{FileSize: MaxAttachmentBytes + 1}}})
	sourceAttachmentEvent(t, f, large, "1204", "wx-alice")
	if len(f.tasks(t)) != 0 {
		t.Fatal("oversize inbound attachment accepted")
	}
}

func TestArtifactsTaskBindingIdempotentNotificationAndTerminalRetry(t *testing.T) {
	f := setup(t)
	f.connect(t)
	task := f.startTask(t)
	a := Artifact{ID: strings.Repeat("a", 64), SHA256: strings.Repeat("a", 64), Name: "result.txt", Kind: "file", MIMEType: "text/plain; charset=utf-8", Size: 4}
	got, err := f.s.AddArtifact(f.device, task, a)
	if err != nil || got.Status != "pending" {
		t.Fatalf("add %#v %v", got, err)
	}
	before := len(chatState(t, f).Notifications)
	if _, err = f.s.AddArtifact("other", task, a); !errors.Is(err, ErrDenied) {
		t.Fatal("cross-device artifact upload")
	}
	if _, err = f.s.AddArtifact(f.device, task, a); err != nil || len(chatState(t, f).Notifications) != before {
		t.Fatal("artifact retry duplicated notification")
	}
	changed := a
	changed.Name = "different.txt"
	if _, err = f.s.AddArtifact(f.device, task, changed); !errors.Is(err, ErrConflict) {
		t.Fatal("same hash changed immutable name")
	}
	f.s.notify = func(context.Context, Notification) (string, string, error) { return "unknown", "fake-job", nil }
	if err = f.s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err = f.s.AddArtifact(f.device, task, a)
	if err != nil || got.Status != "unknown" || got.JobID != "fake-job" {
		t.Fatalf("unknown receipt reset %#v %v", got, err)
	}
	if len(chatState(t, f).Notifications) != before {
		t.Fatal("unknown outcome blindly requeued")
	}
	f.event(t, "task.completed", task, map[string]any{"output": "done", "provider_session_id": "synthetic"})
	if _, err = f.s.AddArtifact(f.device, task, a); err != nil {
		t.Fatalf("terminal idempotent retry %v", err)
	}
	newArtifact := a
	newArtifact.ID = strings.Repeat("b", 64)
	newArtifact.SHA256 = newArtifact.ID
	if _, err = f.s.AddArtifact(f.device, task, newArtifact); !errors.Is(err, ErrConflict) {
		t.Fatal("terminal task got new artifact")
	}
}

func TestArtifactsEnforceTaskCountAndByteCapacity(t *testing.T) {
	f := setup(t)
	f.connect(t)
	task := f.startTask(t)
	for i := 0; i < MaxTaskAttachments; i++ {
		digest := strings.Repeat(string(rune('a'+i)), 64)
		a := Artifact{ID: digest, SHA256: digest, Name: "result.txt", Kind: "file", MIMEType: "text/plain", Size: 1}
		if i >= 6 {
			digest = strings.Repeat(string(rune('0'+i)), 64)
			a.ID = digest
			a.SHA256 = digest
		}
		if _, err := f.s.AddArtifact(f.device, task, a); err != nil {
			t.Fatal(err)
		}
	}
	digest := strings.Repeat("9", 64)
	if _, err := f.s.AddArtifact(f.device, task, Artifact{ID: digest, SHA256: digest, Name: "extra.txt", Kind: "file", MIMEType: "text/plain", Size: 1}); !errors.Is(err, ErrCapacity) {
		t.Fatalf("artifact count cap %v", err)
	}
	if err := f.s.change(func(st *State) error { st.Tasks[task].Artifacts = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"a", "b"} {
		digest = strings.Repeat(c, 64)
		if _, err := f.s.AddArtifact(f.device, task, Artifact{ID: digest, SHA256: digest, Name: c + ".bin", Kind: "file", MIMEType: "application/octet-stream", Size: MaxAttachmentBytes}); err != nil {
			t.Fatal(err)
		}
	}
	digest = strings.Repeat("c", 64)
	if _, err := f.s.AddArtifact(f.device, task, Artifact{ID: digest, SHA256: digest, Name: "overflow.bin", Kind: "file", MIMEType: "application/octet-stream", Size: 1}); !errors.Is(err, ErrCapacity) {
		t.Fatalf("artifact byte cap %v", err)
	}
}
