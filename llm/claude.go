package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
)

// ClaudeBackend implements LLMBackend for the Anthropic Messages API.
type ClaudeBackend struct {
	apiKey      string
	model       string
	baseURL     string
	name        string
	maxTokens   int
	temperature float64

	systemPrompt       string
	extraSystemPrompt  string
	history            []Message
	mu                 sync.Mutex
}

// NewClaudeBackend creates a ClaudeBackend from config.
func NewClaudeBackend(cfg ProviderConfig) *ClaudeBackend {
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	maxTokens := cfg.MaxTokens
	if maxTokens == 0 {
		maxTokens = 8192
	}
	return &ClaudeBackend{
		apiKey:      cfg.APIKey,
		model:       cfg.Model,
		baseURL:     baseURL,
		name:        cfg.Name,
		maxTokens:   maxTokens,
		temperature: cfg.Temperature,
		history:     make([]Message, 0),
	}
}

// claudeRequest is the JSON body for the Anthropic Messages API.
type claudeRequest struct {
	Model       string          `json:"model"`
	MaxTokens   int             `json:"max_tokens"`
	Temperature float64         `json:"temperature,omitempty"`
	Stream      bool            `json:"stream"`
	System      json.RawMessage `json:"system,omitempty"`
	Messages    []any           `json:"messages"`
	Tools       []any           `json:"tools,omitempty"`
}

// claudeToolDef is a tool definition in Claude format.
type claudeToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

// ChatStream sends messages to the Claude API and returns a StreamResult.
func (b *ClaudeBackend) ChatStream(ctx context.Context, req *ChatRequest) (*StreamResult, error) {
	body, err := b.buildRequestBody(req, true)
	if err != nil {
		return nil, fmt.Errorf("claude: build request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("claude: create request: %w", err)
	}
	b.setHeaders(httpReq)

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("claude: send request: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("claude: API error %d: %s", resp.StatusCode, string(respBody))
	}

	events, results := ParseSSE(ctx, resp.Body)
	return &StreamResult{Events: events, Result: results}, nil
}

// Chat sends messages and returns a complete response (non-streaming).
func (b *ClaudeBackend) Chat(ctx context.Context, req *ChatRequest) (*Response, error) {
	body, err := b.buildRequestBody(req, false)
	if err != nil {
		return nil, fmt.Errorf("claude: build request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("claude: create request: %w", err)
	}
	b.setHeaders(httpReq)

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("claude: send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("claude: API error %d: %s", resp.StatusCode, string(respBody))
	}

	var result Response
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("claude: decode response: %w", err)
	}
	return &result, nil
}

// GetHistory returns the conversation history.
func (b *ClaudeBackend) GetHistory() []Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Message, len(b.history))
	copy(out, b.history)
	return out
}

// SetHistory replaces the conversation history.
func (b *ClaudeBackend) SetHistory(messages []Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.history = make([]Message, len(messages))
	copy(b.history, messages)
}

// TrimHistory compresses old messages to fit the context window.
func (b *ClaudeBackend) TrimHistory(maxTokens int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Simple strategy: keep messages from the tail.
	// Rough estimate: ~4 chars per token.
	maxChars := maxTokens * 4
	totalChars := 0
	for _, m := range b.history {
		totalChars += len(m.Content)
	}
	if totalChars <= maxChars {
		return
	}
	// Trim from the front
	for len(b.history) > 0 && totalChars > maxChars {
		removed := len(b.history[0].Content)
		b.history = b.history[1:]
		totalChars -= removed
	}
	slog.Debug("claude: trimmed history", "remaining", len(b.history), "chars", totalChars)
}

// GetModel returns the model name.
func (b *ClaudeBackend) GetModel() string { return b.model }

// GetName returns the backend name.
func (b *ClaudeBackend) GetName() string {
	if b.name != "" {
		return b.name
	}
	return "claude"
}

// SetExtraSystemPrompt sets an additional system prompt appended to the main one.
func (b *ClaudeBackend) SetExtraSystemPrompt(prompt string) {
	b.extraSystemPrompt = prompt
}

// setHeaders sets the required Anthropic API headers.
func (b *ClaudeBackend) setHeaders(req *http.Request) {
	req.Header.Set("x-api-key", b.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")
}

// buildRequestBody constructs the JSON request body.
func (b *ClaudeBackend) buildRequestBody(req *ChatRequest, stream bool) ([]byte, error) {
	// Build system prompt with cache_control for prompt caching
	systemPrompt := req.SystemPrompt
	if systemPrompt == "" {
		systemPrompt = b.systemPrompt
	}
	if b.extraSystemPrompt != "" {
		systemPrompt = systemPrompt + "\n\n" + b.extraSystemPrompt
	}

	var systemJSON json.RawMessage
	if systemPrompt != "" {
		sysVal, _ := json.Marshal([]map[string]any{
			{
				"type":         "text",
				"text":         systemPrompt,
				"cache_control": map[string]string{"type": "persistent"},
			},
		})
		systemJSON = sysVal
	}

	// Build messages
	messages := b.buildMessages(req.Messages)

	// Build tools
	var toolsJSON []any
	for _, t := range req.Tools {
		toolsJSON = append(toolsJSON, map[string]any{
			"name":         t.Name,
			"description":  t.Description,
			"input_schema": t.Parameters,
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

	cr := claudeRequest{
		Model:       b.model,
		MaxTokens:   maxTokens,
		Temperature: temperature,
		Stream:      stream,
		System:      systemJSON,
		Messages:    messages,
		Tools:       toolsJSON,
	}

	return json.Marshal(cr)
}

// buildMessages converts []Message to Claude API format.
func (b *ClaudeBackend) buildMessages(msgs []Message) []any {
	var result []any
	for _, m := range msgs {
		switch m.Role {
		case "user":
			content := m.Content
			if content != "" {
				result = append(result, map[string]any{
					"role": "user",
					"content": []map[string]any{
						{
							"type":          "text",
							"text":          content,
							"cache_control": map[string]string{"type": "ephemeral"},
						},
					},
				})
			}
			// Append tool results if present
			if m.ToolResult != nil {
				tr := m.ToolResult
				result = append(result, map[string]any{
					"role": "user",
					"content": []map[string]any{
						{
							"type":       "tool_result",
							"tool_use_id": tr.ToolUseID,
							"content":    tr.Content,
						},
					},
				})
			}
		case "assistant":
			var content []any
			if m.Content != "" {
				content = append(content, map[string]any{
					"type": "text",
					"text": m.Content,
				})
			}
			for _, tc := range m.ToolCalls {
				content = append(content, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": tc.Arguments,
				})
			}
			if len(content) > 0 {
				result = append(result, map[string]any{
					"role":    "assistant",
					"content": content,
				})
			}
		}
	}
	return result
}
