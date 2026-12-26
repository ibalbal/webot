package sqlite_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

const ruleNow int64 = 1800000000

func ruleFixture(t *testing.T) (*sqlite.DB, *store.Rule) {
	t.Helper()
	db := openTestDB(t)
	db.SetClock(&fakeClock{time.Unix(ruleNow, 0)})
	u, err := db.CreateUser("rule-owner", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "test", "ilink", "primary", json.RawMessage(`{"ilink_user_id":"owner"}`))
	if err != nil {
		t.Fatal(err)
	}
	r := &store.Rule{
		ID: "orders", BotID: b.ID, UserID: u.ID, Enabled: true, Secret: "private-key",
		RuleConfig: store.RuleConfig{Name: "Orders", Match: "prefix", Priority: 5, Keyword: "order",
			URL: "https://example.com/endpoint", Then: store.RuleAction{Target: "reply", Template: "hello"}},
	}
	if err = db.CreateRule(r); err != nil {
		t.Fatal(err)
	}
	return db, r
}

func ruleInput(r *store.Rule, n int64) *store.RuleRun {
	return &store.RuleRun{ID: fmt.Sprintf("run-%d", n), RuleID: r.ID, Revision: r.Revision, BotID: r.BotID, UserID: r.UserID, MessageID: n,
		Sender: "private-sender", Text: "private-text", Binding: "owner", CreatedAt: ruleNow}
}

func TestRuleOwnershipOrderAndRevision(t *testing.T) {
	db, r := ruleFixture(t)
	other, err := db.CreateUser("other", "Other")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(other.ID, "other", "ilink", "other", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{{other.ID, r.BotID}, {other.ID, b.ID}, {r.UserID, b.ID}} {
		uid, bid := tc[0], tc[1]
		if rules, err := db.ListRules(uid, bid); err != nil || len(rules) != 0 {
			t.Fatal("another account listed rules")
		}
		if _, err := db.GetRule(uid, bid, r.ID); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("another account read rule secret")
		}
		if _, err := db.ListRuleRuns(uid, bid, r.ID); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("another account read rule history")
		}
		if err := db.DeleteRule(uid, bid, r.ID); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("another account deleted rule")
		}
		patch := *r
		patch.UserID, patch.BotID = uid, bid
		if err := db.UpdateRule(&patch); !errors.Is(err, store.ErrRuleConflict) {
			t.Fatal("another account edited rule")
		}
		if err := db.EnqueueRuleRun(ruleInput(&patch, 1)); !errors.Is(err, store.ErrRuleConflict) {
			t.Fatal("another account queued rule")
		}
	}
	for _, cfg := range []struct {
		id       string
		priority int
		created  int64
	}{{"later", 0, ruleNow + 1}, {"b", 0, ruleNow}, {"a", 0, ruleNow}} {
		insert := *r
		insert.ID, insert.Priority, insert.CreatedAt = cfg.id, cfg.priority, cfg.created
		if err := db.CreateRule(&insert); err != nil {
			t.Fatal(err)
		}
	}
	list, err := db.ListRules(r.UserID, r.BotID)
	if err != nil || len(list) != 4 {
		t.Fatalf("list: %v, %d", err, len(list))
	}
	for i, id := range []string{"a", "b", "later", "orders"} {
		if list[i].ID != id || !list[i].HasSecret || list[i].Secret != "" {
			t.Fatalf("unexpected rule order or visible secret at %d", i)
		}
	}
	saved, err := db.GetRule(r.UserID, r.BotID, r.ID)
	if err != nil || saved.Secret != r.Secret || saved.Revision != 1 || saved.RuleConfig != r.RuleConfig {
		t.Fatalf("load private config: %v", err)
	}
	j, _ := json.Marshal(saved)
	if strings.Contains(string(j), r.Secret) {
		t.Fatal("secret in JSON")
	}
	saved.Enabled = false
	if err := db.UpdateRule(saved); err != nil || saved.Revision != 2 {
		t.Fatalf("update: %v", err)
	}
	if err := db.UpdateRule(r); !errors.Is(err, store.ErrRuleConflict) {
		t.Fatal("lost update")
	}
	for _, rule := range []*store.Rule{r, saved} {
		if err := db.EnqueueRuleRun(ruleInput(rule, 1)); !errors.Is(err, store.ErrRuleConflict) {
			t.Fatal("stale or paused rule ran")
		}
	}
}

