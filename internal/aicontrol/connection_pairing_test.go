package aicontrol

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestConnectionPairingExchangesOwnerTicketWithoutSecondApproval(t *testing.T) {
	f := setup(t)
	p, code, err := f.s.CreateConnectionPairing(f.owner, f.bot.ID)
	if err != nil || !p.ConnectionToken || p.Status != "pending" {
		t.Fatalf("create connection pairing: %#v %v", p, err)
	}
	if _, _, err = f.s.CreateConnectionPairing("other-owner", f.bot.ID); !errors.Is(err, ErrDenied) {
		t.Fatalf("cross-owner ticket: %v", err)
	}
	// A process restart must preserve the owner's one-click approval policy.
	f.s, err = New(f.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	pid, claim, expires, err := f.s.Claim(code, "Laptop", strings.Repeat("a", 32))
	if err != nil || pid != p.ID || expires != p.ExpiresAt {
		t.Fatalf("claim: %q %d %v", pid, expires, err)
	}
	if _, _, _, err = f.s.Claim(code, "Other", strings.Repeat("b", 32)); !errors.Is(err, ErrExpired) {
		t.Fatalf("bootstrap code reused: %v", err)
	}
	if _, _, _, err = f.s.Complete(pid, "wrong-claim-token"); !errors.Is(err, ErrExpired) {
		t.Fatalf("incorrect claim credential: %v", err)
	}
	device, token, pending, err := f.s.Complete(pid, claim)
	if err != nil || pending || device == "" || token == "" {
		t.Fatalf("second approval unexpectedly required: %q %q %v %v", device, token, pending, err)
	}
	if _, _, _, err = f.s.Complete(pid, claim); !errors.Is(err, ErrExpired) {
		t.Fatalf("claim credential reused: %v", err)
	}
	if got, err := f.s.Authenticate(token); err != nil || got.ID != device {
		t.Fatalf("device token not usable: %#v %v", got, err)
	}
	if grants, err := f.s.Grants(f.owner, f.bot.ID); err != nil || len(grants) != 0 {
		t.Fatalf("binding silently authorized a chat operator: %#v %v", grants, err)
	}
	_, stored, err := f.db.LoadAIControlState()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{code, claim, token} {
		if strings.Contains(string(stored), secret) {
			t.Fatal("plaintext credential persisted")
		}
	}
}

func TestConnectionPairingExpiryAndDisabledInstallation(t *testing.T) {
	for _, stage := range []string{"claim", "complete"} {
		t.Run("expiry-"+stage, func(t *testing.T) {
			f := setup(t)
			now := time.Now()
			f.s.now = func() time.Time { return now }
			_, code, err := f.s.CreateConnectionPairing(f.owner, f.bot.ID)
			if err != nil {
				t.Fatal(err)
			}
			var pid, claim string
			if stage == "complete" {
				pid, claim, _, err = f.s.Claim(code, "Laptop", strings.Repeat("a", 32))
				if err != nil {
					t.Fatal(err)
				}
			}
			now = now.Add(301 * time.Second)
			if stage == "claim" {
				_, _, _, err = f.s.Claim(code, "Laptop", strings.Repeat("a", 32))
			} else {
				_, _, _, err = f.s.Complete(pid, claim)
			}
			if !errors.Is(err, ErrExpired) {
				t.Fatalf("expired ticket accepted: %v", err)
			}
		})
		t.Run("disabled-"+stage, func(t *testing.T) {
			f := setup(t)
			_, code, err := f.s.CreateConnectionPairing(f.owner, f.bot.ID)
			if err != nil {
				t.Fatal(err)
			}
			var pid, claim string
			if stage == "complete" {
				pid, claim, _, err = f.s.Claim(code, "Laptop", strings.Repeat("a", 32))
				if err != nil {
					t.Fatal(err)
				}
			}
			if err = f.db.UpdateBotAIControlEnabled(f.bot.ID, false); err != nil {
				t.Fatal(err)
			}
			if _, _, err = f.s.CreateConnectionPairing(f.owner, f.bot.ID); !errors.Is(err, ErrDenied) {
				t.Fatalf("disabled installation created ticket: %v", err)
			}
			if stage == "claim" {
				_, _, _, err = f.s.Claim(code, "Laptop", strings.Repeat("a", 32))
			} else {
				_, _, _, err = f.s.Complete(pid, claim)
			}
			if !errors.Is(err, ErrDenied) {
				t.Fatalf("disabled installation accepted ticket: %v", err)
			}
		})
	}
}

func TestLegacyPairingStillRequiresOwnerApproval(t *testing.T) {
	f := setup(t)
	p, code, err := f.s.CreatePairing(f.owner, f.bot.ID)
	if err != nil || p.ConnectionToken {
		t.Fatalf("legacy ticket changed mode: %#v %v", p, err)
	}
	pid, claim, _, err := f.s.Claim(code, "Laptop", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, token, pending, err := f.s.Complete(pid, claim); err != nil || !pending || token != "" {
		t.Fatalf("legacy approval bypassed: %v %v", pending, err)
	}
	if err = f.s.ApprovePairing("other-owner", pid); !errors.Is(err, ErrDenied) {
		t.Fatalf("cross-owner approval: %v", err)
	}
	if err = f.s.ApprovePairing(f.owner, pid); err != nil {
		t.Fatal(err)
	}
	if _, _, pending, err := f.s.Complete(pid, claim); err != nil || pending {
		t.Fatalf("approved legacy pairing could not finish: %v %v", pending, err)
	}
}
