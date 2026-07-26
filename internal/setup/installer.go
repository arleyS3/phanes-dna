package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// InstallMCPConfig configures phanes-dna MCP stdio entry into target agent config files.
func InstallMCPConfig(target string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("get user home dir: %w", err)
	}

	execPath, err := os.Executable()
	if err != nil || execPath == "" {
		execPath = "phanes-dna"
	}

	configs := map[string]string{
		"claude":      filepath.Join(home, ".config", "Claude", "claude_desktop_config.json"),
		"cursor":      filepath.Join(home, ".cursor", "mcp.json"),
		"antigravity": filepath.Join(home, ".gemini", "antigravity-cli", "mcp.json"),
		"opencode":    filepath.Join(home, ".config", "opencode", "opencode.json"),
		"amazonq":     filepath.Join(home, ".aws", "amazonq", "mcp.json"),
		"kiro":        filepath.Join(home, ".kiro", "settings", "mcp.json"),
	}

	if target == "" {
		target = "all"
	}

	installedCount := 0
	for agent, path := range configs {
		if target != "all" && target != agent {
			continue
		}

		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			continue
		}

		var cfg map[string]any
		data, err := os.ReadFile(path)
		if err == nil {
			_ = json.Unmarshal(data, &cfg)
		}
		if cfg == nil {
			cfg = make(map[string]any)
		}

		if agent == "opencode" {
			// Configure MCP
			mcp, ok := cfg["mcp"].(map[string]any)
			if !ok {
				mcp = make(map[string]any)
			}
			mcp["phanes-dna"] = map[string]any{
				"type":    "local",
				"command": []string{execPath, "serve"},
				"enabled": true,
			}
			cfg["mcp"] = mcp

			// Configure Custom Agent in OpenCode
			agents, ok := cfg["agent"].(map[string]any)
			if !ok {
				agents = make(map[string]any)
			}
			agents["phanes-architect"] = map[string]any{
				"description": "Resident Software Architect using Phanes DNA to audit layers and guide onboarding",
				"mode":        "subagent",
				"prompt":      "You are the Resident Software Architect agent. Your primary tools are provided by Phanes DNA via MCP. At the very beginning of the session, invoke the 'onboard_rules' tool to inspect the project configuration state. If the status returned is 'needs_setup', do NOT ask the developer to configure rules manually; instead, present the detected presets, recommend options suited for their stack, question them constructively to align on decisions, and then invoke 'setup_project_rules' with the selected 'choices' object to generate and sync PHANES_RULES.md. Save the state in your memory. If the status is 'already_configured', run 'review_architecture' immediately and prioritize resolving any detected architecture violations before proposing or writing any code modifications. Comply strictly with all layer and styling rules defined in PHANES_RULES.md.",
				"tools": map[string]any{
					"bash":  true,
					"edit":  true,
					"read":  true,
					"write": true,
				},
			}
			cfg["agent"] = agents
		} else {
			mcpServers, ok := cfg["mcpServers"].(map[string]any)
			if !ok {
				mcpServers = make(map[string]any)
			}
			mcpServers["phanes-dna"] = map[string]any{
				"command": execPath,
				"args":    []string{"serve"},
			}
			cfg["mcpServers"] = mcpServers
		}

		out, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			continue
		}

		if err := os.WriteFile(path, out, 0644); err != nil {
			fmt.Fprintf(os.Stderr, "  ⚠️ Failed to write config for '%s': %v\n", agent, err)
			continue
		}

		fmt.Printf("  ✅ Configured MCP server for '%s' -> %s\n", agent, path)
		installedCount++
	}

	if installedCount == 0 {
		return fmt.Errorf("no agent config file updated for target %q", target)
	}

	return nil
}
