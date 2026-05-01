package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
)

// OpenAIBackend implements LLMBackend for OpenAI Chat Completions API
// and compatible providers (DeepSeek, Kimi, etc.).
type OpenAIBackend struct {
	apiKey      string
	model       string
	baseURL     string
	name        string
	maxTokens   int
	temperature float64

	systemPrompt      string
	extraSystemPrompt string
	history           []Message
	mu                sync.Mutex
}

// NewOpenAIBackend creates an OpenAIBackend from config.
func NewOpenAIBackend(cfg ProviderConfig) *OpenAIBackend {
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	// Strip trailing slash
	baseURL = strings.TrimRight(baseURL, "/")
	maxTokens := cfg.MaxTokens
	if maxTokens == 0 {
		maxTokens = 4096
	}
	return &OpenAIBackend{
		apiKey:      cfg.APIKey,
		model:       cfg.Model,
		baseURL:     baseURL,
		name:        cfg.Name,
		maxTokens:   maxTokens,
		temperature: cfg.Temperature,
		history:     make([]Message, 0),
	}
}

// openaiChatRequest is the JSON body for the OpenAI Chat Completions API.
type openaiChatRequest struct {
	Model       string           `json:"model"`
	MaxTokens   int              `json:"max_tokens,omitempty"`
	Temperature float64          `json:"temperature,omitempty"`
	Stream      bool             `json:"stream"`
	Messages    []any            `json:"messages"`
	Tools       []map[string]any `json:"tools,omitempty"`
}

// ChatStream sends messages to the OpenAI API and returns a StreamResult.
func (b *OpenAIBackend) ChatStream(ctx context.Context, req *ChatRequest) (*StreamResult, error) {
	body, err := b.buildRequestBody(req, true)
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}

	endpoint := b.baseURL + "/v1/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("openai: create request: %w", err)
	}
	b.setHeaders(httpReq)

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai: send request: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("openai: API error %d: %s", resp.StatusCode, string(respBody))
	}

	events, results := ParseSSE(ctx, resp.Body)
	return &StreamResult{Events: events, Result: results}, nil
}

// Chat sends messages and returns a complete response (non-streaming).
func (b *OpenAIBackend) Chat(ctx context.Context, req *ChatRequest) (*Response, error) {
	body, err := b.buildRequestBody(req, false)
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}

	endpoint := b.baseURL + "/v1/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("openai: create request: %w", err)
	}
	b.setHeaders(httpReq)

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai: send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("openai: API error %d: %s", resp.StatusCode, string(respBody))
	}

	// Parse non-streaming response
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("openai: decode response: %w", err)
	}

	return b.parseNonStreamingResponse(raw), nil
}

// GetHistory returns the conversation history.
func (b *OpenAIBackend) GetHistory() []Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Message, len(b.history))
	copy(out, b.history)
	return out
}

// SetHistory replaces the conversation history.
func (b *OpenAIBackend) SetHistory(messages []Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.history = make([]Message, len(messages))
	copy(b.history, messages)
}

// TrimHistory compresses old messages to fit the context window.
func (b *OpenAIBackend) TrimHistory(maxTokens int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	maxChars := maxTokens * 4
	totalChars := 0
	for _, m := range b.history {
		totalChars += len(m.Content)
	}
	if totalChars <= maxChars {
		return
	}
	for len(b.history) > 0 && totalChars > maxChars {
		removed := len(b.history[0].Content)
		b.history = b.history[1:]
		totalChars -= removed
	}
	slog.Debug("openai: trimmed history", "remaining", len(b.history), "chars", totalChars)
}

// GetModel returns the model name.
func (b *OpenAIBackend) GetModel() string { return b.model }

// GetName returns the backend name.
func (b *OpenAIBackend) GetName() string {
	if b.name != "" {
		return b.name
	}
	return "openai"
}

// SetExtraSystemPrompt sets an additional system prompt.
func (b *OpenAIBackend) SetExtraSystemPrompt(prompt string) {
	b.extraSystemPrompt = prompt
}

// setHeaders sets the required OpenAI API headers.
func (b *OpenAIBackend) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+b.apiKey)
	req.Header.Set("content-type", "application/json")
}

