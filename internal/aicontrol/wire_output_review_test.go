package aicontrol

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The Agent frames a bounded final preview separately from the complete final
// result. Real long output must survive both normal and late-unknown completion.
func TestFinalOutputChunksSurviveCompletionPreview(t *testing.T) {
	for _, late := range []bool{false, true} {
		name := "normal"
		if late {
			name = "late_unknown"
		}
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.connect(t)
			tid := f.startTask(t)
			f.event(t, "output.delta", tid, map[string]any{"text": "temporary progress text"})
			if late {
				f.event(t, "task.failed", tid, map[string]any{"unknown": true, "error": "connection interrupted"})
			}
			final := strings.Repeat("完整结果", 1800) + "FINAL-TAIL"
			f.event(t, "output.delta", tid, map[string]any{"text": final[:9000], "reset": true})
			f.event(t, "output.delta", tid, map[string]any{"text": final[9000:]})
			f.event(t, "task.completed", tid, map[string]any{"output": final[:8000], "output_truncated": true})
			task := f.tasks(t)[0]
			if task.Status != "succeeded" || task.Output != final {
				t.Fatalf("complete final chunks lost: state=%s bytes=%d want=%d", task.Status, len(task.Output), len(final))
			}
		})
	}
}

func TestLateResultUsesNewNotificationReceiptAndIdenticalUnknownDoesNot(t *testing.T) {
	f := setup(t)
	f.connect(t)
	tid := f.startTask(t)
	deliveries := map[string]int{}
	f.s.notify = func(_ context.Context, n Notification) (string, string, error) {
		deliveries[n.ID]++
		return "accepted", "receipt:" + n.ID, nil
	}
	f.event(t, "task.failed", tid, map[string]any{"unknown": true, "error": "connection interrupted"})
	if err := f.s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	initial := f.tasks(t)[0]
	if initial.NotificationStatus != "accepted" || initial.NotificationRevision != 1 {
		t.Fatalf("initial unknown receipt: %#v", initial)
	}
	f.event(t, "task.failed", tid, map[string]any{"unknown": true, "error": "connection interrupted"})
	repeated := f.tasks(t)[0]
	if repeated.NotificationID != initial.NotificationID || repeated.NotificationStatus != "accepted" {
		t.Fatal("identical unknown report reset its completed notification")
	}
	f.event(t, "task.completed", tid, map[string]any{"output": "definitive final result"})
	reconciled := f.tasks(t)[0]
	if reconciled.NotificationID == initial.NotificationID || reconciled.NotificationRevision != 2 || reconciled.NotificationStatus != "pending" || reconciled.Error != "" {
		t.Fatalf("late result did not create clean revised receipt: %#v", reconciled)
	}
	if err := f.s.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	final := f.tasks(t)[0]
	if final.Status != "succeeded" || final.NotificationStatus != "accepted" || final.NotificationJobID != "receipt:"+final.NotificationID {
		t.Fatalf("late result notification stuck or changed execution: %#v", final)
	}
	if deliveries[initial.NotificationID] != 1 || deliveries[final.NotificationID] != 1 {
		t.Fatalf("notification revisions were resent: %#v", deliveries)
	}
}

func TestNinthApprovalCommitsAndRequestsStopInsteadOfPoisoningOutbox(t *testing.T) {
	f := setup(t)
	f.connect(t)
	tid := f.startTask(t)
	for index := 0; index < 8; index++ {
		id := fmt.Sprintf("approval-%d", index)
		f.event(t, "approval.requested", tid, map[string]any{"approval_id": id, "summary": "one bounded operation"})
		if err := f.s.Resolve(f.owner, id, false); err != nil {
			t.Fatal(err)
		}
	}
	f.event(t, "approval.requested", tid, map[string]any{"approval_id": "approval-nine", "summary": "over the configured limit"})
	if got := f.tasks(t)[0].Status; got != "cancel_requested" {
		t.Fatalf("approval limit did not request a reliable stop: %s", got)
	}
	f.s.flush(f.device)
	found := false
	for _, frame := range f.frames {
		if frame.Type == "task.cancel" && frame.TaskID == tid {
			found = true
		}
	}
	if !found {
		t.Fatal("no persisted cancellation was dispatched")
	}
	f.event(t, "task.canceled", tid, map[string]any{})
	if got := f.tasks(t)[0].Status; got != "canceled" {
		t.Fatal(got)
	}
}

