package kilo

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ModelInfo is one model row parsed from the Kilo /models response.
type ModelInfo struct {
	ID                  string
	Name                string
	Created             int64
	free                bool
	ContextLength       int
	MaxCompletionTokens int
	InputModalities     []string
	OutputModalities    []string
	SupportedParameters []string
}

func (m ModelInfo) displayName() string {
	if strings.TrimSpace(m.Name) != "" {
		return m.Name
	}
	return m.ID
}

func (m ModelInfo) hasReasoning() bool {
	for _, p := range m.SupportedParameters {
		if strings.EqualFold(p, "reasoning") || strings.HasPrefix(strings.ToLower(p), "reasoning") {
			return true
		}
	}
	return false
}

type rawModels struct {
	Data []rawModel `json:"data"`
}

type rawModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Created       int64  `json:"created"`
	IsFree        *bool  `json:"isFree"`
	ContextLength int    `json:"context_length"`
	Architecture  struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
	TopProvider struct {
		ContextLength       int `json:"context_length"`
		MaxCompletionTokens int `json:"max_completion_tokens"`
	} `json:"top_provider"`
	SupportedParameters []string        `json:"supported_parameters"`
	Pricing             json.RawMessage `json:"pricing"`
}

// parseModels parses the Kilo /models payload into ModelInfo rows.
func parseModels(body []byte) ([]ModelInfo, error) {
	var parsed rawModels
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	out := make([]ModelInfo, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		if strings.TrimSpace(item.ID) == "" {
			continue
		}
		contextLength := item.ContextLength
		if contextLength == 0 {
			contextLength = item.TopProvider.ContextLength
		}
		info := ModelInfo{
			ID:                  item.ID,
			Name:                item.Name,
			Created:             item.Created,
			ContextLength:       contextLength,
			MaxCompletionTokens: item.TopProvider.MaxCompletionTokens,
			InputModalities:     item.Architecture.InputModalities,
			OutputModalities:    item.Architecture.OutputModalities,
			SupportedParameters: item.SupportedParameters,
			free:                isFreeEntry(item),
		}
		if len(info.InputModalities) == 0 {
			info.InputModalities = []string{"text"}
		}
		out = append(out, info)
	}
	return out, nil
}

func isFreeEntry(item rawModel) bool {
	if item.IsFree != nil {
		return *item.IsFree
	}
	if isFreeID(item.ID) {
		return true
	}
	return pricingZero(item.Pricing)
}

// isFreeID mirrors kilo2api's static free rules.
func isFreeID(id string) bool {
	s := strings.ToLower(strings.TrimSpace(id))
	return s == "kilo-auto/free" || s == "openrouter/free" || strings.HasSuffix(s, ":free")
}

func pricingZero(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var pricing map[string]any
	if err := json.Unmarshal(raw, &pricing); err != nil {
		return false
	}
	return isZero(pricing["prompt"]) && isZero(pricing["completion"])
}

func isZero(value any) bool {
	if value == nil {
		return true
	}
	switch v := value.(type) {
	case float64:
		return v == 0
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return true
		}
		parsed, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return false
		}
		return parsed == 0
	default:
		return false
	}
}

