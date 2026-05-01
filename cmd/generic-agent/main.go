package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/imloama/generic-agent/agent"
	"github.com/imloama/generic-agent/api"
	"github.com/imloama/generic-agent/llm"
	"github.com/imloama/generic-agent/reflect"
	"github.com/imloama/generic-agent/tools"
)

func main() {
	// Parse flags
	taskDir := flag.String("task", "", "File I/O task mode (directory)")
	reflectScript := flag.String("reflect", "", "Reflect monitoring mode (YAML rule file)")
	inputPrompt := flag.String("input", "", "Input prompt for task mode")
	serve := flag.Bool("serve", false, "Start API server + Web UI")
	port := flag.Int("port", 8080, "API server port")
	configPath := flag.String("config", "config.yaml", "Config file path")
	verbose := flag.Bool("verbose", false, "Verbose output")
	llmNo := flag.Int("llm", 0, "Select LLM provider by index")
	flag.Parse()

	// Setup structured logging
	logLevel := slog.LevelInfo
	if *verbose {
		logLevel = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel})))

	// Determine base directory (where config and assets live)
	baseDir := filepath.Dir(*configPath)
	memDir := filepath.Join(baseDir, "memory")
	tempDir := filepath.Join(baseDir, "temp")
	os.MkdirAll(tempDir, 0755)
	os.MkdirAll(memDir, 0755)

	// Create orchestrator
	orch, err := agent.NewOrchestrator(*configPath, memDir, tempDir, *verbose)
	if err != nil {
		slog.Error("failed to create orchestrator", "error", err)
		os.Exit(1)
	}

	// Register tools and wire up dispatcher
	registry := tools.NewRegistry()
	registry.Register(&tools.FileReadTool{Cwd: baseDir})
	registry.Register(&tools.FileWriteTool{Cwd: baseDir})
	registry.Register(&tools.FilePatchTool{Cwd: baseDir})
	registry.Register(&tools.CodeRunTool{Cwd: baseDir})
	registry.Register(&tools.AskUserTool{})
	registry.Register(&tools.WorkingCheckpointTool{})
	registry.Register(&tools.LongTermUpdateTool{MemoryDir: memDir})
	registry.Register(&tools.WebScanTool{})
	registry.Register(&tools.WebExecuteJSTool{})

	// Create dispatcher that wraps the registry, breaking the agent<->tools import cycle
	orch.SetToolDispatcher(func(ctx context.Context, toolName string, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
		tool, ok := registry.Get(toolName)
		if !ok || tool == nil {
			ch := make(chan agent.DispatchEvent, 1)
			ch <- agent.DispatchEvent{
				Result: &agent.StepOutcome{
					Data: fmt.Sprintf("unknown tool: %s", toolName),
				},
			}
			close(ch)
			return ch
		}
		return tool.Execute(ctx, args, response, index)
	})
	orch.SetToolsSchema(registry.Schemas())

	// Select LLM
	if err := orch.SwitchLLM(*llmNo); err != nil {
		slog.Error("failed to switch LLM", "error", err)
		os.Exit(1)
	}

	// Setup signal handling
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *serve {
		runServeMode(ctx, orch, *port)
	} else if *taskDir != "" {
		runTaskMode(ctx, orch, *taskDir, *inputPrompt)
	} else if *reflectScript != "" {
		runReflectMode(ctx, orch, *reflectScript)
	} else {
		runInteractiveMode(ctx, orch)
	}
}

// runServeMode starts the API server.
func runServeMode(ctx context.Context, orch *agent.Orchestrator, port int) {
	addr := fmt.Sprintf(":%d", port)
	srv := api.NewServer(orch, nil, addr)

	// Start orchestrator in background
	go orch.Run(ctx)

	// Start config hot-reload watcher
	if err := orch.WatchConfig(ctx); err != nil {
		slog.Warn("config hot-reload unavailable", "error", err)
	}

	slog.Info("starting API server", "addr", addr)
	if err := srv.Start(ctx); err != nil {
		slog.Error("server error", "error", err)
	}
}

