package aicontrol

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestDeleteDeviceRevokesCredentialsHidesListAndRetainsTaskHistory(t *testing.T) {
	f := setup(t)
	if err := f.db.UpdateBotCredentials(f.bot.ID, "", json.RawMessage(`{"ilink_user_id":"wx-owner"}`)); err != nil {
		t.Fatal(err)
	}
	f.connect(t)
	f.chat(t, "delete-list", "查看我的电脑")
	f.chat(t, "delete-con", "连接 1")
	task := f.startTask(t)
	f.chat(t, "queued-before-delete", "second task")
	closed := false
	f.s.mu.Lock()
	p := f.s.peers[f.device]
	p.close = func() { closed = true }
	f.s.peers[f.device] = p
	f.s.mu.Unlock()
	before := chatState(t, f)
	if err := f.s.DeleteDevice("different-owner", f.device); !errors.Is(err, ErrDenied) {
		t.Fatal("other owner deleted computer")
	}
	if _, err := f.s.Authenticate(f.token); err != nil {
		t.Fatal("denied delete changed device")
	}
	if err := f.s.DeleteDevice(f.owner, f.device); err != nil {
		t.Fatal(err)
	}
	if !closed {
		t.Fatal("deleted device peer left connected")
	}
	if _, err := f.s.Authenticate(f.token); !errors.Is(err, ErrDenied) {
		t.Fatal("old credential authenticated")
	}
	if _, err := f.s.Attach(f.device, func(Envelope) bool { return true }, func() {}); !errors.Is(err, ErrDenied) {
		t.Fatal("deleted device reattached")
	}
	devices, err := f.s.Devices(f.owner, f.bot.ID)
	if err != nil || len(devices) != 0 {
		t.Fatalf("deleted device remained visible %#v %v", devices, err)
	}
	st := chatState(t, f)
	if st.Devices[f.device].DeletedAt == 0 || st.Devices[f.device].Status != "revoked" || st.Tasks[task].Status != "cancel_requested" {
		t.Fatal("deleted device did not retain cancellation tombstone")
	}
	if len(st.Tasks) != len(before.Tasks) || len(st.Events) != len(before.Events) {
		t.Fatal("device delete erased execution or receipt history")
	}
	for _, other := range st.Tasks {
		if other.ID != task && other.Status != "canceled" {
			t.Fatal("queued task survived device deletion")
		}
	}
	grants, err := f.s.Grants(f.owner, f.bot.ID)
	if err != nil || len(grants) != 0 {
		t.Fatal("deleted computer retained or recreated grants")
	}
	if _, err = f.s.UpdateDevice(f.owner, f.device, "renamed", "", ""); !errors.Is(err, ErrDenied) {
		t.Fatal("edited deleted computer")
	}
	if err = f.s.DeleteDevice(f.owner, f.device); err != nil {
		t.Fatalf("repeated delete not idempotent: %v", err)
	}
	if !f.s.ChatRoute(f.bot.ID, "wx-alice", "ordinary message") {
		t.Fatal("deleted environment silently fell back to another AI")
	}
	f.chat(t, "after-delete", "must not execute")
	if len(f.tasks(t)) != len(before.Tasks) {
		t.Fatal("deleted environment created new task")
	}
	f.chat(t, "exit-deleted", "退出电脑")
	if f.s.ChatRoute(f.bot.ID, "wx-alice", "normal chat") {
		t.Fatal("cannot exit deleted environment")
	}
}

func TestRevokeDeviceRetainsRecordUntilExplicitDelete(t *testing.T) {
	f := setup(t)
	f.connect(t)
	if err := f.s.Revoke(f.owner, f.device); err != nil {
		t.Fatal(err)
	}
	devices, err := f.s.Devices(f.owner, f.bot.ID)
	if err != nil || len(devices) != 1 || devices[0].Status != "revoked" || devices[0].DeletedAt != 0 {
		t.Fatal("legacy revoke unexpectedly deleted list record")
	}
	if err = f.s.DeleteDevice(f.owner, f.device); err != nil {
		t.Fatal(err)
	}
	devices, err = f.s.Devices(f.owner, f.bot.ID)
	if err != nil || len(devices) != 0 {
		t.Fatal("revoked computer could not be deleted")
	}
}

func TestDeleteDeviceReleasesLiveCapacityAndBoundsTombstones(t *testing.T) {
	f := setup(t)
	f.connect(t)
	if err := f.s.change(func(st *State) error {
		for i := 0; i < 31; i++ {
			id := fmt.Sprintf("fake-%d", i)
			st.Devices[id] = &Device{ID: id, OwnerID: f.owner, BotID: f.bot.ID, Status: "offline"}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, code, err := f.s.CreateConnectionPairing(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, claim, _, err := f.s.Claim(code, "New", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = f.s.Complete(p.ID, claim); !errors.Is(err, ErrCapacity) {
		t.Fatal("32 live computer cap did not apply")
	}
	if err = f.s.DeleteDevice(f.owner, f.device); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = f.s.Complete(p.ID, claim); err != nil {
		t.Fatalf("tombstone consumed live computer capacity %v", err)
	}
	if err = f.s.change(func(st *State) error {
		for len(st.Devices) < maxDeviceRecords {
			id := fmt.Sprintf("tomb-%d", len(st.Devices))
			st.Devices[id] = &Device{ID: id, OwnerID: f.owner, BotID: f.bot.ID, Status: "revoked", DeletedAt: f.s.now().Unix()}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.DeleteDevice(f.owner, "fake-0"); err != nil {
		t.Fatal(err)
	}
	p, code, err = f.s.CreateConnectionPairing(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, claim, _, err = f.s.Claim(code, "Another", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = f.s.Complete(p.ID, claim); !errors.Is(err, ErrCapacity) {
		t.Fatal("bounded device record capacity did not apply")
	}
}

func TestDeletedDeviceTombstoneExpiresAfterSevenDaysExceptInflightDependencies(t *testing.T) {
	f := setup(t)
	f.connect(t)
	task := f.startTask(t)
	if err := f.s.DeleteDevice(f.owner, f.device); err != nil {
		t.Fatal(err)
	}
	base := f.s.now()
	f.s.now = func() time.Time { return base.Add(8 * 24 * time.Hour) }
	if err := f.s.change(func(st *State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if chatState(t, f).Devices[f.device] == nil {
		t.Fatal("deleted record lost inflight dependency")
	}
	if err := f.s.change(func(st *State) error {
		st.Tasks[task].Status = "unknown"
		st.Tasks[task].UpdatedAt = f.s.now().Unix()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.change(func(st *State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if chatState(t, f).Devices[f.device] != nil {
		t.Fatal("expired tombstone was not cleaned")
	}
	if chatState(t, f).Tasks[task] == nil {
		t.Fatal("tombstone cleanup erased retained task history")
	}
}