// builtinModels is the frozen Kilo free-model catalog, using the real upstream
// ids (slashes kept as-is, e.g. "kilo-auto/free"). It is the single source of
// truth for this channel's model list: the gateway never fetches models from the
// upstream at runtime. To update, re-fetch the upstream catalog and rewrite this
// slice (see AGENTS.md section 12).
var builtinModels = []ModelInfo{
	{
		ID:                  "kilo-auto/free",
		Name:                "Auto Free",
		Created:             0,
		ContextLength:       256000,
		MaxCompletionTokens: 32768,
		InputModalities:     []string{"text"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"max_tokens", "temperature", "tools", "reasoning", "include_reasoning"},
		free:                true,
	},
	{
		ID:                  "meta/muse-ember-1.1:free",
		Name:                "Meta: Muse Ember 1.1 (free)",
		Created:             1796741635,
		ContextLength:       1048576,
		MaxCompletionTokens: 524288,
		InputModalities:     []string{"text", "image", "video", "file", "audio", "pdf"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"include_reasoning", "max_tokens", "reasoning", "reasoning_effort", "repetition_penalty", "response_format", "seed", "structured_outputs", "temperature", "tool_choice", "tools", "top_k", "top_p"},
		free:                true,
	},
	{
		ID:                  "recursive/flint-v1.1:free",
		Name:                "Recursive: Flint 1.1 (free)",
		Created:             1796248465,
		ContextLength:       262144,
		MaxCompletionTokens: 235929,
		InputModalities:     []string{"text"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"include_reasoning", "logprobs", "max_tokens", "reasoning", "response_format", "seed", "stop", "temperature", "tools", "top_logprobs", "top_p"},
		free:                true,
	},
	{
		ID:                  "scaledown/toolcall:free",
		Name:                "ScaleDown: Toolcall (free)",
		Created:             1796133865,
		ContextLength:       1000000,
		MaxCompletionTokens: 900000,
		InputModalities:     []string{"text"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"tool_choice", "tools"},
		free:                true,
	},
	{
		ID:                  "liquid/lfm-3-1.7b:free",
		Name:                "LiquidAI: LFM3-1.7B (free)",
		Created:             1794009477,
		ContextLength:       262144,
		MaxCompletionTokens: 8192,
		InputModalities:     []string{"text"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"frequency_penalty", "include_reasoning", "logprobs", "max_completion_tokens", "max_tokens", "min_p", "presence_penalty", "reasoning", "repetition_penalty", "response_format", "seed", "stop", "structured_outputs", "temperature", "tool_choice", "tools", "top_k", "top_logprobs", "top_p"},
		free:                true,
	},
	{
		ID:                  "nvidia/nemotron-3.5-super-vl:free",
		Name:                "NVIDIA: Nemotron 3.5 Super VL (free)",
		Created:             1792076662,
		ContextLength:       1000000,
		MaxCompletionTokens: 131072,
		InputModalities:     []string{"text", "image", "video"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"include_reasoning", "max_tokens", "reasoning", "response_format", "seed", "structured_outputs", "temperature", "tool_choice", "tools", "top_p"},
		free:                true,
	},
	{
		ID:                  "nvidia/nemotron-3.5-lightning:free",
		Name:                "NVIDIA: Nemotron 3.5 Lightning (free)",
		Created:             1786452751,
		ContextLength:       1000000,
		MaxCompletionTokens: 65536,
		InputModalities:     []string{"text"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"include_reasoning", "max_tokens", "reasoning", "seed", "temperature", "tool_choice", "tools", "top_p"},
		free:                true,
	},
	{
		ID:                  "nvidia/nemotron-3-ultra-550b-a55b:free",
		Name:                "NVIDIA: Nemotron 3 Ultra (free)",
		Created:             1780551208,
		ContextLength:       1000000,
		MaxCompletionTokens: 65536,
		InputModalities:     []string{"text"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"include_reasoning", "max_tokens", "reasoning", "reasoning_effort", "seed", "temperature", "tool_choice", "tools", "top_p"},
		free:                true,
	},
	{
		ID:                  "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning:free",
		Name:                "NVIDIA: Nemotron 3 Nano Omni (free)",
		Created:             1777393095,
		ContextLength:       256000,
		MaxCompletionTokens: 65536,
		InputModalities:     []string{"text", "audio", "image", "video"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"include_reasoning", "max_tokens", "reasoning", "seed", "temperature", "tool_choice", "tools", "top_p"},
		free:                true,
	},
	{
		ID:                  "google/gemma-4-31b-it:free",
		Name:                "Google: Gemma 4 31B (free)",
		Created:             1775148486,
		ContextLength:       262144,
		MaxCompletionTokens: 32768,
		InputModalities:     []string{"image", "text", "video"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"include_reasoning", "max_tokens", "reasoning", "response_format", "seed", "temperature", "tool_choice", "tools", "top_p"},
		free:                true,
	},
	{
		ID:                  "openrouter/free",
		Name:                "OpenRouter Free Models Router",
		Created:             1769917427,
		ContextLength:       200000,
		MaxCompletionTokens: 0,
		InputModalities:     []string{"text", "image"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"frequency_penalty", "include_reasoning", "logprobs", "max_completion_tokens", "max_tokens", "min_p", "presence_penalty", "reasoning", "reasoning_effort", "repetition_penalty", "response_format", "seed", "stop", "structured_outputs", "temperature", "tool_choice", "tools", "top_k", "top_logprobs", "top_p"},
		free:                true,
	},
	{
		ID:                  "reflection/beam-contributor",
		Name:                "Reflection: Beam 1.0 Contributor",
		Created:             1796083200,
		ContextLength:       1048576,
		MaxCompletionTokens: 131072,
		InputModalities:     []string{"text"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"max_tokens", "temperature", "stop", "tools", "tool_choice", "reasoning", "include_reasoning", "response_format", "structured_outputs"},
		free:                true,
	},
	{
		ID:                  "stealth/glyph-cluster",
		Name:                "Glyph Cluster",
		Created:             1791331200,
		ContextLength:       256000,
		MaxCompletionTokens: 256000,
		InputModalities:     []string{"text"},
		OutputModalities:    []string{"text"},
		SupportedParameters: []string{"max_tokens", "temperature", "stop", "tools", "tool_choice", "reasoning", "include_reasoning"},
		free:                true,
	},
}
