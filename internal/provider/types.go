package provider

import "encoding/json"

// Message is the OpenAI-compatible chat message shape.
type Message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// Usage mirrors the OpenAI usage object returned by chat completions.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatRequest is the decoded view of an incoming /v1/chat/completions body.
// Raw keeps the original fields so the gateway can forward anything it does
// not explicitly understand (tools, response_format, etc.).
type ChatRequest struct {
	Model  string
	Stream bool
	Raw    map[string]any
}

// WithModel returns a copy of the raw body with "model" overridden, used
// when the fallback chain swaps in a different upstream model name.
func (r *ChatRequest) BodyForModel(upstreamModel string) ([]byte, error) {
	m := make(map[string]any, len(r.Raw)+1)
	for k, v := range r.Raw {
		m[k] = v
	}
	m["model"] = upstreamModel
	return json.Marshal(m)
}

// ChatResponse is a buffered (non-streaming) upstream response.
type ChatResponse struct {
	StatusCode int
	Body       []byte
	Usage      Usage
	Model      string
}

func DecodeChatRequest(body []byte) (*ChatRequest, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	req := &ChatRequest{Raw: raw}
	if m, ok := raw["model"].(string); ok {
		req.Model = m
	}
	if s, ok := raw["stream"].(bool); ok {
		req.Stream = s
	}
	return req, nil
}
