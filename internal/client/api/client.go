package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Timeouts.
const (
	ConnectTimeout  = 10 * time.Second
	RequestTimeout  = 30 * time.Second
	LongPollTimeout = 60 * time.Second
	maxResponse     = 8 << 20
)

// ErrInsecureURL is returned for a plain-HTTP server URL that is not on a
// loopback host when insecure mode is off.
var ErrInsecureURL = errors.New("api: server URL must use https (use --insecure to allow http)")

// NewTransport returns the HTTP transport shared by every client in a
// process: 10 s connect timeout, TLS 1.2 or newer.
func NewTransport() *http.Transport {
	return &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: ConnectTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: ConnectTimeout,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConnsPerHost: 4,
		ForceAttemptHTTP2:   true,
	}
}

// Client calls one relay. It is safe for concurrent use.
type Client struct {
	base  *url.URL
	hc    *http.Client
	token string
}

// Options configure New.
type Options struct {
	ServerURL string
	Insecure  bool              // allow http:// to a non-loopback host
	Token     string            // bearer token, may be empty
	Transport http.RoundTripper // shared transport; NewTransport() if nil
}

// New validates the server URL and returns a Client.
func New(opts Options) (*Client, error) {
	base, err := ParseServerURL(opts.ServerURL, opts.Insecure)
	if err != nil {
		return nil, err
	}
	rt := opts.Transport
	if rt == nil {
		rt = NewTransport()
	}
	return &Client{base: base, hc: &http.Client{Transport: rt}, token: opts.Token}, nil
}

// ParseServerURL checks that raw is an http(s) URL without query or
// fragment and that plain http is used only for loopback hosts unless
// insecure is set. It returns the URL without a trailing slash.
func ParseServerURL(raw string, insecure bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("%w: invalid server URL %q", proto.ErrInvalid, raw)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("%w: server URL must not contain credentials, a query or a fragment", proto.ErrInvalid)
	}
	if u.Scheme == "http" && !insecure && !isLoopback(u.Hostname()) {
		return nil, ErrInsecureURL
	}
	return u, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ServerURL returns the normalized server URL.
func (c *Client) ServerURL() string { return c.base.String() }

// WithToken returns a copy of c that sends token.
func (c *Client) WithToken(token string) *Client {
	cp := *c
	cp.token = token
	return &cp
}

// Error is an error response from the relay. errors.Is matches the proto
// sentinel for its code.
type Error struct {
	Status  int
	Code    string
	Message string
}

// Error implements error.
func (e *Error) Error() string { return e.Message }

// Unwrap returns the proto sentinel for the code.
func (e *Error) Unwrap() error { return proto.ErrFor(e.Code) }

// do sends a request and decodes a JSON response into out (if non-nil).
func (c *Client) do(ctx context.Context, method, path string, timeout time.Duration, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, rd)
	if err != nil {
		return fmt.Errorf("api: build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return transportError(ctx, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return transportError(ctx, err)
	}
	if resp.StatusCode >= 300 {
		return decodeError(resp.StatusCode, data)
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: malformed server response", proto.ErrInternal)
	}
	return nil
}

// transportError reports caller cancellation as is and anything else
// (refused connection, DNS, TLS, timeout) as proto.ErrUnreachable.
func transportError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("%w: %v", proto.ErrUnreachable, err)
}

func decodeError(status int, data []byte) error {
	var er proto.ErrorResponse
	if err := json.Unmarshal(data, &er); err != nil || er.Error.Code == "" {
		code := proto.CodeInternal
		if status == http.StatusNotFound {
			code = proto.CodeNotFound
		}
		return &Error{Status: status, Code: code, Message: fmt.Sprintf("server returned HTTP %d", status)}
	}
	return &Error{Status: status, Code: er.Error.Code, Message: er.Error.Message}
}
