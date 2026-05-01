package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/imloama/generic-agent/agent"
	"github.com/imloama/generic-agent/browser"
	"github.com/imloama/generic-agent/llm"
)

// FileReadTool reads file content with line numbers, keyword search, and fuzzy suggestions.
type FileReadTool struct {
	Cwd string
}

func (t *FileReadTool) Name() string { return "file_read" }

func (t *FileReadTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "file_read",
		Description: "Read file content. Supports line range, keyword search, and fuzzy file suggestion on 404.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":         map[string]any{"type": "string", "description": "File path to read"},
				"start":        map[string]any{"type": "integer", "description": "Start line number (1-based)", "default": 1},
				"count":        map[string]any{"type": "integer", "description": "Number of lines to read", "default": 200},
				"keyword":      map[string]any{"type": "string", "description": "Search keyword (case-insensitive)"},
				"show_linenos": map[string]any{"type": "boolean", "description": "Show line numbers", "default": true},
			},
			"required": []string{"path"},
		},
	}
}

func (t *FileReadTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)
		path := t.resolvePath(args["path"].(string))
		start := intArg(args, "start", 1)
		count := intArg(args, "count", 200)
		keyword, _ := args["keyword"].(string)
		showLinenos := boolArg(args, "show_linenos", true)

		ch <- agent.DispatchEvent{Text: fmt.Sprintf("\n[Action] Reading file: %s\n", path)}

		result, err := fileRead(path, start, count, keyword, showLinenos)
		if err != nil {
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       fmt.Sprintf("Error: %s", err),
				NextPrompt: "\n",
			}}
			return
		}

		result = agent.SmartFormat(result, 20000, "\n\n[omitted long content]\n\n")

		nextPrompt := "\n"
		ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
			Data:       result,
			NextPrompt: nextPrompt,
		}}
	}()
	return ch
}

func (t *FileReadTool) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(t.Cwd, path))
}

// fileRead implements the core file reading logic.
// Port of Python's file_read from ga.py:209-247.
func fileRead(path string, start, count int, keyword string, showLinenos bool) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Sprintf("Error: File not found: %s", path), nil
		}
		return "", err
	}
	defer f.Close()

	var lines []struct{ num int; text string }
	scanner := bufio.NewScanner(f)
	lineno := 0
	for scanner.Scan() {
		lineno++
		if lineno < start {
			continue
		}
		text := scanner.Text()
		if keyword != "" {
			if !strings.Contains(strings.ToLower(text), strings.ToLower(keyword)) {
				continue
			}
		}
		lines = append(lines, struct{ num int; text string }{lineno, text})
		if len(lines) >= count {
			break
		}
	}

	if len(lines) == 0 && keyword != "" {
		return fmt.Sprintf("Keyword '%s' not found after line %d.", keyword, start), nil
	}

	totalLines := lineno
	partial := totalLines > len(lines)
	var sb strings.Builder
	if showLinenos {
		sb.WriteString(fmt.Sprintf("[FILE] %d lines", totalLines))
		if partial {
			sb.WriteString(fmt.Sprintf(" | PARTIAL showing %d; assess need for more", len(lines)))
		}
		sb.WriteString("\n")
	}

	for _, l := range lines {
		maxLineLen := 8000
		text := l.text
		if len(text) > maxLineLen {
			text = text[:maxLineLen] + " ... [TRUNCATED]"
		}
		if showLinenos {
			sb.WriteString(fmt.Sprintf("%d|%s\n", l.num, text))
		} else {
			sb.WriteString(text + "\n")
		}
	}

	if !showLinenos && partial {
		sb.WriteString(fmt.Sprintf("\n[FILE PARTIAL: showing %d/%d lines]", len(lines), totalLines))
	}

	return sb.String(), nil
}

// FileWriteTool writes content to a file.
type FileWriteTool struct {
	Cwd string
}

func (t *FileWriteTool) Name() string { return "file_write" }

func (t *FileWriteTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "file_write",
		Description: "Write content to a file. Content must be in <file_content> tags. Supports overwrite/append/prepend modes.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "File path to write"},
				"mode": map[string]any{"type": "string", "description": "Write mode: overwrite/append/prepend", "default": "overwrite"},
			},
			"required": []string{"path"},
		},
	}
}

