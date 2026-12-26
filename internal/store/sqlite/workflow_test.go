package sqlite_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

const workflowNow = 1800000111

func workflowFixture(t *testing.T, trigger string) (*sqlite.DB, *store.Workflow) {
	t.Helper()
	db := openTestDB(t)
	db.SetClock(&fakeClock{time.Unix(workflowNow, 0)})
	u, err := db.CreateUser("workflow-owner", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "Bot", "ilink", "current", json.RawMessage(`{"ilink_user_id":"owner"}`))
	if err != nil {
		t.Fatal(err)
	}
	w := &store.Workflow{
		ID: "flow", UserID: u.ID, BotID: b.ID, Enabled: true, Secrets: map[string]string{"lookup": "private-key", "unused": "obsolete"},
		Draft: store.WorkflowGraph{Name: "Order", Priority: 10, Nodes: []store.WorkflowNode{
			{ID: "start", Type: trigger}, {ID: "lookup", Type: "http", Secret: "unfiltered"},
			{ID: "answer", Type: "reply"}, {ID: "alert", Type: "owner"},
		}},
	}
	if err := db.CreateWorkflow(w); err != nil {
		t.Fatal(err)
	}
	if w.Enabled || w.Version != 0 || w.Revision != 1 || w.Published != nil {
		t.Fatal("new workflow must be an unpublished draft")
	}
	if trigger == "schedule" {
		w.NextRunAt = workflowNow
	}
	if err := db.PublishWorkflow(w); err != nil {
		t.Fatal(err)
	}
	if !w.Enabled || w.Version != 1 || w.Revision != 2 || w.Published == nil || w.LiveSecrets["lookup"] != "private-key" {
		t.Fatal("not published")
	}
	return db, w
}

func workflowMessage(w *store.Workflow, messageID int64) *store.WorkflowRun {
	return &store.WorkflowRun{
		ID: fmt.Sprintf("run-%d", messageID), BotID: w.BotID, UserID: w.UserID, WorkflowID: w.ID, Version: w.Version,
		Trigger: "message", EventKey: fmt.Sprintf("message:%d", messageID), MessageID: messageID,
		Sender: "visitor", Binding: "owner", Text: "raw-input", CreatedAt: workflowNow,
	}
}

func workflowClaim(t *testing.T, db *sqlite.DB, w *store.Workflow) *store.WorkflowRun {
	t.Helper()
	msg := workflowMessage(w, 1)
	if _, created, err := db.EnqueueWorkflowRun(msg, 0, 0); err != nil || !created {
		t.Fatalf("queue: %v", err)
	}
	r, err := db.ClaimWorkflowRun(workflowNow)
	if err != nil || r.Text != "raw-input" || r.Sender != "visitor" || r.Binding != "owner" || r.Status != "running" {
		t.Fatalf("claim: %v", err)
	}
	return r
}

func workflowJob(r *store.WorkflowRun, nodeID, recipient string) *store.SendJob {
	return &store.SendJob{ID: r.ID + "-" + nodeID, InstallationID: "flow:" + r.ID + ":" + nodeID,
		BotID: r.BotID, KeyHash: "key", Fingerprint: "fingerprint", Payload: json.RawMessage(fmt.Sprintf(`{"type":"text","to":%q,"content":"message"}`, recipient)),
		CreatedAt: workflowNow + 1, AvailableAt: workflowNow + 1, ExpiresAt: workflowNow + 86400}
}

