package llm

import "context"

// StreamResult captures both streaming chunks and the final assembled response.
// Used for LLM communication (external SSE).
type StreamResult struct {
	Events <-chan StreamEvent // buffered(64): incremental SSE chunks
	Result <-chan *Response   // unbuffered: final assembled response, sent exactly once
}

// StreamEvent represents an incremental SSE event from an LLM API.
type StreamEvent struct {
	Type     string    // "content_delta", "tool_call_delta", "thinking_delta", "done", "error"
	Content  string    // text content delta
	ToolCall *ToolCall // non-nil for tool_call events
	Error    error     // non-nil for error events
}

// Response is the fully assembled LLM response.
type Response struct {
	Content   string     // main text content
	Thinking  string     // thinking/reasoning content (if supported)
	ToolCalls []ToolCall // tool calls requested by the model
	StopReason string   // "end_turn", "tool_use", "max_tokens", "stop"
	Model     string     // model that generated this response
	Usage     Usage      // token usage stats
}

// Usage tracks token consumption.
type Usage struct {
	InputTokens  int
	OutputTokens int
	CacheRead    int // tokens read from prompt cache
	CacheWrite   int // tokens written to prompt cache
}

// Message represents a chat message.
type Message struct {
	Role       string     // "system", "user", "assistant"
	Content    string     // text content
	ToolCalls  []ToolCall // for assistant messages with tool calls
	ToolResult *ToolResult // for tool result messages
}

// ToolCall represents a tool call from the LLM.
type ToolCall struct {
	ID       string         // unique tool call ID
	Name     string         // tool name
	Arguments map[string]any // parsed arguments
	RawArgs  string         // raw JSON arguments string
}

// ToolResult is the result of executing a tool call.
type ToolResult struct {
	ToolUseID string // matches ToolCall.ID
	Content   string // result content
	IsError   bool   // true if tool execution failed
}

// ToolSchema defines the JSON schema for a tool.
type ToolSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ChatRequest is the request to send to an LLM backend.
type ChatRequest struct {
	Messages     []Message    // conversation messages
	Tools        []ToolSchema // available tools (may be empty)
	SystemPrompt string       // system prompt (separate from messages for some providers)
	MaxTokens    int          // max output tokens
	Temperature  float64      // sampling temperature
	Stream       bool         // whether to stream the response
}

// LLMBackend handles raw communication with an LLM API.
// Does NOT know about tools — just sends messages and returns streaming responses.
type LLMBackend interface {
	// ChatStream sends messages and returns a StreamResult.
	ChatStream(ctx context.Context, req *ChatRequest) (*StreamResult, error)
	// Chat sends messages and returns a complete response (non-streaming).
	Chat(ctx context.Context, req *ChatRequest) (*Response, error)
	// History management
	GetHistory() []Message
	SetHistory(messages []Message)
	// TrimHistory compresses old messages to fit context window.
	TrimHistory(maxTokens int)
	// Metadata
	GetModel() string
	GetName() string
	// Configuration
	SetExtraSystemPrompt(prompt string)
}

// ToolClient wraps an LLMBackend and adds tool calling capability.
type ToolClient interface {
	// Chat sends messages with tool schemas and returns streaming response.
	Chat(ctx context.Context, messages []Message, tools []ToolSchema) (*StreamResult, error)
	// Backend returns the underlying LLM backend.
	Backend() LLMBackend
	// ResetTools clears cached tool descriptions.
	ResetTools()
}
