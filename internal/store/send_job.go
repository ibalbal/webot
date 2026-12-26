package store

import (
	"encoding/json"
	"errors"
)

var ErrSendQueueFull = errors.New("bot send queue is full")

// SendJob holds a durable receipt, or a queued request awaiting execution.
// Payload is erased on completion; keys are hashed and scoped to an installation.
type SendJob struct {
	ID, InstallationID, BotID, KeyHash, Fingerprint          string
	Payload                                                  json.RawMessage
	Status, Owner                                            string
	Attempts, HTTPStatus                                     int
	Response                                                 json.RawMessage
	CreatedAt, AvailableAt, ExpiresAt, LeaseUntil, UpdatedAt int64
}

// SendJobStore is optional so the upstream in-memory demo store remains usable.
type SendJobStore interface {
	ReserveSendJob(*SendJob) (*SendJob, bool, error)
	GetSendJob(string) (*SendJob, error)
	FindSendJob(installationID, keyHash string) (*SendJob, error)
	ListSendJobs(botID, status string, beforeTime int64, beforeID string, limit int) ([]SendJob, error)
	DueSendJobs(int64, int) ([]SendJob, error)
	ClaimSendJob(id, owner string, now, leaseUntil int64) (bool, error)
	MarkSendJobSending(id, owner string, now int64) (bool, error)
	TouchSendJob(id, owner string, now, leaseUntil int64) (bool, error)
	FinishSendJob(id, owner, status string, code int, response json.RawMessage, availableAt, now int64) (bool, error)
	RecoverSendJobs(now int64) error
}
