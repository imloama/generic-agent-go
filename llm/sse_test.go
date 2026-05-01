package llm

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// buildClaudeSSE builds a typical Claude-format SSE stream.
func buildClaudeSSE() string {
	return strings.Join([]string{
		`event: message_start`,
		`data: {"type":"message_start","message":{"id":"msg_123","model":"claude-3","role":"assistant"}}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" world"}}`,
		``,
		`event: message_delta`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":10}}`,
		``,
		`event: message_stop`,
		`data: {"type":"message_stop"}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")
}

func collectSSE(events <-chan StreamEvent, results <-chan *Response) ([]StreamEvent, *Response, error) {
	var allEvents []StreamEvent
	var resp *Response
	timeout := time.After(10 * time.Second)

	// Phase 1: read until we get the result
	for resp == nil {
		select {
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			allEvents = append(allEvents, ev)
		case r, ok := <-results:
			if ok {
				resp = r
			}
			if !ok {
				results = nil
			}
		case <-timeout:
			return nil, nil, fmt.Errorf("timed out waiting for result")
		}
	}

	// Phase 2: drain remaining events until channel closes
	if events != nil {
	drain:
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					break drain
				}
				allEvents = append(allEvents, ev)
			case <-timeout:
				return nil, nil, fmt.Errorf("timed out draining events")
			}
		}
	}

	return allEvents, resp, nil
}

func TestParseSSE_ClaudeFormat(t *testing.T) {
	reader := strings.NewReader(buildClaudeSSE())
	events, results := ParseSSE(context.Background(), reader)

	allEvents, resp, err := collectSSE(events, results)
	if err != nil {
		t.Fatalf("collectSSE: %v", err)
	}

	// Check response content
	if resp.Content != "Hello world" {
		t.Errorf("Content = %q, want %q", resp.Content, "Hello world")
	}
	if resp.Model != "claude-3" {
		t.Errorf("Model = %q, want %q", resp.Model, "claude-3")
	}
	if resp.StopReason != "end_turn" {
		t.Errorf("StopReason = %q, want %q", resp.StopReason, "end_turn")
	}
	if resp.Usage.OutputTokens != 10 {
		t.Errorf("OutputTokens = %d, want %d", resp.Usage.OutputTokens, 10)
	}

	// Check streaming events
	var contentEvents []StreamEvent
	var doneSeen bool
	for _, ev := range allEvents {
		if ev.Type == "content_delta" {
			contentEvents = append(contentEvents, ev)
		}
		if ev.Type == "done" {
			doneSeen = true
		}
	}

	if !doneSeen {
		t.Error("expected done event")
	}
	if len(contentEvents) != 2 {
		t.Fatalf("content events count = %d, want 2", len(contentEvents))
	}
	if contentEvents[0].Content != "Hello" {
		t.Errorf("first content = %q, want %q", contentEvents[0].Content, "Hello")
	}
	if contentEvents[1].Content != " world" {
		t.Errorf("second content = %q, want %q", contentEvents[1].Content, " world")
	}
}

func TestParseSSE_OpenAIFormat(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4","choices":[{"index":0,"delta":{"content":"Hi"},"finish_reason":null}]}`,
		``,
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4","choices":[{"index":0,"delta":{"content":" there"},"finish_reason":null}]}`,
		``,
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	events, results := ParseSSE(context.Background(), strings.NewReader(sse))

	var contentEvents []StreamEvent
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				goto checkResult
			}
			if ev.Type == "content_delta" {
				contentEvents = append(contentEvents, ev)
			}
		case <-timeout:
			t.Fatal("timed out")
		}
	}
checkResult:
	select {
	case resp, ok := <-results:
		if !ok {
			t.Fatal("results channel closed without response")
		}
		if resp.Content != "Hi there" {
			t.Errorf("Content = %q, want %q", resp.Content, "Hi there")
		}
		if resp.Model != "gpt-4" {
			t.Errorf("Model = %q, want %q", resp.Model, "gpt-4")
		}
		if resp.StopReason != "stop" {
			t.Errorf("StopReason = %q, want %q", resp.StopReason, "stop")
		}
		if resp.Usage.InputTokens != 10 {
			t.Errorf("InputTokens = %d, want %d", resp.Usage.InputTokens, 10)
		}
		if resp.Usage.OutputTokens != 5 {
			t.Errorf("OutputTokens = %d, want %d", resp.Usage.OutputTokens, 5)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for result")
	}
	if len(contentEvents) != 2 {
		t.Errorf("content events count = %d, want 2", len(contentEvents))
	}
}

