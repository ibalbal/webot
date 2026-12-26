package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/messaging"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

func startTestSendWorker(t *testing.T, s *Server) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.RunSendWorker(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("worker did not stop")
		}
	})
}

func awaitJob(t *testing.T, repo store.SendJobStore, id, status string) *store.SendJob {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		j, err := repo.GetSendJob(id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == status {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not become %s", id, status)
	return nil
}

func TestQueuedJobsResumeWithNewWorkerAndReplayIdempotently(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	status, id, err := s.enqueueBotSendJob(context.Background(), b.ID, "queue-1", sendRequest{Content: "queued"})
	if err != nil || status != "queued" || id == "" {
		t.Fatalf("enqueue: status=%s id=%s err=%v", status, id, err)
	}
	if len(p.messages) != 0 {
		t.Fatal("enqueue executed synchronously")
	}

	// Idempotent replay before execution returns same job ID
	status2, id2, err := s.enqueueBotSendJob(context.Background(), b.ID, "queue-1", sendRequest{Content: "queued"})
	if err != nil || id2 != id || status2 != "queued" {
		t.Fatalf("replay mismatch: status=%s id=%s err=%v", status2, id2, err)
	}

	// Conflicting body with same key fails without overwriting
	status3, _, err := s.enqueueBotSendJob(context.Background(), b.ID, "queue-1", sendRequest{Content: "different"})
	if err != nil || status3 != "failed" {
		t.Fatalf("expected failed on fingerprint mismatch, got status=%s err=%v", status3, err)
	}

	newServer := &Server{Store: s.Store, BotManager: s.BotManager, Config: s.Config}
	startTestSendWorker(t, newServer)
	job := awaitJob(t, s.Store.(store.SendJobStore), id, "accepted")
	if job.Attempts != 1 {
		t.Fatalf("job claimed %d times, want 1", job.Attempts)
	}

	// Replaying after completion returns accepted without resending
	status4, id4, err := newServer.enqueueBotSendJob(context.Background(), b.ID, "queue-1", sendRequest{Content: "queued"})
	if err != nil || id4 != id || status4 != "accepted" {
		t.Fatalf("post-completion replay: status=%s id=%s err=%v", status4, id4, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 1 {
		t.Fatalf("expected 1 send, got %d", len(p.messages))
	}
}

func TestUnknownDeliveryIsNotRetried(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		name := "network outcome unknown"
		if rejected {
			name = "explicit upstream rejection"
		}
		t.Run(name, func(t *testing.T) {
			s, b, p := setupBotSendEnv(t)
			var calls atomic.Int32
			p.sendFunc = func(context.Context, provider.OutboundMessage) (string, error) {
				calls.Add(1)
				if rejected {
					return "", provider.ErrSendRejected
				}
				return "", errors.New("timeout after request was written")
			}
			_, id, err := s.enqueueBotSendJob(context.Background(), b.ID, "uncertain-1", sendRequest{Content: "test"})
			if err != nil {
				t.Fatal(err)
			}
			startTestSendWorker(t, s)
			state := "unknown"
			if rejected {
				state = "failed"
			}
			awaitJob(t, s.Store.(store.SendJobStore), id, state)
			if calls.Load() != 1 {
				t.Fatalf("expected 1 upstream call, got %d", calls.Load())
			}
		})
	}
}

func TestDurableQuotaWaitRemainsQueued(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	p.sendFunc = func(context.Context, provider.OutboundMessage) (string, error) {
		return "", errors.Join(provider.ErrSendNotStarted, messaging.ErrRateLimited)
	}
	_, id, err := s.enqueueBotSendJob(context.Background(), b.ID, "quota-wait", sendRequest{Content: "wait for quota"})
	if err != nil {
		t.Fatal(err)
	}
	startTestSendWorker(t, s)
	repo := s.Store.(store.SendJobStore)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		j, err := repo.GetSendJob(id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == "queued" && j.Attempts >= 1 {
			if j.AvailableAt <= time.Now().Unix() || string(j.Payload) == "{}" {
				t.Fatal("rate-limited request lost payload or backoff")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("rate-limited request was not retried/requeued")
}

func TestBotRateLimitAndRefill(t *testing.T) {
	s := &Server{}
	now := time.Now()
	for range 5 {
		if !s.allowSend("a", now) {
			t.Fatal("initial budget too small")
		}
	}
	if s.allowSend("a", now) {
		t.Fatal("burst unbounded")
	}
	if !s.allowSend("b", now) {
		t.Fatal("unrelated bot blocked")
	}
	if !s.allowSend("a", now.Add(time.Second)) {
		t.Fatal("budget did not refill")
	}
	if s.allowSend("a", now.Add(time.Second)) {
		t.Fatal("refill allowed too many sends")
	}
}

func TestQueuedJobKeepsRecipientAcrossRebind(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	_, id, err := s.enqueueBotSendJob(context.Background(), b.ID, "before-rebind", sendRequest{To: "alice", Content: "for original owner"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.UpdateBotCredentials(b.ID, "", json.RawMessage(`{"ilink_user_id":"bob"}`)); err != nil {
		t.Fatal(err)
	}
	for _, sender := range []string{"alice", "bob"} {
		if _, err := s.Store.SaveMessage(&store.Message{BotID: b.ID, Direction: "inbound", FromUserID: sender, ContextToken: sender + "-new-context", ItemList: json.RawMessage(`[]`)}); err != nil {
			t.Fatal(err)
		}
	}
	startTestSendWorker(t, s)
	awaitJob(t, s.Store.(store.SendJobStore), id, "accepted")
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.messages) != 1 || p.messages[0].Recipient != "alice" {
		t.Fatalf("rebind redirected queued notification: %#v", p.messages)
	}
}

func TestBotSendRateLimitReturns429(t *testing.T) {
	s, b, p := setupBotSendEnv(t)
	future := time.Now().Add(time.Hour)
	for range 5 {
		s.allowSend(b.ID, future)
	}
	code, _ := s.executeBotSend(context.Background(), b.ID, sendRequest{To: "alice", Type: "text", Content: "limited"})
	if code != http.StatusTooManyRequests || len(p.messages) != 0 {
		t.Fatalf("expected 429 and 0 sends, got code=%d sends=%d", code, len(p.messages))
	}
}
