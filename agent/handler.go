package agent

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/imloama/generic-agent/llm"
)

// ToolDispatcher is a function that routes a tool call by name and returns
// a channel of DispatchEvent. This decouples the handler from the tools package,
// breaking the import cycle (agent -> tools -> agent).
type ToolDispatcher func(ctx context.Context, toolName string, args map[string]any, response *llm.Response, index int) <-chan DispatchEvent

// GenericAgentHandler implements Handler with tool dispatch.
// Port of Python's GenericAgentHandler from ga.py.
type GenericAgentHandler struct {
	*BaseHandler // embed for noop callbacks and working memory

	orch       *Orchestrator
	history    []string
	tempDir    string
	dispatcher ToolDispatcher

	mu sync.Mutex
}

// NewGenericAgentHandler creates a handler with tool dispatch capability.
func NewGenericAgentHandler(orch *Orchestrator, historyInfo []string, tempDir string) *GenericAgentHandler {
	h := &GenericAgentHandler{
		BaseHandler: NewBaseHandler(),
		orch:        orch,
		history:     historyInfo,
		tempDir:     tempDir,
		dispatcher:  orch.toolDispatcher,
	}
	// Store history info in working memory for anchor prompt access
	if len(historyInfo) > 0 {
		h.SetWorking("_history_info", historyInfo)
	}
	return h
}

// Dispatch routes a tool call to the appropriate tool via the dispatcher.
func (h *GenericAgentHandler) Dispatch(ctx context.Context, toolName string, args map[string]any, response *llm.Response, index int) <-chan DispatchEvent {
	if h.dispatcher == nil {
		ch := make(chan DispatchEvent, 1)
		ch <- DispatchEvent{
			Result: &StepOutcome{
				Data:       fmt.Sprintf("no tool dispatcher configured: %s", toolName),
				NextPrompt: "",
			},
		}
		close(ch)
		return ch
	}
	return h.dispatcher(ctx, toolName, args, response, index)
}

// TurnEndCallback overrides BaseHandler to add agent-specific behavior.
// It invokes the standalone TurnEndCallback from turn_end.go for summary
// extraction, safety prompts, and memory injection, then runs registered hooks.
func (h *GenericAgentHandler) TurnEndCallback(ctx context.Context, response *llm.Response, toolCalls []llm.ToolCall, toolResults []llm.ToolResult, turn int, nextPrompt string, exitReason map[string]any) string {
	// Determine memory directory
	memDir := ""
	if h.orch != nil && h.orch.memorySvc != nil {
		memDir = h.orch.memorySvc.BaseDir()
	}

	// Apply standalone turn-end logic (summary, safety, memory injection)
	nextPrompt = TurnEndCallback(ctx, h, h.currentClient(), response, toolCalls, toolResults, turn, nextPrompt, exitReason, memDir)

	// Run registered hooks from BaseHandler
	return h.BaseHandler.TurnEndCallback(ctx, response, toolCalls, toolResults, turn, nextPrompt, exitReason)
}

// ToolBeforeCallback overrides BaseHandler to add logging.
func (h *GenericAgentHandler) ToolBeforeCallback(ctx context.Context, toolName string, args map[string]any, response *llm.Response) {
	slog.Debug("tool before", "tool", toolName, "args", CompactToolArgs(toolName, args))
	h.BaseHandler.ToolBeforeCallback(ctx, toolName, args, response)
}

// ToolAfterCallback overrides BaseHandler to add logging.
func (h *GenericAgentHandler) ToolAfterCallback(ctx context.Context, toolName string, args map[string]any, response *llm.Response, result *StepOutcome) {
	if result != nil {
		slog.Debug("tool after", "tool", toolName, "has_data", result.Data != nil, "should_exit", result.ShouldExit)
	}
	h.BaseHandler.ToolAfterCallback(ctx, toolName, args, response, result)
}

// currentClient returns the current LLM client from the orchestrator.
func (h *GenericAgentHandler) currentClient() llm.ToolClient {
	if h.orch != nil {
		return h.orch.currentLLM
	}
	return nil
}
