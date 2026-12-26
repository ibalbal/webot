package store

import "io"

// Store is the aggregate interface for all storage operations.
type Store interface {
	UserStore
	BotStore
	MessageStore
	CredentialStore
	ConfigStore
	SessionStore
	SkillStore
	RouterSampleStore
	io.Closer
}
