// Package upstream bridges the opencode2api gateway to the ocproxy node pool.
package upstream

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/zhuweiyou/ocproxy/internal/model"
	"github.com/zhuweiyou/ocproxy/internal/proxypool"
	api "opencode2api/pkg/ocproxy"
)

const defaultResponseHeaderTimeout = 300 * time.Second

// NewClients returns the regular and Bun-shaped clients used by the synthetic
// proxy entry injected into opencode2api. Both clients select a node from pool
// for every attempt and retry on 403/429/5xx.
func NewClients(pool *proxypool.Pool, connectTimeout time.Duration) (*http.Client, *http.Client) {
	rejectRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	regular := &http.Client{
		Transport:     &roundTripper{pool: pool, bun: false, connectTimeout: connectTimeout},
		CheckRedirect: rejectRedirect,
	}
	bun := &http.Client{
		Transport:     &roundTripper{pool: pool, bun: true, connectTimeout: connectTimeout},
		CheckRedirect: rejectRedirect,
	}
	return regular, bun
}

type roundTripper struct {
	pool           *proxypool.Pool
	bun            bool
	connectTimeout time.Duration
}

func (t *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}

	attempts := t.pool.Retry()
	var lastErr error
	var lastResponse *http.Response
	for attempt := 0; attempt < attempts; attempt++ {
		node, err := t.pool.Take(req.Context())
		if err != nil {
			return nil, err
		}
		attemptRequest := cloneRequest(req, body)
		response, err := t.do(node, attemptRequest)
		t.pool.RecordCall(node)
		if err != nil {
			t.pool.Report(node, http.StatusBadGateway)
			lastErr = err
			continue
		}
		t.pool.Report(node, response.StatusCode)
		switch {
		case response.StatusCode >= 200 && response.StatusCode < 300:
			return response, nil
		case response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500:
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
		lastErr = fmt.Errorf("ocproxy: no usable upstream node")
	}
	return nil, lastErr
}

func (t *roundTripper) do(node model.Dialer, req *http.Request) (*http.Response, error) {
	connectTimeout := t.connectTimeout
	if connectTimeout <= 0 {
		connectTimeout = 10 * time.Second
	}
	if t.bun {
		transport, err := api.NewBunRoundTripper(node.Dial, connectTimeout, defaultResponseHeaderTimeout)
		if err != nil {
			return nil, err
		}
		return transport.RoundTrip(req)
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
}

func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	defer req.Body.Close()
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
