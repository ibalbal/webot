package api

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

func TestScheduleCalendar(t *testing.T) {
	parse := func(s string) time.Time {
		t.Helper()
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name, zone, frequency, date, clock, after, want string
	}{
		{"once", "Asia/Kuala_Lumpur", "once", "2027-01-02", "00:00", "2027-01-01T00:00:00Z", "2027-01-01T16:00:00Z"},
		{"skip weekend", "Asia/Shanghai", "weekdays", "", "09:30", "2027-01-01T01:30:00Z", "2027-01-04T01:30:00Z"},
		{"Sunday", "UTC", "weekly", "", "10:00", "2027-01-03T10:00:00Z", "2027-01-10T10:00:00Z"},
		{"spring gap", "America/New_York", "daily", "", "02:30", "2026-03-07T08:00:00Z", "2026-03-09T06:30:00Z"},
		{"fall fold", "America/New_York", "daily", "", "01:30", "2026-11-01T05:30:00Z", "2026-11-02T06:30:00Z"},
		{"invalid date", "UTC", "once", "2027-02-29", "12:00", "2027-01-01T00:00:00Z", ""},
		{"nonexistent time", "America/New_York", "once", "2026-03-08", "02:30", "2026-03-07T08:00:00Z", ""},
		{"past", "UTC", "once", "2027-01-01", "12:00", "2027-01-01T12:00:00Z", ""},
		{"invalid zone", "Local", "daily", "", "12:00", "2027-01-01T00:00:00Z", ""},
		{"bad clock", "UTC", "daily", "", "9:00", "2027-01-01T00:00:00Z", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at, err := nextScheduleTime(&store.Schedule{
				Timezone: tc.zone, Frequency: tc.frequency, Date: tc.date, Time: tc.clock,
			}, parse(tc.after))
			if tc.want == "" {
				if err == nil {
					t.Fatal("invalid schedule accepted")
				}
			} else if err != nil || at != parse(tc.want).Unix() {
				t.Fatalf("got %v (%v), want %s", time.Unix(at, 0).UTC(), err, tc.want)
			}
		})
	}
}

const dailyNotification = `{"name":"每日提醒","content":"整理周报","to":"alice","frequency":"daily","time":"09:30"}`

func TestScheduleCRUDAndIsolation(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	owner := sendAPIOwner(t, s, b.UserID)
	user, err := s.Store.CreateUser("other-scheduler", "Other")
	if err != nil {
		t.Fatal(err)
	}
	other := sendAPIOwner(t, s, user.ID)
	root := "/api/bots/" + b.ID + "/schedules"
	for _, body := range []string{
		dailyNotification + "{}",
		strings.Replace(dailyNotification, "daily", "weekly", 1),
		strings.Replace(dailyNotification, "daily", "monthly", 1),
		strings.Replace(dailyNotification, "alice", "bad id", 1),
		strings.Replace(dailyNotification, "整理周报", "   ", 1),
		strings.Replace(dailyNotification, "整理周报", strings.Repeat("信", 4001), 1),
		strings.Replace(dailyNotification, "09:30", "25:00", 1),
		strings.Replace(dailyNotification, "to", "user_id", 1),
	} {
		owner.request(t, "POST", root, body, "", 400)
	}
	item := owner.request(t, "POST", root, dailyNotification, "", 200)
	if item["enabled"] != true || item["timezone"] != defaultScheduleTimezone || item["next_run_at"].(float64) <= 0 || item["binding"] != nil || item["user_id"] != nil {
		t.Fatalf("bad schedule defaults or private fields leaked: %v", item)
	}
	path := root + "/" + item["id"].(string)
	for _, method := range []string{"GET", "POST"} {
		other.request(t, method, root, dailyNotification, "", 404)
	}
	for _, method := range []string{"PUT", "PATCH", "DELETE"} {
		other.request(t, method, path, dailyNotification, "", 404)
	}
	second, err := s.Store.CreateBot(b.UserID, "second", b.Provider, "", b.Credentials)
	if err != nil {
		t.Fatal(err)
	}
	owner.request(t, "DELETE", strings.Replace(path, b.ID, second.ID, 1), "", "", 404)
	paused := owner.request(t, "PATCH", path, `{"enabled":false}`, "", 200)
	if paused["next_run_at"] != float64(0) || paused["enabled"] != false {
		t.Fatal("paused schedule has a future occurrence")
	}
	replaced := owner.request(t, "PUT", path, strings.Replace(dailyNotification, "daily", "weekdays", 1), "", 200)
	if replaced["frequency"] != "weekdays" || replaced["enabled"] != false {
		t.Fatal("edit did not preserve disabled state")
	}
	owner.request(t, "PATCH", path, `{"enabled":true}`, "", 200)
	if items := owner.request(t, "GET", root, "", "", 200)["items"].([]any); len(items) != 1 || items[0].(map[string]any)["enabled"] != true {
		t.Fatalf("wrong list after enabling: %v", items)
	}
	owner.request(t, "DELETE", path, "", "", 200)
	if items := owner.request(t, "GET", root, "", "", 200)["items"].([]any); len(items) != 0 {
		t.Fatal("deleted schedule still listed")
	}
}

