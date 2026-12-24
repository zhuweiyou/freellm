package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

var (
	probeSessionPattern = regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
	probeProjectPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func TestActiveProbeRequestShape(t *testing.T) {
	probe := NewActiveProbe("https://opencode.ai/inference")
	req, err := probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", req.Method)
	}
	if got := req.URL.String(); got != "https://opencode.ai/inference/openai/v1/chat/completions" {
		t.Errorf("url = %s", got)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer public" {
		t.Errorf("authorization = %q", got)
	}
	ua := req.Header.Get("User-Agent")
	if !strings.HasPrefix(ua, "opencode/latest/") || !strings.HasSuffix(ua, "/cli") {
		t.Errorf("user-agent = %q, want opencode/latest/.../cli", ua)
	}
	if got := req.Header.Get("x-opencode-client"); got != "cli" {
		t.Errorf("x-opencode-client = %q", got)
	}
	session := req.Header.Get("x-opencode-session")
	if !probeSessionPattern.MatchString(session) {
		t.Errorf("x-opencode-session = %q, want canonical ses_ shape", session)
	}
	for _, key := range []string{"x-opencode-session-id", "x-session-affinity", "X-Session-Id"} {
		if got := req.Header.Get(key); got != session {
			t.Errorf("%s = %q, want the session id %q", key, got, session)
		}
	}
	if got := req.Header.Get("x-opencode-project"); !probeProjectPattern.MatchString(got) {
		t.Errorf("x-opencode-project = %q, want 40 hex characters", got)
	}
	if got := req.Header.Get("x-opencode-request"); got != "" {
		t.Errorf("x-opencode-request = %q, want none on the v2 lane", got)
	}

	body, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["model"] != "big-pickle" || ProbeModel != "big-pickle" {
		t.Errorf("model = %v (ProbeModel = %s), want big-pickle", payload["model"], ProbeModel)
	}
	if payload["stream"] != true {
		t.Errorf("stream = %v, want true", payload["stream"])
	}
	if payload["max_tokens"] == nil && payload["max_completion_tokens"] == nil {
		t.Error("probe body carries no completion limit")
	}
	if tools, ok := payload["tools"].([]any); !ok || len(tools) == 0 {
		t.Errorf("tools = %v, want the official tool set appended", payload["tools"])
	}
	options, _ := payload["stream_options"].(map[string]any)
	if usage, _ := options["include_usage"].(bool); !usage {
		t.Errorf("stream_options = %v, want include_usage", payload["stream_options"])
	}
	messages, _ := payload["messages"].([]any)
	if len(messages) < 2 {
		t.Fatalf("messages = %v, want system prompt + user message", payload["messages"])
	}
	first, _ := messages[0].(map[string]any)
	if role, _ := first["role"].(string); role != "system" {
		t.Errorf("first message role = %v, want system", first["role"])
	}
	if content, _ := first["content"].(string); !strings.Contains(content, "You are opencode, an interactive CLI tool") {
		t.Errorf("first message content = %q, want the official prompt", content)
	}
	last, _ := messages[len(messages)-1].(map[string]any)
	if last["role"] != "user" || last["content"] != "Reply with OK." {
		t.Errorf("last message = %v", last)
	}
}

func TestActiveProbeUsesFlatRouteForOtherBases(t *testing.T) {
	probe := NewActiveProbe("http://127.0.0.1:9999/")
	req, err := probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := req.URL.String(); got != "http://127.0.0.1:9999/v1/chat/completions" {
		t.Errorf("url = %s", got)
	}
}

func TestActiveProbeBuildsFreshIdentityPerRequest(t *testing.T) {
	probe := NewActiveProbe("https://opencode.ai/inference")
	first, err := probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Header.Get("x-opencode-session") == second.Header.Get("x-opencode-session") {
		t.Error("two probes reused the same session id")
	}
	if first.Header.Get("x-opencode-project") == second.Header.Get("x-opencode-project") {
		t.Error("two probes reused the same project id")
	}
}

type stubDialer struct{}

func (stubDialer) Dial(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("not dialed")
}
func (stubDialer) Label() string { return "stub" }
func (stubDialer) Key() string   { return "stub" }

func TestActiveProbeTransportIsNotPlainHTTP(t *testing.T) {
	rt, err := NewProbeTransport(stubDialer{})
	if err != nil {
		t.Fatal(err)
	}
	if rt == nil {
		t.Fatal("probe transport is nil")
	}
	if _, plain := rt.(*http.Transport); plain {
		t.Fatal("probe transport is a plain http.Transport; the free tier answers 429 for its fingerprint")
	}
}