func (t *FileWriteTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)
		path := t.resolvePath(args["path"].(string))
		mode, _ := args["mode"].(string)
		if mode == "" {
			mode = "overwrite"
		}

		actionStr := "Overwriting"
		if mode == "append" {
			actionStr = "Appending to"
		} else if mode == "prepend" {
			actionStr = "Prepending to"
		}
		ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Action] %s file: %s\n", actionStr, filepath.Base(path))}

		// Extract content from <file_content> tags in response
		content := extractFileContent(response.Content)
		if content == "" {
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       map[string]any{"status": "error", "msg": "No content found. Put content inside <file_content>...</file_content> tags."},
				NextPrompt: "\n",
			}}
			return
		}

		// Expand file references
		expanded, err := agent.ExpandFileRefs(content, t.Cwd)
		if err != nil {
			ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Status] Reference expansion failed: %s\n", err)}
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       map[string]any{"status": "error", "msg": err.Error()},
				NextPrompt: "\n",
			}}
			return
		}
		content = expanded

		// Ensure parent directory exists
		os.MkdirAll(filepath.Dir(path), 0755)

		var writeErr error
		switch mode {
		case "append":
			writeErr = os.WriteFile(path, []byte(existingContent(path)+content), 0644)
		case "prepend":
			writeErr = os.WriteFile(path, []byte(content+existingContent(path)), 0644)
		default:
			writeErr = os.WriteFile(path, []byte(content), 0644)
		}

		if writeErr != nil {
			ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Status] Write failed: %s\n", writeErr)}
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       map[string]any{"status": "error", "msg": writeErr.Error()},
				NextPrompt: "\n",
			}}
			return
		}

		ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Status] ✅ %s success (%d bytes)\n", strings.Title(mode), len(content))}
		ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
			Data:       map[string]any{"status": "success", "writed_bytes": len(content)},
			NextPrompt: "\n",
		}}
	}()
	return ch
}

func (t *FileWriteTool) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(t.Cwd, path))
}

func existingContent(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

// FilePatchTool patches a file by finding and replacing exact text blocks.
type FilePatchTool struct {
	Cwd string
}

func (t *FilePatchTool) Name() string { return "file_patch" }

func (t *FilePatchTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "file_patch",
		Description: "Find and replace exact text block in a file. Old content must be unique.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":        map[string]any{"type": "string", "description": "File path"},
				"old_content": map[string]any{"type": "string", "description": "Exact text to find"},
				"new_content": map[string]any{"type": "string", "description": "Replacement text"},
			},
			"required": []string{"path", "old_content", "new_content"},
		},
	}
}

func (t *FilePatchTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)
		path := t.resolvePath(args["path"].(string))
		oldContent, _ := args["old_content"].(string)
		newContent, _ := args["new_content"].(string)

		ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Action] Patching file: %s\n", path)}

		// Expand file refs in new content
		expanded, err := agent.ExpandFileRefs(newContent, t.Cwd)
		if err != nil {
			ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Status] ❌ Reference expansion failed: %s\n", err)}
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       map[string]any{"status": "error", "msg": err.Error()},
				NextPrompt: "\n",
			}}
			return
		}
		newContent = expanded

		result := filePatch(path, oldContent, newContent)
		ch <- agent.DispatchEvent{Text: fmt.Sprintf("\n%v\n", result)}
		ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
			Data:       result,
			NextPrompt: "\n",
		}}
	}()
	return ch
}

func (t *FilePatchTool) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(t.Cwd, path))
}

// filePatch implements find-and-replace logic.
// Port of Python's file_patch from ga.py:187-200.
func filePatch(path, oldContent, newContent string) map[string]any {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return map[string]any{"status": "error", "msg": "文件不存在"}
	}
	if oldContent == "" {
		return map[string]any{"status": "error", "msg": "old_content 为空"}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{"status": "error", "msg": err.Error()}
	}
	fullText := string(data)

	count := strings.Count(fullText, oldContent)
	if count == 0 {
		return map[string]any{"status": "error", "msg": "未找到匹配的旧文本块，建议：先用 file_read 确认当前内容，再分小段进行 patch。"}
	}
	if count > 1 {
		return map[string]any{"status": "error", "msg": fmt.Sprintf("找到 %d 处匹配，无法确定唯一位置。请提供更长、更具体的旧文本块。", count)}
	}

	updated := strings.Replace(fullText, oldContent, newContent, 1)
	if err := os.WriteFile(path, []byte(updated), 0644); err != nil {
		return map[string]any{"status": "error", "msg": err.Error()}
	}
	return map[string]any{"status": "success", "msg": "文件局部修改成功"}
}

// CodeRunTool executes code snippets.
type CodeRunTool struct {
	Cwd         string
	StopSignal  <-chan struct{} // closed when abort is requested
}

