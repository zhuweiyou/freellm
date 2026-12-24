package kilo

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestActiveProbeRequestShape(t *testing.T) {
	probe := NewActiveProbe("https://ai-gateway.kilo.ai/api/v1/")
	req, err := probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" {
		t.Errorf("method = %s, want POST", req.Method)
	}
	if got, want := req.URL.String(), "https://ai-gateway.kilo.ai/api/v1/chat/completions"; got != want {
		t.Errorf("url = %s, want %s", got, want)
	}
	wantHeaders := map[string]string{
		"authorization":         "Bearer anonymous",
		"content-type":          "application/json",
		"accept":                "application/json",
		"user-agent":            userAgent,
		"http-referer":          "https://kilo.ai/",
		"x-title":               "Kilo Code",
		"x-kilocode-editorname": editorName,
	}
	for k, want := range wantHeaders {
		if got := req.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if got := req.Header.Get("x-kilocode-machineid"); len(got) != 32 {
		t.Errorf("x-kilocode-machineid = %q, want 32 hex chars", got)
	}
	if got := req.Header.Get("x-kilocode-taskid"); got == "" {
		t.Error("x-kilocode-taskid is empty")
	}
	if got := req.Header.Get("x-kilocode-projectid"); len(got) != 40 {
		t.Errorf("x-kilocode-projectid = %q, want 40 hex chars", got)
	}

	body, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["model"] != ProbeModel || ProbeModel != "kilo-auto/free" {
		t.Errorf("model = %v (ProbeModel = %s), want kilo-auto/free", payload["model"], ProbeModel)
	}
	if payload["stream"] != true {
		t.Errorf("stream = %v, want true", payload["stream"])
	}
	if payload["max_tokens"] != float64(64) {
		t.Errorf("max_tokens = %v, want 64", payload["max_tokens"])
	}
	options, _ := payload["stream_options"].(map[string]any)
	if usage, _ := options["include_usage"].(bool); !usage {
		t.Errorf("stream_options = %v, want include_usage", payload["stream_options"])
	}
	messages, _ := payload["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("messages = %v, want 1 user message", payload["messages"])
	}
	msg, _ := messages[0].(map[string]any)
	if msg["role"] != "user" || msg["content"] != "Reply with OK." {
		t.Errorf("message = %v", msg)
	}
}

func TestActiveProbeFreshIDsPerRequest(t *testing.T) {
	probe := NewActiveProbe("https://ai-gateway.kilo.ai/api/v1")
	first, err := probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Header.Get("x-kilocode-machineid") != second.Header.Get("x-kilocode-machineid") {
		t.Error("machine id should be stable within one probe")
	}
	if first.Header.Get("x-kilocode-taskid") == second.Header.Get("x-kilocode-taskid") {
		t.Error("task id should be fresh per request")
	}
	if first.Header.Get("x-kilocode-projectid") == second.Header.Get("x-kilocode-projectid") {
		t.Error("project id should be fresh per request")
	}
	if !strings.Contains(first.Header.Get("x-kilocode-taskid"), "-") {
		t.Errorf("task id = %q, want UUID", first.Header.Get("x-kilocode-taskid"))
	}
}

func TestProbeModelInBuiltinCatalog(t *testing.T) {
	for _, m := range BuiltinModels() {
		if m.ID == ProbeModel {
			return
		}
	}
	t.Fatalf("ProbeModel %q not found in builtin catalog", ProbeModel)
}
