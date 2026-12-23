package chat

// TurnMetrics describes the live turn and is never written to history.
type TurnMetrics struct {
	TTFTMs          *int64  `json:"ttftMs,omitempty"`
	OutputTokens    int     `json:"outputTokens,omitempty"`
	GenerationMs    int64   `json:"generationMs,omitempty"`
	TokensPerSecond float64 `json:"tokensPerSecond,omitempty"`
}
