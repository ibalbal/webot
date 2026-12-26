// Package messaging applies the shared outbound policy before provider calls.
package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

const ContextMaxAge = 24 * time.Hour
const MaxMediaBytes = 20 << 20

var (
	ErrInvalidMessage    = errors.New("invalid message")
	ErrMediaTooLarge     = errors.New("media exceeds 20 MiB")
	ErrRecipientRequired = errors.New("recipient is required")
	ErrContextRequired   = errors.New("no fresh context for recipient; send a WeChat message to the bot first")
	ErrNotConnected      = errors.New("bot is not connected")
	ErrSessionExpired    = errors.New("bot session expired; rebind the bot")
	ErrStore             = errors.New("cannot load send context")
	ErrRateLimited       = errors.New("bot send rate exceeded")
)

// ResolveOutbound never trusts a caller-supplied iLink context. Contexts are
// obtained from recent inbound messages for this bot and this exact recipient.
func ResolveOutbound(ctx context.Context, s store.Store, botID, status string, msg provider.OutboundMessage) (provider.OutboundMessage, error) {
	if err := ctx.Err(); err != nil {
		return msg, err
	}
	if len(msg.Data) > MaxMediaBytes {
		return msg, ErrMediaTooLarge
	}
	if len(msg.Data) == 0 && strings.TrimSpace(msg.Text) == "" {
		return msg, fmt.Errorf("%w: content is empty", ErrInvalidMessage)
	}
	if len(msg.Data) > 0 && msg.FileName == "" {
		return msg, fmt.Errorf("%w: filename is required for media", ErrInvalidMessage)
	}
	b, err := s.GetBot(botID)
	if err != nil {
		return msg, ErrStore
	}
	if b.Provider != "ilink" {
		if msg.ContextToken == "" {
			msg.ContextToken = s.GetLatestContextToken(botID)
		}
		return msg, nil
	}
	if status == "session_expired" {
		return msg, ErrSessionExpired
	}
	if status != "connected" {
		return msg, ErrNotConnected
	}
	if msg.Recipient == "" {
		var credentials struct {
			UserID string `json:"ilink_user_id"`
		}
		if json.Unmarshal(b.Credentials, &credentials) != nil || credentials.UserID == "" {
			return msg, ErrRecipientRequired
		}
		msg.Recipient = credentials.UserID
	}
	msg.ContextToken, err = s.GetRecipientContextToken(botID, msg.Recipient, ContextMaxAge)
	if err != nil {
		return msg, ErrStore
	}
	if msg.ContextToken == "" {
		return msg, ErrContextRequired
	}
	return msg, nil
}

// Guard protects direct provider.Send calls made by app replies, AI, webhooks,
// reminders, and future entry points, as well as the HTTP/MCP/WS handlers.
func Guard(p provider.Provider, s store.Store, botID string) provider.Provider {
	return &guardedProvider{Provider: p, store: s, botID: botID}
}

type guardedProvider struct {
	provider.Provider
	store store.Store
	botID string
}

func (p *guardedProvider) Health() provider.Health {
	if reporter, ok := p.Provider.(provider.HealthReporter); ok {
		return reporter.Health()
	}
	return provider.Health{State: "unavailable"}
}

func (p *guardedProvider) Send(ctx context.Context, msg provider.OutboundMessage) (string, error) {
	resolved, err := ResolveOutbound(ctx, p.store, p.botID, p.Status(), msg)
	if err != nil {
		return "", fmt.Errorf("%w: %w", provider.ErrSendNotStarted, err)
	}
	limiter, ok := p.store.(store.SendRateStore)
	if !ok {
		return "", fmt.Errorf("%w: %w", provider.ErrSendNotStarted, ErrStore)
	}
	budgetCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	allowed, err := limiter.AcquireSendPermit(budgetCtx, p.botID)
	cancel()
	if err != nil {
		return "", fmt.Errorf("%w: %w", provider.ErrSendNotStarted, ErrStore)
	}
	if !allowed {
		return "", fmt.Errorf("%w: %w", provider.ErrSendNotStarted, ErrRateLimited)
	}
	return p.Provider.Send(ctx, resolved)
}
