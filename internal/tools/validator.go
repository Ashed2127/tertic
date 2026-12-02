package tools

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// MarshalJSON helper for arguments
func MarshalJSON(v interface{}) ([]byte, error) {
	return json.Marshal(v)
}

// UnmarshalJSON helper for arguments
func UnmarshalJSON(data []byte, v interface{}) error {
	return json.Unmarshal(data, v)
}

// ToolValidator validates tool calls before execution to protect Android/workspace environments
type ToolValidator struct {
	AllowedTools   map[string]bool
	DangerousCmds  []string
	SandboxEnabled bool
	SandboxRoots   []string
}

func NewToolValidator() *ToolValidator {
	return &ToolValidator{
		AllowedTools: map[string]bool{
			"execute_bash":   true,
			"write_file":     true,
			"read_file":      true,
			"edit_file":      true,
			"list_dir":       true,
			"grep_search":    true,
			"find_files":     true,
			"update_steps":   true,
			"ask_user":       true,
			"invoke_subagent": true,
			"activate_skill": true,
		},
		DangerousCmds: []string{
			"rm -rf /",
			":(){ :|:& };:",
			"mkfs",
			"> /dev/sda",
			"dd if=/dev/zero",
		},
	}
}

// ConfigureSandbox restricts file tools to workspaceRoot and optional extraDirs when enabled.
func (v *ToolValidator) ConfigureSandbox(enabled bool, workspaceRoot string, extraDirs []string) {
	v.SandboxEnabled = enabled
	v.SandboxRoots = nil
	if !enabled {
		return
	}
	if workspaceRoot != "" {
		if abs, err := filepath.Abs(workspaceRoot); err == nil {
			v.SandboxRoots = append(v.SandboxRoots, abs)
		}
	}
	for _, d := range extraDirs {
		if abs, err := filepath.Abs(d); err == nil {
			v.SandboxRoots = append(v.SandboxRoots, abs)
		}
	}
}

func (v *ToolValidator) checkSandboxPath(rawPath string) error {
	if !v.SandboxEnabled || len(v.SandboxRoots) == 0 {
		return nil
	}
	abs, err := filepath.Abs(rawPath)
	if err != nil {
		return fmt.Errorf("sandbox: cannot resolve path %q: %w", rawPath, err)
	}
	for _, root := range v.SandboxRoots {
		rel, rErr := filepath.Rel(root, abs)
		if rErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil
		}
	}
	return fmt.Errorf("sandbox: path %q is outside allowed workspace directories", rawPath)
}

// Validate inspects tool call and arguments, rejecting invalid or unsafe operations
func (v *ToolValidator) Validate(name string, args map[string]interface{}) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("tool name cannot be empty")
	}

	if !v.AllowedTools[name] && !strings.HasPrefix(name, "mcp_") {
		return fmt.Errorf("unauthorized or unknown tool: %s", name)
	}

	if args == nil {
		args = make(map[string]interface{})
	}

	switch name {
	case "execute_bash":
		cmd, ok := args["command"].(string)
		if !ok || strings.TrimSpace(cmd) == "" {
			return fmt.Errorf("missing or empty 'command' argument for execute_bash")
		}
		trimmedCmd := strings.TrimSpace(cmd)
		for _, dangerous := range v.DangerousCmds {
			if strings.Contains(trimmedCmd, dangerous) {
				return fmt.Errorf("command rejected: dangerous operation detected (%s)", dangerous)
			}
		}

	case "write_file":
		path, ok1 := args["path"].(string)
		if !ok1 || strings.TrimSpace(path) == "" {
			return fmt.Errorf("missing or empty 'path' argument for write_file")
		}
		if err := v.checkSandboxPath(path); err != nil {
			return err
		}
		if _, ok2 := args["content"].(string); !ok2 {
			return fmt.Errorf("missing 'content' argument for write_file")
		}

	case "read_file":
		path, ok := args["path"].(string)
		if !ok || strings.TrimSpace(path) == "" {
			return fmt.Errorf("missing or empty 'path' argument for read_file")
		}
		if err := v.checkSandboxPath(path); err != nil {
			return err
		}

	case "edit_file":
		path, ok1 := args["path"].(string)
		if !ok1 || strings.TrimSpace(path) == "" {
			return fmt.Errorf("missing or empty 'path' argument for edit_file")
		}
		if err := v.checkSandboxPath(path); err != nil {
			return err
		}
		target, ok2 := args["target"].(string)
		if !ok2 || target == "" {
			return fmt.Errorf("missing or empty 'target' argument for edit_file")
		}
		if _, ok3 := args["replacement"].(string); !ok3 {
			return fmt.Errorf("missing 'replacement' argument for edit_file")
		}

	case "list_dir", "find_files", "grep_search":
		if p, ok := args["path"].(string); ok && strings.TrimSpace(p) != "" {
			if err := v.checkSandboxPath(p); err != nil {
				return err
			}
		}
		if name == "grep_search" || name == "find_files" {
			pat, ok := args["pattern"].(string)
			if !ok || strings.TrimSpace(pat) == "" {
				return fmt.Errorf("missing or empty 'pattern' argument for %s", name)
			}
		}
	}

	return nil
}
