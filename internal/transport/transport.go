package transport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
)

const defaultResponseHeaderTimeout = 300 * time.Second

// NodePool is the narrow contract a channel needs from the proxy pool. The
// pool module implements it structurally; channels never import proxypool.
type NodePool interface {
	Retry() int
	Take(ctx context.Context, channel string) (model.Dialer, error)
	RecordCall(model.Dialer)
	Report(node model.Dialer, channel string, status int)
}

// AttemptFunc performs one HTTP attempt through a selected node.
type AttemptFunc func(ctx context.Context, node model.Dialer, req *http.Request) (*http.Response, error)

// NewHTTPClient builds a node-aware HTTP client with the same retry policy used
// by all channels: 403/429/5xx switch nodes and retry, other statuses pass through.
func NewHTTPClient(pool NodePool, connectTimeout time.Duration, channel string) *http.Client {
	return &http.Client{
		Transport: &nodeRoundTripper{pool: pool, connectTimeout: connectTimeout, channel: channel},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type nodeRoundTripper struct {
	pool           NodePool
	connectTimeout time.Duration
	channel        string
}

func (t *nodeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return Do(t.pool, req, t.channel, func(_ context.Context, node model.Dialer, req *http.Request) (*http.Response, error) {
		connectTimeout := t.connectTimeout
		if connectTimeout <= 0 {
			connectTimeout = 10 * time.Second
		}
		transport := &http.Transport{
			DialContext:           node.Dial,
			TLSHandshakeTimeout:   connectTimeout,
			ResponseHeaderTimeout: defaultResponseHeaderTimeout,
			IdleConnTimeout:       120 * time.Second,
			MaxIdleConnsPerHost:   8,
			ForceAttemptHTTP2:     true,
		}
		return transport.RoundTrip(req)
	})
}

// Do runs one request across up to pool.Retry() nodes. The request body is
// buffered once so every retry gets a fresh reader.
func Do(pool NodePool, req *http.Request, channel string, attempt AttemptFunc) (*http.Response, error) {
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}

	attempts := pool.Retry()
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	var lastResponse *http.Response
	for i := 0; i < attempts; i++ {
		node, err := pool.Take(req.Context(), channel)
		if err != nil {
			return nil, err
		}
		response, err := attempt(req.Context(), node, cloneRequest(req, body))
		pool.RecordCall(node)
		if err != nil {
			pool.Report(node, channel, http.StatusBadGateway)
			lastErr = err
			continue
		}
		pool.Report(node, channel, response.StatusCode)
		switch {
		case response.StatusCode >= 200 && response.StatusCode < 300:
			return response, nil
		case response.StatusCode == http.StatusForbidden ||
			response.StatusCode == http.StatusTooManyRequests ||
			response.StatusCode >= 500:
			drain(response)
			lastResponse = response
			continue
		default:
			return response, nil
		}
	}
	if lastResponse != nil {
		return lastResponse, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("freellm: no usable upstream node")
	}
	return nil, lastErr
}

func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	defer func() { _ = req.Body.Close() }()
	return io.ReadAll(req.Body)
}

func cloneRequest(req *http.Request, body []byte) *http.Request {
	clone := req.Clone(req.Context())
	if body != nil {
		clone.Body = io.NopCloser(bytes.NewReader(body))
		clone.ContentLength = int64(len(body))
		clone.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(body)), nil
		}
	}
	return clone
}

func drain(response *http.Response) {
	if response == nil || response.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	_ = response.Body.Close()
}