func TestRuleCaptureDedupAndRecovery(t *testing.T) {
	db, r := ruleFixture(t)
	for v, raw := range []string{
		"broken", `{"chat_modes":{"x":{}}}`, `{"chat_modes":{"x":"broken"}}`,
		`{"chat_modes":{"x":{"sender_id":"private-sender","bot_id":"` + r.BotID + `"}}}`, `{}`,
	} {
		if ok, err := db.SaveAIControlState(int64(v), json.RawMessage(raw)); err != nil || !ok {
			t.Fatalf("control state %d: %v", v, err)
		}
		err := db.EnqueueRuleRun(ruleInput(r, 1))
		if raw == `{}` {
			if err != nil {
				t.Fatal(err)
			}
		} else if !errors.Is(err, store.ErrRuleConflict) {
			t.Fatalf("private control message enqueued: %d, %v", v, err)
		}
	}
	next := *r
	next.ID = "other-rule"
	if err := db.CreateRule(&next); err != nil {
		t.Fatal(err)
	}
	dup := ruleInput(&next, 1)
	dup.ID = "other-id"
	if err := db.EnqueueRuleRun(dup); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 8)
	for range 8 {
		go func() {
			run, err := db.ClaimRuleRun(ruleNow)
			if err == nil && (run.ID != "run-1" || run.Status != "running" || run.Text != "private-text" || run.Sender != "private-sender" || run.Binding != "owner") {
				err = errors.New("wrong claim")
			}
			results <- err
		}()
	}
	claims := 0
	for range 8 {
		if err := <-results; err == nil {
			claims++
		} else if !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(err)
		}
	}
	if claims != 1 {
		t.Fatalf("got %d claims", claims)
	}
	// Simulate a worker lost after making the remote request.
	if err := db.CleanupRuleRuns(ruleNow + 120); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimRuleRun(ruleNow + 121); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("interrupted call replayed")
	}
	history, err := db.ListRuleRuns(r.UserID, r.BotID, r.ID)
	if err != nil || len(history) != 1 || history[0].Status != "unknown" {
		t.Fatalf("history: %v %v", history, err)
	}
	if err := db.DeleteRule(r.UserID, r.BotID, r.ID); err != nil {
		t.Fatal(err)
	}
	if seen, err := db.HasRuleRun(r.BotID, 1); err != nil || !seen {
		t.Fatal("deletion dropped dedup receipt")
	}
	if err := db.CleanupRuleRuns(ruleNow + 8*86400); err != nil {
		t.Fatal(err)
	}
	if seen, err := db.HasRuleRun(r.BotID, 1); err != nil || seen {
		t.Fatal("expired receipt retained")
	}
}

func readyRun(t *testing.T, db *sqlite.DB, r *store.Rule) *store.RuleRun {
	t.Helper()
	if err := db.EnqueueRuleRun(ruleInput(r, 1)); err != nil {
		t.Fatal(err)
	}
	run, err := db.ClaimRuleRun(ruleNow)
	if err != nil {
		t.Fatal(err)
	}
	run.Status, run.Branch, run.Target, run.HTTPStatus = "ready", "then", "reply", 201
	if err = db.FinishRuleRun(run); err != nil {
		t.Fatal(err)
	}
	return run
}

func ruleJob(run *store.RuleRun) *store.SendJob {
	return &store.SendJob{ID: "job-1", InstallationID: store.RuleScopePrefix + run.ID, BotID: run.BotID, KeyHash: "key", Fingerprint: "fingerprint",
		Payload: json.RawMessage(`{"type":"text","content":"message","to":"private-sender"}`), CreatedAt: ruleNow + 1, AvailableAt: ruleNow + 1, ExpiresAt: ruleNow + 86400}
}

func TestRuleJobAtomicReservationAndAuthorization(t *testing.T) {
	for _, op := range []string{"complete", "edit", "pause", "delete", "change owner", "expire", "disable user", "block recipient", "remove account", "edit while sending"} {
		t.Run(op, func(t *testing.T) {
			db, r := ruleFixture(t)
			run := readyRun(t, db, r)
			job := ruleJob(run)
			if _, created, err := db.ReserveSendJob(job); err != nil || !created {
				t.Fatalf("reserve: %v", err)
			}
			j, err := db.GetSendJob(job.ID)
			if err != nil || j.ExpiresAt != ruleNow+900 {
				t.Fatalf("deadline: %v", err)
			}
			extra := ruleJob(run)
			extra.ID, extra.KeyHash = "extra", "other-key"
			if _, _, err := db.ReserveSendJob(extra); err == nil {
				t.Fatal("duplicate job accepted")
			}
			if ok, err := db.ClaimSendJob(job.ID, "worker", ruleNow+2, ruleNow+1000); err != nil || !ok {
				t.Fatalf("claim send: %v", err)
			}
			now := ruleNow + 3
			switch op {
			case "edit", "pause":
				r.Enabled = op != "pause"
				r.Name = "Changed"
				err = db.UpdateRule(r)
			case "delete":
				err = db.DeleteRule(r.UserID, r.BotID, r.ID)
			case "change owner":
				err = db.UpdateBotCredentials(r.BotID, "new-device", json.RawMessage(`{"ilink_user_id":"new-owner"}`))
			case "block recipient":
				visitor, e := db.UpsertCustomer(r.BotID, "private-sender")
				if e != nil {
					t.Fatal(e)
				}
				block := true
				err = db.UpdateCustomer(visitor.ID, store.CustomerPatch{Blocked: &block})
			case "remove account":
				err = db.DeleteUser(r.UserID)
			case "disable user":
				err = db.UpdateUserStatus(r.UserID, store.StatusDisabled)
			case "expire":
				now = ruleNow + 900
			}
			if err != nil {
				t.Fatal(err)
			}
			ok, err := db.MarkSendJobSending(job.ID, "worker", now)
			allowed := op == "complete" || op == "edit while sending"
			if err != nil || ok != allowed {
				t.Fatalf("mark sending returned %v: %v", ok, err)
			}
			wantRun, wantJob := "failed", "failed"
			if op == "edit" || op == "pause" {
				wantRun = "cancelled"
			}
			if allowed {
				if op == "edit while sending" {
					r.Enabled = false
					if err := db.UpdateRule(r); err != nil {
						t.Fatal(err)
					}
				}
				ok, err = db.FinishSendJob(job.ID, "worker", "accepted", 200, json.RawMessage(`{"sensitive":"hidden"}`), now, now)
				if err != nil || !ok {
					t.Fatalf("complete: %v", err)
				}
				wantRun, wantJob = "accepted", "accepted"
			}
			j, err = db.GetSendJob(job.ID)
			if err != nil || j.Status != wantJob || string(j.Payload) != "{}" {
				t.Fatalf("job state: %v %v", j, err)
			}
			if op == "remove account" {
				if exists, e := db.HasRuleRun(r.BotID, run.MessageID); e != nil || exists {
					t.Fatal("account receipt retained")
				}
				return
			}
			var private string
			if err = db.QueryRow("SELECT sender||content||binding FROM automation_rule_runs WHERE id=?", run.ID).Scan(&private); err != nil || private != "" {
				t.Fatal("retained transient input")
			}
			if op == "delete" {
				return
			}
			history, err := db.ListRuleRuns(r.UserID, r.BotID, r.ID)
			if err != nil || len(history) != 1 {
				t.Fatalf("list history: %v", err)
			}
			h := history[0]
			if h.Status != wantRun || h.HTTPStatus != 201 || h.Branch != "then" || h.Target != "reply" || h.Text != "" || h.Sender != "" || h.Binding != "" || h.JobID != job.ID {
				t.Fatalf("history: %+v", h)
			}
		})
	}
}