func (t *CodeRunTool) Name() string { return "code_run" }

func (t *CodeRunTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "code_run",
		Description: "Execute Python or shell code. Use python for complex scripts, shell for system commands.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"code":    map[string]any{"type": "string", "description": "Code to execute"},
				"type":    map[string]any{"type": "string", "description": "Code type: python, powershell, bash", "default": "python"},
				"timeout": map[string]any{"type": "integer", "description": "Timeout in seconds", "default": 60},
				"cwd":     map[string]any{"type": "string", "description": "Working directory"},
			},
			"required": []string{"code"},
		},
	}
}

func (t *CodeRunTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)
		code, _ := args["code"].(string)
		if code == "" {
			code, _ = args["script"].(string)
		}
		codeType, _ := args["type"].(string)
		if codeType == "" {
			codeType = "python"
		}
		timeout := intArg(args, "timeout", 60)
		cwdOverride, _ := args["cwd"].(string)
		cwd := t.Cwd
		if cwdOverride != "" {
			cwd = filepath.Clean(filepath.Join(t.Cwd, cwdOverride))
		}

		preview := code
		if len(preview) > 60 {
			preview = preview[:60] + "..."
		}
		preview = strings.ReplaceAll(preview, "\n", " ")
		ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Action] Running %s in %s: %s\n", codeType, filepath.Base(cwd), preview)}

		result := t.executeCode(ctx, code, codeType, timeout, cwd)
		ch <- agent.DispatchEvent{Result: result}
	}()
	return ch
}

func (t *CodeRunTool) executeCode(ctx context.Context, code, codeType string, timeout int, cwd string) *agent.StepOutcome {
	var cmd *exec.Cmd
	tmpPath := ""

	switch codeType {
	case "python", "py":
		tmpFile, err := os.CreateTemp(cwd, ".ai-*.py")
		if err != nil {
			return &agent.StepOutcome{Data: map[string]any{"status": "error", "msg": err.Error()}, NextPrompt: "\n"}
		}
		tmpFile.WriteString(code)
		tmpFile.Close()
		tmpPath = tmpFile.Name()
		cmd = exec.CommandContext(ctx, "python", "-u", tmpPath)
	case "powershell", "bash", "sh", "shell", "ps1", "pwsh":
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", code)
		} else {
			cmd = exec.CommandContext(ctx, "bash", "-c", code)
		}
	default:
		return &agent.StepOutcome{Data: map[string]any{"status": "error", "msg": fmt.Sprintf("不支持的类型: %s", codeType)}, NextPrompt: "\n"}
	}

	cmd.Dir = cwd
	// Hide window on Windows
	if runtime.GOOS == "windows" {
		attr := syscallSysProcAttr()
		cmd.SysProcAttr = &attr
	}

	// Set timeout
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	cmd = exec.CommandContext(ctx, cmd.Args[0], cmd.Args[1:]...)
	cmd.Dir = cwd

	output, err := cmd.CombinedOutput()
	if tmpPath != "" {
		os.Remove(tmpPath)
	}

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	status := "success"
	if exitCode != 0 {
		status = "error"
	}

	stdout := string(output)
	if ctx.Err() == context.DeadlineExceeded {
		stdout += "\n[Timeout Error] 超时强制终止"
	}

	return &agent.StepOutcome{
		Data: map[string]any{
			"status":    status,
			"stdout":    agent.SmartFormat(stdout, 10000, "\n\n[omitted long output]\n\n"),
			"exit_code": exitCode,
		},
		NextPrompt: "\n",
	}
}

// AskUserTool interrupts execution to ask the user a question.
type AskUserTool struct{}

func (t *AskUserTool) Name() string { return "ask_user" }

func (t *AskUserTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "ask_user",
		Description: "Ask the user a question and wait for their response. Returns interrupt signal.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"question":    map[string]any{"type": "string", "description": "Question to ask"},
				"candidates": map[string]any{"type": "array", "description": "Optional list of choices"},
			},
			"required": []string{"question"},
		},
	}
}

func (t *AskUserTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)
		question, _ := args["question"].(string)
		candidates := args["candidates"]
		ch <- agent.DispatchEvent{Text: "Waiting for your answer ...\n"}
		ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
			Data: map[string]any{
				"status":  "INTERRUPT",
				"intent":  "HUMAN_INTERVENTION",
				"data":    map[string]any{"question": question, "candidates": candidates},
			},
			NextPrompt: "",
			ShouldExit: true,
		}}
	}()
	return ch
}

