// Package safehttp restricts outbound requests to public HTTP(S) destinations.
package safehttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var ErrResponseTooLarge = errors.New("response exceeds size limit")

// WithoutURL keeps transport diagnostics without logging signed paths, query
// strings, or URL credentials from net/http's *url.Error wrapper.
func WithoutURL(err error) error {
	var target *url.Error
	for errors.As(err, &target) {
		err = target.Err
		target = nil
	}
	return err
}

func Host(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func privateIP(ip net.IP) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	for _, cidr := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "fec0::/10", "2001:db8::/32"} {
		if netip.MustParsePrefix(cidr).Contains(addr) {
			return true
		}
	}
	return false
}

func ValidateURL(u *url.URL) error {
	if u == nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Opaque != "" {
		return fmt.Errorf("callback must use HTTP(S) without embedded credentials")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || host == "metadata.google.internal" || strings.Contains(host, "%") {
		return fmt.Errorf("callback destination is not public")
	}
	if ip := net.ParseIP(host); ip != nil && privateIP(ip) {
		return fmt.Errorf("callback destination is not public")
	}
	return nil
}

func dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve callback destination: %w", err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("callback destination has no address")
	}
	for _, ip := range ips {
		if privateIP(ip.IP) {
			return nil, fmt.Errorf("callback resolved to a non-public address")
		}
	}
	var last error
	for _, ip := range ips {
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

type publicTransport struct{ base http.RoundTripper }

func (t publicTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := ValidateURL(r.URL); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(r)
}

var transport = func() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = dialPublic
	t.TLSHandshakeTimeout = 5 * time.Second
	return publicTransport{base: t}
}()

func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		// Never forward installation credentials or signed events to redirects.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// NewDownloadClient follows public redirects for credential-free GET downloads.
// Every redirect and every dial is checked; callbacks use NewClient instead.
func NewDownloadClient(timeout time.Duration) *http.Client {
	c := NewClient(timeout)
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("too many download redirects")
		}
		if req.Method != http.MethodGet {
			return fmt.Errorf("only GET downloads may redirect")
		}
		if err := ValidateURL(req.URL); err != nil {
			return err
		}
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		req.Header.Del("X-API-Key")
		return nil
	}
	return c
}

func ReadBody(body io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("invalid response size limit")
	}
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrResponseTooLarge, maxBytes)
	}
	return data, nil
}

func Download(ctx context.Context, rawURL string, maxBytes int64) ([]byte, string, error) {
	return DownloadWithClient(ctx, NewDownloadClient(10*time.Second), rawURL, maxBytes)
}

func DownloadWithClient(ctx context.Context, client *http.Client, rawURL string, maxBytes int64) ([]byte, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", fmt.Errorf("invalid download URL")
	}
	if err := ValidateURL(u); err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", WithoutURL(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, "", fmt.Errorf("%w: %d bytes", ErrResponseTooLarge, maxBytes)
	}
	data, err := ReadBody(resp.Body, maxBytes)
	if err != nil {
		return nil, "", err
	}
	return data, strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]), nil
}
