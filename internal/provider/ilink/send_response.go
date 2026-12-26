package ilink

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/openilink/openilink-hub/internal/provider"
)

// The SDK currently checks only HTTP status for sendmessage. We must also
// validate the iLink result before reporting acceptance or saving a sent message.
type sendResponseClient struct{ client *http.Client }

func (c sendResponseClient) Do(r *http.Request) (*http.Response, error) {
	resp, err := c.client.Do(r)
	if err != nil || !strings.HasSuffix(r.URL.Path, "/ilink/bot/sendmessage") {
		return resp, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ilink send: HTTP %d", resp.StatusCode)
	}
	const maxResponse = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("ilink send: read response: %w", err)
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("ilink send: response exceeds 64 KiB")
	}
	if err := validateSendResponse(body); err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

func validateSendResponse(body []byte) error {
	var result map[string]json.RawMessage
	if err := json.Unmarshal(body, &result); err != nil || result == nil {
		return fmt.Errorf("ilink send: invalid response")
	}
	confirmed := false
	for _, field := range []string{"ret", "errcode"} {
		if raw, ok := result[field]; ok {
			var code int64
			if bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, &code) != nil {
				return fmt.Errorf("ilink send: invalid %s", field)
			}
			if code != 0 {
				// Never include the raw response: upstream errors may echo credentials.
				return fmt.Errorf("%w: ilink %s=%d", provider.ErrSendRejected, field, code)
			}
			confirmed = true
		}
	}
	// Some successful iLink responses contain only a 64-bit message_id.
	if raw, ok := result["message_id"]; ok {
		var id uint64
		if json.Unmarshal(raw, &id) != nil || id == 0 {
			return fmt.Errorf("ilink send: invalid message_id")
		}
		confirmed = true
	}
	if !confirmed {
		return fmt.Errorf("ilink send: missing result code or message_id")
	}
	return nil
}