func TestWorkflowVersionsAndIsolation(t *testing.T) {
	db, w := workflowFixture(t, "message")
	other, err := db.CreateUser("other-workflow", "Other")
	if err != nil {
		t.Fatal(err)
	}
	foreign := *w
	foreign.UserID = other.ID
	if _, err := db.GetWorkflow(foreign.UserID, w.BotID, w.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("foreign owner read credential")
	}
	if list, err := db.ListWorkflows(foreign.UserID, w.BotID); err != nil || len(list) != 0 {
		t.Fatal("foreign owner read workflow")
	}
	if history, err := db.ListWorkflowVersions(foreign.UserID, w.BotID, w.ID); err != nil || len(history) != 0 {
		t.Fatal("foreign owner read versions")
	}
	for _, change := range []func(*store.Workflow) error{db.PublishWorkflow, db.SaveWorkflowDraft, db.ToggleWorkflow, db.SetWorkflowToken} {
		if err := change(&foreign); !errors.Is(err, store.ErrWorkflowConflict) {
			t.Fatalf("foreign owner edited: %v", err)
		}
	}
	if err := db.DeleteWorkflow(foreign.UserID, w.BotID, w.ID, w.Revision); !errors.Is(err, store.ErrWorkflowConflict) {
		t.Fatal("foreign owner deleted")
	}
	if _, _, err := db.EnqueueWorkflowRun(workflowMessage(&foreign, 4), 0, 0); !errors.Is(err, store.ErrWorkflowConflict) {
		t.Fatal("foreign owner executed")
	}
	stale := *w
	w.Draft.Priority = 5
	w.Draft.Name = "Updated"
	w.Secrets = map[string]string{"lookup": "new-key"}
	if err := db.SaveWorkflowDraft(w); err != nil {
		t.Fatal(err)
	}
	if w.Version != 1 || w.Revision != 3 || w.Published.Name != "Order" || w.LiveSecrets["lookup"] != "private-key" || w.Secrets["lookup"] != "new-key" {
		t.Fatal("draft changed publication")
	}
	if err := db.PublishWorkflow(&stale); !errors.Is(err, store.ErrWorkflowConflict) {
		t.Fatal("published stale editor")
	}
	if err := db.PublishWorkflow(w); err != nil {
		t.Fatal(err)
	}
	if w.Version != 2 || w.Published.Name != "Updated" || w.LiveSecrets["lookup"] != "new-key" {
		t.Fatal("missing second publication")
	}
	list, err := db.ListWorkflows(w.UserID, w.BotID)
	if err != nil || len(list) != 1 || list[0].LiveSecrets != nil || list[0].Secrets != nil || !list[0].Published.Nodes[1].HasSecret {
		t.Fatal("unsafe listing")
	}
	versions, err := db.ListWorkflowVersions(w.UserID, w.BotID, w.ID)
	if err != nil || len(versions) != 2 || versions[0].Version != 2 || versions[1].Graph.Name != "Order" {
		t.Fatal("publication history was rewritten")
	}
	raw, _ := json.Marshal([]any{list, versions, w})
	for _, s := range []string{"private-key", "new-key", "unfiltered", "obsolete"} {
		if strings.Contains(string(raw), s) {
			t.Fatal("secret leaked through workflow projection")
		}
	}
}

func TestWorkflowScheduleAndWebhookAdmission(t *testing.T) {
	t.Run("schedule", func(t *testing.T) {
		db, w := workflowFixture(t, "schedule")
		list, err := db.DueWorkflows(workflowNow)
		if err != nil || len(list) != 1 || list[0].Published == nil || list[0].LiveSecrets != nil {
			t.Fatal("bad schedule listing")
		}
		r := &store.WorkflowRun{ID: "occurrence", WorkflowID: w.ID, UserID: w.UserID, BotID: w.BotID, Version: w.Version,
			Trigger: "schedule", EventKey: "schedule:flow:now", Binding: "owner"}
		next := int64(workflowNow + 86400)
		if _, created, err := db.EnqueueWorkflowRun(r, workflowNow, next); err != nil || !created {
			t.Fatalf("schedule enqueue: %v", err)
		}
		if _, created, err := db.EnqueueWorkflowRun(r, workflowNow, next); err != nil || created {
			t.Fatal("schedule ran twice")
		}
		if list, err := db.DueWorkflows(workflowNow); err != nil || len(list) != 0 {
			t.Fatal("schedule failed to advance")
		}
		db.SetClock(&fakeClock{time.Unix(next, 0)})
		r.ID = ""
		if _, created, err := db.EnqueueWorkflowRun(r, next, next+86400); err != nil || created {
			t.Fatalf("skip: %v", err)
		}
		after, err := db.GetWorkflow(w.UserID, w.BotID, w.ID)
		if err != nil || after.NextRunAt != next+86400 || after.Revision != w.Revision {
			t.Fatal("schedule advance changed editor")
		}
		if runs, err := db.ListWorkflowRuns(w.UserID, w.BotID, ""); err != nil || len(runs) != 1 {
			t.Fatal("unexpected run for missed occurrence")
		}
	})
	t.Run("webhook", func(t *testing.T) {
		db, w := workflowFixture(t, "webhook")
		w.TokenHash = "first"
		if err := db.SetWorkflowToken(w); err != nil {
			t.Fatal(err)
		}
		r := &store.WorkflowRun{ID: "webhook", WorkflowID: w.ID, UserID: w.UserID, BotID: w.BotID, Version: w.Version,
			Trigger: "webhook", TokenHash: w.TokenHash, EventKey: "webhook:flow:key", Binding: "owner", Payload: `{"private":true}`}
		w.TokenHash = "second"
		if err := db.SetWorkflowToken(w); err != nil {
			t.Fatal(err)
		}
		if _, _, err := db.EnqueueWorkflowRun(r, 0, 0); !errors.Is(err, store.ErrWorkflowConflict) {
			t.Fatal("accepted revoked token")
		}
		r.TokenHash = "second"
		if _, created, err := db.EnqueueWorkflowRun(r, 0, 0); err != nil || !created {
			t.Fatal("token rejected")
		}
		r.ID = "duplicate"
		if id, created, err := db.EnqueueWorkflowRun(r, 0, 0); err != nil || created || id != "webhook" {
			t.Fatal("wrong idempotent result")
		}
		run, err := db.ClaimWorkflowRun(workflowNow)
		if err != nil || run.Payload != r.Payload {
			t.Fatal("lost webhook data")
		}
		if err := db.CleanupWorkflowRuns(workflowNow + 360); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ClaimWorkflowRun(workflowNow + 361); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("replayed interrupted run")
		}
		saved, err := db.GetWorkflowRun(w.UserID, w.BotID, run.ID)
		if err != nil || saved.Status != "unknown" || saved.Payload != "" {
			t.Fatal("missing interrupted receipt")
		}
		var raw string
		if err := db.QueryRow("SELECT payload||sender||binding||content FROM workflow_runs WHERE id=?", run.ID).Scan(&raw); err != nil || raw != "" {
			t.Fatal("interrupted run retained private data")
		}
	})
}

