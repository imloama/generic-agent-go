package agent

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/imloama/generic-agent/api"
	"github.com/imloama/generic-agent/llm"
	"github.com/imloama/generic-agent/memory"
)

// Orchestrator manages the agent lifecycle: LLM sessions, task queue, history.
// Port of Python's GeneraticAgent class from agentmain.py:42-172.
type Orchestrator struct {
	mu          sync.Mutex
	taskDir     string
	history     []string // display history ("[USER]: ...")
	historyInfo []string // handler's history_info passed between sessions

	// Task queue channel — replaces Python's queue.Queue
	taskQueue chan *Task

	isRunning   bool
	verbose     bool
	incremental bool

	// LLM management
	clients     []llm.ToolClient // all available LLM clients
	clientIndex int              // current active client index
	currentLLM  llm.ToolClient   // cached current client

	// Memory
	memorySvc *memory.FileMemoryService

	// Config
	configPath string
	providers  []llm.ProviderConfig // loaded config for listing/switching

	// Handler from last session (for working memory transfer)
	lastHandler *GenericAgentHandler

	// Tools
	toolDispatcher ToolDispatcher   // function to dispatch tool calls (breaks import cycle)
	toolsSchema   []llm.ToolSchema

	// Cancel function for current task
	cancelFunc context.CancelFunc

	// Callback for display events
	onEvent func(event api.DisplayEvent)
}

// Task represents a pending user task.
type Task struct {
	Query  string
	Source string // "user", "task", "reflect", "system"
	Images []string
	Result chan api.DisplayEvent // output channel for the submitter
}

// NewOrchestrator creates a new orchestrator.
func NewOrchestrator(configPath string, memDir string, tempDir string, verbose bool) (*Orchestrator, error) {
	o := &Orchestrator{
		taskQueue:  make(chan *Task, 64),
		verbose:    verbose,
		configPath: configPath,
	}

	// Load LLM sessions from config
	if err := o.loadLLMSessions(); err != nil {
		return nil, fmt.Errorf("load LLM sessions: %w", err)
	}

	// Initialize memory service
	o.memorySvc = memory.NewFileMemoryService(memDir)
	if err := o.memorySvc.Init(); err != nil {
		slog.Warn("memory init failed, continuing without memory", "error", err)
	}

	// Load tool schemas
	o.loadToolsSchema()

	return o, nil
}

// loadLLMSessions loads config from YAML and creates backends + tool clients.
// Port from agentmain.py:54-78.
func (o *Orchestrator) loadLLMSessions() error {
	providers, err := llm.LoadConfig(o.configPath)
	if err != nil {
		return fmt.Errorf("load config %s: %w", o.configPath, err)
	}
	o.providers = providers

	var clients []llm.ToolClient
	var mixinConfigs []llm.ProviderConfig
	var mixinIndices []int

	for _, cfg := range providers {
		if cfg.Type == "mixin" {
			mixinConfigs = append(mixinConfigs, cfg)
			mixinIndices = append(mixinIndices, len(clients))
			clients = append(clients, nil) // placeholder
			continue
		}
		backend, err := llm.CreateBackend(cfg)
		if err != nil {
			slog.Warn("skip provider", "name", cfg.Name, "error", err)
			continue
		}
		client := llm.CreateToolClient(backend, cfg)
		clients = append(clients, client)
	}

	// Resolve mixins
	for i, mixinCfg := range mixinConfigs {
		idx := mixinIndices[i]
		primary := findClientByName(clients, providers, mixinCfg.Primary)
		secondary := findClientByName(clients, providers, mixinCfg.Secondary)
		if primary == nil || secondary == nil {
			slog.Warn("skip mixin", "name", mixinCfg.Name, "error", "missing primary or secondary")
			continue
		}
		mixin := llm.CreateMixinBackend(mixinCfg, primary.Backend(), secondary.Backend())
		clients[idx] = llm.CreateToolClient(mixin, mixinCfg)
	}

	o.clients = clients
	if len(clients) > 0 {
		o.clientIndex = 0
		o.currentLLM = clients[0]
	}

	slog.Info("loaded LLM sessions", "count", len(clients))
	return nil
}

// findClientByName finds a ToolClient by the provider's name field.
func findClientByName(clients []llm.ToolClient, providers []llm.ProviderConfig, name string) llm.ToolClient {
	for i, cfg := range providers {
		if cfg.Name == name && i < len(clients) && clients[i] != nil {
			return clients[i]
		}
	}
	return nil
}

// PutTask submits a task and returns an event channel.
// Port from agentmain.py:106-109 + run() method.
func (o *Orchestrator) PutTask(query string, source string, images []string) <-chan api.DisplayEvent {
	ch := make(chan api.DisplayEvent, 128)
	o.taskQueue <- &Task{Query: query, Source: source, Images: images, Result: ch}
	return ch
}

// Run is the main task processing loop. Port from agentmain.py:127-172.
func (o *Orchestrator) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case task := <-o.taskQueue:
			o.processTask(ctx, task)
		}
	}
}

