package model

// ModelInfo is the pure, channel-neutral description of one model exposed by
// a channel. Channels own their built-in catalogs; the gateway and the model
// table formatting only consume this DTO.
type ModelInfo struct {
	ID               string
	Name             string
	OwnedBy          string
	Created          int64
	ContextWindow    int
	MaxInput         int
	MaxOutput        int
	InputModalities  []string
	OutputModalities []string
	Reasoning        bool
	ToolCall         bool
	StructuredOutput bool
	ReasoningEfforts []string
	NativeProtocol   string
	// SupportedEndpoints is used by opencode models.
	SupportedEndpoints []string
	// SupportedParameters is used by kilo models.
	SupportedParameters []string
	Free                bool
}

// ProbeTarget is one upstream endpoint a node must reach to be considered
// healthy for an enabled channel.
type ProbeTarget struct {
	Addr       string // host:port
	ServerName string // TLS SNI
	Insecure   bool
}
