package reflect

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CheckResult is the output of a check function.
type CheckResult struct {
	Triggered bool
	Data      map[string]any // extra context for task template
}

// Checker performs a specific type of check.
type Checker func(ctx context.Context, cfg map[string]any) (*CheckResult, error)

// Checkers maps check_type strings to their implementations.
var Checkers = map[string]Checker{
	"file_exists": checkFileExists,
	"http_get":    checkHTTPGet,
	"time_cron":   checkTimeCron,
	"command":     checkCommand,
}

func checkFileExists(_ context.Context, cfg map[string]any) (*CheckResult, error) {
	path, _ := cfg["path"].(string)
	if path == "" {
		return nil, fmt.Errorf("file_exists check requires 'path'")
	}
	_, err := os.Stat(path)
	if err == nil {
		return &CheckResult{Triggered: true, Data: map[string]any{"path": path}}, nil
	}
	return &CheckResult{Triggered: false}, nil
}

func checkHTTPGet(ctx context.Context, cfg map[string]any) (*CheckResult, error) {
	url, _ := cfg["url"].(string)
	if url == "" {
		return nil, fmt.Errorf("http_get check requires 'url'")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("http_get build request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return &CheckResult{Triggered: false}, nil // network error = not triggered
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	// Check expected status code if specified.
	if wantStatus, ok := cfg["status"].(float64); ok && resp.StatusCode != int(wantStatus) {
		return &CheckResult{Triggered: false}, nil
	}

	// Check body contains substring if specified.
	if contains, ok := cfg["contains"].(string); ok && !strings.Contains(string(body), contains) {
		return &CheckResult{Triggered: false}, nil
	}

	return &CheckResult{
		Triggered: true,
		Data: map[string]any{
			"url":        url,
			"status":     resp.StatusCode,
			"body_len":   len(body),
		},
	}, nil
}

func checkTimeCron(_ context.Context, cfg map[string]any) (*CheckResult, error) {
	expr, _ := cfg["expr"].(string)
	if expr == "" {
		return nil, fmt.Errorf("time_cron check requires 'expr'")
	}

	now := time.Now()
	matched, err := matchCron(expr, now)
	if err != nil {
		return nil, fmt.Errorf("time_cron parse: %w", err)
	}
	if !matched {
		return &CheckResult{Triggered: false}, nil
	}

	return &CheckResult{
		Triggered: true,
		Data: map[string]any{
			"now":  now.Format(time.RFC3339),
			"expr": expr,
		},
	}, nil
}

func checkCommand(ctx context.Context, cfg map[string]any) (*CheckResult, error) {
	cmdStr, _ := cfg["cmd"].(string)
	if cmdStr == "" {
		return nil, fmt.Errorf("command check requires 'cmd'")
	}

	timeoutSec := 30
	if v, ok := cfg["timeout"].(float64); ok {
		timeoutSec = int(v)
	}

	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "sh", "-c", cmdStr)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return &CheckResult{Triggered: false}, nil
	}

	return &CheckResult{
		Triggered: true,
		Data: map[string]any{
			"output": string(output),
			"cmd":    cmdStr,
		},
	}, nil
}