// WorkingCheckpointTool updates the agent's working memory.
type WorkingCheckpointTool struct{}

func (t *WorkingCheckpointTool) Name() string { return "update_working_checkpoint" }

func (t *WorkingCheckpointTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "update_working_checkpoint",
		Description: "Update the agent's short-term working memory (key_info and related_sop).",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"key_info":    map[string]any{"type": "string", "description": "Key information to remember for this task"},
				"related_sop": map[string]any{"type": "string", "description": "Path to a relevant SOP file"},
			},
		},
	}
}

func (t *WorkingCheckpointTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)
		// This tool's logic is handled by the handler's SetWorking
		// The actual key_info update happens in the handler, not here
		ch <- agent.DispatchEvent{Text: "[Info] Updated key_info and related_sop.\n"}
		ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
			Data:       map[string]any{"result": "working key_info updated"},
			NextPrompt: "\n",
		}}
	}()
	return ch
}

// LongTermUpdateTool triggers memory crystallization.
type LongTermUpdateTool struct {
	MemoryDir string
}

func (t *LongTermUpdateTool) Name() string { return "start_long_term_update" }

func (t *LongTermUpdateTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "start_long_term_update",
		Description: "Trigger long-term memory crystallization after a successful task.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *LongTermUpdateTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)
		ch <- agent.DispatchEvent{Text: "[Info] Start distilling good memory for long-term storage.\n"}

		prompt := "### [总结提炼经验] 既然你觉得当前任务有重要信息需要记忆，请提取最近一次任务中【事实验证成功且长期有效】的信息。\n"
		prompt += "**只能提取行动验证成功的信息**：\n"
		prompt += "- **环境事实**（路径/凭证/配置）→ `file_patch` 更新 L2，同步 L1\n"
		prompt += "- **复杂任务经验**（关键坑点/前置条件/重要步骤）→ L3 精简 SOP\n"
		prompt += "**禁止**：临时变量、未验证信息、通用常识\n"

		// Try to read L0 SOP
		sopPath := filepath.Join(t.MemoryDir, "memory_management_sop.md")
		var result string
		if data, err := os.ReadFile(sopPath); err == nil {
			result = "自动读取L0内容：\n" + string(data)
		} else {
			result = "Memory Management SOP not found. Do not update memory."
		}

		ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
			Data:       result,
			NextPrompt: prompt,
		}}
	}()
	return ch
}

// WebScanTool scans web pages via browser control.
type WebScanTool struct{}

func (t *WebScanTool) Name() string { return "web_scan" }

func (t *WebScanTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "web_scan",
		Description: "Get simplified HTML content from current browser page. Requires chromedp.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabs_only":     map[string]any{"type": "boolean", "description": "Only return tab list, no HTML"},
				"switch_tab_id": map[string]any{"type": "string", "description": "Switch to this tab before scanning"},
				"text_only":     map[string]any{"type": "boolean", "description": "Return text only, no HTML"},
			},
		},
	}
}

func (t *WebScanTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)

		ctrl := browser.GetController()
		tabsOnly := boolArg(args, "tabs_only", false)
		switchTabID, _ := args["switch_tab_id"].(string)
		textOnly := boolArg(args, "text_only", false)

		if switchTabID != "" {
			if err := ctrl.SwitchTab(ctx, switchTabID); err != nil {
				ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
					Data:       map[string]any{"status": "error", "msg": fmt.Sprintf("switch tab failed: %s", err)},
					NextPrompt: "\n",
				}}
				return
			}
		}

		tabs, err := ctrl.GetTabs(ctx)
		if err != nil {
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       map[string]any{"status": "error", "msg": fmt.Sprintf("browser error (is Chrome installed?): %s", err)},
				NextPrompt: "\n",
			}}
			return
		}

		tabList := make([]map[string]string, 0, len(tabs))
		for _, t := range tabs {
			tabList = append(tabList, map[string]string{"id": t.ID, "title": t.Title, "url": t.URL})
		}

		if tabsOnly {
			ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Info] %d tabs open\n", len(tabs))}
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       map[string]any{"status": "ok", "tabs": tabList},
				NextPrompt: "\n",
			}}
			return
		}

		html, err := ctrl.GetHTML(ctx)
		if err != nil {
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       map[string]any{"status": "error", "msg": fmt.Sprintf("get HTML: %s", err)},
				NextPrompt: "\n",
			}}
			return
		}

		var content string
		if textOnly {
			content, err = browser.ExtractText(html, 10000)
		} else {
			content, err = browser.SimplifyHTML(html, 35000)
		}
		if err != nil {
			content = html
		}

		ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Info] %d tabs, content: %d chars\n", len(tabs), len(content))}

		result := map[string]any{"status": "ok", "tabs": tabList}
		resultJSON, _ := json.Marshal(result)

		ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
			Data:       string(resultJSON) + fmt.Sprintf("\n```html\n%s\n```", content),
			NextPrompt: "\n",
		}}
	}()
	return ch
}

