package api

// DisplayEvent is sent from the orchestrator to frontends (Web UI, CLI, etc.)
type DisplayEvent struct {
	Next   string `json:"next,omitempty"`   // streaming text chunk
	Done   string `json:"done,omitempty"`   // final complete response
	Source string `json:"source,omitempty"` // "user", "task", "reflect", "system"
	Error  string `json:"error,omitempty"`  // error message
}

// Orchestrator is the interface the API layer uses to interact with the agent core.
// Implemented by agent.Orchestrator.
type Orchestrator interface {
	// PutTask submits a task and returns a channel of display events.
	PutTask(query string, source string, images []string) <-chan DisplayEvent
	// Abort stops the current running task.
	Abort()
	// IsRunning returns whether the agent is currently processing a task.
	IsRunning() bool
	// GetHistory returns the conversation history summaries.
	GetHistory() []string
	// ListLLMs returns available LLM providers as (index, name, isActive) tuples.
	ListLLMs() [][3]any
	// SwitchLLM switches to the LLM at the given index.
	SwitchLLM(n int) error
	// GetConfig returns the current provider config info.
	GetConfig() map[string]any
}
