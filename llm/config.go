package llm

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// ProviderConfig describes a single LLM provider configuration.
type ProviderConfig struct {
	Name        string  `yaml:"name"`
	Type        string  `yaml:"type"` // "claude", "native_claude", "openai", "native_oai", "openai_compat", "mixin"
	APIKey      string  `yaml:"api_key"`
	Model       string  `yaml:"model"`
	BaseURL     string  `yaml:"base_url"`
	MaxTokens   int     `yaml:"max_tokens"`
	Temperature float64 `yaml:"temperature"`

	// Mixin-specific: names of primary and secondary providers
	Primary   string `yaml:"primary"`
	Secondary string `yaml:"secondary"`

	// Failover interval in seconds for mixin spring-back
	FailoverIntervalSec int `yaml:"failover_interval_sec"`
}

// ConfigFile is the top-level YAML structure.
type ConfigFile struct {
	Providers []ProviderConfig `yaml:"providers"`
}

// LoadConfig reads provider configurations from a YAML file.
func LoadConfig(path string) ([]ProviderConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg ConfigFile
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg.Providers, nil
}

// CreateBackend creates an LLMBackend from a provider config.
func CreateBackend(cfg ProviderConfig) (LLMBackend, error) {
	switch cfg.Type {
	case "claude":
		return NewClaudeBackend(cfg), nil
	case "native_claude":
		return NewNativeClaudeBackend(cfg), nil
	case "openai", "native_oai", "openai_compat":
		return NewOpenAIBackend(cfg), nil
	case "mixin":
		return nil, fmt.Errorf("mixin backends must be created via CreateMixinBackend")
	default:
		return nil, fmt.Errorf("unknown provider type: %s", cfg.Type)
	}
}

// CreateMixinBackend creates a mixin backend wrapping primary and secondary.
func CreateMixinBackend(cfg ProviderConfig, primary, secondary LLMBackend) LLMBackend {
	interval := cfg.FailoverIntervalSec
	if interval <= 0 {
		interval = 60
	}
	return NewMixinBackend(primary, secondary, interval)
}

// CreateToolClient wraps a backend with the appropriate tool client.
func CreateToolClient(backend LLMBackend, cfg ProviderConfig) ToolClient {
	switch cfg.Type {
	case "native_claude", "native_oai":
		return NewNativeToolClient(backend)
	default:
		return NewPromptToolClient(backend)
	}
}