func scheduleFixture(t *testing.T, s *Server, b *store.Bot, due time.Time, frequency string) (*sqlite.DB, *store.Schedule) {
	t.Helper()
	db := s.Store.(*sqlite.DB)
	// Exercise the real iLink policy and session checks with the in-process provider.
	if _, err := db.Exec("UPDATE bots SET provider='ilink' WHERE id=?", b.ID); err != nil {
		t.Fatal(err)
	}
	input := `{"name":"周报","content":"整理周报","frequency":"` + frequency + `","time":"` + due.UTC().Format("15:04") + `","timezone":"UTC","date":"2099-12-31"}`
	id := sendAPIOwner(t, s, b.UserID).request(t, "POST", "/api/bots/"+b.ID+"/schedules", input, "", 200)["id"].(string)
	if _, err := db.Exec("UPDATE notification_schedules SET next_run_at=? WHERE id=?", due.Unix(), id); err != nil {
		t.Fatal(err)
	}
	items, err := db.DueSchedules(due.Unix(), 100)
	if err != nil || len(items) != 1 || items[0].Recipient != "alice" {
		t.Fatalf("wrong due schedules: %v %v", items, err)
	}
	return db, &items[0]
}

func readSchedule(t *testing.T, db *sqlite.DB, item *store.Schedule) *store.Schedule {
	t.Helper()
	current, err := db.GetSchedule(item.UserID, item.BotID, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return current
}

func TestScheduleOneShotEnqueuesAndSendsOnce(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	now := time.Now()
	db, item := scheduleFixture(t, s, b, now.Add(-time.Minute), "once")
	if err := s.dispatchSchedule(db, db, item, now); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatchSchedule(db, db, item, now); !errors.Is(err, store.ErrScheduleConflict) {
		t.Fatalf("a stale poller could enqueue the same run again: %v", err)
	}
	saved := readSchedule(t, db, item)
	if saved.Enabled || saved.NextRunAt != 0 || saved.LastRunAt != item.NextRunAt || saved.LastStatus != "queued" || saved.LastJobID == "" {
		t.Fatalf("one-shot did not advance atomically: %+v", saved)
	}
	startTestSendWorker(t, s)
	job := awaitJob(t, db, saved.LastJobID, "accepted")
	if job.ExpiresAt != item.NextRunAt+900 || job.Attempts != 1 || readSchedule(t, db, item).LastStatus != "accepted" {
		t.Fatal("incorrect scheduled job deadline, attempts or receipt")
	}
	if items, err := db.DueSchedules(now.Add(24*time.Hour).Unix(), 100); err != nil || len(items) != 0 {
		t.Fatal("one-shot due again")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 1 || p.messages[0].Text != "整理周报" || p.messages[0].Recipient != "alice" {
		t.Fatalf("wrong mock notifications: %v", p.messages)
	}
}

func TestScheduleMissedRunAndRebind(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	now := time.Now()
	db, item := scheduleFixture(t, s, b, now.Add(-scheduleGrace), "daily")
	if err := s.dispatchSchedule(db, db, item, now); err != nil {
		t.Fatal(err)
	}
	saved := readSchedule(t, db, item)
	if !saved.Enabled || saved.NextRunAt <= now.Unix() || saved.LastStatus != "skipped" || saved.LastJobID != "" {
		t.Fatalf("missed run not skipped: %+v", saved)
	}
	if err := db.UpdateBotCredentials(b.ID, "another", []byte(`{"ilink_user_id":"bob"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatchSchedule(db, db, saved, time.Unix(saved.NextRunAt, 0)); err != nil {
		t.Fatal(err)
	}
	saved = readSchedule(t, db, item)
	if saved.Enabled || saved.LastStatus != "failed" || saved.LastJobID != "" {
		t.Fatalf("old notification still enabled after rebind: %+v", saved)
	}
	sendAPIOwner(t, s, b.UserID).request(t, "PATCH", "/api/bots/"+b.ID+"/schedules/"+saved.ID, `{"enabled":true}`, "", 409)
}

func TestScheduleCancellationBeforeSend(t *testing.T) {
	for _, op := range []string{"pause", "edit", "delete", "disable owner", "rebind"} {
		t.Run(op, func(t *testing.T) {
			s, b, p := setupBotSendEnv(t)
			now := time.Now()
			db, item := scheduleFixture(t, s, b, now.Add(-time.Minute), "daily")
			if err := s.dispatchSchedule(db, db, item, now); err != nil {
				t.Fatal(err)
			}
			saved := readSchedule(t, db, item)
			path := "/api/bots/" + b.ID + "/schedules/" + item.ID
			owner := sendAPIOwner(t, s, b.UserID)
			switch op {
			case "pause":
				if ok, err := db.ClaimSendJob(saved.LastJobID, "test", now.Unix()+1, now.Unix()+60); err != nil || !ok {
					t.Fatalf("claim: %v %v", ok, err)
				}
				owner.request(t, "PATCH", path, `{"enabled":false}`, "", 200)
				if ok, err := db.MarkSendJobSending(saved.LastJobID, "test", now.Unix()+2); err != nil || ok {
					t.Fatal("cancelled job could enter sending")
				}
			case "edit":
				owner.request(t, "PUT", path, dailyNotification, "", 200)
			case "delete":
				owner.request(t, "DELETE", path, "", "", 200)
			case "disable owner":
				if err := db.UpdateUserStatus(b.UserID, store.StatusDisabled); err != nil {
					t.Fatal(err)
				}
			case "rebind":
				if err := db.UpdateBotCredentials(b.ID, "another", []byte(`{"ilink_user_id":"bob"}`)); err != nil {
					t.Fatal(err)
				}
			}
			startTestSendWorker(t, s)
			awaitJob(t, db, saved.LastJobID, "failed")
			p.mu.Lock()
			defer p.mu.Unlock()
			if len(p.messages) != 0 {
				t.Fatal("stale notification sent")
			}
		})
	}
}

func TestScheduleLongOutagePreservesRecentOccurrence(t *testing.T) {
	s, b, _ := setupBotSendEnv(t)
	now := time.Now().UTC().Truncate(time.Minute)
	today := now.Add(-5 * time.Minute)
	db, item := scheduleFixture(t, s, b, today.AddDate(0, 0, -3), "daily")
	if err := s.dispatchSchedule(db, db, item, now); err != nil {
		t.Fatal(err)
	}
	pending := readSchedule(t, db, item)
	if pending.NextRunAt != today.Unix() || pending.LastJobID != "" {
		t.Fatalf("expected only today's notification to remain due, got %+v", pending)
	}
	if err := s.dispatchSchedule(db, db, pending, now); err != nil {
		t.Fatal(err)
	}
	saved := readSchedule(t, db, item)
	if saved.LastRunAt != today.Unix() || saved.NextRunAt != today.AddDate(0, 0, 1).Unix() || saved.LastStatus != "queued" {
		t.Fatalf("wrong catch-up occurrence: %+v", saved)
	}
}

func TestScheduleAtomicSendAuthorization(t *testing.T) {
	for _, op := range []string{"expire", "disable owner", "rebind"} {
		t.Run(op, func(t *testing.T) {
			s, b, _ := setupBotSendEnv(t)
			now := time.Now()
			db, item := scheduleFixture(t, s, b, now.Add(-time.Minute), "once")
			if err := s.dispatchSchedule(db, db, item, now); err != nil {
				t.Fatal(err)
			}
			id := readSchedule(t, db, item).LastJobID
			at := time.Now().Unix()
			if ok, err := db.ClaimSendJob(id, "test", at, at+1000); err != nil || !ok {
				t.Fatalf("claim: %v %v", ok, err)
			}
			if ok, err := db.ScheduleJobActive(b.ID, id, at); err != nil || !ok {
				t.Fatalf("initial authorization: %v %v", ok, err)
			}
			switch op {
			case "expire":
				at = item.NextRunAt + 900
			case "disable owner":
				if err := db.UpdateUserStatus(b.UserID, store.StatusDisabled); err != nil {
					t.Fatal(err)
				}
			case "rebind":
				if err := db.UpdateBotCredentials(b.ID, "another", []byte(`{"ilink_user_id":"bob"}`)); err != nil {
					t.Fatal(err)
				}
			}
			if ok, err := db.MarkSendJobSending(id, "test", at); err != nil || ok {
				t.Fatalf("changed or expired job could enter sending: %v %v", ok, err)
			}
		})
	}
}
