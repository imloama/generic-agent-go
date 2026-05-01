package agent

import (
	"context"
	"fmt"
	"sync"

	"github.com/imloama/generic-agent/llm"
)

// BaseHandler provides a base implementation of Handler with noop callbacks.
// Embed this in concrete handler types to avoid implementing every method.
type BaseHandler struct {
	MaxTurns     int
	CurrentTurn  int
	Working      map[string]any
	DoneHooks    []string
	HistoryInfo  []string
	TurnEndHooks map[string]TurnEndHook
	cancelFunc   context.CancelFunc

	mu sync.RWMutex
}

// NewBaseHandler creates a BaseHandler with sensible defaults.
func NewBaseHandler() *BaseHandler {
	return &BaseHandler{
		MaxTurns:     50,
		CurrentTurn:  0,
		Working:      make(map[string]any),
		DoneHooks:    nil,
		HistoryInfo:  nil,
		TurnEndHooks: make(map[string]TurnEndHook),
	}
}

// SetCancelFunc stores the context cancellation function.
func (b *BaseHandler) SetCancelFunc(fn context.CancelFunc) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cancelFunc = fn
}

// Cancel calls the stored cancellation function if set.
func (b *BaseHandler) Cancel() {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.cancelFunc != nil {
		b.cancelFunc()
	}
}

// Dispatch routes a tool call. Base implementation returns a channel with
// a single error result. Concrete handlers should override this.
func (b *BaseHandler) Dispatch(ctx context.Context, toolName string, args map[string]any, response *llm.Response, index int) <-chan DispatchEvent {
	ch := make(chan DispatchEvent, 1)
	ch <- DispatchEvent{
		Text: "",
		Result: &StepOutcome{
			Data:       fmt.Sprintf("no handler for tool: %s", toolName),
			NextPrompt: "",
			ShouldExit: false,
		},
	}
	close(ch)
	return ch
}

// TurnEndCallback is a noop base implementation that runs registered hooks.
func (b *BaseHandler) TurnEndCallback(ctx context.Context, response *llm.Response, toolCalls []llm.ToolCall, toolResults []llm.ToolResult, turn int, nextPrompt string, exitReason map[string]any) string {
	b.mu.RLock()
	hooks := make(map[string]TurnEndHook, len(b.TurnEndHooks))
	for k, v := range b.TurnEndHooks {
		hooks[k] = v
	}
	b.mu.RUnlock()

	locals := TurnEndLocals{
		Response:    response,
		ToolCalls:   toolCalls,
		ToolResults: toolResults,
		Turn:        turn,
		NextPrompt:  nextPrompt,
		ExitReason:  exitReason,
	}

	for _, hook := range hooks {
		hook(locals)
		select {
		case <-ctx.Done():
			return nextPrompt
		default:
		}
	}

	return nextPrompt
}

// ToolBeforeCallback is a noop base implementation.
func (b *BaseHandler) ToolBeforeCallback(ctx context.Context, toolName string, args map[string]any, response *llm.Response) {
	// noop
}

// ToolAfterCallback is a noop base implementation.
func (b *BaseHandler) ToolAfterCallback(ctx context.Context, toolName string, args map[string]any, response *llm.Response, result *StepOutcome) {
	// noop
}

// PopDoneHook removes and returns the first done hook, or empty string if none.
func (b *BaseHandler) PopDoneHook() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.DoneHooks) == 0 {
		return ""
	}
	hook := b.DoneHooks[0]
	b.DoneHooks = b.DoneHooks[1:]
	return hook
}

// HasDoneHooks returns true if there are pending done hooks.
func (b *BaseHandler) HasDoneHooks() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.DoneHooks) > 0
}

// GetWorking returns the working memory map.
func (b *BaseHandler) GetWorking() map[string]any {
	b.mu.RLock()
	defer b.mu.RUnlock()
	// Return a copy to avoid data races
	cp := make(map[string]any, len(b.Working))
	for k, v := range b.Working {
		cp[k] = v
	}
	return cp
}

// SetWorking sets a key in working memory.
func (b *BaseHandler) SetWorking(key string, value any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Working[key] = value
}
