package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"gopkg.in/yaml.v3"
)

const DefaultConfigPath = ".phanes/config.yaml"

type Config struct {
	Analysis      AnalysisConfig      `yaml:"analysis"`
	Rules         RulesConfig         `yaml:"rules"`
	MCP           MCPConfig           `yaml:"mcp"`
	Context       ContextConfig       `yaml:"context"`
	Storage       StorageConfig       `yaml:"storage"`
	Observability ObservabilityConfig `yaml:"observability"`
}

type AnalysisConfig struct {
	ExcludePatterns []string `yaml:"exclude_patterns"`
	ParallelWorkers int      `yaml:"parallel_workers"`
}

type RulesConfig struct {
	StrictMode      bool     `yaml:"strict_mode"`
	CustomRulesPath string   `yaml:"custom_rules_path"`
	Language        string   `yaml:"language"`
	TechnicalTerms  []string `yaml:"technical_terms"`
}

type MCPConfig struct {
	RateLimit string `yaml:"rate_limit"`
	Timeout   string `yaml:"timeout"`
}

type ContextConfig struct {
	Budget int `yaml:"budget"`
}

type StorageConfig struct {
	DatabasePath string `yaml:"database_path"`
}

type ObservabilityConfig struct {
	ListenAddr string `yaml:"listen_addr"`
}

func Default() Config {
	return Config{
		Analysis: AnalysisConfig{ParallelWorkers: 1},
		Rules:    RulesConfig{Language: "en"},
		MCP:      MCPConfig{RateLimit: "100/min", Timeout: "30s"},
		Context:  ContextConfig{Budget: dna.DefaultContextBudget},
		Storage:  StorageConfig{DatabasePath: "phanes.db"},
	}
}

// Load reads .phanes/config.yaml below root. PHANES_CONFIG can select another
// file; PHANES_DB_PATH and PHANES_CONTEXT_BUDGET remain final overrides for
// backwards compatibility with existing deployments.
func Load(root string) (Config, error) {
	cfg := Default()
	path := os.Getenv("PHANES_CONFIG")
	if path == "" {
		path = filepath.Join(root, DefaultConfigPath)
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}

	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	if err == nil {
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse config %s: %w", path, err)
		}
	}

	if raw := strings.TrimSpace(os.Getenv("PHANES_DB_PATH")); raw != "" {
		cfg.Storage.DatabasePath = raw
	}
	if raw := strings.TrimSpace(os.Getenv("PHANES_CONTEXT_BUDGET")); raw != "" {
		budget, err := strconv.Atoi(raw)
		if err != nil || budget <= 0 {
			return Config{}, fmt.Errorf("PHANES_CONTEXT_BUDGET must be a positive integer")
		}
		cfg.Context.Budget = budget
	}
	if raw := strings.TrimSpace(os.Getenv("PHANES_HTTP_ADDR")); raw != "" {
		cfg.Observability.ListenAddr = raw
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if c.Analysis.ParallelWorkers < 1 {
		return fmt.Errorf("analysis.parallel_workers must be at least 1")
	}
	if c.Context.Budget <= 0 {
		return fmt.Errorf("context.budget must be a positive integer")
	}
	if c.Storage.DatabasePath == "" {
		return fmt.Errorf("storage.database_path cannot be empty")
	}
	if _, err := c.RateLimitPerMinute(); err != nil {
		return err
	}
	if _, err := c.TimeoutDuration(); err != nil {
		return err
	}
	switch strings.ToLower(c.Rules.Language) {
	case "", "en", "es", "de":
	default:
		return fmt.Errorf("rules.language must be one of en, es, de")
	}
	return nil
}

func (c Config) RateLimitPerMinute() (int, error) {
	raw := strings.TrimSpace(c.MCP.RateLimit)
	parts := strings.Split(raw, "/")
	if len(parts) != 2 || parts[1] != "min" {
		return 0, fmt.Errorf("mcp.rate_limit must use the form <positive integer>/min")
	}
	limit, err := strconv.Atoi(parts[0])
	if err != nil || limit < 1 {
		return 0, fmt.Errorf("mcp.rate_limit must use the form <positive integer>/min")
	}
	return limit, nil
}

func (c Config) TimeoutDuration() (time.Duration, error) {
	d, err := time.ParseDuration(c.MCP.Timeout)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("mcp.timeout must be a positive Go duration")
	}
	return d, nil
}

func (c Config) CustomRulesAbsolutePath(root string) string {
	if c.Rules.CustomRulesPath == "" || filepath.IsAbs(c.Rules.CustomRulesPath) {
		return c.Rules.CustomRulesPath
	}
	return filepath.Join(root, c.Rules.CustomRulesPath)
}

func (c Config) IsExcluded(relativePath string) bool {
	relativePath = filepath.ToSlash(strings.TrimPrefix(relativePath, "./"))
	for _, pattern := range c.Analysis.ExcludePatterns {
		pattern = filepath.ToSlash(strings.TrimSpace(pattern))
		if pattern == "" {
			continue
		}
		if strings.HasSuffix(pattern, "/") && strings.HasPrefix(relativePath, pattern) {
			return true
		}
		if matched, _ := filepath.Match(pattern, relativePath); matched {
			return true
		}
		if matched, _ := filepath.Match(pattern, filepath.Base(relativePath)); matched {
			return true
		}
	}
	return false
}
