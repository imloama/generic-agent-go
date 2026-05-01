package reflect

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/imloama/generic-agent/api"
)

// AgentSubmitFunc is how the monitor submits tasks to the agent.
// It matches the Orchestrator's PutTask signature.
type AgentSubmitFunc func(query string, source string, images []string) <-chan api.DisplayEvent

// Monitor manages reflect check rules and triggers agent tasks.
type Monitor struct {
	rules  *RuleSet
	submit AgentSubmitFunc
	logDir string

	mu        sync.Mutex
	triggered map[string]time.Time // rule name -> last trigger time (for cron dedup)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewMonitor creates a reflect monitor.
func NewMonitor(rules *RuleSet, submit AgentSubmitFunc, logDir string) *Monitor {
	return &Monitor{
		rules:     rules,
		submit:    submit,
		logDir:    logDir,
		triggered: make(map[string]time.Time),
	}
}

// Start begins monitoring all enabled rules.
func (m *Monitor) Start(ctx context.Context) {
	m.ctx, m.cancel = context.WithCancel(ctx)
	for i := range m.rules.Rules {
		rule := m.rules.Rules[i]
		if !rule.Enabled {
			slog.Info("reflect rule disabled, skipping", "rule", rule.Name)
			continue
		}
		if rule.Interval == 0 {
			rule.Interval = 5 * time.Second
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.runRule(m.ctx, rule)
		}()
	}
}

// Stop cancels all running checks and waits for goroutines to finish.
func (m *Monitor) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
	m.wg.Wait()
}

// runRule runs a single rule on a ticker.
func (m *Monitor) runRule(ctx context.Context, rule CheckRule) {
	ticker := time.NewTicker(rule.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checker, ok := Checkers[rule.CheckType]
			if !ok {
				slog.Error("unknown check type", "type", rule.CheckType, "rule", rule.Name)
				continue
			}
			result, err := checker(ctx, rule.CheckConfig)
			if err != nil {
				slog.Error("check error", "rule", rule.Name, "error", err)
				continue
			}
			if !result.Triggered {
				continue
			}

			// Cron dedup: skip if triggered within the same minute.
			if rule.CheckType == "time_cron" {
				m.mu.Lock()
				if last, ok := m.triggered[rule.Name]; ok && time.Since(last) < time.Minute {
					m.mu.Unlock()
					continue
				}
				m.triggered[rule.Name] = time.Now()
				m.mu.Unlock()
			}

			slog.Info("reflect triggered", "rule", rule.Name)

			// Submit task to agent.
			ch := m.submit(rule.TaskTemplate, "reflect", nil)

			// Drain the result channel.
			var taskResult string
			for ev := range ch {
				if ev.Done != "" {
					taskResult = ev.Done
				}
				if ev.Error != "" {
					taskResult = "ERROR: " + ev.Error
				}
			}

			// Log result.
			m.logResult(rule.Name, taskResult)

			// Run on_done command.
			if rule.OnDone != "" {
				m.runOnDone(rule.OnDone, taskResult)
			}

			// If once mode, stop this rule.
			if rule.Once {
				slog.Info("reflect rule ONCE mode, disabling", "rule", rule.Name)
				return
			}
		}
	}
}

// logResult appends to the daily log file.
func (m *Monitor) logResult(ruleName, result string) {
	if err := os.MkdirAll(m.logDir, 0755); err != nil {
		slog.Error("reflect log mkdir", "error", err)
		return
	}
	filename := fmt.Sprintf("%s_%s.log", ruleName, time.Now().Format("2006-01-02"))
	path := filepath.Join(m.logDir, filename)
	entry := fmt.Sprintf("[%s]\n%s\n\n", time.Now().Format("01-02 15:04"), result)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		slog.Error("reflect log open", "error", err)
		return
	}
	defer f.Close()
	if _, err := f.WriteString(entry); err != nil {
		slog.Error("reflect log write", "error", err)
	}
}

// runOnDone executes the on_done command with the result as an environment variable.
func (m *Monitor) runOnDone(cmd string, result string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Env = append(os.Environ(), "REFLECT_RESULT="+result)
	if output, err := c.CombinedOutput(); err != nil {
		slog.Error("reflect on_done error", "cmd", cmd, "error", err, "output", string(output))
	} else {
		slog.Info("reflect on_done completed", "cmd", cmd)
	}
}
