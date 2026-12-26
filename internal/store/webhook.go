package store

import (
	"encoding/json"
	"errors"
)

var ErrWebhookLimit = errors.New("webhook subscription limit reached")

type Webhook struct {
	ID        string   `json:"id"`
	BotID     string   `json:"bot_id"`
	URL       string   `json:"url"`
	Events    []string `json:"events"`
	Enabled   bool     `json:"enabled"`
	CreatedAt int64    `json:"created_at"`
	Secret    string   `json:"-"`
}

type WebhookDelivery struct {
	ID            string          `json:"id"`
	EventID       string          `json:"event_id"`
	Event         string          `json:"event"`
	Status        string          `json:"status"`
	Attempts      int             `json:"attempts"`
	HTTPStatus    int             `json:"http_status"`
	CreatedAt     int64           `json:"created_at"`
	UpdatedAt     int64           `json:"updated_at"`
	NextAttemptAt int64           `json:"next_attempt_at"`
	BotID         string          `json:"-"`
	URL           string          `json:"-"`
	Secret        string          `json:"-"`
	Data          json.RawMessage `json:"-"`
}

type WebhookStore interface {
	CreateWebhook(userID string, h *Webhook) error
	ListWebhooks(botID string) ([]Webhook, error)
	SetWebhookEnabled(botID, id string, enabled bool) error
	DeleteWebhook(botID, id string) error
	WebhookDeliveries(botID, id string) ([]WebhookDelivery, error)
	ClaimWebhook(now int64) (*WebhookDelivery, error)
	FinishWebhook(d *WebhookDelivery, now int64, statusCode int) error
	CleanupWebhooks(now int64) error
}