// WebExecuteJSTool executes JavaScript in browser.
type WebExecuteJSTool struct{}

func (t *WebExecuteJSTool) Name() string { return "web_execute_js" }

func (t *WebExecuteJSTool) Schema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "web_execute_js",
		Description: "Execute JavaScript in the browser. Requires chromedp.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"script":        map[string]any{"type": "string", "description": "JavaScript to execute"},
				"switch_tab_id": map[string]any{"type": "string", "description": "Switch to this tab first"},
				"save_to_file":  map[string]any{"type": "string", "description": "Save result to file"},
			},
			"required": []string{"script"},
		},
	}
}

func (t *WebExecuteJSTool) Execute(ctx context.Context, args map[string]any, response *llm.Response, index int) <-chan agent.DispatchEvent {
	ch := make(chan agent.DispatchEvent, 16)
	go func() {
		defer close(ch)

		script, _ := args["script"].(string)
		if script == "" {
			script = extractCodeBlock(response, "javascript")
		}
		if script == "" {
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       "[Error] Script missing. Use ```javascript block or 'script' arg.",
				NextPrompt: "\n",
			}}
			return
		}

		ctrl := browser.GetController()
		switchTabID, _ := args["switch_tab_id"].(string)
		saveToFile, _ := args["save_to_file"].(string)

		if switchTabID != "" {
			ctrl.SwitchTab(ctx, switchTabID)
		}

		ch <- agent.DispatchEvent{Text: fmt.Sprintf("[Action] Executing JS (%d chars)\n", len(script))}

		result, err := ctrl.ExecuteJS(ctx, script)
		if err != nil {
			ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
				Data:       map[string]any{"status": "error", "msg": err.Error()},
				NextPrompt: "\n",
			}}
			return
		}

		if saveToFile != "" {
			content := fmt.Sprintf("%v", result)
			os.WriteFile(saveToFile, []byte(content), 0644)
		}

		ch <- agent.DispatchEvent{Result: &agent.StepOutcome{
			Data:       map[string]any{"status": "ok", "js_return": result},
			NextPrompt: "\n",
		}}
	}()
	return ch
}

// extractCodeBlock extracts code from a fenced code block in response content.
func extractCodeBlock(response *llm.Response, lang string) string {
	if response == nil || response.Content == "" {
		return ""
	}
	marker := "```" + lang
	start := strings.Index(response.Content, marker)
	if start < 0 {
		return ""
	}
	contentStart := start + len(marker)
	end := strings.Index(response.Content[contentStart:], "```")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(response.Content[contentStart : contentStart+end])
}

// --- Helper functions ---

func intArg(args map[string]any, key string, defaultVal int) int {
	if v, ok := args[key]; ok {
		switch n := v.(type) {
		case int:
			return n
		case float64:
			return int(n)
		}
	}
	return defaultVal
}

func boolArg(args map[string]any, key string, defaultVal bool) bool {
	if v, ok := args[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return defaultVal
}

func extractFileContent(text string) string {
	// Try <file_content> tags first
	start := strings.Index(text, "<file_content")
	if start >= 0 {
		tagEnd := strings.Index(text[start:], ">")
		if tagEnd >= 0 {
			contentStart := start + tagEnd + 1
			end := strings.Index(text[contentStart:], "</file_content>")
			if end >= 0 {
				return strings.TrimSpace(text[contentStart : contentStart+end])
			}
		}
	}
	// Fallback: extract from code blocks
	first := strings.Index(text, "```")
	last := strings.LastIndex(text, "```")
	if first >= 0 && last > first {
		inner := text[first : last+3]
		// Remove first line (language identifier)
		newlineIdx := strings.Index(inner, "\n")
		if newlineIdx >= 0 {
			return strings.TrimSpace(inner[newlineIdx+1 : len(inner)-3])
		}
	}
	return ""
}

func syscallSysProcAttr() syscallSysProcAttrType {
	// Platform-specific, defined in sysctl_*.go files
	return syscallSysProcAttrType{}
}
