package safehttp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRejectInternalDestinations(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1", "http://127.1", "http://[::1]", "http://[::ffff:127.0.0.1]",
		"http://10.0.0.1", "https://192.168.1.1", "http://172.16.0.1", "http://169.254.169.254",
		"http://100.64.0.1", "http://198.18.0.1", "http://localhost.", "http://test.localhost",
		"http://test.local", "http://metadata.google.internal", "file:///etc/passwd", "http://user:pass@example.com",
	} {
		t.Run(raw, func(t *testing.T) {
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := ValidateURL(u); err != nil {
				return
			}
			// Non-canonical numeric addresses must also fail at resolution/dial time.
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			conn, err := dialPublic(ctx, "tcp", u.Hostname()+":80")
			if err == nil {
				conn.Close()
				t.Fatal("internal destination was dialed")
			}
		})
	}
	for _, raw := range []string{"https://example.com/path", "http://8.8.8.8", "https://[2606:4700:4700::1111]"} {
		u, _ := url.Parse(raw)
		if err := ValidateURL(u); err != nil {
			t.Errorf("public URL %s: %v", raw, err)
		}
	}
}

func TestClientNeverReachesLoopback(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	resp, err := NewClient(time.Second).Post(srv.URL, "application/json", strings.NewReader(`{"app_token":"secret"}`))
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || calls.Load() != 0 {
		t.Fatalf("private callback reached server: calls=%d err=%v", calls.Load(), err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientDoesNotForwardRedirects(t *testing.T) {
	client := NewClient(time.Second)
	calls := 0
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"https://other.example/collect"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	resp, err := client.Post("https://public.example/install", "application/json", strings.NewReader(`{"app_token":"secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if calls != 1 || resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatal("installation credentials were forwarded through redirect")
	}
}
