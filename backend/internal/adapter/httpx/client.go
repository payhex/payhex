package httpx

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/payhex/payhex/backend/internal/kit"
)

const maxResponseBytes = 4 << 20 // 4 MiB

// Client wraps a hardened net/http.Client for outbound adapter HTTP/JSON-RPC calls.
type Client struct {
	hc *http.Client
}

func New(timeout time.Duration, allowPrivate bool) *Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Client{hc: kit.NewSafeHTTPClient(timeout, allowPrivate)}
}

// HTTPClient returns the underlying SSRF-hardened *http.Client (used by go-ethereum rpc.WithHTTPClient).
func (c *Client) HTTPClient() *http.Client {
	return c.hc
}

func (c *Client) Do(ctx context.Context, method, endpoint string, headers map[string]string, body []byte) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return 0, nil, fmt.Errorf("build request: %s", kit.RedactSensitive(err.Error()))
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("http %s: %s", method, kit.RedactSensitive(err.Error()))
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("read response: %w", err)
	}
	return resp.StatusCode, data, nil
}
