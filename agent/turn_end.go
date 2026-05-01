package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/imloama/generic-agent/llm"
	"log/slog"
)

// summaryRegex extracts content between <summary> tags.
var summaryRegex = regexp.MustCompile("(?s)<summary>(.*?)</summary>")

// TurnEndCallback processes post-turn logic: summary extraction, safety prompts,
// global memory injection, key info and intervene file injection, and turn end hooks.
// Port of ga.py:520-547.
//
// Returns the (possibly modified) nextPrompt.
func TurnEndCallback(
	ctx context.Context,
	h Handler,
	client llm.ToolClient,
	response *llm.Response,
	toolCalls []llm.ToolCall,
	toolResults []llm.ToolResult,
	turn int,
	nextPrompt string,
	exitReason map[string]any,
	memoryDir string,
) string {
	// Extract summary from <summary> tags in the response
	if response != nil && response.Content != "" {
		if match := summaryRegex.FindStringSubmatch(response.Content); len(match) > 1 {
			summary := strings.TrimSpace(match[1])
			if summary != "" {
				h.SetWorking("_last_summary", summary)
			}
		}
	}

	// Safety prompt every N turns (default: every 5 turns)
	if turn > 0 && turn%5 == 0 {
		safetyPrompt := "\n[SAFETY CHECK] Please verify your actions so far are correct and aligned with the task. " +
			"If anything looks wrong, correct it now."
		nextPrompt += safetyPrompt
	}

	// Global memory injection every 10 turns
	if turn > 0 && turn%10 == 0 && memoryDir != "" {
		globalMemPath := filepath.Join(memoryDir, "global_mem.txt")
		if data, err := os.ReadFile(globalMemPath); err == nil && len(data) > 0 {
			nextPrompt += fmt.Sprintf("\n[Global Memory]\n%s", string(data))
		}
	}

	// _keyinfo file injection
	if memoryDir != "" {
		keyInfoPath := filepath.Join(memoryDir, "_keyinfo")
		if data, err := os.ReadFile(keyInfoPath); err == nil && len(data) > 0 {
			content := strings.TrimSpace(string(data))
			if content != "" {
				h.SetWorking("key_info", content)
				nextPrompt += fmt.Sprintf("\n[Key Info Update]\n%s", content)
				// Clear after injection
				os.Remove(keyInfoPath)
			}
		}
	}

	// _intervene file injection
	if memoryDir != "" {
		intervenePath := filepath.Join(memoryDir, "_intervene")
		if data, err := os.ReadFile(intervenePath); err == nil && len(data) > 0 {
			content := strings.TrimSpace(string(data))
			if content != "" {
				nextPrompt += fmt.Sprintf("\n[User Intervention]\n%s", content)
				// Clear after injection
				os.Remove(intervenePath)
			}
		}
	}

	slog.Debug("turn end callback completed",
		"turn", turn,
		"has_summary", h.GetWorking()["_last_summary"] != nil,
		"next_prompt_len", len(nextPrompt),
	)

	return nextPrompt
}