func TestParseSSE_OpenAIToolCalls(t *testing.T) {
	// OpenAI tool call: arguments sent as JSON string in one chunk,
	// followed by finish_reason="tool_calls" to finalize.
	sse := strings.Join([]string{
		`data: {"id":"chatcmpl-1","model":"gpt-4","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_abc","function":{"name":"read_file","arguments":"{\"path\":\"/tmp/f\"}"}}]},"finish_reason":null}]}`,
		``,
		`data: {"id":"chatcmpl-1","model":"gpt-4","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	_, results := ParseSSE(context.Background(), strings.NewReader(sse))

	timeout := time.After(5 * time.Second)
	select {
	case resp, ok := <-results:
		if !ok {
			t.Fatal("results channel closed without response")
		}
		if len(resp.ToolCalls) != 1 {
			t.Fatalf("ToolCalls count = %d, want 1", len(resp.ToolCalls))
		}
		tc := resp.ToolCalls[0]
		if tc.ID != "call_abc" {
			t.Errorf("ToolCall.ID = %q, want %q", tc.ID, "call_abc")
		}
		if tc.Name != "read_file" {
			t.Errorf("ToolCall.Name = %q, want %q", tc.Name, "read_file")
		}
		pathVal, _ := tc.Arguments["path"].(string)
		if pathVal != "/tmp/f" {
			t.Errorf("ToolCall.Arguments[\"path\"] = %q, want %q", pathVal, "/tmp/f")
		}
		if resp.StopReason != "tool_calls" {
			t.Errorf("StopReason = %q, want %q", resp.StopReason, "tool_calls")
		}
	case <-timeout:
		t.Fatal("timed out")
	}
}

func TestParseSSE_DONESentinel(t *testing.T) {
	// Minimal stream: just [DONE]
	sse := "data: [DONE]\n\n"
	events, results := ParseSSE(context.Background(), strings.NewReader(sse))

	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("events closed before done")
			}
			if ev.Type == "done" {
				goto checkResult
			}
		case <-timeout:
			t.Fatal("timed out")
		}
	}
checkResult:
	select {
	case resp, ok := <-results:
		if !ok {
			t.Fatal("results closed without response")
		}
		if resp.StopReason != "end_turn" {
			t.Errorf("StopReason = %q, want %q (default)", resp.StopReason, "end_turn")
		}
	case <-timeout:
		t.Fatal("timed out waiting for result")
	}
}

func TestParseSSE_EmptyAndMalformedData(t *testing.T) {
	sse := strings.Join([]string{
		`data:`,
		``,
		`data: `,
		``,
		`data: not-json`,
		``,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	_, results := ParseSSE(context.Background(), strings.NewReader(sse))

	timeout := time.After(5 * time.Second)
	select {
	case resp, ok := <-results:
		if !ok {
			t.Fatal("results closed without response")
		}
		// Should have parsed the one valid event, skipping bad lines
		if resp.Content != "ok" {
			t.Errorf("Content = %q, want %q", resp.Content, "ok")
		}
	case <-timeout:
		t.Fatal("timed out")
	}
}

func TestParseSSE_WithHook(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"original"}}`,
		``,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"filtered"}}`,
		``,
		`data: {"custom":"event"}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	// Hook that skips "filtered" events and injects custom events
	hook := func(raw map[string]any) ([]StreamEvent, bool) {
		// Skip events containing "filtered" delta text
		if delta, ok := raw["delta"].(map[string]any); ok {
			if txt, ok := delta["text"].(string); ok && txt == "filtered" {
				return nil, true // skip entirely
			}
		}
		// Handle custom event types (no Claude/OpenAI format match)
		if _, ok := raw["custom"]; ok {
			return []StreamEvent{{Type: "content_delta", Content: "hooked"}}, false
		}
		return nil, false // pass through to normal parsing
	}

	eventsCh, resultsCh := ParseSSEWithHook(context.Background(), strings.NewReader(sse), hook)

	allEvents, resp, err := collectSSE(eventsCh, resultsCh)
	if err != nil {
		t.Fatalf("collectSSE: %v", err)
	}

	// resp.Content only includes what Claude parser accumulated:
	// "original" was parsed, "filtered" was skipped by hook, "custom" was handled by hook (not Claude parser)
	if resp.Content != "original" {
		t.Errorf("Content = %q, want %q", resp.Content, "original")
	}

	// Events channel should have: "original" from Claude parser + "hooked" from custom hook
	var gotContent []string
	for _, ev := range allEvents {
		if ev.Type == "content_delta" {
			gotContent = append(gotContent, ev.Content)
		}
	}

	wantEvents := []string{"original", "hooked"}
	if len(gotContent) != len(wantEvents) {
		t.Fatalf("events = %v, want %v", gotContent, wantEvents)
	}
	for i, w := range wantEvents {
		if gotContent[i] != w {
			t.Errorf("events[%d] = %q, want %q", i, gotContent[i], w)
		}
	}
}

