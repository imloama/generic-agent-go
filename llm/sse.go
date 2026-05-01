package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// SSEEventType identifies the type of an SSE event line.
type SSEEventType int

const (
	sseData    SSEEventType = iota // data: {...}
	sseEvent                       // event: ...
	sseDone                        // data: [DONE]
	sseEmpty                       // blank line separator
	sseOther                       // comment or unknown
)

// classifySSELine classifies a raw SSE line.
func classifySSELine(line string) (SSEEventType, string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return sseEmpty, ""
	}
	if strings.HasPrefix(trimmed, ":") {
		return sseOther, ""
	}
	if strings.HasPrefix(trimmed, "data: ") {
		payload := strings.TrimPrefix(trimmed, "data: ")
		if payload == "[DONE]" {
			return sseDone, ""
		}
		return sseData, payload
	}
	if strings.HasPrefix(trimmed, "data:") {
		payload := strings.TrimPrefix(trimmed, "data:")
		payload = strings.TrimSpace(payload)
		if payload == "[DONE]" {
			return sseDone, ""
		}
		return sseData, payload
	}
	if strings.HasPrefix(trimmed, "event: ") {
		return sseEvent, strings.TrimPrefix(trimmed, "event: ")
	}
	if strings.HasPrefix(trimmed, "event:") {
		return sseEvent, strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
	}
	return sseOther, ""
}

// SSEParserHook allows provider-specific post-processing of raw SSE JSON.
// Return true to skip sending this event (filtered out).
type SSEParserHook func(raw map[string]any) (events []StreamEvent, skip bool)

// ParseSSE reads an SSE stream from reader and returns channels of StreamEvent and Response.
// It handles both Claude and OpenAI SSE formats.
// The events channel is buffered (64). The result channel delivers exactly one final Response.
func ParseSSE(ctx context.Context, reader io.Reader) (<-chan StreamEvent, <-chan *Response) {
	return ParseSSEWithHook(ctx, reader, nil)
}

// ParseSSEWithHook is like ParseSSE but accepts a provider-specific hook for custom post-processing.
func ParseSSEWithHook(ctx context.Context, reader io.Reader, hook SSEParserHook) (<-chan StreamEvent, <-chan *Response) {
	events := make(chan StreamEvent, 64)
	results := make(chan *Response, 1)

	go func() {
		defer close(events)
		defer close(results)

		scanner := bufio.NewScanner(reader)
		// Allow lines up to 1MB for large tool call arguments
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

		var (
			currentEvent string                // tracks "event:" type
			resp         Response              // accumulated response
			toolCalls    = map[int]*ToolCall{} // accumulate tool_call deltas by index
		)

		sendEvents := func(evts []StreamEvent) {
			for _, e := range evts {
				select {
				case events <- e:
				case <-ctx.Done():
					return
				}
			}
		}

		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			default:
			}

			line := scanner.Text()
			kind, payload := classifySSELine(line)

			switch kind {
			case sseEvent:
				currentEvent = payload
			case sseDone:
				// Finalize response
				if len(toolCalls) > 0 {
					resp.ToolCalls = make([]ToolCall, 0, len(toolCalls))
					for i := 0; i < len(toolCalls); i++ {
						if tc, ok := toolCalls[i]; ok {
							resp.ToolCalls = append(resp.ToolCalls, *tc)
						}
					}
				}
				if resp.StopReason == "" {
					resp.StopReason = "end_turn"
				}
				select {
				case events <- StreamEvent{Type: "done"}:
				case <-ctx.Done():
					return
				}
				select {
				case results <- &resp:
				case <-ctx.Done():
					return
				}
				return
			case sseData:
				var raw map[string]any
				if err := json.Unmarshal([]byte(payload), &raw); err != nil {
					slog.Debug("SSE: failed to parse JSON", "payload", payload[:min(len(payload), 200)], "error", err)
					continue
				}

				// Apply hook first
				if hook != nil {
					hookEvents, skip := hook(raw)
					if skip {
						continue
					}
					if len(hookEvents) > 0 {
						sendEvents(hookEvents)
						continue
					}
				}

				// Auto-detect format: Claude vs OpenAI
				events2 := parseClaudeSSE(raw, currentEvent, &resp, toolCalls)
				if events2 == nil {
					events2 = parseOpenAISSE(raw, &resp, toolCalls)
				}
				if events2 != nil {
					sendEvents(events2)
				}

				currentEvent = "" // reset event type after processing

			case sseEmpty, sseOther:
				// no-op
			}
		}

		if err := scanner.Err(); err != nil {
			select {
			case events <- StreamEvent{Type: "error", Error: fmt.Errorf("SSE scanner error: %w", err)}:
			case <-ctx.Done():
			}
		}
	}()

	return events, results
}

