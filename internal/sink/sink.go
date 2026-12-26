package sink

import "github.com/openilink/openilink-hub/internal/provider"

// Delivery holds context for delivering an inbound message to a sink.
type Delivery struct {
	BotDBID       string
	Provider      provider.Provider
	Message       provider.InboundMessage
	SeqID         int64
	MsgType       string
	Content       string
	AIEnabled     bool
	AIModel       string
	TypingManaged bool
}

// Sink processes inbound messages.
type Sink interface {
	Name() string
	Handle(d Delivery)
}
