// Package opencode bridges the opencode2api gateway to a node pool through a
// narrow transport contract. It never imports the proxypool package.
package opencode

import (
	"context"
	"net/http"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
	"github.com/zhuweiyou/freellm/internal/transport"
	api "opencode2api/pkg/ocproxy"
)

const defaultResponseHeaderTimeout = 300 * time.Second

// NewClients returns the regular and Bun-shaped clients used by the synthetic
// proxy entry injected into opencode2api.
func NewClients(pool transport.NodePool, connectTimeout time.Duration) (*http.Client, *http.Client) {
	rejectRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	regular := transport.NewHTTPClient(pool, connectTimeout, model.ChannelOpencode)
	return regular, &http.Client{
		Transport:     &bunRoundTripper{pool: pool, connectTimeout: connectTimeout},
		CheckRedirect: rejectRedirect,
	}
}

type bunRoundTripper struct {
	pool           transport.NodePool
	connectTimeout time.Duration
}

func (t *bunRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport.Do(t.pool, req, model.ChannelOpencode, func(_ context.Context, node model.Dialer, req *http.Request) (*http.Response, error) {
		connectTimeout := t.connectTimeout
		if connectTimeout <= 0 {
			connectTimeout = 10 * time.Second
		}
		tr, err := api.NewBunRoundTripper(node.Dial, connectTimeout, defaultResponseHeaderTimeout)
		if err != nil {
			return nil, err
		}
		return tr.RoundTrip(req)
	})
}
