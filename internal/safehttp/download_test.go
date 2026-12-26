package safehttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDownloadRedirectsRemainPublicAndDropCredentials(t *testing.T) {
	for _, target := range []string{"http://127.0.0.1/metadata", "https://next.example/media"} {
		client := NewDownloadClient(time.Second)
		calls := 0
		client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return &http.Response{StatusCode: 302, Header: http.Header{"Location": {target}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
			}
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Fatal("redirect leaked credentials")
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("media")), Request: r}, nil
		})
		req, _ := http.NewRequest(http.MethodGet, "https://public.example/media", nil)
		req.Header.Set("Authorization", "secret")
		req.Header.Set("Cookie", "secret")
		resp, err := client.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		if strings.Contains(target, "127.0.0.1") {
			if err == nil || calls != 1 {
				t.Fatal("download redirected to a private destination")
			}
		} else if err != nil || calls != 2 {
			t.Fatal("public download redirect failed", err)
		}
	}
}

type brokenReader struct{}

func (brokenReader) Read(p []byte) (int, error) {
	return copy(p, "partial"), errors.New("interrupted read")
}

func TestDownloadNeverReturnsPartialOrOversizedData(t *testing.T) {
	for _, body := range []io.Reader{strings.NewReader("too much data"), brokenReader{}} {
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, ContentLength: -1, Header: make(http.Header), Body: io.NopCloser(body)}, nil
		})}
		data, _, err := DownloadWithClient(context.Background(), client, "https://public.example/media", 5)
		if err == nil || data != nil {
			t.Fatal("unsafe partial media returned")
		}
	}
}

func TestTransportErrorDoesNotExposeSignedURL(t *testing.T) {
	secret := "https://user:password@example.com/private-token?signature=secret"
	err := WithoutURL(&url.Error{Op: "Get", URL: secret, Err: context.DeadlineExceeded})
	if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "signature") || strings.Contains(err.Error(), "password") {
		t.Fatal("error exposed URL credentials or lost its cause")
	}
	if Host(secret) != "example.com" {
		t.Fatal("safe destination diagnostic exposed extra URL components")
	}
}
