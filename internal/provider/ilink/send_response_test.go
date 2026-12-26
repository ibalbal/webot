package ilink

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openilink/openilink-hub/internal/provider"
)

func TestSendValidatesBusinessResponse(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		wantError  bool
	}{
		{"ret failure", `{"ret":-2,"errmsg":"prepare failed"}`, true},
		{"errcode failure", `{"errcode":-14}`, true},
		{"conflicting success", `{"ret":0,"errcode":-2}`, true},
		{"invalid json", `not-json`, true},
		{"array", `[]`, true},
		{"empty object", `{}`, true},
		{"explicit success", `{"ret":0}`, false},
		{"message id", `{"message_id":7524460383487901064}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stop := make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/getupdates") {
					select {
					case <-r.Context().Done():
					case <-stop:
					}
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer upstream.Close()
			defer close(stop)
			p := &Provider{}
			credentials, _ := json.Marshal(Credentials{BotToken: "fake-token", BaseURL: upstream.URL, ILinkUserID: "user"})
			if err := p.Start(context.Background(), provider.StartOptions{Credentials: credentials}); err != nil {
				t.Fatal(err)
			}
			defer p.Stop()
			_, err := p.Send(context.Background(), provider.OutboundMessage{Recipient: "user", ContextToken: "context", Text: "test"})
			if (err != nil) != tc.wantError {
				t.Fatalf("send err=%v; wantError=%v", err, tc.wantError)
			}
		})
	}
}
