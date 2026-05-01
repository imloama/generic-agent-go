package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// SmartFormat truncates data if it exceeds maxStrLen, showing head+omit+tail.
// Port of Python's smart_format from ga.py:249-252.
func SmartFormat(data string, maxStrLen int, omitStr string) string {
	if len(data) < maxStrLen+len(omitStr)*2 {
		return data
	}
	half := maxStrLen / 2
	return data[:half] + omitStr + data[len(data)-half:]
}

// ExpandFileRefs expands {{file:PATH:START:END}} references in text.
// Port of Python's expand_file_refs from ga.py:173-185.
func ExpandFileRefs(text string, baseDir string) (string, error) {
	pattern := regexp.MustCompile(`\{\{file:(.+?):(\d+):(\d+)\}\}`)
	var err error
	result := pattern.ReplaceAllStringFunc(text, func(match string) string {
		if err != nil {
			return match
		}
		sub := pattern.FindStringSubmatch(match)
		path := sub[1]
		start := 0
		end := 0
		fmt.Sscanf(sub[2], "%d", &start)
		fmt.Sscanf(sub[3], "%d", &end)

		// Resolve relative paths
		if !filepath.IsAbs(path) {
			path = filepath.Join(baseDir, path)
		}
		path = filepath.Clean(path)

		data, readErr := os.ReadFile(path)
		if readErr != nil {
			err = fmt.Errorf("引用文件不存在: %s", path)
			return match
		}
		lines := strings.Split(string(data), "\n")
		if start < 1 || end > len(lines) || start > end {
			err = fmt.Errorf("行号越界: %s 共%d行, 请求%d-%d", path, len(lines), start, end)
			return match
		}
		return strings.Join(lines[start-1:end], "\n")
	})
	return result, err
}

// FormatError returns a structured error string with file:line info.
// Port of Python's format_error from ga.py:143-149.
func FormatError(err error) string {
	if err == nil {
		return ""
	}
	// Get caller info
	_, file, line, ok := runtime.Caller(1)
	if ok {
		file = filepath.Base(file)
		return fmt.Sprintf("%s @ %s:%d", err.Error(), file, line)
	}
	return err.Error()
}

// CompactToolArgs returns a compact string representation of tool arguments.
// Port of Python's _compact_tool_args from agent_loop.py:113-123.
func CompactToolArgs(name string, args map[string]any) string {
	// Filter out internal _index key
	filtered := make(map[string]any)
	for k, v := range args {
		if k != "_index" {
			filtered[k] = v
		}
	}

	switch name {
	case "update_working_checkpoint":
		s, _ := filtered["key_info"].(string)
		if len(s) > 60 {
			return s[:60] + "..."
		}
		return s
	case "ask_user":
		q, _ := filtered["question"].(string)
		candidates, _ := filtered["candidates"].([]any)
		if len(candidates) > 0 {
			var cs []string
			for _, c := range candidates {
				cs = append(cs, fmt.Sprintf("- %v", c))
			}
			q += "\ncandidates:\n" + strings.Join(cs, "\n")
		}
		return q
	}

	// Generic: JSON representation truncated
	s := fmt.Sprintf("%v", filtered)
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}
