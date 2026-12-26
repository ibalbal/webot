package provider

// Health reports safe, process-local transport diagnostics. Timestamps are Unix
// seconds, and zero means no observation yet. It never contains protocol data.
type Health struct {
	State               string `json:"state"`
	StartedAt           int64  `json:"started_at"`
	LastPollSuccessAt   int64  `json:"last_poll_success_at"`
	LastPollErrorAt     int64  `json:"last_poll_error_at"`
	LastPollErrorCode   string `json:"last_poll_error_code,omitempty"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
}

// HealthReporter is optional: providers without diagnostics remain compatible.
type HealthReporter interface {
	Health() Health
}