func TestParseSSE_ClaudeThinking(t *testing.T) {
	sse := strings.Join([]string{
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"let me think"}}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"answer"}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	events, results := ParseSSE(context.Background(), strings.NewReader(sse))

	var thinkingEvents []StreamEvent
	var contentEvents []StreamEvent
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				goto checkResult
			}
			switch ev.Type {
			case "thinking_delta":
				thinkingEvents = append(thinkingEvents, ev)
			case "content_delta":
				contentEvents = append(contentEvents, ev)
			}
		case <-timeout:
			t.Fatal("timed out")
		}
	}
checkResult:
	select {
	case resp, ok := <-results:
		if !ok {
			t.Fatal("results closed")
		}
		if resp.Thinking != "let me think" {
			t.Errorf("Thinking = %q, want %q", resp.Thinking, "let me think")
		}
		if resp.Content != "answer" {
			t.Errorf("Content = %q, want %q", resp.Content, "answer")
		}
	case <-timeout:
		t.Fatal("timed out")
	}
	if len(thinkingEvents) != 1 {
		t.Errorf("thinking events = %d, want 1", len(thinkingEvents))
	}
	if len(contentEvents) != 1 {
		t.Errorf("content events = %d, want 1", len(contentEvents))
	}
}

func TestParseSSE_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	sse := buildClaudeSSE()
	events, results := ParseSSE(ctx, strings.NewReader(sse))

	// With immediate cancellation, channels should close without delivering
	timeout := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				goto checkResults
			}
		case _, ok := <-results:
			if !ok {
				return // both closed, test passes
			}
		case <-timeout:
			t.Fatal("timed out - channels should have closed on cancelled context")
		}
	}
checkResults:
	// events closed, check results
	select {
	case _, ok := <-results:
		if !ok {
			return // both closed
		}
	case <-timeout:
		t.Fatal("timed out waiting for results to close")
	}
}

func TestClassifySSELine(t *testing.T) {
	tests := []struct {
		name      string
		line      string
		wantKind  SSEEventType
		wantValue string
	}{
		{"data line", "data: {\"key\":\"val\"}", sseData, `{"key":"val"}`},
		{"data DONE", "data: [DONE]", sseDone, ""},
		{"data DONE no space", "data:[DONE]", sseDone, ""},
		{"event line", "event: message_start", sseEvent, "message_start"},
		{"event no space", "event:message_stop", sseEvent, "message_stop"},
		{"empty line", "", sseEmpty, ""},
		{"blank line", "   ", sseEmpty, ""},
		{"comment", ": this is a comment", sseOther, ""},
		{"unknown", "id: 12345", sseOther, ""},
		{"data no space", "data:hello", sseData, "hello"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, value := classifySSELine(tt.line)
			if kind != tt.wantKind {
				t.Errorf("kind = %v, want %v", kind, tt.wantKind)
			}
			if value != tt.wantValue {
				t.Errorf("value = %q, want %q", value, tt.wantValue)
			}
		})
	}
}
