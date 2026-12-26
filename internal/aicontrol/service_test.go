package aicontrol

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type fixture struct {
	s                    *Service
	db                   *sqlite.DB
	owner                string
	bot                  *store.Bot
	device, token, epoch string
	seq                  int64
	frames               []Envelope
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, e := sqlite.Open(filepath.Join(t.TempDir(), "ai.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	u, e := db.CreateUser("alice", "Alice")
	if e != nil {
		t.Fatal(e)
	}
	b, e := db.CreateBot(u.ID, "test", "mock", "", json.RawMessage(`{}`))
	if e != nil {
		t.Fatal(e)
	}
	if e = db.UpdateBotAIControlEnabled(b.ID, true); e != nil {
		t.Fatal(e)
	}
	b, e = db.GetBot(b.ID)
	if e != nil {
		t.Fatal(e)
	}
	svc, e := New(db, nil)
	if e != nil {
		t.Fatal(e)
	}
	return &fixture{s: svc, db: db, owner: u.ID, bot: b}
}

func (f *fixture) pair(t *testing.T, name string) (string, string) {
	t.Helper()
	p, code, e := f.s.CreatePairing(f.owner, f.bot.ID)
	if e != nil {
		t.Fatal(e)
	}
	pid, claim, _, e := f.s.Claim(code, name, strings.Repeat("a", 32))
	if e != nil {
		t.Fatal(e)
	}
	if e = f.s.ApprovePairing(f.owner, p.ID); e != nil {
		t.Fatal(e)
	}
	d, token, pending, e := f.s.Complete(pid, claim)
	if e != nil || pending {
		t.Fatalf("complete: %v %v", pending, e)
	}
	return d, token
}

func (f *fixture) connect(t *testing.T) {
	t.Helper()
	f.device, f.token = f.pair(t, "Mac")
	welcome, e := f.s.Attach(f.device, func(e Envelope) bool { f.frames = append(f.frames, e); return true }, func() {})
	if e != nil {
		t.Fatal(e)
	}
	f.epoch = welcome.Epoch
	f.event(t, "device.hello", "", map[string]any{"capabilities": map[string]Capability{"codex": {Available: true, SupportsApproval: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "workspace-write"}}})
	_, e = f.s.PutGrant(f.owner, Grant{BotID: f.bot.ID, SenderID: "wx-alice", DeviceID: f.device, Workspace: "repo", Policy: "workspace-write"})
	if e != nil {
		t.Fatal(e)
	}
}

func (f *fixture) event(t *testing.T, kind, task string, data any) {
	t.Helper()
	f.seq++
	e := frame(kind, id("event_"), data)
	e.Seq = f.seq
	e.DeviceID = f.device
	e.Epoch = f.epoch
	e.TaskID = task
	if err := f.s.Receive(f.device, f.epoch, e); err != nil {
		t.Fatalf("receive %s: %v", kind, err)
	}
}

func (f *fixture) chat(t *testing.T, source, text string) {
	t.Helper()
	b, err := f.db.GetBot(f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.HandleMessage(b, "wx-alice", "text", text, source, 0); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) tasks(t *testing.T) []Task {
	t.Helper()
	v, e := f.s.Tasks(f.owner, f.bot.ID)
	if e != nil {
		t.Fatal(e)
	}
	return v
}

func (f *fixture) startTask(t *testing.T) string {
	f.chat(t, id("m_"), "使用 Mac codex repo")
	f.chat(t, id("m_"), "inspect")
	f.s.flush(f.device)
	ts := f.tasks(t)
	if len(ts) != 1 || ts[0].Status != "dispatched" {
		t.Fatalf("tasks %#v", ts)
	}
	f.event(t, "task.accepted", ts[0].ID, map[string]any{})
	return ts[0].ID
}

func TestPairingOwnerExpiryConsumptionAndNoPlainSecrets(t *testing.T) {
	f := setup(t)
	p, code, e := f.s.CreatePairing(f.owner, f.bot.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = f.s.CreatePairing("other", f.bot.ID); !errors.Is(e, ErrDenied) {
		t.Fatalf("cross owner %v", e)
	}
	pid, claim, _, e := f.s.Claim(code, "Mac", strings.Repeat("b", 32))
	if e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = f.s.Claim(code, "evil", strings.Repeat("c", 32)); e == nil {
		t.Fatal("code reused")
	}
	if _, token, pending, e := f.s.Complete(pid, claim); e != nil || !pending || token != "" {
		t.Fatal("approval not required")
	}
	if e = f.s.ApprovePairing("other", p.ID); !errors.Is(e, ErrDenied) {
		t.Fatal("cross owner approval")
	}
	if e = f.s.ApprovePairing(f.owner, p.ID); e != nil {
		t.Fatal(e)
	}
	d, token, _, e := f.s.Complete(pid, claim)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = f.s.Complete(pid, claim); e == nil {
		t.Fatal("credential issued twice")
	}
	if got, e := f.s.Authenticate(token); e != nil || got.ID != d {
		t.Fatal(e)
	}
	_, b, e := f.db.LoadAIControlState()
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{code, claim, token} {
		if strings.Contains(string(b), secret) {
			t.Fatal("plaintext secret persisted")
		}
	}
	if e = f.s.Revoke(f.owner, d); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.Authenticate(token); e == nil {
		t.Fatal("revoked token accepted")
	}
}

func TestPairingExpiry(t *testing.T) {
	f := setup(t)
	now := time.Now()
	f.s.now = func() time.Time { return now }
	_, code, e := f.s.CreatePairing(f.owner, f.bot.ID)
	if e != nil {
		t.Fatal(e)
	}
	now = now.Add(301 * time.Second)
	if _, _, _, e = f.s.Claim(code, "Mac", strings.Repeat("a", 32)); !errors.Is(e, ErrExpired) {
		t.Fatal(e)
	}
}

func TestRoutingGrantSourceDedupAndQueuedCancellation(t *testing.T) {
	f := setup(t)
	f.connect(t)
	f.chat(t, "select", "使用 Mac codex repo")
	f.chat(t, "source", "inspect")
	f.chat(t, "source", "inspect")
	ts := f.tasks(t)
	if len(ts) != 1 {
		t.Fatalf("got %d tasks", len(ts))
	}
	if e := f.s.Cancel("other", ts[0].ID); !errors.Is(e, ErrDenied) {
		t.Fatal("cross user task access")
	}
	if e := f.s.Cancel(f.owner, ts[0].ID); e != nil {
		t.Fatal(e)
	}
	if got := f.tasks(t)[0].Status; got != "canceled" {
		t.Fatal(got)
	}
	if e := f.s.DeleteTask(f.owner, ts[0].ID); e != nil {
		t.Fatal(e)
	}
	f.chat(t, "source", "inspect")
	if len(f.tasks(t)) != 0 {
		t.Fatal("delete removed source tombstone")
	}
	if e := f.s.HandleMessage(f.bot, "", "text", "run", "no-sender", 0); e != nil {
		t.Fatal(e)
	}
	if e := f.s.HandleMessage(f.bot, "wx-alice", "text", "run", "", 0); e != nil {
		t.Fatal(e)
	}
	if len(f.tasks(t)) != 0 {
		t.Fatal("invalid path executed")
	}
}

func TestConcurrentSameSourceCreatesOneTask(t *testing.T) {
	f := setup(t)
	f.connect(t)
	f.chat(t, "select", "使用 Mac codex repo")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f.s.HandleMessage(f.bot, "wx-alice", "text", "inspect", "one-source", 0); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(f.tasks(t)) != 1 {
		t.Fatal("duplicate execution")
	}
}

func TestCompletionApprovalCancelAndNotificationAreSeparate(t *testing.T) {
	f := setup(t)
	f.connect(t)
	tid := f.startTask(t)
	f.event(t, "task.started", tid, map[string]any{"provider_session_id": "thread-one"})
	f.event(t, "approval.requested", tid, map[string]any{"approval_id": "A1", "summary": "edit one file"})
	if e := f.s.Resolve("other", "A1", true); !errors.Is(e, ErrDenied) {
		t.Fatal("cross user approval")
	}
	if e := f.s.Resolve(f.owner, "A1", false); e != nil {
		t.Fatal(e)
	}
	if e := f.s.Resolve(f.owner, "A1", true); e == nil {
		t.Fatal("approval replay")
	}
	if e := f.s.Cancel(f.owner, tid); e != nil {
		t.Fatal(e)
	}
	if got := f.tasks(t)[0].Status; got != "cancel_requested" {
		t.Fatal(got)
	}
	f.event(t, "task.canceled", tid, map[string]any{})
	if got := f.tasks(t)[0].Status; got != "canceled" {
		t.Fatal(got)
	}
	f.s.notify = func(context.Context, Notification) (string, string, error) { return "failed", "sj_one", nil }
	if e := f.s.Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	task := f.tasks(t)[0]
	if task.Status != "canceled" || task.NotificationStatus != "failed" {
		t.Fatalf("notification changed execution: %#v", task)
	}
}

func TestReconnectEpochFenceAndExactSession(t *testing.T) {
	f := setup(t)
	f.connect(t)
	tid := f.startTask(t)
	f.event(t, "task.started", tid, map[string]any{"provider_session_id": "thread-one"})
	old := f.epoch
	welcome, e := f.s.Attach(f.device, func(Envelope) bool { return true }, func() {})
	if e != nil {
		t.Fatal(e)
	}
	hb := frame("heartbeat", "", nil)
	hb.DeviceID = f.device
	hb.Epoch = old
	if e = f.s.Receive(f.device, old, hb); !errors.Is(e, ErrDenied) {
		t.Fatal("old epoch accepted")
	}
	f.epoch = welcome.Epoch
	f.event(t, "device.hello", "", map[string]any{"capabilities": map[string]Capability{"codex": {Available: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "workspace-write"}}})
	f.event(t, "task.completed", tid, map[string]any{"provider_session_id": "thread-one", "output": "done"})
	f.chat(t, "new", "新会话")
	var newID string
	_ = f.s.read(func(st *State) error { newID = st.Selections[selectionKey(f.bot.ID, "wx-alice")]; return nil })
	f.chat(t, "reselect", "使用 Mac codex repo")
	_ = f.s.read(func(st *State) error {
		if st.Selections[selectionKey(f.bot.ID, "wx-alice")] != newID {
			t.Fatal("reselected old thread randomly")
		}
		return nil
	})
	f.chat(t, "read", "只读 inspect")
	ts := f.tasks(t)
	for _, v := range ts {
		if v.ID != tid && v.Policy != "read-only" {
			t.Fatal("read-only prefix not enforced")
		}
	}
}

type failingRepo struct {
	store.AIControlStore
	fail bool
}

func (r *failingRepo) SaveAIControlState(v int64, b json.RawMessage) (bool, error) {
	if r.fail {
		return false, errors.New("test write failed")
	}
	return r.AIControlStore.SaveAIControlState(v, b)
}

func TestDispatchNeverEscapesFailedCommit(t *testing.T) {
	f := setup(t)
	f.connect(t)
	f.chat(t, "select", "使用 Mac codex repo")
	f.chat(t, "task", "inspect")
	repo := &failingRepo{AIControlStore: f.s.repo, fail: true}
	f.s.repo = repo
	f.frames = nil
	f.s.flush(f.device)
	if len(f.frames) != 0 {
		t.Fatal("dispatched before durable commit")
	}
	repo.fail = false
	if got := f.tasks(t)[0].Status; got != "queued" {
		t.Fatal(got)
	}
}

func TestGrantRevocationDoesNotBlockTerminalOutbox(t *testing.T) {
	f := setup(t)
	f.connect(t)
	tid := f.startTask(t)
	grants, e := f.s.Grants(f.owner, f.bot.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.s.DeleteGrant(f.owner, grants[0].ID); e != nil {
		t.Fatal(e)
	}
	f.event(t, "output.delta", tid, map[string]any{"text": "last buffered output"})
	f.event(t, "task.canceled", tid, map[string]any{})
	if f.tasks(t)[0].Status != "canceled" {
		t.Fatal("revocation jammed outbox")
	}
}

func TestOldCommittedSequenceSafeReplayAndFingerprints(t *testing.T) {
	f := setup(t)
	f.connect(t)
	for i := 0; i < 80; i++ {
		f.event(t, "device.hello", "", map[string]any{"capabilities": map[string]Capability{"codex": {Available: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "workspace-write"}}})
	}
	old := frame("device.hello", "unretained", map[string]any{})
	old.DeviceID = f.device
	old.Epoch = f.epoch
	old.Seq = 1
	if e := f.s.Receive(f.device, f.epoch, old); e != nil {
		t.Fatal("old committed seq blocks ordered replay", e)
	}
	_ = f.s.read(func(st *State) error {
		if len(st.Events) > 64 {
			t.Fatal("unbounded event receipts")
		}
		return nil
	})
}

func TestAdmissionReservesCapacityForActiveCompletion(t *testing.T) {
	f := setup(t)
	f.connect(t)
	tid := f.startTask(t)
	if e := f.s.change(func(st *State) error {
		for i := 0; i < 240; i++ {
			st.Tasks[id("old_")] = &Task{ID: id("old_"), Status: "succeeded", Output: strings.Repeat("x", MaxOutput), UpdatedAt: f.s.now().Unix()}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	f.chat(t, "full", "inspect another")
	_ = f.s.read(func(st *State) error {
		if len(st.Tasks) != 241 {
			t.Fatal("capacity admission created extra task")
		}
		return nil
	})
	f.event(t, "output.delta", tid, map[string]any{"text": strings.Repeat("\x00", MaxOutput)})
	f.event(t, "task.completed", tid, map[string]any{"output": strings.Repeat("\x00", MaxOutput)})
	task, _, e := f.s.Task(f.owner, tid)
	if e != nil || task.Status != "succeeded" {
		t.Fatalf("active task could not finish: %v %s", e, task.Status)
	}
}

func TestRestartPreservesIntentAndDoesNotRerunRunningTask(t *testing.T) {
	f := setup(t)
	f.connect(t)
	tid := f.startTask(t)
	f.event(t, "task.started", tid, map[string]any{"provider_session_id": "exact-thread"})
	next, e := New(f.db, nil)
	if e != nil {
		t.Fatal(e)
	}
	devs, e := next.Devices(f.owner, f.bot.ID)
	if e != nil || len(devs) != 1 || devs[0].Status != "offline" {
		t.Fatalf("restart presence %v %#v", e, devs)
	}
	task, _, e := next.Task(f.owner, tid)
	if e != nil || task.Status != "running" {
		t.Fatalf("lost intent %v %#v", e, task)
	}
	frames := []Envelope{}
	welcome, e := next.Attach(f.device, func(e Envelope) bool { frames = append(frames, e); return true }, func() {})
	if e != nil {
		t.Fatal(e)
	}
	hello := frame("device.hello", "restart-hello", map[string]any{"capabilities": map[string]Capability{"codex": {Available: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "workspace-write"}}})
	hello.DeviceID = f.device
	hello.Epoch = welcome.Epoch
	hello.Seq = f.seq + 1
	if e = next.Receive(f.device, welcome.Epoch, hello); e != nil {
		t.Fatal(e)
	}
	next.Sync(f.device)
	for _, frame := range frames {
		if frame.Type == "task.submit" {
			t.Fatal("running task submitted again after restart")
		}
	}
}

func TestSubmitPayloadFrozenAcrossThreadUpdates(t *testing.T) {
	f := setup(t)
	f.connect(t)
	f.chat(t, "select", "使用 Mac codex repo")
	f.chat(t, "task", "inspect")
	f.s.flush(f.device)
	var first Envelope
	for _, v := range f.frames {
		if v.Type == "task.submit" {
			first = v
		}
	}
	if first.TaskID == "" {
		t.Fatal("no submit")
	}
	if e := f.s.change(func(st *State) error {
		st.Sessions[st.Tasks[first.TaskID].SessionID].ProviderID = "thread-changed-after-dispatch"
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	f.frames = nil
	f.s.flush(f.device)
	for _, v := range f.frames {
		if v.Type == "task.submit" && string(v.Data) != string(first.Data) {
			t.Fatal("stable event id reused with changed submit payload")
		}
	}
}