func TestLateOutboxAfterHistoryRemovalDoesNotRevokeValidDevice(t *testing.T) {
	for _, cleanup := range []bool{false, true} {
		name := "manual_delete"
		if cleanup {
			name = "retention_cleanup"
		}
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.connect(t)
			tid := f.startTask(t)
			f.event(t, "task.failed", tid, map[string]any{"unknown": true, "error": "result not yet known"})
			if cleanup {
				future := time.Now().Add(8 * 24 * time.Hour)
				f.s.now = func() time.Time { return future }
				if err := f.s.change(func(*State) error { return nil }); err != nil {
					t.Fatal(err)
				}
			} else if err := f.s.DeleteTask(f.owner, tid); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.s.Task(f.owner, tid); !errors.Is(err, ErrDenied) {
				t.Fatal("task was not removed")
			}
			f.event(t, "output.delta", tid, map[string]any{"text": "retained offline output", "reset": true})
			f.event(t, "task.completed", tid, map[string]any{"output": "late result"})
			if _, err := f.s.Authenticate(f.token); err != nil {
				t.Fatal("late old-task outbox invalidated the device credential")
			}
			if _, _, err := f.s.Task(f.owner, tid); !errors.Is(err, ErrDenied) {
				t.Fatal("late result recreated deleted history")
			}
			// Existing task ownership remains strict: the safe old-history path
			// must never let another device write to a live task.
			other, _ := f.pair(t, "Other")
			if err := f.s.change(func(st *State) error {
				st.Tasks["live-other-device"] = &Task{ID: "live-other-device", DeviceID: other, Status: "running"}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			f.seq++
			event := frame("task.completed", "cross-device", map[string]string{"output": "must not attach"})
			event.DeviceID, event.Epoch, event.Seq, event.TaskID = f.device, f.epoch, f.seq, "live-other-device"
			if err := f.s.Receive(f.device, f.epoch, event); !errors.Is(err, ErrDenied) {
				t.Fatalf("existing cross-device task accepted: %v", err)
			}
		})
	}
}

func TestGlobalApprovalCapacityReservesSlotsAndStillAcknowledgesStop(t *testing.T) {
	// The last available slots belong to already-running tasks and the full
	// budget of a prospective task, rather than whichever request arrives first.
	admission := newState()
	admission.Tasks["active"] = &Task{ID: "active", Status: "running"}
	for index := 0; index < maxApprovals-2*maxTaskApprovals; index++ {
		key := fmt.Sprintf("history-%d", index)
		admission.Approvals[key] = &Approval{ID: key, TaskID: "historical", Status: "resolved"}
	}
	if !canAdmit(admission) {
		t.Fatal("a task with a fully reserved approval budget was refused")
	}
	admission.Approvals["one-more"] = &Approval{ID: "one-more", TaskID: "historical", Status: "resolved"}
	if canAdmit(admission) {
		t.Fatal("new task was admitted without enough approval slots")
	}

	// Compatibility safety: if an older client reaches the cap despite admission
	// checks, its permission event must be committed and cancellation must finish.
	f := setup(t)
	f.connect(t)
	tid := f.startTask(t)
	if err := f.s.change(func(st *State) error {
		for index := 0; index < maxApprovals; index++ {
			key := fmt.Sprintf("full-history-%d", index)
			st.Approvals[key] = &Approval{ID: key, TaskID: "historical", Status: "resolved"}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.chat(t, "new-task-at-global-cap", "another task")
	if len(f.tasks(t)) != 1 {
		t.Fatal("capacity exhaustion admitted another model task")
	}
	f.event(t, "approval.requested", tid, map[string]any{"approval_id": "over-global-cap", "summary": "cannot allocate another approval"})
	if got := f.tasks(t)[0].Status; got != "cancel_requested" {
		t.Fatalf("global approval cap did not request stop: %s", got)
	}
	f.s.flush(f.device)
	found := false
	for _, frame := range f.frames {
		if frame.Type == "task.cancel" && frame.TaskID == tid {
			found = true
		}
	}
	if !found {
		t.Fatal("global approval cap did not dispatch its persisted cancellation")
	}
	f.event(t, "task.canceled", tid, map[string]any{})
	if got := f.tasks(t)[0].Status; got != "canceled" {
		t.Fatalf("global capacity prevented final cancellation: %s", got)
	}
	if _, err := f.s.Authenticate(f.token); err != nil {
		t.Fatal("capacity exhaustion revoked a valid device", err)
	}
}
