package transport

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/zhuweiyou/freellm/internal/model"
)

type fakeDialer string

func (d fakeDialer) Dial(context.Context, string, string) (net.Conn, error) { return nil, nil }
func (d fakeDialer) Label() string                                          { return string(d) }
func (d fakeDialer) Key() string                                            { return string(d) }

type fakePool struct {
	nodes            []model.Dialer
	retry            int
	taken            int
	reported         []int
	takenChannels    []string
	reportedChannels []string
}

func (p *fakePool) Retry() int { return p.retry }
func (p *fakePool) Take(_ context.Context, channel string) (model.Dialer, error) {
	p.takenChannels = append(p.takenChannels, channel)
	node := p.nodes[p.taken%len(p.nodes)]
	p.taken++
	return node, nil
}
func (p *fakePool) RecordCall(model.Dialer) {}
func (p *fakePool) Report(_ model.Dialer, channel string, status int) {
	p.reported = append(p.reported, status)
	p.reportedChannels = append(p.reportedChannels, channel)
}

func TestDoRetriesOnServerError(t *testing.T) {
	pool := &fakePool{
		nodes: []model.Dialer{fakeDialer("one"), fakeDialer("two")},
		retry: 2,
	}
	req, err := http.NewRequest(http.MethodGet, "http://upstream.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	response, err := Do(pool, req, model.ChannelKilo, func(_ context.Context, _ model.Dialer, _ *http.Request) (*http.Response, error) {
		attempts++
		if attempts == 1 {
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       io.NopCloser(strings.NewReader("temporary")),
				Header:     make(http.Header),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
			Header:     make(http.Header),
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
	if len(pool.reported) != 2 || pool.reported[0] != 500 || pool.reported[1] != 200 {
		t.Fatalf("reported = %v", pool.reported)
	}
	for i, ch := range append(pool.takenChannels, pool.reportedChannels...) {
		if ch != model.ChannelKilo {
			t.Fatalf("channel[%d] = %q, want %q", i, ch, model.ChannelKilo)
		}
	}
}

func TestDoDoesNotRetryClientError(t *testing.T) {
	pool := &fakePool{nodes: []model.Dialer{fakeDialer("one")}, retry: 3}
	req, err := http.NewRequest(http.MethodGet, "http://upstream.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	response, err := Do(pool, req, model.ChannelKilo, func(_ context.Context, _ model.Dialer, _ *http.Request) (*http.Response, error) {
		attempts++
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader("bad")),
			Header:     make(http.Header),
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusBadRequest || attempts != 1 {
		t.Fatalf("status=%d attempts=%d", response.StatusCode, attempts)
	}
}
