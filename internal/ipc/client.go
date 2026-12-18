package ipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// ErrDaemonUnreachable indicates that kizukid is not listening on control.sock.
var ErrDaemonUnreachable = errors.New("kizukid daemon is unreachable")

// APIError represents a structured error response from kizukid.
type APIError struct {
	StatusCode int
	Detail     ErrorDetail
}

func (e *APIError) Error() string {
	if e.Detail.Hint != "" {
		return fmt.Sprintf("%s: %s (hint: %s)", e.Detail.Code, e.Detail.Message, e.Detail.Hint)
	}
	return fmt.Sprintf("%s: %s", e.Detail.Code, e.Detail.Message)
}

// Client communicates with kizukid over a Unix domain socket.
type Client struct {
	socketPath string
	httpClient *http.Client
}

// NewClient creates a Unix-socket HTTP client for socketPath.
func NewClient(socketPath string) *Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		socketPath: socketPath,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   10 * time.Second,
		},
	}
}

// DoJSON sends an HTTP/JSON request to the daemon and decodes the response into out (if non-nil).
func (c *Client) DoJSON(ctx context.Context, method, path string, in any, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w (%s): %v", ErrDaemonUnreachable, c.socketPath, err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		var env ErrorEnvelope
		if err := json.Unmarshal(respBytes, &env); err == nil && env.Error.Code != "" {
			return &APIError{StatusCode: resp.StatusCode, Detail: env.Error}
		}
		return fmt.Errorf("http %d: %s", resp.StatusCode, string(respBytes))
	}

	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}
