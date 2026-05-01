package subagent

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// SubAgent manages a child generic-agent process for isolated task execution.
// Port of Python's --task mode (agentmain.py:202-221).
type SubAgent struct {
	binaryPath string // path to generic-agent binary
	workDir    string // working directory for file I/O
}

// NewSubAgent creates a new SubAgent.
// binaryPath is the path to the generic-agent binary (can be os.Args[0]).
func NewSubAgent(binaryPath, workDir string) *SubAgent {
	return &SubAgent{
		binaryPath: binaryPath,
		workDir:    workDir,
	}
}

// RunResult is the result of a SubAgent run.
type RunResult struct {
	Output string
	Rounds int
	Error  error
}

// Run starts a child process to execute a task.
// It uses --task mode: write input.txt, run the binary, read output.txt.
func (sa *SubAgent) Run(ctx context.Context, task string, timeout time.Duration) *RunResult {
	taskDir := filepath.Join(sa.workDir, "subagent_tasks")
	if err := os.MkdirAll(taskDir, 0755); err != nil {
		return &RunResult{Error: fmt.Errorf("mkdir subagent_tasks: %w", err)}
	}

	// Write input file.
	inputPath := filepath.Join(taskDir, "input.txt")
	if err := os.WriteFile(inputPath, []byte(task), 0644); err != nil {
		return &RunResult{Error: fmt.Errorf("write input: %w", err)}
	}

	// Run child process with timeout.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, sa.binaryPath,
		"--task", taskDir,
		"--input", task,
	)
	cmd.Dir = sa.workDir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	slog.Info("subagent starting", "task_dir", taskDir)
	err := cmd.Run()

	// Read output file.
	outputPath := filepath.Join(taskDir, "output0.txt")
	output, readErr := os.ReadFile(outputPath)
	if readErr != nil {
		// No output file; use stdout if available.
		return &RunResult{
			Output: stdout.String(),
			Error:  err,
		}
	}

	return &RunResult{
		Output: string(output),
		Error:  err,
	}
}

// RunMultiRound runs a multi-round conversation with the subagent.
// After each round, replyFunc is called with the round number and output;
// its return value is written to reply.txt for the next round.
func (sa *SubAgent) RunMultiRound(ctx context.Context, task string, maxRounds int, timeout time.Duration, replyFunc func(round int, output string) string) *RunResult {
	taskDir := filepath.Join(sa.workDir, "subagent_tasks")
	if err := os.MkdirAll(taskDir, 0755); err != nil {
		return &RunResult{Error: fmt.Errorf("mkdir subagent_tasks: %w", err)}
	}

	var lastOutput string
	currentInput := task

	for round := 0; round < maxRounds; round++ {
		result := sa.Run(ctx, currentInput, timeout)
		if result.Error != nil {
			result.Rounds = round + 1
			return result
		}

		lastOutput = result.Output

		// Check if replyFunc wants to continue.
		reply := replyFunc(round, lastOutput)
		if reply == "" {
			return &RunResult{
				Output: lastOutput,
				Rounds: round + 1,
			}
		}

		// Write reply for next round.
		replyPath := filepath.Join(taskDir, fmt.Sprintf("reply%d.txt", round))
		if err := os.WriteFile(replyPath, []byte(reply), 0644); err != nil {
			return &RunResult{
				Output: lastOutput,
				Rounds: round + 1,
				Error:  fmt.Errorf("write reply: %w", err),
			}
		}
		currentInput = reply
	}

	return &RunResult{
		Output: lastOutput,
		Rounds: maxRounds,
	}
}
