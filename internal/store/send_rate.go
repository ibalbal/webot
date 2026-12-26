package store

import "context"

// SendRateStore shares the actual provider-call budget across server instances.
type SendRateStore interface {
	AcquireSendPermit(context.Context, string) (bool, error)
}
