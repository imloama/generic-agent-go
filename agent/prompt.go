package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/imloama/generic-agent/assets"
	"github.com/imloama/generic-agent/llm"
)

// getSystemPrompt builds the system prompt with date and global memory injection.
func (o *Orchestrator) getSystemPrompt(ctx context.Context) string {
	var sb strings.Builder

	// Load system prompt from embedded assets based on GA_LANG
	prompt := o.loadSysPromptFile()
	sb.WriteString(prompt)
	sb.WriteString(fmt.Sprintf("Today: %s\n", time.Now().Format("2006-01-02 Mon")))

	// Inject global memory
	if o.memorySvc != nil {
		tempDir := filepath.Join(filepath.Dir(o.configPath), "temp")
		sb.WriteString(o.memorySvc.GetGlobalMemory(ctx, tempDir))
	}

	return sb.String()
}

// loadSysPromptFile reads the system prompt from embedded assets.
// Selects sys_prompt_en.txt when GA_LANG is "en", otherwise sys_prompt.txt.
// Falls back to a minimal default if neither file is found.
func (o *Orchestrator) loadSysPromptFile() string {
	filename := "sys_prompt.txt"
	if strings.EqualFold(os.Getenv("GA_LANG"), "en") {
		filename = "sys_prompt_en.txt"
	}

	data, err := fs.ReadFile(assets.FS, filename)
	if err != nil {
		slog.Warn("sys prompt file not found in embedded assets, using default", "file", filename, "error", err)
		return "You are GenericAgent, an autonomous AI assistant.\nYou have tools to read/write files, run code, and browse the web.\nUse tools to accomplish the user's task step by step.\n"
	}
	return string(data) + "\n"
}

// loadToolsSchema loads tool schemas from embedded assets if none are set externally.
func (o *Orchestrator) loadToolsSchema() {
	if len(o.toolsSchema) > 0 {
		slog.Info("loaded tool schemas", "count", len(o.toolsSchema))
		return
	}

	// Try loading from embedded assets
	data, err := fs.ReadFile(assets.FS, "tools_schema.json")
	if err != nil {
		slog.Info("no tool schemas configured, running without tools")
		return
	}

	// JSON format: [{"type":"function","function":{"name":"...","description":"...","parameters":{...}}}]
	var raw []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			Parameters  map[string]any `json:"parameters"`
		} `json:"function"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		slog.Warn("failed to parse tools_schema.json from assets", "error", err)
		return
	}

	schemas := make([]llm.ToolSchema, 0, len(raw))
	for _, item := range raw {
		schemas = append(schemas, llm.ToolSchema{
			Name:        item.Function.Name,
			Description: item.Function.Description,
			Parameters:  item.Function.Parameters,
		})
	}
	o.toolsSchema = schemas
	slog.Info("loaded tool schemas from embedded assets", "count", len(schemas))
}