func TestRulePendingSurvivesRestart(t *testing.T) {
	db, r := ruleFixture(t)
	var index int
	var dbName, dsn string
	if err := db.QueryRow("PRAGMA database_list").Scan(&index, &dbName, &dsn); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(dsn) {
		t.Fatal("fixture should use an on-disk database")
	}
	if err := db.EnqueueRuleRun(ruleInput(r, 1)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	run, err := reopened.ClaimRuleRun(ruleNow + 10)
	if err != nil || run.MessageID != 1 {
		t.Fatalf("lost pending message: %v", err)
	}
	run.Status = "skipped"
	if err = reopened.FinishRuleRun(run); err != nil {
		t.Fatal(err)
	}
}

func TestRuleInterruptionAndPendingCleanup(t *testing.T) {
	for _, op := range []string{"shutdown", "expired", "edit ready", "disable pending", "edit pending", "edit running", "failed reservation", "ready timeout"} {
		t.Run(op, func(t *testing.T) {
			db, r := ruleFixture(t)
			if err := db.EnqueueRuleRun(ruleInput(r, 1)); err != nil {
				t.Fatal(err)
			}
			want := "cancelled"
			var err error
			switch op {
			case "expired", "disable pending", "edit pending":
				if op == "disable pending" {
					err = db.UpdateUserStatus(r.UserID, store.StatusDisabled)
				}
				if op == "edit pending" {
					err = db.UpdateRule(r)
				}
				if err != nil {
					t.Fatal(err)
				}
				now := ruleNow
				if op == "expired" {
					now += 900
				}
				if _, err = db.ClaimRuleRun(now); !errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("stale claim: %v", err)
				}
				err = db.CleanupRuleRuns(now)
			default:
				run, e := db.ClaimRuleRun(ruleNow)
				if e != nil {
					t.Fatal(e)
				}
				if op == "shutdown" {
					want = "unknown"
					run.Status = want
					err = db.FinishRuleRun(run)
					break
				}
				if op == "edit running" {
					if err = db.UpdateRule(r); err != nil {
						t.Fatal(err)
					}
					run.Status = "ready"
					if err = db.FinishRuleRun(run); !errors.Is(err, store.ErrRuleConflict) {
						t.Fatal("stale response accepted")
					}
					err = nil
					break
				}
				run.Status = "ready"
				if err = db.FinishRuleRun(run); err != nil {
					t.Fatal(err)
				}
				switch op {
				case "ready timeout":
					err = db.CleanupRuleRuns(ruleNow + 120)
					want = "unknown"
				case "edit ready":
					err = db.UpdateRule(r)
				case "failed reservation":
					want = "failed"
					run.Status = want
					err = db.FinishRuleRun(run)
				}
				if _, _, e = db.ReserveSendJob(ruleJob(run)); e == nil {
					t.Fatal("reserved stale job")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			var status, private string
			if err = db.QueryRow("SELECT status,sender||content||binding FROM automation_rule_runs WHERE id='run-1'").Scan(&status, &private); err != nil || status != want || private != "" {
				t.Fatalf("unexpected result or retained private input: %q, %v", status, err)
			}
		})
	}
}
