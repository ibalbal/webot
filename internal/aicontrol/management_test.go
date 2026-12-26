package aicontrol

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestDefaultOwnerGrantFollowsVerifiedAccountAndLocalPolicy(t *testing.T) {
	f := setup(t)
	if err := f.db.UpdateBotCredentials(f.bot.ID, "", json.RawMessage(`{"ilink_user_id":"wx-owner"}`)); err != nil {
		t.Fatal(err)
	}
	f.connect(t)
	grants, err := f.s.Grants(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ownerGrant *Grant
	for i := range grants {
		if grants[i].OwnerDefault {
			ownerGrant = &grants[i]
		}
	}
	if ownerGrant == nil || ownerGrant.SenderID != "wx-owner" || ownerGrant.Workspace != "repo" || ownerGrant.Policy != "workspace-write" {
		t.Fatalf("default owner grant: %#v", grants)
	}
	if err = f.s.DeleteGrant(f.owner, ownerGrant.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("deleted ownership: %v", err)
	}
	f.event(t, "device.hello", "", map[string]any{"capabilities": map[string]Capability{"codex": {Available: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "read-only"}}})
	grants, err = f.s.Grants(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if g.OwnerDefault && (g.Policy != "read-only" || g.ID != ownerGrant.ID) {
			t.Fatalf("owner permission did not follow local policy: %#v", g)
		}
	}
	if err = f.db.UpdateBotCredentials(f.bot.ID, "", json.RawMessage(`{"ilink_user_id":"wx-new-owner"}`)); err != nil {
		t.Fatal(err)
	}
	grants, err = f.s.Grants(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if g.OwnerDefault && g.SenderID != "wx-new-owner" {
			t.Fatal("previous QR identity retained implicit access")
		}
	}
	if err = f.s.Revoke(f.owner, f.device); err != nil {
		t.Fatal(err)
	}
	grants, err = f.s.Grants(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if g.OwnerDefault {
			t.Fatal("revoked device retained default grant")
		}
	}
}

func TestOwnerGrantBackfillsExistingDeviceWithoutGuessingContact(t *testing.T) {
	f := setup(t)
	f.connect(t)
	if err := f.db.UpdateBotCredentials(f.bot.ID, "", json.RawMessage(`{"ilink_user_id":"verified-owner"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Devices("wrong-owner", f.bot.ID); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	grants, err := f.s.Grants(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range grants {
		if g.OwnerDefault {
			found = true
			if g.SenderID != "verified-owner" {
				t.Fatal("guessed owner from contact")
			}
		}
	}
	if !found {
		t.Fatal("existing device not backfilled")
	}
	if err = f.db.UpdateBotCredentials(f.bot.ID, "", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	grants, err = f.s.Grants(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if g.OwnerDefault {
			t.Fatal("guessed identity without QR binding")
		}
	}
}

func TestDeviceEditingValidatesDefaultsAndSurvivesHello(t *testing.T) {
	f := setup(t)
	f.connect(t)
	if _, err := f.s.UpdateDevice("wrong-owner", f.device, "New", "codex", "repo"); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	for _, input := range [][3]string{{"", "codex", "repo"}, {"bad\nname", "codex", "repo"}, {strings.Repeat("a", 81), "codex", "repo"}, {"New", "claude", "repo"}, {"New", "codex", "unknown"}} {
		if _, err := f.s.UpdateDevice(f.owner, f.device, input[0], input[1], input[2]); !errors.Is(err, ErrConflict) {
			t.Fatalf("invalid edit accepted: %#v %v", input, err)
		}
	}
	if _, err := f.s.UpdateDevice(f.owner, f.device, "我的电脑", "codex", "repo"); err != nil {
		t.Fatal(err)
	}
	f.event(t, "device.hello", "", map[string]any{"capabilities": map[string]Capability{"codex": {Available: true}}, "workspaces": []Workspace{{Alias: "repo", Policy: "workspace-write"}}})
	devices, err := f.s.Devices(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Name != "我的电脑" || devices[0].DefaultEngine != "codex" || devices[0].DefaultWorkspace != "repo" {
		t.Fatalf("hello overwrote edit: %#v", devices)
	}
	if _, err = f.s.UpdateDevice(f.owner, f.device, "New", "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteConnectionRecordInvalidatesTicketButKeepsDevice(t *testing.T) {
	f := setup(t)
	for _, claimed := range []bool{false, true} {
		p, code, err := f.s.CreateConnectionPairing(f.owner, f.bot.ID)
		if err != nil {
			t.Fatal(err)
		}
		var pid, claim string
		if claimed {
			pid, claim, _, err = f.s.Claim(code, "Laptop", strings.Repeat("a", 32))
			if err != nil {
				t.Fatal(err)
			}
		}
		if err = f.s.DeletePairing("wrong-owner", p.ID); !errors.Is(err, ErrDenied) {
			t.Fatal(err)
		}
		if err = f.s.DeletePairing(f.owner, p.ID); err != nil {
			t.Fatal(err)
		}
		if claimed {
			if _, _, _, err = f.s.Complete(pid, claim); !errors.Is(err, ErrExpired) {
				t.Fatalf("deleted claim remained usable: %v", err)
			}
		} else {
			if _, _, _, err = f.s.Claim(code, "Laptop", strings.Repeat("a", 32)); !errors.Is(err, ErrExpired) {
				t.Fatalf("deleted ticket remained usable: %v", err)
			}
		}
	}
	d, token := f.pair(t, "Laptop")
	ps, err := f.s.Pairings(f.owner, f.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.DeviceID == d {
			if err = f.s.DeletePairing(f.owner, p.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got, err := f.s.Authenticate(token); err != nil || got.ID != d {
		t.Fatalf("deleting history revoked device: %v", err)
	}
}