// parseClaudeSSE attempts to parse Claude-format SSE events.
// Returns nil if the payload is not Claude format.
func parseClaudeSSE(raw map[string]any, eventType string, resp *Response, toolCalls map[int]*ToolCall) []StreamEvent {
	// Claude format has "type" at top level
	msgType, _ := raw["type"].(string)
	if msgType == "" && eventType == "" {
		return nil
	}
	// If no top-level type, use the event type
	if msgType == "" {
		msgType = eventType
	}

	switch msgType {
	case "message_start":
		// Extract message-level metadata
		if msg, ok := raw["message"].(map[string]any); ok {
			if m, ok := msg["model"].(string); ok {
				resp.Model = m
			}
			if usage, ok := msg["usage"].(map[string]any); ok {
				resp.Usage.InputTokens = jsonInt(usage, "input_tokens")
				resp.Usage.CacheRead = jsonInt(usage, "cache_read_input_tokens")
				resp.Usage.CacheWrite = jsonInt(usage, "cache_creation_input_tokens")
			}
			if sr, ok := msg["stop_reason"].(string); ok {
				resp.StopReason = sr
			}
		}
		return nil // no streaming event for message_start

	case "content_block_start":
		return nil

	case "content_block_delta":
		delta, ok := raw["delta"].(map[string]any)
		if !ok {
			return nil
		}
		deltaType, _ := delta["type"].(string)
		switch deltaType {
		case "text_delta":
			text, _ := delta["text"].(string)
			resp.Content += text
			return []StreamEvent{{Type: "content_delta", Content: text}}
		case "thinking_delta":
			thinking, _ := delta["thinking"].(string)
			resp.Thinking += thinking
			return []StreamEvent{{Type: "thinking_delta", Content: thinking}}
		case "input_json_delta":
			// Tool call partial JSON
			partialJSON, _ := delta["partial_json"].(string)
			idx := jsonInt(raw, "index")
			if _, exists := toolCalls[idx]; !exists {
				toolCalls[idx] = &ToolCall{}
			}
			toolCalls[idx].RawArgs += partialJSON
			return nil
		}

	case "content_block_stop":
		// When a content block stops, finalize tool calls
		idx := jsonInt(raw, "index")
		if tc, ok := toolCalls[idx]; ok {
			if tc.RawArgs != "" && tc.Arguments == nil {
				var args map[string]any
				if json.Unmarshal([]byte(tc.RawArgs), &args) == nil {
					tc.Arguments = args
				}
			}
		}
		return nil

	case "message_delta":
		if delta, ok := raw["delta"].(map[string]any); ok {
			if sr, ok := delta["stop_reason"].(string); ok {
				resp.StopReason = sr
			}
		}
		if usage, ok := raw["usage"].(map[string]any); ok {
			resp.Usage.OutputTokens = jsonInt(usage, "output_tokens")
		}
		return nil

	case "message_stop":
		return nil

	case "ping":
		return nil

	case "error":
		errMsg, _ := raw["error"].(map[string]any)
		msg := "unknown error"
		if errMsg != nil {
			if m, ok := errMsg["message"].(string); ok {
				msg = m
			}
		}
		return []StreamEvent{{Type: "error", Error: fmt.Errorf("API error: %s", msg)}}
	}

	return nil
}

// parseOpenAISSE attempts to parse OpenAI-format SSE events.
// Returns nil if the payload is not OpenAI format.
func parseOpenAISSE(raw map[string]any, resp *Response, toolCalls map[int]*ToolCall) []StreamEvent {
	// OpenAI format has "choices" array
	choices, ok := raw["choices"].([]any)
	if !ok || len(choices) == 0 {
		return nil
	}

	// Extract model
	if m, ok := raw["model"].(string); ok && resp.Model == "" {
		resp.Model = m
	}

	choice, ok := choices[0].(map[string]any)
	if !ok {
		return nil
	}

	var events []StreamEvent
	index := 0
	if idx, ok := choice["index"].(float64); ok {
		index = int(idx)
	}
	_ = index

	delta, ok := choice["delta"].(map[string]any)
	if ok {
		// Text content
		if content, ok := delta["content"].(string); ok && content != "" {
			resp.Content += content
			events = append(events, StreamEvent{Type: "content_delta", Content: content})
		}

		// Reasoning content (for reasoning models)
		if reasoning, ok := delta["reasoning_content"].(string); ok && reasoning != "" {
			resp.Thinking += reasoning
			events = append(events, StreamEvent{Type: "thinking_delta", Content: reasoning})
		}

		// Tool calls
		if tcList, ok := delta["tool_calls"].([]any); ok {
			for _, tcRaw := range tcList {
				tcMap, ok := tcRaw.(map[string]any)
				if !ok {
					continue
				}
				tcIdx := int(jsonFloat(tcMap, "index"))
				if _, exists := toolCalls[tcIdx]; !exists {
					toolCalls[tcIdx] = &ToolCall{}
				}
				tc := toolCalls[tcIdx]

				if id, ok := tcMap["id"].(string); ok {
					tc.ID = id
				}
				if fn, ok := tcMap["function"].(map[string]any); ok {
					if name, ok := fn["name"].(string); ok {
						tc.Name = name
					}
					if args, ok := fn["arguments"].(string); ok {
						tc.RawArgs += args
					}
				}
			}
		}
	}

	// Check finish_reason
	if fr, ok := choice["finish_reason"].(string); ok && fr != "" && fr != "null" {
		resp.StopReason = fr
		// Finalize tool calls
		if fr == "tool_calls" || fr == "function_call" {
			for i := 0; i < len(toolCalls); i++ {
				if tc, ok := toolCalls[i]; ok {
					if tc.RawArgs != "" && tc.Arguments == nil {
						var args map[string]any
						if json.Unmarshal([]byte(tc.RawArgs), &args) == nil {
							tc.Arguments = args
						}
					}
				}
			}
		}
	}

	// Usage (present in the last chunk for some providers)
	if usage, ok := raw["usage"].(map[string]any); ok {
		resp.Usage.InputTokens = jsonInt(usage, "prompt_tokens")
		resp.Usage.OutputTokens = jsonInt(usage, "completion_tokens")
	}

	return events
}

// jsonInt extracts an int from a map[string]any, handling float64 from JSON.
func jsonInt(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

// jsonFloat extracts a float64 from a map[string]any.
func jsonFloat(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}
