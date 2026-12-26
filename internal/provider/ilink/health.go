package ilink

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
	sdk "github.com/openilink/openilink-sdk-go"
)

func pollErrorCode(err error) string {
	var httpErr *sdk.HTTPError
	if errors.As(err, &httpErr) {
		return "upstream"
	}
	var apiErr *sdk.APIError
	if errors.As(err, &apiErr) {
		if apiErr.IsSessionExpired() {
			return "session_expired"
		}
		return "upstream"
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	return "transport"
}

// The SDK converts client-side timeouts into empty successful-looking replies.
// Only responses carrying actual HTTP metadata prove official reachability.
func (p *Provider) observePollResponse(resp *sdk.GetUpdatesResp) bool {
	if resp == nil || resp.RawResponse() == nil {
		p.pollFailed("timeout")
		return false
	}
	p.pollSucceeded()
	return true
}

func (p *Provider) resetHealth() {
	p.healthMu.Lock()
	p.health = provider.Health{StartedAt: time.Now().Unix()}
	p.healthMu.Unlock()
}

func (p *Provider) pollSucceeded() {
	p.healthMu.Lock()
	p.health.LastPollSuccessAt = time.Now().Unix()
	p.health.ConsecutiveFailures = 0
	p.healthMu.Unlock()
}

func (p *Provider) pollFailed(code string) {
	p.healthMu.Lock()
	p.health.LastPollErrorAt = time.Now().Unix()
	p.health.LastPollErrorCode = code
	p.health.ConsecutiveFailures++
	p.healthMu.Unlock()
}

func (p *Provider) Health() provider.Health {
	p.healthMu.RLock()
	health := p.health
	p.healthMu.RUnlock()
	switch status := p.Status(); {
	case status == "session_expired":
		health.State = "session_expired"
	case status != "connected":
		health.State = status
	case health.ConsecutiveFailures > 0:
		health.State = "retrying"
	case health.LastPollSuccessAt == 0:
		health.State = "waiting"
	default:
		health.State = "healthy"
	}
	return health
}
