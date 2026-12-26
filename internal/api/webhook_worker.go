package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/store"
)

type webhookEvent struct {
	ID        string          `json:"event_id"`
	Event     string          `json:"event"`
	BotID     string          `json:"bot_id"`
	CreatedAt int64           `json:"created_at"`
	Data      json.RawMessage `json:"data"`
}

// A zero status is a local or transport error. Never store/log a callback's
// response body, signed URL, raw transport error, or signature.
func postWebhook(ctx context.Context, client *http.Client, d *store.WebhookDelivery) int {
	if _, ok := webhookEndpoint(d.URL); !ok {
		return 0
	}
	body, err := json.Marshal(webhookEvent{d.EventID, d.Event, d.BotID, d.CreatedAt, d.Data})
	if err != nil {
		return 0
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return 0
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(d.Secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Webot-Event-Id", d.EventID)
	req.Header.Set("X-Webot-Timestamp", stamp)
	req.Header.Set("X-Webot-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (s *Server) RunWebhookWorker(ctx context.Context) {
	repo, ok := s.Store.(store.WebhookStore)
	if !ok {
		return
	}
	client := safehttp.NewClient(8 * time.Second)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 4)
	var cleanupAt int64
	for ctx.Err() == nil {
		now := time.Now().Unix()
		if now >= cleanupAt {
			if repo.CleanupWebhooks(now) != nil {
				slog.Error("webhook cleanup failed")
			}
			cleanupAt = now + 60
		}
		for free := cap(slots) - len(slots); free > 0 && ctx.Err() == nil; free-- {
			d, err := repo.ClaimWebhook(now)
			if err != nil {
				if !errors.Is(err, sql.ErrNoRows) {
					slog.Error("webhook claim failed")
				}
				break
			}
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				code := postWebhook(ctx, client, d)
				if repo.FinishWebhook(d, time.Now().Unix(), code) != nil {
					slog.Error("webhook completion failed", "delivery_id", d.ID)
				}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
