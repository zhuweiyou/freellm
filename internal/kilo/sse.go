package kilo

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// buildPayload shapes an incoming OpenAI request into the form the Kilo gateway
// accepts: override model, drop local-only fields, add stream_options, and clean
// each message (reasoning_content -> reasoning, tool-call args to strings).
func buildPayload(payload map[string]any, model string) map[string]any {
	root := payload
	root["model"] = model
	delete(root, "api_key")
	delete(root, "apiKey")
	delete(root, "metadata")

	if stream, _ := root["stream"].(bool); stream {
		if _, ok := root["stream_options"]; !ok {
			root["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	if messages, ok := root["messages"].([]any); ok {
		cleanMessages(messages)
	}
	return root
}

func cleanMessages(messages []any) {
	for _, raw := range messages {
		message, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if reasoningContent, ok := message["reasoning_content"].(string); ok {
			if _, has := message["reasoning"]; !has && reasoningContent != "" {
				message["reasoning"] = reasoningContent
			}
		}
		delete(message, "reasoning_content")

		if content, has := message["content"]; !has || content == nil {
			if _, hasCalls := message["tool_calls"]; !hasCalls {
				message["content"] = ""
			}
		}

		if calls, ok := message["tool_calls"].([]any); ok {
			for _, rawCall := range calls {
				call, ok := rawCall.(map[string]any)
				if !ok {
					continue
				}
				fn, ok := call["function"].(map[string]any)
				if !ok {
					continue
				}
				if args, ok := fn["arguments"].(map[string]any); ok {
					if encoded, err := json.Marshal(args); err == nil {
						fn["arguments"] = string(encoded)
					}
				}
			}
		}
	}
}

// sseMirror rewrites an upstream SSE byte stream so every delta that carries
// `reasoning` also carries `reasoning_content`, mirroring kilo2api behaviour. It
// is safe across chunk boundaries by buffering incomplete lines.
type sseMirror struct {
	buf  []byte
	done bool
}

func newSSEMirror() *sseMirror { return &sseMirror{} }

func (m *sseMirror) push(chunk []byte) []byte {
	if m.done {
		return nil
	}
	m.buf = append(m.buf, chunk...)
	var out bytes.Buffer
	for {
		idx := bytes.IndexByte(m.buf, '\n')
		if idx < 0 {
			break
		}
		line := m.buf[:idx+1]
		m.buf = m.buf[idx+1:]
		m.handleLine(line, &out)
		if m.done {
			break
		}
	}
	return out.Bytes()
}

func (m *sseMirror) finish() []byte {
	var out bytes.Buffer
	if !m.done && len(m.buf) > 0 {
		line := m.buf
		m.buf = nil
		m.handleLine(line, &out)
	}
	return out.Bytes()
}

func (m *sseMirror) handleLine(line []byte, out *bytes.Buffer) {
	text := strings.TrimRight(string(line), "\r\n")
	if strings.HasPrefix(text, "data:") {
		payload := strings.TrimSpace(text[5:])
		if payload == "" {
			return
		}
		if payload == "[DONE]" {
			out.WriteString("data: [DONE]\n\n")
			m.done = true
			return
		}
		rewritten := mirrorPayload([]byte(payload))
		out.WriteString("data: ")
		if rewritten != nil {
			out.Write(rewritten)
		} else {
			out.WriteString(payload)
		}
		out.WriteString("\n\n")
		return
	}
	if text == "" {
		return
	}
	out.WriteString(text)
	out.WriteString("\n")
}

// mirrorPayload adds reasoning_content to every delta that has reasoning.
// Returns nil when nothing changed.
func mirrorPayload(payload []byte) []byte {
	var value map[string]any
	if err := json.Unmarshal(payload, &value); err != nil {
		return nil
	}
	choices, ok := value["choices"].([]any)
	if !ok {
		return nil
	}
	changed := false
	for _, rawChoice := range choices {
		choice, ok := rawChoice.(map[string]any)
		if !ok {
			continue
		}
		delta, ok := choice["delta"].(map[string]any)
		if !ok {
			continue
		}
		reasoning, ok := delta["reasoning"].(string)
		if !ok || reasoning == "" {
			continue
		}
		if _, has := delta["reasoning_content"]; has {
			continue
		}
		delta["reasoning_content"] = reasoning
		changed = true
	}
	if !changed {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return encoded
}

type callAccum struct {
	id        string
	name      string
	arguments string
}

// sseCollector aggregates an SSE stream into a single non-stream completion.
type sseCollector struct {
	id        string
	model     string
	created   int64
	content   string
	reasoning string
	finish    string
	usage     any
	calls     map[int]*callAccum
}

func newSSECollector() *sseCollector {
	return &sseCollector{calls: map[int]*callAccum{}}
}

func (c *sseCollector) feedText(text string) {
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(line[5:])
		if payload == "" {
			continue
		}
		c.push(payload)
	}
}

func (c *sseCollector) push(payload string) {
	if payload == "[DONE]" {
		return
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(payload), &value); err != nil {
		return
	}
	if c.id == "" {
		if id, ok := value["id"].(string); ok {
			c.id = id
		}
	}
	if c.model == "" {
		if model, ok := value["model"].(string); ok {
			c.model = model
		}
	}
	if c.created == 0 {
		if created, ok := value["created"].(float64); ok {
			c.created = int64(created)
		}
	}
	if usage, ok := value["usage"]; ok && usage != nil {
		c.usage = usage
	}

	choices, ok := value["choices"].([]any)
	if !ok {
		return
	}
	for _, rawChoice := range choices {
		choice, ok := rawChoice.(map[string]any)
		if !ok {
			continue
		}
		if reason, ok := choice["finish_reason"].(string); ok && reason != "" {
			c.finish = reason
		}
		delta, ok := choice["delta"].(map[string]any)
		if !ok {
			continue
		}
		if content, ok := delta["content"].(string); ok {
			c.content += content
		}
		for _, key := range []string{"reasoning", "reasoning_content"} {
			if text, ok := delta[key].(string); ok {
				c.reasoning += text
			}
		}
		calls, ok := delta["tool_calls"].([]any)
		if !ok {
			continue
		}
		for _, rawCall := range calls {
			call, ok := rawCall.(map[string]any)
			if !ok {
				continue
			}
			index := 0
			if v, ok := call["index"].(float64); ok {
				index = int(v)
			}
			entry := c.calls[index]
			if entry == nil {
				entry = &callAccum{}
				c.calls[index] = entry
			}
			if entry.id == "" {
				if id, ok := call["id"].(string); ok {
					entry.id = id
				}
			}
			fn, ok := call["function"].(map[string]any)
			if !ok {
				continue
			}
			if entry.name == "" {
				if name, ok := fn["name"].(string); ok {
					entry.name = name
				}
			}
			if args, ok := fn["arguments"].(string); ok {
				entry.arguments += args
			}
		}
	}
}

func (c *sseCollector) intoValue() map[string]any {
	message := map[string]any{"role": "assistant", "content": c.content}
	if c.reasoning != "" {
		message["reasoning_content"] = c.reasoning
	}
	if len(c.calls) > 0 {
		indexes := make([]int, 0, len(c.calls))
		for index := range c.calls {
			indexes = append(indexes, index)
		}
		sort.Ints(indexes)
		toolCalls := make([]any, 0, len(indexes))
		for _, index := range indexes {
			call := c.calls[index]
			toolCalls = append(toolCalls, map[string]any{
				"id":   call.id,
				"type": "function",
				"function": map[string]any{
					"name":      call.name,
					"arguments": call.arguments,
				},
			})
		}
		message["tool_calls"] = toolCalls
	}

	finish := c.finish
	if finish == "" {
		if _, has := message["tool_calls"]; has {
			finish = "tool_calls"
		} else {
			finish = "stop"
		}
	}

	result := map[string]any{
		"id":      fallback(c.id, "chatcmpl-kilo"),
		"object":  "chat.completion",
		"created": c.created,
		"model":   c.model,
		"choices": []any{
			map[string]any{"index": 0, "message": message, "finish_reason": finish},
		},
	}
	if c.usage != nil {
		result["usage"] = c.usage
	}
	return result
}

// decorateJSON adds message.reasoning_content from message.reasoning for a
// non-stream completion body. Returns the input unchanged if nothing changed.
func decorateJSON(raw []byte) []byte {
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		return raw
	}
	choices, ok := value["choices"].([]any)
	if !ok {
		return raw
	}
	changed := false
	for _, rawChoice := range choices {
		choice, ok := rawChoice.(map[string]any)
		if !ok {
			continue
		}
		message, ok := choice["message"].(map[string]any)
		if !ok {
			continue
		}
		reasoning, ok := message["reasoning"].(string)
		if !ok || reasoning == "" {
			continue
		}
		if _, has := message["reasoning_content"]; has {
			continue
		}
		message["reasoning_content"] = reasoning
		changed = true
	}
	if !changed {
		return raw
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return raw
	}
	return encoded
}

// upstreamErrorBody translates an upstream non-2xx body into an OpenAI-style error.
func upstreamErrorBody(status int, body string) map[string]any {
	message, code := parseUpstream(body)
	if message == "" {
		message = "Upstream returned " + httpStatusText(status)
	}
	return map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    errorType(status),
			"code":    normalizeCode(status, code),
		},
	}
}

