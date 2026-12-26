package ilink

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
	sdk "github.com/openilink/openilink-sdk-go"
)

type safeLogBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

type syntheticTimeout struct{}

func (syntheticTimeout) Error() string   { return "private-timeout-error" }
func (syntheticTimeout) Timeout() bool   { return true }
func (syntheticTimeout) Temporary() bool { return true }

func TestSyntheticSDKTimeoutDoesNotCountAsOfficialSuccess(t *testing.T) {
	client := sdk.NewClient("private-token", sdk.WithHTTPClient(logTestDoer(func(*http.Request) (*http.Response, error) {
		return nil, syntheticTimeout{}
	})))
	response, err := client.GetUpdates(context.Background(), "private-sync")
	if err != nil || response == nil || response.RawResponse() != nil {
		t.Fatal("SDK timeout contract changed", err)
	}
	p := &Provider{}
	p.status.Store("connected")
	p.resetHealth()
	if p.observePollResponse(response) {
		t.Fatal("synthetic response recorded as official")
	}
	health := p.Health()
	if health.LastPollSuccessAt != 0 || health.LastPollErrorCode != "timeout" || health.State != "retrying" {
		t.Fatalf("false healthy state: %+v", health)
	}
	if code := pollErrorCode(&sdk.HTTPError{StatusCode: 503, Body: []byte("private-response")}); code != "upstream" {
		t.Fatal("HTTP failure misclassified", code)
	}
}

func (b *safeLogBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func (b *safeLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func TestPollingHealthTracksAutomaticRecoveryWithoutRawErrors(t *testing.T) {
	var logs safeLogBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	var calls atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"ret":1,"errcode":5,"errmsg":"private-upstream-response-secret"}`))
		case 2:
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"ret":0,"msgs":[],"get_updates_buf":"private-sync-cursor"}`))
		default:
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}
	}))
	defer server.Close()
	defer close(release)
	p := &Provider{}
	credentials, _ := json.Marshal(Credentials{BotToken: "private-bot-token", BaseURL: server.URL})
	if err := p.Start(context.Background(), provider.StartOptions{Credentials: credentials}); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	wait := func(state string) provider.Health {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			health := p.Health()
			if health.State == state {
				return health
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("poll did not reach state %s", state)
		return provider.Health{}
	}
	failed := wait("retrying")
	if failed.LastPollErrorAt == 0 || failed.LastPollErrorCode != "upstream" || failed.ConsecutiveFailures != 1 {
		t.Fatalf("missing failure diagnostic: %+v", failed)
	}
	recovered := wait("healthy")
	if recovered.LastPollSuccessAt == 0 || recovered.ConsecutiveFailures != 0 || recovered.LastPollErrorAt != failed.LastPollErrorAt {
		t.Fatalf("missing recovery diagnostic: %+v", recovered)
	}
	data, _ := json.Marshal(recovered)
	for _, secret := range []string{"private-upstream-response-secret", "private-sync-cursor", "private-bot-token"} {
		if strings.Contains(logs.String()+string(data), secret) {
			t.Fatalf("poll diagnostic leaked %s", secret)
		}
	}
}

func TestHealthCanBeReadWhilePollingChanges(t *testing.T) {
	p := &Provider{}
	p.status.Store("connected")
	p.resetHealth()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				p.pollFailed("transport")
				p.pollSucceeded()
				_ = p.Health()
			}
		}()
	}
	wg.Wait()
	p.status.Store("session_expired")
	if p.Health().State != "session_expired" {
		t.Fatal("expired session reported healthy")
	}
}
