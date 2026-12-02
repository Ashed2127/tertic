package ui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/Ashed2127/tertic/internal/runtime"
	"github.com/Ashed2127/tertic/internal/theme"
)

// PromptToolPermission prompts the user interactively to approve, session-allow, or deny a tool call.
func PromptToolPermission(reader *bufio.Reader, toolName string, args map[string]interface{}) (runtime.PermissionDecision, error) {
	th := theme.Current()
	preview := formatPermissionSummary(toolName, args)
	fmt.Printf("\n%s%s[Permission Required]%s %s\n", th.Warning, th.Bold, th.Reset, preview)
	fmt.Printf("%s[y] Allow once  [a] Always allow '%s' this session  [n] Deny:%s ", th.Muted, toolName, th.Reset)

	line, err := reader.ReadString('\n')
	if err != nil {
		return runtime.PermDeny, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "":
		return runtime.PermAllowOnce, nil
	case "a", "always":
		return runtime.PermAllowSession, nil
	default:
		return runtime.PermDeny, nil
	}
}

func formatPermissionSummary(toolName string, args map[string]interface{}) string {
	if toolName == "execute_bash" {
		if cmd, _ := args["command"].(string); cmd != "" {
			return fmt.Sprintf("execute_bash → `%s`", cmd)
		}
	}
	if p, _ := args["path"].(string); p != "" {
		return fmt.Sprintf("%s → %s", toolName, p)
	}
	raw, _ := json.Marshal(args)
	s := string(raw)
	if len(s) > 100 {
		s = s[:97] + "..."
	}
	return fmt.Sprintf("%s %s", toolName, s)
}

// AskUserInteractive prompts the user with a question (and optional choices) during ask_user or /grill-me.
func AskUserInteractive(reader *bufio.Reader, question string, options []string) (string, error) {
	th := theme.Current()
	fmt.Printf("\n%s%s? %s%s\n", th.Primary, th.Bold, question, th.Reset)
	if len(options) > 0 {
		opts := append([]string{}, options...)
		opts = append(opts, "Other (type custom answer)")
		idx := SelectInteractiveWithTheme("Choose an option (↑/↓ & Enter):", opts)
		if idx >= 0 && idx < len(options) {
			return options[idx], nil
		}
		fmt.Printf("%sAnswer >%s ", th.Primary, th.Reset)
	} else {
		fmt.Printf("%sAnswer >%s ", th.Primary, th.Reset)
	}

	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// RenderStepsChecklist prints a compact live checklist for update_steps.
func RenderStepsChecklist(steps []runtime.StepItem) {
	if len(steps) == 0 {
		return
	}
	th := theme.Current()
	fmt.Printf("\n%s%sChecklist:%s\n", th.Bold, th.Secondary, th.Reset)
	for _, s := range steps {
		var badge string
		switch s.Status {
		case "done":
			badge = fmt.Sprintf("%s✔%s", th.Success, th.Reset)
		case "in_progress":
			badge = fmt.Sprintf("%s●%s", th.Primary, th.Reset)
		case "failed":
			badge = fmt.Sprintf("%s✖%s", th.Error, th.Reset)
		case "skipped":
			badge = fmt.Sprintf("%s-%s", th.Muted, th.Reset)
		default:
			badge = fmt.Sprintf("%s○%s", th.Muted, th.Reset)
		}
		fmt.Printf("  %s %s\n", badge, s.Title)
	}
	fmt.Println()
}

// IsInteractiveTTY checks whether stdin is attached to a terminal.
func IsInteractiveTTY() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}
