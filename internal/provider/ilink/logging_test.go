package ilink

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/provider"
	sdk "github.com/openilink/openilink-sdk-go"
)

type logTestDoer func(*http.Request) (*http.Response, error)

func (f logTestDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestSendKeepsContextOnWireButOutOfLogs(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	const secret = "sensitive-user-context"
	called := false
	client := sdk.NewClient("fake-bot-credential", sdk.WithHTTPClient(logTestDoer(func(r *http.Request) (*http.Response, error) {
		called = true
		var body struct {
			Msg struct {
				Context string `json:"context_token"`
			} `json:"msg"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Msg.Context != secret {
			t.Fatal("message context was lost")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ret":0}`))}, nil
	})))
	p := &Provider{client: client}
	if _, err := p.Send(context.Background(), provider.OutboundMessage{Recipient: "test-recipient", ContextToken: secret, Text: "test"}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("send did not reach protocol client")
	}
	if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), "fake-bot-credential") {
		t.Fatal("credentials leaked in send log")
	}
	if !strings.Contains(logs.String(), `"has_context":true`) {
		t.Fatal("missing safe context-presence diagnostic")
	}
}