func TestWorkflowQueueAndTrace(t *testing.T) {
	db, w := workflowFixture(t, "message")
	r := workflowClaim(t, db, w)
	if id, created, err := db.EnqueueWorkflowRun(workflowMessage(w, 1), 0, 0); err != nil || created || id != r.ID {
		t.Fatal("duplicate message consumed twice")
	}
	if _, err := db.ClaimWorkflowRun(workflowNow + 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("claimed twice")
	}
	if _, err := db.GetWorkflowRun(w.UserID, "other", r.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("other bot read trace")
	}
	if _, _, err := db.ReserveSendJob(workflowJob(r, "alert", "visitor")); err == nil {
		t.Fatal("sent owner notification to visitor")
	}
	if _, _, err := db.ReserveSendJob(workflowJob(r, "lookup", "owner")); err == nil {
		t.Fatal("non-action node sent message")
	}
	for _, pair := range [][2]string{{"answer", "visitor"}, {"alert", "owner"}} {
		job := workflowJob(r, pair[0], pair[1])
		if _, created, err := db.ReserveSendJob(job); err != nil || !created {
			t.Fatalf("reserve %s: %v", pair[0], err)
		}
		other := *job
		other.ID, other.KeyHash = "extra", "other"
		if _, _, err := db.ReserveSendJob(&other); err == nil {
			t.Fatal("duplicate send per node")
		}
		got, err := db.GetSendJob(job.ID)
		if err != nil || got.ExpiresAt != workflowNow+900 {
			t.Fatal("missing deadline")
		}
		r.Steps = append(r.Steps, store.WorkflowStep{NodeID: pair[0], JobID: job.ID, Status: "queued", Content: "private-message"})
		if err := db.SaveWorkflowRun(r); err != nil {
			t.Fatal(err)
		}
	}
	r.Status = "succeeded"
	if err := db.SaveWorkflowRun(r); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveWorkflowRun(r); !errors.Is(err, store.ErrWorkflowConflict) {
		t.Fatal("terminal run rewritten")
	}
	for _, step := range r.Steps {
		if ok, err := db.ClaimSendJob(step.JobID, "worker", workflowNow+2, workflowNow+30); err != nil || !ok {
			t.Fatalf("claim: %v", err)
		}
		if ok, err := db.MarkSendJobSending(step.JobID, "worker", workflowNow+3); err != nil || !ok {
			t.Fatalf("send: %v", err)
		}
		if ok, err := db.FinishSendJob(step.JobID, "worker", "accepted", 200, json.RawMessage(`{"provider":"sensitive"}`), workflowNow+4, workflowNow+4); err != nil || !ok {
			t.Fatal("finish")
		}
	}
	list, err := db.ListWorkflowRuns(w.UserID, w.BotID, w.ID)
	if err != nil || len(list) != 1 || list[0].Status != "succeeded" || len(list[0].Steps) != 2 || list[0].Steps[0].Status != "accepted" || list[0].Steps[1].Status != "accepted" {
		t.Fatalf("trace: %v %+v", err, list)
	}
	var private string
	if err := db.QueryRow("SELECT payload||sender||binding||content FROM workflow_runs WHERE id=?", r.ID).Scan(&private); err != nil || private != "" {
		t.Fatal("private data retained")
	}
	j, _ := json.Marshal(list)
	for _, text := range []string{"private-message", "raw-input", "visitor", "sensitive"} {
		if strings.Contains(string(j), text) {
			t.Fatal("unsafe trace")
		}
	}
}

