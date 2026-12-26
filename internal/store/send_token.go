package store

import "errors"

var ErrSendTokenExists = errors.New("bot already has a send token")

// HTTPSendScopePrefix namespaces durable job receipts by the issuing token.
const HTTPSendScopePrefix = "http:"

// SendToken stores the digest and display suffix only. The plaintext token
// exists only when issued and must never be recovered from storage.
type SendToken struct {
	BotID     string
	UserID    string
	Hash      string `json:"-"`
	Suffix    string
	CreatedAt int64
}

type SendTokenStore interface {
	GetSendToken(botID string) (*SendToken, error)
	FindSendToken(hash string) (*SendToken, error)
	PutSendToken(t *SendToken, replace bool) error
	DeleteSendToken(botID string) error
}
