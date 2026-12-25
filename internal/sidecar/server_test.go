package sidecar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zhuweiyou/freellm/internal/model"
)

type fakeInstance struct {
	shutdown bool
	err      error
}

func (i *fakeInstance) Shutdown()    { i.shutdown = true }
func (i *fakeInstance) Error() error { return i.err }

type fakeFactory struct {
	started   []Spec
	instances []*fakeInstance
	last      *fakeInstance
	models    []model.ModelInfo
	channel   string
}

func (f *fakeFactory) Start(_ context.Context, spec Spec) (Instance, error) {
	f.started = append(f.started, spec)
	inst := &fakeInstance{}
	f.instances = append(f.instances, inst)
	f.last = inst
	return inst, nil
}

func (f *fakeFactory) Models(channel string) ([]model.ModelInfo, error) {
	f.channel = channel
	return f.models, nil
}

func TestServerHealthIsPublicAndInstancesRequireKey(t *testing.T) {
	server := NewServer(context.Background(), "control-key", &fakeFactory{})
	handler := server.Handler()

	health := httptest.NewRecorder()
	handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("health status = %d", health.Code)
	}

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/instances", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}
}

func TestServerCreateListRemove(t *testing.T) {
	factory := &fakeFactory{}
	server := NewServer(context.Background(), "control-key", factory)
	handler := server.Handler()

	body := `{"channel":"kilo","subscription":"https://example.com/sub.yaml","strategy":"round-robin"}`
	create := httptest.NewRequest(http.MethodPost, "/instances", strings.NewReader(body))
	create.Header.Set("x-magpie-key", "control-key")
	createRecorder := httptest.NewRecorder()
	handler.ServeHTTP(createRecorder, create)
	if createRecorder.Code != http.StatusOK {
		t.Fatalf("create status = %d body=%s", createRecorder.Code, createRecorder.Body.String())
	}
	var created InstanceResponse
	if err := json.Unmarshal(createRecorder.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Channel != "kilo" || created.Strategy != model.StrategyRoundRobin || created.ID == "" || created.Port == 0 {
		t.Fatalf("created response = %+v", created)
	}
	if created.ActiveProbeInterval != "30m0s" {
		t.Fatalf("created active_probe_interval = %q, want 30m0s", created.ActiveProbeInterval)
	}
	if len(factory.started) != 1 || factory.started[0].Strategy != model.StrategyRoundRobin || factory.started[0].ActiveProbeInterval != 30*time.Minute {
		t.Fatalf("factory specs = %+v", factory.started)
	}

	list := httptest.NewRequest(http.MethodGet, "/instances", nil)
	list.Header.Set("x-magpie-key", "control-key")
	listRecorder := httptest.NewRecorder()
	handler.ServeHTTP(listRecorder, list)
	if listRecorder.Code != http.StatusOK || !strings.Contains(listRecorder.Body.String(), created.ID) {
		t.Fatalf("list status = %d body=%s", listRecorder.Code, listRecorder.Body.String())
	}

	remove := httptest.NewRequest(http.MethodDelete, "/instances/"+created.ID, nil)
	remove.Header.Set("x-magpie-key", "control-key")
	removeRecorder := httptest.NewRecorder()
	handler.ServeHTTP(removeRecorder, remove)
	if removeRecorder.Code != http.StatusOK {
		t.Fatalf("remove status = %d", removeRecorder.Code)
	}
	if !factory.last.shutdown {
		t.Fatal("instance was not shut down")
	}
}

func TestServerRejectsUnknownChannel(t *testing.T) {
	server := NewServer(context.Background(), "control-key", &fakeFactory{})
	req := httptest.NewRequest(http.MethodPost, "/instances", strings.NewReader(`{"channel":"unknown","subscription":"x","strategy":"fill-first"}`))
	req.Header.Set("x-magpie-key", "control-key")
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestServerActiveProbeInterval(t *testing.T) {
	factory := &fakeFactory{}
	server := NewServer(context.Background(), "control-key", factory)
	handler := server.Handler()
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/instances", strings.NewReader(body))
		req.Header.Set("x-magpie-key", "control-key")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	rec := post(`{"channel":"opencode","subscription":"https://example.com/sub.yaml","strategy":"fill-first","active_probe_interval":"1h"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created InstanceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ActiveProbeInterval != "1h0m0s" {
		t.Fatalf("response active_probe_interval = %q, want 1h0m0s", created.ActiveProbeInterval)
	}
	if len(factory.started) != 1 || factory.started[0].ActiveProbeInterval != time.Hour {
		t.Fatalf("factory specs = %+v", factory.started)
	}

	// Changing the interval replaces the existing instance.
	rec = post(`{"channel":"opencode","subscription":"https://example.com/sub.yaml","strategy":"fill-first","active_probe_interval":"0s"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("replace status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(factory.started) != 2 || factory.started[1].ActiveProbeInterval != 0 {
		t.Fatalf("factory specs after change = %+v", factory.started)
	}
	if len(factory.instances) != 2 || !factory.instances[0].shutdown {
		t.Fatal("previous instance was not shut down")
	}

	// Omitted field keeps the default (30m) for older plugins.
	rec = post(`{"channel":"opencode","subscription":"https://example.com/other.yaml","strategy":"fill-first"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("default status = %d body=%s", rec.Code, rec.Body.String())
	}
	if factory.started[len(factory.started)-1].ActiveProbeInterval != 30*time.Minute {
		t.Fatalf("default interval spec = %+v", factory.started[len(factory.started)-1])
	}

	// Invalid durations are rejected before an instance starts.
	before := len(factory.started)
	rec = post(`{"channel":"opencode","subscription":"https://example.com/bad.yaml","strategy":"fill-first","active_probe_interval":"oops"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid interval status = %d, want 400", rec.Code)
	}
	if len(factory.started) != before {
		t.Fatalf("invalid interval started %d instance(s)", len(factory.started)-before)
	}

	// Explicit empty string means off (0s), matching the plugin's custom prompt.
	rec = post(`{"channel":"opencode","subscription":"https://example.com/empty.yaml","strategy":"fill-first","active_probe_interval":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty interval status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := factory.started[len(factory.started)-1].ActiveProbeInterval; got != 0 {
		t.Fatalf("empty interval spec = %s, want 0", got)
	}
}

func TestServerModelsDoNotNeedAnInstance(t *testing.T) {
	factory := &fakeFactory{models: []model.ModelInfo{{ID: "big-pickle", Name: "big-pickle"}}}
	server := NewServer(context.Background(), "control-key", factory)
	handler := server.Handler()

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/models?channel=opencode", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want 401", unauthorized.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/models?channel=opencode", nil)
	req.Header.Set("x-magpie-key", "control-key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if factory.channel != "opencode" || !strings.Contains(rec.Body.String(), `"big-pickle"`) {
		t.Fatalf("channel = %q body = %s", factory.channel, rec.Body.String())
	}
	if len(factory.started) != 0 {
		t.Fatalf("models endpoint started %d instances", len(factory.started))
	}

	bad := httptest.NewRequest(http.MethodGet, "/models?channel=unknown", nil)
	bad.Header.Set("x-magpie-key", "control-key")
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("bad channel status = %d, want 400", badRec.Code)
	}
}
