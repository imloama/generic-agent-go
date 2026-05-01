package tools

import (
	"context"

	"github.com/imloama/generic-agent/agent"
	"github.com/imloama/generic-agent/llm"
)

// Tool is the interface for an atomic agent tool.
type Tool interface {
	// Name returns the tool's unique name.
	Name() string
	// Schema returns the JSON schema describing the tool's parameters.
	Schema() llm.ToolSchema
	// Execute runs the tool and returns a channel of dispatch events (streaming output + final result).
	Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent
}

// Registry manages all available tools.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry creates a new tool registry.
func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

// Register adds a tool to the registry.
func (r *Registry) Register(t Tool) {
	r.tools[t.Name()] = t
}

// Get returns a tool by name.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Schemas returns all tool schemas.
func (r *Registry) Schemas() []llm.ToolSchema {
	schemas := make([]llm.ToolSchema, 0, len(r.tools))
	for _, t := range r.tools {
		schemas = append(schemas, t.Schema())
	}
	return schemas
}

// Names returns all registered tool names.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	return names
}
