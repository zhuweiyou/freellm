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