func parseUpstream(body string) (string, string) {
	var value map[string]any
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		return strings.TrimSpace(body), ""
	}
	var message, code string
	if errObj, ok := value["error"].(map[string]any); ok {
		if m, ok := errObj["message"].(string); ok {
			message = m
		}
		switch c := errObj["code"].(type) {
		case string:
			code = c
		case float64:
			code = strconv.FormatInt(int64(c), 10)
		}
		if code == "" {
			if t, ok := errObj["type"].(string); ok {
				code = t
			}
		}
	}
	if message == "" {
		if m, ok := value["message"].(string); ok {
			message = m
		}
	}
	if code == "" {
		if t, ok := value["error_type"].(string); ok {
			code = t
		}
	}
	return message, code
}

func errorType(status int) string {
	switch {
	case status == 429:
		return "rate_limit_error"
	case status >= 401 && status <= 403:
		return "authentication_error"
	case status >= 400 && status <= 499:
		return "invalid_request_error"
	default:
		return "upstream_error"
	}
}

func normalizeCode(status int, upstream string) string {
	switch strings.ToLower(upstream) {
	case "paid_model_auth_required", "authentication_required", "invalid_token":
		return "upstream_auth_error"
	case "":
		switch {
		case status == 429:
			return "rate_limit_exceeded"
		case status >= 401 && status <= 403:
			return "upstream_auth_error"
		case status == 404:
			return "model_not_found"
		case status >= 400 && status <= 499:
			return "upstream_invalid_request"
		default:
			return "upstream_error"
		}
	default:
		return upstream
	}
}

func httpStatusText(status int) string {
	switch status {
	case 400:
		return "400 Bad Request"
	case 401:
		return "401 Unauthorized"
	case 402:
		return "402 Payment Required"
	case 403:
		return "403 Forbidden"
	case 404:
		return "404 Not Found"
	case 408:
		return "408 Request Timeout"
	case 429:
		return "429 Too Many Requests"
	case 500:
		return "500 Internal Server Error"
	case 502:
		return "502 Bad Gateway"
	case 503:
		return "503 Service Unavailable"
	case 504:
		return "504 Gateway Timeout"
	default:
		return "Upstream error"
	}
}

func fallback(value, def string) string {
	if value == "" {
		return def
	}
	return value
}
