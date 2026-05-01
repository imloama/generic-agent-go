package agent

import (
	"context"

	"github.com/imloama/generic-agent/llm"
)

// StepOutcome is the result of a single tool dispatch.
type StepOutcome struct {
	Data       any    // tool return data
	NextPrompt string // prompt to send back to LLM (empty = task done)
	ShouldExit bool   // true = user intervention needed, stop loop
}

// DispatchEvent is used for tool dispatch (internal).
// Single channel: text chunks during execution, final StepOutcome on completion.
type DispatchEvent struct {
	Text   string        // streaming output text (display to user)
	Result *StepOutcome  // non-nil on the terminal event (dispatch complete)
}

// TurnEndLocals defines the data available to _turn_end_hooks.
type TurnEndLocals struct {
	Response    *llm.Response
	ToolCalls   []llm.ToolCall
	ToolResults []llm.ToolResult
	Turn        int
	NextPrompt  string
	ExitReason  map[string]any
}

// TurnEndHook is registered by frontends for post-processing after each agent turn.
type TurnEndHook func(locals TurnEndLocals)

// Handler handles tool dispatch and lifecycle callbacks.
type Handler interface {
	// Dispatch routes a tool call to the appropriate handler method.
	// index is the position of this tool call in the parallel batch (0-based).
	// When index > 0, the anchor prompt is skipped.
	Dispatch(ctx context.Context, toolName string, args map[string]any, response *llm.Response, index int) <-chan DispatchEvent
	// TurnEndCallback is called at the end of each agent turn.
	TurnEndCallback(ctx context.Context, response *llm.Response, toolCalls []llm.ToolCall, toolResults []llm.ToolResult, turn int, nextPrompt string, exitReason map[string]any) string
	// Lifecycle callbacks
	ToolBeforeCallback(ctx context.Context, toolName string, args map[string]any, response *llm.Response)
	ToolAfterCallback(ctx context.Context, toolName string, args map[string]any, response *llm.Response, result *StepOutcome)
	// DoneHooks manages the queue of follow-up tasks.
	PopDoneHook() string
	HasDoneHooks() bool
	// Working memory access
	GetWorking() map[string]any
	SetWorking(key string, value any)
}
