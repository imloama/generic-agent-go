package reflect

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// CheckRule defines a single reflect monitoring rule loaded from YAML.
type CheckRule struct {
	Name        string         `yaml:"name"`
	Interval    time.Duration  `yaml:"interval"`     // polling interval (e.g., "30s", "5m")
	CheckType   string         `yaml:"check_type"`   // "file_exists", "http_get", "time_cron", "command"
	CheckConfig map[string]any `yaml:"check_config"` // type-specific config

	// file_exists: {"path": "/path/to/watch"}
	// http_get: {"url": "http://...", "contains": "expected text", "status": 200}
	// time_cron: {"expr": "0 9 * * 1-5"} (weekday 9am)
	// command: {"cmd": "python check.py", "timeout": 30}

	TaskTemplate string `yaml:"task_template"` // template for agent task when triggered
	Once         bool   `yaml:"once"`          // trigger once then stop
	OnDone       string `yaml:"on_done"`       // command to run after task completes
	Enabled      bool   `yaml:"enabled"`       // enable/disable this rule
}

// RuleSet is a collection of check rules loaded from a YAML file.
type RuleSet struct {
	Rules []CheckRule `yaml:"rules"`
}

// LoadRules reads check rules from a YAML file.
func LoadRules(path string) (*RuleSet, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read rules %s: %w", path, err)
	}
	var rs RuleSet
	if err := yaml.Unmarshal(data, &rs); err != nil {
		return nil, fmt.Errorf("parse rules %s: %w", path, err)
	}
	return &rs, nil
}
