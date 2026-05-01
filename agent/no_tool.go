package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/imloama/generic-agent/llm"
)

// codeBlockRegex matches large code blocks in responses.
var codeBlockRegex = regexp.MustCompile("(?s)```.*?```")

// HandleNoTool processes the case when the LLM response contains no tool calls.
// Port of ga.py:441-489.
//
// It handles:
// - Empty response retry
// - max_tokens stop detection
// - Plan-mode completion check
// - Large code block detection (suggests file write)
func HandleNoTool(ctx context.Context, response *llm.Response, handler Handler) *StepOutcome {
	content := strings.TrimSpace(response.Content)

	// Case 1: Empty response — treat as retryable
	if content == "" {
		return &StepOutcome{
			Data:       nil,
			NextPrompt: "Your previous response was empty. Please continue.",
			ShouldExit: false,
		}
	}

	// Case 2: max_tokens stop — ask model to continue
	if response.StopReason == "max_tokens" {
		return &StepOutcome{
			Data:       nil,
			NextPrompt: "Your previous response was cut off due to max_tokens. Please continue from where you left off.",
			ShouldExit: false,
		}
	}

	// Case 3: Plan mode completion check
	// If the working memory indicates plan mode and the response looks like
	// a plan summary (no actionable tool calls), mark task as done.
	working := handler.GetWorking()
	if planMode, ok := working["_plan_mode"].(bool); ok && planMode {
		// In plan mode, a response without tool calls means the plan is complete
		return &StepOutcome{
			Data:       nil,
			NextPrompt: "",
			ShouldExit: false,
		}
	}

	// Case 4: Large code block detection
	// If the response contains a large code block without a tool call,
	// suggest writing it to a file.
	codeBlocks := codeBlockRegex.FindAllString(content, -1)
	for _, block := range codeBlocks {
		if len(block) > 500 {
			return &StepOutcome{
				Data: nil,
				NextPrompt: fmt.Sprintf(
					"You provided a large code block but didn't write it to a file. "+
						"Please use the appropriate file writing tool to save it.\n\n"+
						"Your response was:\n%s", SmartFormat(content, 500, "\n...truncated...\n")),
				ShouldExit: false,
			}
		}
	}

	// Default: no tool calls, no special conditions — task is done
	return &StepOutcome{
		Data:       nil,
		NextPrompt: "",
		ShouldExit: false,
	}
}
