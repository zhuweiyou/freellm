package kilo

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildPayload(t *testing.T) {
	payload := map[string]any{
		"model":   "ignored",
		"api_key": "x",
		"stream":  true,
		"messages": []any{
			map[string]any{"role": "assistant", "reasoning_content": "think"},
			map[string]any{"role": "user", "content": "hi", "tool_calls": []any{
				map[string]any{"function": map[string]any{"arguments": map[string]any{"a": 1}}},
			}},
		},
	}
	root := buildPayload(payload, "kilo-auto/free")
	if root["model"] != "kilo-auto/free" {
		t.Errorf("model not overridden: %v", root["model"])
	}
	if _, ok := root["api_key"]; ok {
		t.Errorf("api_key not deleted")
	}
	if _, ok := root["stream_options"]; !ok {
		t.Errorf("stream_options not added")
	}
	msgs := root["messages"].([]any)
	first := msgs[0].(map[string]any)
	if first["reasoning"] != "think" {
		t.Errorf("reasoning_content not mapped to reasoning: %v", first)
	}
	if _, ok := first["reasoning_content"]; ok {
		t.Errorf("reasoning_content not removed")
	}
	second := msgs[1].(map[string]any)
	call := second["tool_calls"].([]any)[0].(map[string]any)
	fn := call["function"].(map[string]any)
	if fn["arguments"] != `{"a":1}` {
		t.Errorf("tool args not stringified: %v", fn["arguments"])
	}
}

func TestMirrorPayload(t *testing.T) {
	in := []byte(`{"choices":[{"delta":{"reasoning":"abc"}}]}`)
	out := mirrorPayload(in)
	if out == nil {
		t.Fatal("expected rewrite")
	}
	var value map[string]any
	_ = json.Unmarshal(out, &value)
	delta := value["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
	if delta["reasoning_content"] != "abc" {
		t.Errorf("reasoning_content not mirrored: %v", delta)
	}
}

func TestSSEMirrorStream(t *testing.T) {
	m := newSSEMirror()
	out := m.push([]byte("data: {\"choices\":[{\"delta\":{\"reasoning\":\"hi\"}}]}\n\ndata: [DONE]\n\n"))
	got := string(out)
	if !strings.Contains(got, `"reasoning_content":"hi"`) {
		t.Errorf("stream mirror missing reasoning_content: %s", got)
	}
	if !strings.Contains(got, "data: [DONE]") || !m.done {
		t.Errorf("DONE not handled: %s", got)
	}
}

func TestDecorateJSON(t *testing.T) {
	in := []byte(`{"choices":[{"message":{"role":"assistant","reasoning":"why","content":"ok"}}]}`)
	out := decorateJSON(in)
	var value map[string]any
	_ = json.Unmarshal(out, &value)
	msg := value["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if msg["reasoning_content"] != "why" {
		t.Errorf("reasoning_content not added: %v", msg)
	}
}

func TestSSECollector(t *testing.T) {
	c := newSSECollector()
	c.feedText("data: {\"id\":\"x\",\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":\"Hello \",\"reasoning\":\"r\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"world\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n")
	value := c.intoValue()
	if value["id"] != "x" || value["model"] != "m" {
		t.Errorf("id/model wrong: %v", value)
	}
	choice := value["choices"].([]any)[0].(map[string]any)
	msg := choice["message"].(map[string]any)
	if msg["content"] != "Hello world" {
		t.Errorf("content aggregation wrong: %v", msg["content"])
	}
	if msg["reasoning_content"] != "r" {
		t.Errorf("reasoning aggregation wrong: %v", msg["reasoning_content"])
	}
	if choice["finish_reason"] != "stop" {
		t.Errorf("finish reason wrong: %v", choice["finish_reason"])
	}
}

func TestGatewayModelsUsesBuiltinCatalog(t *testing.T) {
	var gateway Gateway
	models := gateway.Models(context.Background())
	if len(models) != len(builtinModels) {
		t.Fatalf("models = %d, want %d", len(models), len(builtinModels))
	}
	for _, item := range models {
		if item.ID == "" || item.OwnedBy != "kilo" || !item.Free {
			t.Errorf("bad model metadata: %+v", item)
		}
	}
}
