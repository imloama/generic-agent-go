package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

const toolProtocolPrompt = `You have access to tools. To use a tool, output a <tool_use> block in your response:

<tool_use>
{"name": "tool_name", "arguments": {"arg1": "value1"}}
</tool_use>

You may make multiple tool calls by using multiple <tool_use> blocks. After receiving tool results, continue your response.`

// PromptToolClient wraps an LLMBackend with prompt-based tool calling.
// For providers that have poor native tool calling, it injects an XML tool
// protocol into the system prompt and parses <tool_use> blocks from responses.
type PromptToolClient struct {
	backend     LLMBackend
	cachedTools []ToolSchema
	mu          sync.Mutex
}

// NewPromptToolClient creates a PromptToolClient wrapping the given backend.
func NewPromptToolClient(backend LLMBackend) *PromptToolClient {
	return &PromptToolClient{
		backend: backend,
	}
}

// Chat sends messages with tool schemas and returns a streaming response.
// Tool schemas are injected into the system prompt as XML documentation.
func (c *PromptToolClient) Chat(ctx context.Context, messages []Message, tools []ToolSchema) (*StreamResult, error) {
	c.mu.Lock()
	c.cachedTools = tools
	c.mu.Unlock()

	// Build tool descriptions for the system prompt
	toolDesc := c.buildToolPrompt(tools)
	systemPrompt := toolProtocolPrompt
	if toolDesc != "" {
		systemPrompt += "\n\n## Available Tools\n\n" + toolDesc
	}

	req := &ChatRequest{
		Messages:     messages,
		Tools:        nil, // no native tools
		SystemPrompt: systemPrompt,
		Stream:       true,
	}

	result, err := c.backend.ChatStream(ctx, req)
	if err != nil {
		return nil, err
	}

	// Wrap the result to parse tool_use blocks from the text response
	return c.wrapResult(result), nil
}

// Backend returns the underlying LLM backend.
func (c *PromptToolClient) Backend() LLMBackend {
	return c.backend
}

// ResetTools clears cached tool descriptions.
func (c *PromptToolClient) ResetTools() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cachedTools = nil
}

// buildToolPrompt generates tool documentation for the system prompt.
func (c *PromptToolClient) buildToolPrompt(tools []ToolSchema) string {
	if len(tools) == 0 {
		return ""
	}
	var b strings.Builder
	for i, t := range tools {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(fmt.Sprintf("### %s\n%s\n", t.Name, t.Description))
		if params, ok := t.Parameters["properties"].(map[string]any); ok {
			b.WriteString("Parameters:\n")
			for pname, pval := range params {
				pmap, ok := pval.(map[string]any)
				if !ok {
					continue
				}
				ptypeLabel := "string"
				if t, ok := pmap["type"].(string); ok {
					ptypeLabel = t
				}
				desc, _ := pmap["description"].(string)
				b.WriteString(fmt.Sprintf("  - %s (%s): %s\n", pname, ptypeLabel, desc))
			}
		}
	}
	return b.String()
}

// toolUseRegex matches <tool_use>...</tool_use> blocks.
var toolUseRegex = regexp.MustCompile(`(?s)<tool_use>\s*(.*?)\s*</tool_use>`)

// wrapResult wraps a StreamResult to parse tool_use blocks from text responses.
func (c *PromptToolClient) wrapResult(sr *StreamResult) *StreamResult {
	wrappedEvents := make(chan StreamEvent, 64)
	wrappedResult := make(chan *Response, 1)

	go func() {
		defer close(wrappedEvents)
		defer close(wrappedResult)

		// Accumulate full text content
		var fullContent strings.Builder

		for {
			select {
			case evt, ok := <-sr.Events:
				if !ok {
					return
				}
				if evt.Type == "content_delta" {
					fullContent.WriteString(evt.Content)
				}
				// Forward all events as-is
				select {
				case wrappedEvents <- evt:
				default:
				}

			case resp, ok := <-sr.Result:
				if !ok {
					return
				}
				if resp != nil {
					// Parse tool_use blocks from accumulated content
					text := fullContent.String()
					toolCalls := parseToolUseBlocks(text)
					if len(toolCalls) > 0 {
						resp.ToolCalls = toolCalls
						resp.StopReason = "tool_use"
						// Strip tool_use blocks from display content
						resp.Content = stripToolUseBlocks(text)
					}
				}
				wrappedResult <- resp
				return
			}
		}
	}()

	return &StreamResult{Events: wrappedEvents, Result: wrappedResult}
}

// parseToolUseBlocks extracts ToolCall objects from <tool_use> XML blocks.
// Falls back to parsing JSON arrays or inline JSON objects from free text.
func parseToolUseBlocks(text string) []ToolCall {
	var calls []ToolCall

	// Primary: parse <tool_use> blocks
	matches := toolUseRegex.FindAllStringSubmatch(text, -1)
	for i, match := range matches {
		jsonStr := match[1]
		var parsed struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
			// Try relaxed parsing: maybe it's a JSON array [name, args]
			var arr []any
			if err2 := json.Unmarshal([]byte(jsonStr), &arr); err2 == nil && len(arr) >= 1 {
				if name, ok := arr[0].(string); ok {
					parsed.Name = name
					if len(arr) >= 2 {
						if args, ok := arr[1].(map[string]any); ok {
							parsed.Arguments = args
						}
					}
				}
			}
			continue
		}
		if parsed.Name == "" {
			continue
		}
		if parsed.Arguments == nil {
			parsed.Arguments = make(map[string]any)
		}
		rawArgs, _ := json.Marshal(parsed.Arguments)
		calls = append(calls, ToolCall{
			ID:        fmt.Sprintf("tool_%d", i),
			Name:      parsed.Name,
			Arguments: parsed.Arguments,
			RawArgs:   string(rawArgs),
		})
	}

	if len(calls) > 0 {
		return calls
	}

	// Fallback: try to find JSON objects with "name" and "arguments" keys
	calls = parseInlineToolJSON(text)
	return calls
}

// parseInlineToolJSON attempts to find tool call JSON objects in free text.
func parseInlineToolJSON(text string) []ToolCall {
	// Look for patterns like {"name": "...", "arguments": {...}}
	jsonObjRegex := regexp.MustCompile(`\{[^{}]*"name"\s*:\s*"[^"]*"\s*,\s*"arguments"\s*:\s*\{[^{}]*\}[^{}]*\}`)
	matches := jsonObjRegex.FindAllString(text, -1)

	var calls []ToolCall
	for i, match := range matches {
		var parsed struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal([]byte(match), &parsed); err != nil {
			continue
		}
		if parsed.Name == "" {
			continue
		}
		if parsed.Arguments == nil {
			parsed.Arguments = make(map[string]any)
		}
		rawArgs, _ := json.Marshal(parsed.Arguments)
		calls = append(calls, ToolCall{
			ID:        fmt.Sprintf("tool_%d", i),
			Name:      parsed.Name,
			Arguments: parsed.Arguments,
			RawArgs:   string(rawArgs),
		})
	}
	return calls
}

// stripToolUseBlocks removes <tool_use> blocks from text for display.
func stripToolUseBlocks(text string) string {
	return strings.TrimSpace(toolUseRegex.ReplaceAllString(text, ""))
}
