package agent

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/imloama/generic-agent/llm"
)

// LoopEvent represents an event emitted by the agent runner loop.
// Text events carry streaming output; Result events carry the final exit reason.
type LoopEvent struct {
	Text   string         // streaming text output
	Result map[string]any // non-nil on loop completion with exit_reason
}

// AgentRunnerLoop is the core agent execution loop.
// Port of Python agent_loop.py:42-97.
//
// It repeatedly:
//  1. Sends messages to the LLM via client.Chat with tool schemas
//  2. Reads StreamResult: Events channel for streaming display, Result for final response
//  3. If no tool_calls → creates synthetic "no_tool" call via HandleNoTool
//  4. For each tool_call → handler.Dispatch() → reads DispatchEvent channel
//  5. Checks StepOutcome.ShouldExit → break with EXITED
//  6. Checks StepOutcome.NextPrompt empty → break with CURRENT_TASK_DONE
//  7. Collects tool_results and next_prompts
//  8. Checks _done_hooks if no next_prompts and no exit
//  9. Calls handler.TurnEndCallback()
//  10. Builds next message with tool_results
//
// Returns a read-only channel of LoopEvent and any startup error.
func AgentRunnerLoop(
	ctx context.Context,
	client llm.ToolClient,
	systemPrompt string,
	userInput string,
	handler Handler,
	toolsSchema []llm.ToolSchema,
	maxTurns int,
	verbose bool,
) (<-chan LoopEvent, error) {
	events := make(chan LoopEvent, 128)

	// Build initial messages
	messages := []llm.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userInput},
	}

	go func() {
		defer close(events)

		var exitReason map[string]any

		for turn := 0; turn < maxTurns; turn++ {
			// Check context cancellation
			select {
			case <-ctx.Done():
				exitReason = map[string]any{
					"reason":  "cancelled",
					"message": ctx.Err().Error(),
				}
				events <- LoopEvent{Result: exitReason}
				return
			default:
			}

			slog.Debug("agent loop turn", "turn", turn+1, "max_turns", maxTurns)

			// Step 1: Call LLM with tools schema
			streamResult, err := client.Chat(ctx, messages, toolsSchema)
			if err != nil {
				slog.Error("LLM chat error", "error", err)
				exitReason = map[string]any{
					"reason":  "error",
					"message": err.Error(),
				}
				events <- LoopEvent{Result: exitReason}
				return
			}

			// Step 2: Read streaming events and final response
			var response *llm.Response
			for {
				select {
				case ev, ok := <-streamResult.Events:
					if !ok {
						continue
					}
					if ev.Error != nil {
						slog.Error("stream event error", "error", ev.Error)
						exitReason = map[string]any{
							"reason":  "stream_error",
							"message": ev.Error.Error(),
						}
						events <- LoopEvent{Result: exitReason}
						return
					}
					if ev.Content != "" {
						events <- LoopEvent{Text: ev.Content}
					}
				case resp, ok := <-streamResult.Result:
					if ok && resp != nil {
						response = resp
					}
					goto responseReady
				case <-ctx.Done():
					exitReason = map[string]any{
						"reason":  "cancelled",
						"message": ctx.Err().Error(),
					}
					events <- LoopEvent{Result: exitReason}
					return
				}
			}

		responseReady:
			if response == nil {
				slog.Error("no response received from LLM")
				exitReason = map[string]any{
					"reason":  "error",
					"message": "no response received from LLM",
				}
				events <- LoopEvent{Result: exitReason}
				return
			}

			// Add assistant response to history
			assistantMsg := llm.Message{
				Role:      "assistant",
				Content:   response.Content,
				ToolCalls: response.ToolCalls,
			}
			messages = append(messages, assistantMsg)

			// Step 3: Handle no-tool case
			if len(response.ToolCalls) == 0 {
				outcome := HandleNoTool(ctx, response, handler)
				if outcome.ShouldExit {
					exitReason = map[string]any{
						"reason": "exited",
						"turn":   turn + 1,
					}
					events <- LoopEvent{Result: exitReason}
					return
				}
				if outcome.NextPrompt == "" {
					// Task is done
					exitReason = map[string]any{
						"reason": "current_task_done",
						"turn":   turn + 1,
					}
					events <- LoopEvent{Result: exitReason}
					return
				}
				// Continue with next prompt
				messages = append(messages, llm.Message{Role: "user", Content: outcome.NextPrompt})
				continue
			}

			// Step 4-6: Process tool calls
			var toolResults []llm.ToolResult
			var nextPrompts []string

			for i, tc := range response.ToolCalls {
				// Check context before each tool dispatch
				select {
				case <-ctx.Done():
					exitReason = map[string]any{
						"reason":  "cancelled",
						"message": ctx.Err().Error(),
					}
					events <- LoopEvent{Result: exitReason}
					return
				default:
				}

				// Fire before callback
				handler.ToolBeforeCallback(ctx, tc.Name, tc.Arguments, response)

				// Dispatch the tool call
				dispatchCh := handler.Dispatch(ctx, tc.Name, tc.Arguments, response, i)

				// Read dispatch events
				var outcome *StepOutcome
				for ev := range dispatchCh {
					if ev.Text != "" {
						events <- LoopEvent{Text: ev.Text}
					}
					if ev.Result != nil {
						outcome = ev.Result
					}
				}

				// Fire after callback
				handler.ToolAfterCallback(ctx, tc.Name, tc.Arguments, response, outcome)

				if outcome == nil {
					// No outcome — treat as empty result
					toolResults = append(toolResults, llm.ToolResult{
						ToolUseID: tc.ID,
						Content:   "",
						IsError:   false,
					})
					continue
				}

				// Build tool result content
				resultContent := fmt.Sprintf("%v", outcome.Data)
				toolResults = append(toolResults, llm.ToolResult{
					ToolUseID: tc.ID,
					Content:   resultContent,
					IsError:   false,
				})

				// Step 5: Check should exit
				if outcome.ShouldExit {
					exitReason = map[string]any{
						"reason": "exited",
						"turn":   turn + 1,
						"tool":   tc.Name,
					}
					events <- LoopEvent{Result: exitReason}
					return
				}

				// Step 6: Collect next prompts
				if outcome.NextPrompt != "" {
					nextPrompts = append(nextPrompts, outcome.NextPrompt)
				}
			}

			// Step 7: Determine next step
			if len(nextPrompts) == 0 {
				// No next prompts — check done hooks
				if handler.HasDoneHooks() {
					hook := handler.PopDoneHook()
					if hook != "" {
						nextPrompts = append(nextPrompts, hook)
					}
				}

				if len(nextPrompts) == 0 {
					// No prompts and no hooks — task done
					exitReason = map[string]any{
						"reason": "current_task_done",
						"turn":   turn + 1,
					}
					events <- LoopEvent{Result: exitReason}
					return
				}
			}

			// Step 8: Turn end callback
			nextPrompt := nextPrompts[0]
			// If multiple next prompts, concatenate them
			if len(nextPrompts) > 1 {
				combined := ""
				for i, p := range nextPrompts {
					if i > 0 {
						combined += "\n\n"
					}
					combined += p
				}
				nextPrompt = combined
			}

			nextPrompt = handler.TurnEndCallback(ctx, response, response.ToolCalls, toolResults, turn+1, nextPrompt, nil)

			// Step 9: Build next message with tool results
			if len(toolResults) > 0 {
				// Send tool results as a single user message
				var resultParts []string
				for _, tr := range toolResults {
					if tr.IsError {
						resultParts = append(resultParts, fmt.Sprintf("[ERROR] %s", tr.Content))
					} else {
						resultParts = append(resultParts, tr.Content)
					}
				}
				combined := ""
				for i, p := range resultParts {
					if i > 0 {
						combined += "\n\n"
					}
					combined += p
				}
				if nextPrompt != "" {
					combined += "\n\n" + nextPrompt
				}
				messages = append(messages, llm.Message{Role: "user", Content: combined})
			} else {
				// No tool results — just send next prompt
				if nextPrompt != "" {
					messages = append(messages, llm.Message{Role: "user", Content: nextPrompt})
				}
			}

			slog.Debug("turn completed",
				"turn", turn+1,
				"tool_calls", len(response.ToolCalls),
				"next_prompt_len", len(nextPrompt),
				"messages", len(messages),
			)
		}

		// Exceeded max turns
		exitReason = map[string]any{
			"reason": "max_turns_reached",
			"turn":   maxTurns,
		}
		events <- LoopEvent{Result: exitReason}
	}()

	return events, nil
}
