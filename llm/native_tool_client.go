package llm

import (
	"context"
	"sync"
)

// NativeToolClient wraps an LLMBackend with native tool calling support.
// It tracks pending tool IDs and merges tool results with new user messages.
type NativeToolClient struct {
	backend      LLMBackend
	pendingIDs   []string
	cachedTools  []ToolSchema
	mu           sync.Mutex
}

// NewNativeToolClient creates a NativeToolClient wrapping the given backend.
func NewNativeToolClient(backend LLMBackend) *NativeToolClient {
	return &NativeToolClient{
		backend: backend,
	}
}

// Chat sends messages with tool schemas and returns a streaming response.
// It merges any pending tool results from previous turns into the message list.
func (c *NativeToolClient) Chat(ctx context.Context, messages []Message, tools []ToolSchema) (*StreamResult, error) {
	c.mu.Lock()
	c.cachedTools = tools
	pending := c.pendingIDs
	c.pendingIDs = nil
	c.mu.Unlock()

	// Build the full message list: prepend any pending tool result context
	fullMessages := make([]Message, 0, len(messages)+len(pending))

	// If there are pending tool IDs that haven't been delivered, we need
	// tool result messages. These should already be in the history from
	// the caller, so we just pass through.
	fullMessages = append(fullMessages, messages...)

	systemPrompt := ""
	req := &ChatRequest{
		Messages:     fullMessages,
		Tools:        tools,
		SystemPrompt: systemPrompt,
		Stream:       true,
	}

	result, err := c.backend.ChatStream(ctx, req)
	if err != nil {
		return nil, err
	}

	// Wrap the result to intercept tool calls and track pending IDs
	return c.wrapResult(result), nil
}

// Backend returns the underlying LLM backend.
func (c *NativeToolClient) Backend() LLMBackend {
	return c.backend
}

// ResetTools clears cached tool descriptions and pending IDs.
func (c *NativeToolClient) ResetTools() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cachedTools = nil
	c.pendingIDs = nil
}

// wrapResult wraps a StreamResult to track tool call IDs from the response.
func (c *NativeToolClient) wrapResult(sr *StreamResult) *StreamResult {
	// We need to intercept the result to extract tool call IDs
	wrappedEvents := make(chan StreamEvent, 64)
	wrappedResult := make(chan *Response, 1)

	go func() {
		defer close(wrappedEvents)
		defer close(wrappedResult)

		for {
			select {
			case evt, ok := <-sr.Events:
				if !ok {
					return
				}
				// Forward tool_call_delta events and track tool call IDs
				if evt.ToolCall != nil && evt.ToolCall.ID != "" {
					c.mu.Lock()
					c.pendingIDs = append(c.pendingIDs, evt.ToolCall.ID)
					c.mu.Unlock()
				}
				select {
				case wrappedEvents <- evt:
				default:
				}
			case resp, ok := <-sr.Result:
				if !ok {
					return
				}
				// Track all tool call IDs from final response
				if resp != nil {
					c.mu.Lock()
					for _, tc := range resp.ToolCalls {
						c.pendingIDs = append(c.pendingIDs, tc.ID)
					}
					c.mu.Unlock()
				}
				wrappedResult <- resp
				return
			}
		}
	}()

	return &StreamResult{Events: wrappedEvents, Result: wrappedResult}
}