func TestWorkflowDeliveryAuthorization(t *testing.T) {
	for _, op := range []string{"pause", "republish", "delete", "suspend", "rebind", "expire", "block", "draft", "later failure", "remove user"} {
		t.Run(op, func(t *testing.T) {
			db, w := workflowFixture(t, "message")
			r := workflowClaim(t, db, w)
			job := workflowJob(r, "answer", "visitor")
			if _, _, err := db.ReserveSendJob(job); err != nil {
				t.Fatal(err)
			}
			if ok, err := db.ClaimSendJob(job.ID, "worker", workflowNow+2, workflowNow+950); err != nil || !ok {
				t.Fatal("claim")
			}
			now := int64(workflowNow + 3)
			var err error
			switch op {
			case "pause":
				w.Enabled = false
				err = db.ToggleWorkflow(w)
			case "republish":
				err = db.PublishWorkflow(w)
			case "delete":
				err = db.DeleteWorkflow(w.UserID, w.BotID, w.ID, w.Revision)
			case "suspend":
				err = db.UpdateUserStatus(w.UserID, store.StatusDisabled)
			case "rebind":
				err = db.UpdateBotCredentials(w.BotID, "different", json.RawMessage(`{"ilink_user_id":"new"}`))
			case "remove user":
				err = db.DeleteUser(w.UserID)
			case "block":
				c, e := db.UpsertCustomer(w.BotID, "visitor")
				if e != nil {
					t.Fatal(e)
				}
				block := true
				err = db.UpdateCustomer(c.ID, store.CustomerPatch{Blocked: &block})
			case "expire":
				now = workflowNow + 900
			case "draft":
				w.Draft.Name = "new"
				err = db.SaveWorkflowDraft(w)
			case "later failure":
				r.Status = "failed"
				err = db.SaveWorkflowRun(r)
			}
			if err != nil {
				t.Fatal(err)
			}
			allowed := op == "draft" || op == "later failure"
			if ok, err := db.MarkSendJobSending(job.ID, "worker", now); err != nil || ok != allowed {
				t.Fatalf("unexpected authorization: %v/%v", ok, err)
			}
			if !allowed {
				got, err := db.GetSendJob(job.ID)
				if err != nil || got.Status != "failed" || string(got.Payload) != "{}" {
					t.Fatalf("uncleared stale job %v %+v", err, got)
				}
			}
			if op == "delete" {
				if found, err := db.HasWorkflowMessage(w.BotID, 1); err != nil || !found {
					t.Fatal("deleted receipt allowed replay")
				}
			}
		})
	}
}

func TestWorkflowQueueLimitsArePerBot(t *testing.T) {
	db, w := workflowFixture(t, "message")
	for i := int64(1); i <= 128; i++ {
		if _, created, err := db.EnqueueWorkflowRun(workflowMessage(w, i), 0, 0); err != nil || !created {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}
	if _, _, err := db.EnqueueWorkflowRun(workflowMessage(w, 129), 0, 0); !errors.Is(err, store.ErrWorkflowQueueFull) {
		t.Fatalf("backlog limit: %v", err)
	}
	if id, created, err := db.EnqueueWorkflowRun(workflowMessage(w, 1), 0, 0); err != nil || created || id != "run-1" {
		t.Fatalf("duplicate: %v %v %v", id, created, err)
	}
	for range 2 {
		if _, err := db.ClaimWorkflowRun(workflowNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ClaimWorkflowRun(workflowNow); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("concurrency limit: %v", err)
	}
	b, err := db.CreateBot(w.UserID, "Second", "ilink", "second", json.RawMessage(`{"ilink_user_id":"owner"}`))
	if err != nil {
		t.Fatal(err)
	}
	other := &store.Workflow{ID: "other", UserID: w.UserID, BotID: b.ID, Draft: w.Draft}
	if err = db.CreateWorkflow(other); err != nil {
		t.Fatal(err)
	}
	if err = db.PublishWorkflow(other); err != nil {
		t.Fatal(err)
	}
	if _, created, err := db.EnqueueWorkflowRun(workflowMessage(other, 130), 0, 0); err != nil || !created {
		t.Fatal(err)
	}
	if r, err := db.ClaimWorkflowRun(workflowNow); err != nil || r.BotID != b.ID {
		t.Fatalf("second bot blocked: %v", err)
	}
}

func TestWorkflowPublishDifferentTriggerRevokesToken(t *testing.T) {
	db, w := workflowFixture(t, "webhook")
	w.TokenHash = "token-hash"
	if err := db.SetWorkflowToken(w); err != nil {
		t.Fatal(err)
	}
	for _, trigger := range []string{"message", "webhook"} {
		w.Draft.Nodes[0].Type = trigger
		if err := db.SaveWorkflowDraft(w); err != nil {
			t.Fatal(err)
		}
		if err := db.PublishWorkflow(w); err != nil {
			t.Fatal(err)
		}
		if w.TokenHash != "" {
			t.Fatal("obsolete webhook token was retained")
		}
	}
}
