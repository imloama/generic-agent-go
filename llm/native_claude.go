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

	"github.com/google/uuid"
)

// NativeClaudeBackend implements LLMBackend spoofing Claude Code CLI headers.
// It uses beta flags for extended features like interleaved thinking.
type NativeClaudeBackend struct {
	apiKey      string
	model       string
	baseURL     string
	name        string
	maxTokens   int
	temperature float64

	systemPrompt      string
	extraSystemPrompt string
	history           []Message
	sessionID         string
	mu                sync.Mutex
}

// NewNativeClaudeBackend creates a NativeClaudeBackend from config.
func NewNativeClaudeBackend(cfg ProviderConfig) *NativeClaudeBackend {
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	maxTokens := cfg.MaxTokens
	if maxTokens == 0 {
		maxTokens = 16384
	}
	return &NativeClaudeBackend{
		apiKey:      cfg.APIKey,
		model:       cfg.Model,
		baseURL:     baseURL,
		name:        cfg.Name,
		maxTokens:   maxTokens,
		temperature: cfg.Temperature,
		history:     make([]Message, 0),
		sessionID:   uuid.New().String(),
	}
}

// ChatStream sends messages to the Claude API with CLI headers and returns a StreamResult.
func (b *NativeClaudeBackend) ChatStream(ctx context.Context, req *ChatRequest) (*StreamResult, error) {
	body, err := b.buildRequestBody(req, true)
	if err != nil {
		return nil, fmt.Errorf("native_claude: build request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("native_claude: create request: %w", err)
	}
	b.setHeaders(httpReq)

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("native_claude: send request: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("native_claude: API error %d: %s", resp.StatusCode, string(respBody))
	}

	events, results := ParseSSE(ctx, resp.Body)
	return &StreamResult{Events: events, Result: results}, nil
}

// Chat sends messages and returns a complete response (non-streaming).
func (b *NativeClaudeBackend) Chat(ctx context.Context, req *ChatRequest) (*Response, error) {
	body, err := b.buildRequestBody(req, false)
	if err != nil {
		return nil, fmt.Errorf("native_claude: build request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("native_claude: create request: %w", err)
	}
	b.setHeaders(httpReq)

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("native_claude: send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("native_claude: API error %d: %s", resp.StatusCode, string(respBody))
	}

	var result Response
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("native_claude: decode response: %w", err)
	}
	return &result, nil
}

// GetHistory returns the conversation history.
func (b *NativeClaudeBackend) GetHistory() []Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Message, len(b.history))
	copy(out, b.history)
	return out
}

// SetHistory replaces the conversation history.
func (b *NativeClaudeBackend) SetHistory(messages []Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.history = make([]Message, len(messages))
	copy(b.history, messages)
}

// TrimHistory compresses old messages to fit the context window.
func (b *NativeClaudeBackend) TrimHistory(maxTokens int) {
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
	slog.Debug("native_claude: trimmed history", "remaining", len(b.history), "chars", totalChars)
}

// GetModel returns the model name.
func (b *NativeClaudeBackend) GetModel() string { return b.model }

// GetName returns the backend name.
func (b *NativeClaudeBackend) GetName() string {
	if b.name != "" {
		return b.name
	}
	return "native_claude"
}

// SetExtraSystemPrompt sets an additional system prompt.
func (b *NativeClaudeBackend) SetExtraSystemPrompt(prompt string) {
	b.extraSystemPrompt = prompt
}

// setHeaders sets Claude Code CLI spoofed headers.
func (b *NativeClaudeBackend) setHeaders(req *http.Request) {
	req.Header.Set("x-api-key", b.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")
	req.Header.Set("user-agent", "claude-cli/2.1.113")
	req.Header.Set("anthropic-beta", "claude-code-20250219,interleaved-thinking-2025-05-14,redact-thinking-2026-02-12")
	if b.sessionID != "" {
		req.Header.Set("x-session-id", b.sessionID)
	}
}

// buildRequestBody constructs the JSON request body.
func (b *NativeClaudeBackend) buildRequestBody(req *ChatRequest, stream bool) ([]byte, error) {
	systemPrompt := req.SystemPrompt
	if systemPrompt == "" {
		systemPrompt = b.systemPrompt
	}
	if b.extraSystemPrompt != "" {
		systemPrompt = systemPrompt + "\n\n" + b.extraSystemPrompt
	}

	var systemJSON json.RawMessage
	if systemPrompt != "" {
		// Native Claude uses ephemeral caching for both system and user
		sysVal, _ := json.Marshal([]map[string]any{
			{
				"type":          "text",
				"text":          systemPrompt,
				"cache_control": map[string]string{"type": "ephemeral"},
			},
		})
		systemJSON = sysVal
	}

	messages := b.buildMessages(req.Messages)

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

	cr := map[string]any{
		"model":       b.model,
		"max_tokens":  maxTokens,
		"stream":      stream,
		"system":      systemJSON,
		"messages":    messages,
		"tools":       toolsJSON,
	}
	if temperature > 0 {
		cr["temperature"] = temperature
	}

	return json.Marshal(cr)
}

// buildMessages converts []Message to Claude API format with ephemeral caching.
func (b *NativeClaudeBackend) buildMessages(msgs []Message) []any {
	var result []any
	for _, m := range msgs {
		switch m.Role {
		case "user":
			if m.Content != "" {
				result = append(result, map[string]any{
					"role": "user",
					"content": []map[string]any{
						{
							"type":          "text",
							"text":          m.Content,
							"cache_control": map[string]string{"type": "ephemeral"},
						},
					},
				})
			}
			if m.ToolResult != nil {
				tr := m.ToolResult
				result = append(result, map[string]any{
					"role": "user",
					"content": []map[string]any{
						{
							"type":        "tool_result",
							"tool_use_id": tr.ToolUseID,
							"content":     tr.Content,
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
