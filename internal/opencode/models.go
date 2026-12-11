package opencode

import "strings"

// builtinModel is one frozen opencode model entry, stored as structured
// Go data rather than a runtime fetch. EntryFromRaw turns it into the /v1/models
// row shape. To update, re-fetch the opencode catalog and rewrite this slice
// (see AGENTS.md section 12).
type builtinModel struct {
	ID                 string
	Name               string
	ContextWindow      int
	MaxInput           int
	MaxOutput          int
	InputModalities    []string
	Reasoning          bool
	ToolCall           bool
	StructuredOutput   bool
	ReasoningEfforts   []string
	NativeProtocol     string
	SupportedEndpoints []string
}

// builtinModels is the frozen opencode free-model catalog (real upstream
// ids, unchanged).
var builtinModels = []builtinModel{
	{
		ID:                 "deepseek-v4.1-flash-free",
		Name:               "deepseek-v4.1-flash-free",
		ContextWindow:      200000,
		MaxInput:           0,
		MaxOutput:          32000,
		InputModalities:    []string{"text", "image"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   true,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "chat",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "flint-v1.1-free",
		Name:               "flint-v1.1-free",
		ContextWindow:      262144,
		MaxInput:           0,
		MaxOutput:          262144,
		InputModalities:    []string{"text"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   false,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "chat",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "hy4-flash-free",
		Name:               "hy4-flash-free",
		ContextWindow:      1048576,
		MaxInput:           983040,
		MaxOutput:          65536,
		InputModalities:    []string{"text", "image"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   false,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "chat",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "iceman-free",
		Name:               "iceman-free",
		ContextWindow:      262144,
		MaxInput:           0,
		MaxOutput:          131072,
		InputModalities:    []string{"text"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   false,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "chat",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "mimo-v2.6-flash-free",
		Name:               "mimo-v2.6-flash-free",
		ContextWindow:      200000,
		MaxInput:           0,
		MaxOutput:          32000,
		InputModalities:    []string{"text", "image", "audio", "video"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   false,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "chat",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "muse-ember-1.1-free",
		Name:               "muse-ember-1.1-free",
		ContextWindow:      1048576,
		MaxInput:           0,
		MaxOutput:          270000,
		InputModalities:    []string{"text", "image", "video", "pdf"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   true,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "responses",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "nemotron-3.5-lightning-free",
		Name:               "nemotron-3.5-lightning-free",
		ContextWindow:      262144,
		MaxInput:           0,
		MaxOutput:          262144,
		InputModalities:    []string{"text"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   true,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "chat",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "nemotron-3.5-super-vl-free",
		Name:               "nemotron-3.5-super-vl-free",
		ContextWindow:      1048576,
		MaxInput:           1048576,
		MaxOutput:          131072,
		InputModalities:    []string{"text", "image"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   false,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "chat",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "seaglass-alpha-free",
		Name:               "seaglass-alpha-free",
		ContextWindow:      1048576,
		MaxInput:           0,
		MaxOutput:          131072,
		InputModalities:    []string{"text"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   false,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "chat",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
	{
		ID:                 "subq-savant-1.4-free",
		Name:               "subq-savant-1.4-free",
		ContextWindow:      4194304,
		MaxInput:           0,
		MaxOutput:          4194304,
		InputModalities:    []string{"text", "image", "pdf"},
		Reasoning:          true,
		ToolCall:           true,
		StructuredOutput:   true,
		ReasoningEfforts:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		NativeProtocol:     "responses",
		SupportedEndpoints: []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
	},
}

// BuiltinModelRows returns the frozen opencode models as generic /v1/models
// rows (the shape EntryFromRaw consumes). It never contacts the upstream.
func BuiltinModelRows() []any {
	rows := make([]any, 0, len(builtinModels))
	for _, m := range builtinModels {
		name := m.Name
		if strings.TrimSpace(name) == "" {
			name = m.ID
		}
		metadata := map[string]any{
			"context_window":    m.ContextWindow,
			"output_modalities": []any{"text"},
			"reasoning":         m.Reasoning,
			"tool_call":         m.ToolCall,
		}
		if len(m.InputModalities) > 0 {
			metadata["input_modalities"] = toAny(m.InputModalities)
		}
		if m.MaxInput > 0 {
			metadata["max_input"] = m.MaxInput
		}
		if m.StructuredOutput {
			metadata["structured_output"] = true
		}
		row := map[string]any{
			"id":                  m.ID,
			"object":              "model",
			"owned_by":            "opencode",
			"name":                name,
			"context_length":      m.ContextWindow,
			"context_window":      m.ContextWindow,
			"max_output":          m.MaxOutput,
			"metadata":            metadata,
			"reasoning":           m.Reasoning,
			"reasoning_efforts":   toAny(m.ReasoningEfforts),
			"supports_reasoning":  m.Reasoning,
			"tool_call":           m.ToolCall,
			"structured_output":   m.StructuredOutput,
			"native_protocol":     m.NativeProtocol,
			"supported_endpoints": toAny(m.SupportedEndpoints),
		}
		if m.MaxInput > 0 {
			row["max_input"] = m.MaxInput
		}
		rows = append(rows, row)
	}
	return rows
}

func toAny(values []string) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}