// runInteractiveMode runs the CLI REPL.
func runInteractiveMode(ctx context.Context, orch *agent.Orchestrator) {
	// Start orchestrator
	go orch.Run(ctx)
	orch.SetIncremental(true)

	fmt.Println("GenericAgent CLI. Type your message (Ctrl+C to exit).")

	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("> ")
		if !scanner.Scan() {
			break
		}
		query := scanner.Text()
		if query == "" {
			continue
		}

		// Submit task
		ch := orch.PutTask(query, "user", nil)

		// Stream output
		for ev := range ch {
			if ev.Next != "" {
				fmt.Print(ev.Next)
			}
			if ev.Done != "" {
				fmt.Println()
			}
			if ev.Error != "" {
				fmt.Fprintf(os.Stderr, "Error: %s\n", ev.Error)
			}
		}

		select {
		case <-ctx.Done():
			return
		default:
		}
	}

	if err := scanner.Err(); err != nil {
		slog.Error("input error", "error", err)
	}
}

// runTaskMode runs a single task from a directory.
// Port of agentmain.py:202-221.
func runTaskMode(ctx context.Context, orch *agent.Orchestrator, taskDir, input string) {
	// Ensure task directory exists
	if info, err := os.Stat(taskDir); err != nil || !info.IsDir() {
		slog.Error("task directory does not exist", "path", taskDir)
		os.Exit(1)
	}

	// If input provided, write to input.txt
	if input != "" {
		inputPath := filepath.Join(taskDir, "input.txt")
		if err := os.WriteFile(inputPath, []byte(input), 0644); err != nil {
			slog.Error("failed to write input.txt", "error", err)
			os.Exit(1)
		}
	}

	// Read input.txt
	inputPath := filepath.Join(taskDir, "input.txt")
	data, err := os.ReadFile(inputPath)
	if err != nil {
		slog.Error("failed to read input.txt", "error", err)
		os.Exit(1)
	}
	query := string(data)

	// Start orchestrator
	go orch.Run(ctx)

	// Submit task
	ch := orch.PutTask(query, "task", nil)

	// Collect response
	var fullResp string
	for ev := range ch {
		if ev.Done != "" {
			fullResp = ev.Done
		}
		if ev.Error != "" {
			slog.Error("task error", "error", ev.Error)
			os.Exit(1)
		}
	}

	// Write output.txt
	outputPath := filepath.Join(taskDir, "output.txt")
	if err := os.WriteFile(outputPath, []byte(fullResp), 0644); err != nil {
		slog.Error("failed to write output.txt", "error", err)
		os.Exit(1)
	}

	slog.Info("task completed", "output", outputPath)
}

// runReflectMode runs the reflect monitoring mode.
func runReflectMode(ctx context.Context, orch *agent.Orchestrator, ruleFile string) {
	// Load YAML rules
	rules, err := reflect.LoadRules(ruleFile)
	if err != nil {
		slog.Error("failed to load reflect rules", "error", err)
		os.Exit(1)
	}

	// Start orchestrator
	go orch.Run(ctx)

	slog.Info("reflect mode started", "rules", len(rules.Rules))

	// Run each enabled rule as a periodic check
	for _, rule := range rules.Rules {
		if !rule.Enabled {
			continue
		}
		go runReflectRule(ctx, orch, rule)
	}

	// Block until context cancelled
	<-ctx.Done()
	slog.Info("reflect mode stopped")
}

// runReflectRule periodically checks a single reflect rule.
func runReflectRule(ctx context.Context, orch *agent.Orchestrator, rule reflect.CheckRule) {
	checker, ok := reflect.Checkers[rule.CheckType]
	if !ok {
		slog.Error("unknown check type", "rule", rule.Name, "type", rule.CheckType)
		return
	}

	if rule.Interval == 0 {
		rule.Interval = 30 // default 30 seconds
	}

	slog.Info("reflect rule started", "name", rule.Name, "interval", rule.Interval)

	ticker := newTicker(rule.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C():
			result, err := checker(ctx, rule.CheckConfig)
			if err != nil {
				slog.Warn("reflect check error", "rule", rule.Name, "error", err)
				continue
			}
			if !result.Triggered {
				continue
			}

			slog.Info("reflect rule triggered", "rule", rule.Name)

			// Submit task from template
			ch := orch.PutTask(rule.TaskTemplate, "reflect", nil)
			for ev := range ch {
				if ev.Error != "" {
					slog.Warn("reflect task error", "rule", rule.Name, "error", ev.Error)
				}
			}

			if rule.Once {
				return
			}
		}
	}
}

// ticker abstracts time.Ticker for testability.
type ticker interface {
	C() <-chan time.Time
	Stop()
}

type timeTicker struct {
	inner *time.Ticker
}

func newTicker(d time.Duration) ticker {
	return &timeTicker{inner: time.NewTicker(d)}
}

func (t *timeTicker) C() <-chan time.Time {
	return t.inner.C
}

func (t *timeTicker) Stop() {
	t.inner.Stop()
}