// buildRequestBody constructs the JSON request body in OpenAI format.
func (b *OpenAIBackend) buildRequestBody(req *ChatRequest, stream bool) ([]byte, error) {
	var messages []any

	// System prompt as first message
	systemPrompt := req.SystemPrompt
	if systemPrompt == "" {
		systemPrompt = b.systemPrompt
	}
	if b.extraSystemPrompt != "" {
		systemPrompt = systemPrompt + "\n\n" + b.extraSystemPrompt
	}
	if systemPrompt != "" {
		messages = append(messages, map[string]any{
			"role":    "system",
			"content": systemPrompt,
		})
	}

	// Convert messages to OpenAI format
	for _, m := range req.Messages {
		messages = append(messages, b.convertMessage(m)...)
	}

	// Build tools
	var tools []map[string]any
	for _, t := range req.Tools {
		tools = append(tools, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  t.Parameters,
			},
		})
	}

	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = b.maxTokens
	}
	temperature := req.Temperature
	if temperature == 0 {
		temperature = b.temperature
	}

	cr := openaiChatRequest{
		Model:       b.model,
		MaxTokens:   maxTokens,
		Temperature: temperature,
		Stream:      stream,
		Messages:    messages,
		Tools:       tools,
	}

	return json.Marshal(cr)
}

// convertMessage converts a Message to OpenAI format messages.
func (b *OpenAIBackend) convertMessage(m Message) []any {
	var result []any

	switch m.Role {
	case "user":
		if m.Content != "" {
			result = append(result, map[string]any{
				"role":    "user",
				"content": m.Content,
			})
		}
		if m.ToolResult != nil {
			tr := m.ToolResult
			content := tr.Content
			if tr.IsError {
				content = "Error: " + content
			}
			result = append(result, map[string]any{
				"role":       "tool",
				"tool_call_id": tr.ToolUseID,
				"content":    content,
			})
		}
	case "assistant":
		msg := map[string]any{
			"role": "assistant",
		}
		if m.Content != "" {
			msg["content"] = m.Content
		}
		if len(m.ToolCalls) > 0 {
			var tcs []map[string]any
			for _, tc := range m.ToolCalls {
				tcs = append(tcs, map[string]any{
					"id":   tc.ID,
					"type": "function",
					"function": map[string]any{
						"name":      tc.Name,
						"arguments": tc.RawArgs,
					},
				})
			}
			msg["tool_calls"] = tcs
		}
		result = append(result, msg)
	}

	return result
}

// parseNonStreamingResponse parses a non-streaming OpenAI response.
func (b *OpenAIBackend) parseNonStreamingResponse(raw map[string]any) *Response {
	resp := &Response{}

	if model, ok := raw["model"].(string); ok {
		resp.Model = model
	}
	if usage, ok := raw["usage"].(map[string]any); ok {
		resp.Usage.InputTokens = jsonInt(usage, "prompt_tokens")
		resp.Usage.OutputTokens = jsonInt(usage, "completion_tokens")
	}

	choices, ok := raw["choices"].([]any)
	if !ok || len(choices) == 0 {
		return resp
	}

	choice, ok := choices[0].(map[string]any)
	if !ok {
		return resp
	}

	if fr, ok := choice["finish_reason"].(string); ok {
		resp.StopReason = fr
	}

	msg, ok := choice["message"].(map[string]any)
	if !ok {
		return resp
	}

	if content, ok := msg["content"].(string); ok {
		resp.Content = content
	}

	if tcList, ok := msg["tool_calls"].([]any); ok {
		for _, tcRaw := range tcList {
			tcMap, ok := tcRaw.(map[string]any)
			if !ok {
				continue
			}
			tc := ToolCall{
				ID: jsonString(tcMap, "id"),
			}
			if fn, ok := tcMap["function"].(map[string]any); ok {
				tc.Name = jsonString(fn, "name")
				tc.RawArgs = jsonString(fn, "arguments")
				if tc.RawArgs != "" {
					var args map[string]any
					if json.Unmarshal([]byte(tc.RawArgs), &args) == nil {
						tc.Arguments = args
					}
				}
			}
			resp.ToolCalls = append(resp.ToolCalls, tc)
		}
	}

	return resp
}

// jsonString extracts a string from a map[string]any.
func jsonString(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}