// processTask processes a single task through the agent loop.
// Port from agentmain.py:138-172.
func (o *Orchestrator) processTask(ctx context.Context, task *Task) {
	o.mu.Lock()
	o.isRunning = true
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		o.isRunning = false
		o.mu.Unlock()
	}()

	// Build system prompt
	sysPrompt := o.getSystemPrompt(ctx)

	// Create handler with working memory transfer
	tempDir := filepath.Join(filepath.Dir(o.configPath), "temp")
	os.MkdirAll(tempDir, 0755)
	handler := NewGenericAgentHandler(o, o.historyInfo, tempDir)

	// Transfer working memory from last handler
	if o.lastHandler != nil {
		working := o.lastHandler.GetWorking()
		if ki, ok := working["key_info"]; ok {
			handler.SetWorking("key_info", ki)
		}
		if ps, ok := working["passed_sessions"]; ok {
			if psi, ok := ps.(int); ok {
				handler.SetWorking("passed_sessions", psi+1)
			}
		}
	}

	// Create cancellable context for this task
	taskCtx, cancel := context.WithCancel(ctx)
	o.mu.Lock()
	o.cancelFunc = cancel
	o.mu.Unlock()
	defer cancel()

	// Run agent loop
	events, err := AgentRunnerLoop(taskCtx, o.currentLLM, sysPrompt, task.Query, handler, o.toolsSchema, 70, o.verbose)
	if err != nil {
		task.Result <- api.DisplayEvent{Error: err.Error(), Source: task.Source}
		close(task.Result)
		return
	}

	// Stream events to display channel
	fullResp := ""
	lastPos := 0
	for ev := range events {
		if ev.Text != "" {
			fullResp += ev.Text
			if len(fullResp)-lastPos > 50 {
				if o.incremental {
					task.Result <- api.DisplayEvent{Next: fullResp[lastPos:], Source: task.Source}
				} else {
					task.Result <- api.DisplayEvent{Next: fullResp, Source: task.Source}
				}
				lastPos = len(fullResp)
			}
		}
		if ev.Result != nil {
			reason, _ := ev.Result["reason"].(string)
			slog.Info("agent loop ended", "reason", reason)
		}
	}

	// Send final chunk if there's remaining text
	if lastPos < len(fullResp) && o.incremental {
		task.Result <- api.DisplayEvent{Next: fullResp[lastPos:], Source: task.Source}
	}

	// Send final done event
	task.Result <- api.DisplayEvent{Done: fullResp, Source: task.Source}
	close(task.Result)

	// Save handler for next task working memory transfer
	o.mu.Lock()
	o.lastHandler = handler
	o.historyInfo = handler.HistoryInfo
	o.history = append(o.history, "[USER]: "+task.Query, "[ASSISTANT]: "+SmartFormat(fullResp, 200, "..."))
	o.mu.Unlock()
}

// Abort cancels the current running task.
func (o *Orchestrator) Abort() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cancelFunc != nil {
		o.cancelFunc()
		o.cancelFunc = nil
	}
}

// IsRunning returns whether the agent is currently processing a task.
func (o *Orchestrator) IsRunning() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.isRunning
}

// GetHistory returns the conversation history summaries.
func (o *Orchestrator) GetHistory() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	cp := make([]string, len(o.history))
	copy(cp, o.history)
	return cp
}

// ListLLMs returns available LLM providers as (index, name, isActive) tuples.
func (o *Orchestrator) ListLLMs() [][3]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	result := make([][3]any, len(o.clients))
	for i, c := range o.clients {
		name := "unknown"
		if c != nil && c.Backend() != nil {
			name = c.Backend().GetName()
		}
		if pn := o.providerName(i); pn != "" {
			name = pn
		}
		result[i] = [3]any{i, name, i == o.clientIndex}
	}
	return result
}

// providerName returns the provider config name for a given client index.
func (o *Orchestrator) providerName(idx int) string {
	if idx < len(o.providers) {
		return o.providers[idx].Name
	}
	return ""
}

// SwitchLLM switches to the LLM at the given index.
// Transfers history from the old backend to the new one.
func (o *Orchestrator) SwitchLLM(n int) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if n < 0 || n >= len(o.clients) || o.clients[n] == nil {
		return fmt.Errorf("invalid LLM index: %d (available: 0-%d)", n, len(o.clients)-1)
	}

	// Transfer history from old to new backend
	var history []llm.Message
	if o.currentLLM != nil && o.currentLLM.Backend() != nil {
		history = o.currentLLM.Backend().GetHistory()
	}

	o.clientIndex = n
	o.currentLLM = o.clients[n]

	if len(history) > 0 && o.currentLLM.Backend() != nil {
		o.currentLLM.Backend().SetHistory(history)
	}

	slog.Info("switched LLM", "index", n, "name", o.providerName(n))
	return nil
}

// GetConfig returns the current provider config info.
func (o *Orchestrator) GetConfig() map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()

	result := map[string]any{
		"config_path": o.configPath,
		"llm_count":   len(o.clients),
		"active_llm":  o.clientIndex,
	}

	if o.clientIndex < len(o.providers) {
		cfg := o.providers[o.clientIndex]
		result["active_name"] = cfg.Name
		result["active_model"] = cfg.Model
		result["active_type"] = cfg.Type
	}

	return result
}

// SetIncremental controls incremental streaming mode.
func (o *Orchestrator) SetIncremental(enabled bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.incremental = enabled
}

// SetOnEvent sets a callback for display events.
func (o *Orchestrator) SetOnEvent(fn func(event api.DisplayEvent)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.onEvent = fn
}

// SetToolDispatcher sets the tool dispatcher function.
// This should be called after NewOrchestrator to wire up tool dispatch.
// The dispatcher is typically created by wrapping a tools.Registry in the cmd package.
func (o *Orchestrator) SetToolDispatcher(dispatcher ToolDispatcher) {
	o.toolDispatcher = dispatcher
}

// SetToolsSchema sets the tool schemas for the LLM.
func (o *Orchestrator) SetToolsSchema(schemas []llm.ToolSchema) {
	o.toolsSchema = schemas
}

// MemoryService returns the memory service.
func (o *Orchestrator) MemoryService() *memory.FileMemoryService {
	return o.memorySvc
}
