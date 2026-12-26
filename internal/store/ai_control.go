package store

import "encoding/json"

// AIControlStore provides an atomic, versioned snapshot for the single-instance
// AI control service. It deliberately does not reuse message-send job storage.
type AIControlStore interface {
	LoadAIControlState() (int64, json.RawMessage, error)
	SaveAIControlState(expected int64, payload json.RawMessage) (bool, error)
}
