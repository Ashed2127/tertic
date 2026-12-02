package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Ashed2127/tertic/internal/agent"
	"github.com/Ashed2127/tertic/internal/config"
	"github.com/Ashed2127/tertic/internal/custom"
	"github.com/Ashed2127/tertic/internal/mcp"
	"github.com/Ashed2127/tertic/internal/session"
	"github.com/Ashed2127/tertic/internal/theme"
)

func isSubcommand(arg string) bool {
	switch strings.ToLower(arg) {
	case "agent", "agents", "models", "config", "conversations", "mcp", "plugin", "plugins", "usage", "changelog", "help":
		return true
	default:
		return false
	}
}

func handleSubcommand(args []string, cfg *AgentConfig, settings config.Settings, agentReg *agent.Registry, workDir string) bool {
	sub := strings.ToLower(args[0])
	rest := args[1:]
	th := theme.Current()

	switch sub {
	case "help":
		printCLIHelp()
		return true

	case "agent", "agents":
		if len(rest) > 0 && rest[0] == "status" {
			fmt.Printf("\n%sTertic Agent Mesh Status:%s\n", th.Bold, th.Reset)
			for _, ag := range agentReg.List() {
				fmt.Printf(" • %-12s [%-12s] Status: %sREADY%s │ Tools: %v\n", ag.Name(), ag.Role(), th.Success, th.Reset, ag.AllowedTools())
			}
			fmt.Println()
			return true
		}
		fmt.Printf("\n%sAvailable Specialized Agents:%s\n", th.Bold, th.Reset)
		for _, ag := range agentReg.List() {
			fmt.Printf(" • %s%-12s%s ─ %s\n", th.Bold, ag.Role(), th.Reset, ag.Description())
		}
		fmt.Println()
		return true

	case "models":
		fmt.Printf("\n%sActive Model:%s %s (%s)\n", th.Bold, th.Reset, cfg.Model, cfg.Provider)
		fmt.Printf("%sSettings Mode:%s %s │ %sEffort:%s %s\n\n", th.Bold, th.Reset, settings.ExecutionMode, th.Bold, th.Reset, settings.Effort)
		return true

	case "config":
		fmt.Printf("\n%sTertic Configuration (%s):%s\n", th.Bold, config.GlobalSettingsPath(), th.Reset)
		fmt.Printf(" Provider:        %s\n", cfg.Provider)
		fmt.Printf(" Model:           %s\n", cfg.Model)
		fmt.Printf(" Execution Mode:  %s\n", settings.ExecutionMode)
		fmt.Printf(" Tool Permission: %s\n", settings.ToolPermission)
		fmt.Printf(" Effort:          %s\n", settings.Effort)
		fmt.Printf(" Sandbox:         %v\n", settings.Sandbox)
		fmt.Printf(" Theme:           %s\n\n", settings.Theme)
		return true

	case "conversations":
		return handleConversationsSubcommand(rest)

	case "mcp":
		return handleMCPSubcommand(rest, workDir)

	case "plugin", "plugins":
		return handlePluginSubcommand(rest, workDir)

	case "usage":
		sessions, _ := session.ListSessions()
		totalPrompt, totalComp, totalAll := 0, 0, 0
		for _, s := range sessions {
			totalPrompt += s.Usage.PromptTokens
			totalComp += s.Usage.CompletionTokens
			totalAll += s.Usage.TotalTokens
		}
		fmt.Printf("\n%sCumulative Usage Across %d Saved Conversations:%s\n", th.Bold, len(sessions), th.Reset)
		fmt.Printf(" Prompt Tokens:     %d\n Completion Tokens: %d\n Total Tokens:      %d\n\n", totalPrompt, totalComp, totalAll)
		return true

	case "changelog":
		fmt.Printf("\n%sTertic %s Changelog:%s\n", th.Bold, terticVersion, th.Reset)
		fmt.Println(" • Unified agy-style ReAct workflow with --mode (auto, accept-edits, plan, goal)")
		fmt.Println(" • Full customization system: AGENTS.md/GEMINI.md rules, SKILL.md progressive skills, hooks.json, plugins")
		fmt.Println(" • Stdio MCP server integration (`tertic mcp` & mcp_config.json)")
		fmt.Println(" • Enhanced tools: grep_search, find_files, line-ranged read_file, update_steps, ask_user, invoke_subagent")
		fmt.Println(" • Session branching (/fork), compaction (/compact), resume picker (/resume), and print JSON/NDJSON modes")
		fmt.Println()
		return true
	}
	return false
}

func handleConversationsSubcommand(args []string) bool {
	th := theme.Current()
	action := "list"
	if len(args) > 0 {
		action = strings.ToLower(args[0])
	}
	switch action {
	case "list":
		list, err := session.ListSessions()
		if err != nil || len(list) == 0 {
			fmt.Println("No saved conversations found.")
			return true
		}
		fmt.Printf("\n%sSaved Conversations (%s):%s\n", th.Bold, session.GetSessionsDir(), th.Reset)
		for _, s := range list {
			fmt.Printf(" • %-22s │ %-16s │ %-10s │ %s\n", s.ID, s.UpdatedAt.Format("2006-01-02 15:04"), s.Mode, s.Title)
		}
		fmt.Println()
	case "clean":
		keep := 10
		if len(args) > 1 {
			if n, err := strconv.Atoi(args[1]); err == nil && n >= 0 {
				keep = n
			}
		}
		removed, err := session.CleanOldSessions(keep)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error cleaning sessions: %v\n", err)
			return true
		}
		fmt.Printf("%s✔ Removed %d old conversation(s), kept latest %d.%s\n", th.Success, removed, keep, th.Reset)
	case "delete":
		if len(args) < 2 {
			fmt.Println("Usage: tertic conversations delete <session-id>")
			return true
		}
		if err := session.DeleteSession(args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete %s: %v\n", args[1], err)
		} else {
			fmt.Printf("%s✔ Deleted conversation %s%s\n", th.Success, args[1], th.Reset)
		}
	default:
		fmt.Println("Usage: tertic conversations [list|clean [keep]|delete <id>]")
	}
	return true
}

func handleMCPSubcommand(args []string, workDir string) bool {
	th := theme.Current()
	action := "list"
	if len(args) > 0 {
		action = strings.ToLower(args[0])
	}
	switch action {
	case "list":
		cfg := mcp.LoadMergedConfig(workDir)
		if len(cfg.MCPServers) == 0 {
			fmt.Println("No MCP servers configured.")
			return true
		}
		fmt.Printf("\n%sConfigured MCP Servers:%s\n", th.Bold, th.Reset)
		for name, sc := range cfg.MCPServers {
			state := "ENABLED"
			if sc.Disabled {
				state = "DISABLED"
			}
			fmt.Printf(" • %-16s [%s] %s %v\n", name, state, sc.Command, sc.Args)
		}
		fmt.Println()
	case "add":
		if len(args) < 3 {
			fmt.Println("Usage: tertic mcp add <name> <command> [args...]")
			return true
		}
		if err := mcp.AddServer(args[1], args[2], args[3:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		} else {
			fmt.Printf("%s✔ Added MCP server %q%s\n", th.Success, args[1], th.Reset)
		}
	case "remove":
		if len(args) < 2 {
			fmt.Println("Usage: tertic mcp remove <name>")
			return true
		}
		if err := mcp.RemoveServer(args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		} else {
			fmt.Printf("%s✔ Removed MCP server %q%s\n", th.Success, args[1], th.Reset)
		}
	case "enable":
		if len(args) < 2 {
			fmt.Println("Usage: tertic mcp enable <name>")
			return true
		}
		if err := mcp.SetServerEnabled(args[1], true); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		} else {
			fmt.Printf("%s✔ Enabled MCP server %q%s\n", th.Success, args[1], th.Reset)
		}
	case "disable":
		if len(args) < 2 {
			fmt.Println("Usage: tertic mcp disable <name>")
			return true
		}
		if err := mcp.SetServerEnabled(args[1], false); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		} else {
			fmt.Printf("%s✔ Disabled MCP server %q%s\n", th.Success, args[1], th.Reset)
		}
	default:
		fmt.Println("Usage: tertic mcp [list|add|remove|enable|disable]")
	}
	return true
}

func handlePluginSubcommand(args []string, workDir string) bool {
	th := theme.Current()
	action := "list"
	if len(args) > 0 {
		action = strings.ToLower(args[0])
	}
	switch action {
	case "list":
		plugins := custom.LoadPlugins(workDir)
		if len(plugins) == 0 {
			fmt.Println("No plugins installed.")
			return true
		}
		fmt.Printf("\n%sInstalled Plugins:%s\n", th.Bold, th.Reset)
		for _, p := range plugins {
			state := "ENABLED"
			if !p.Enabled {
				state = "DISABLED"
			}
			fmt.Printf(" • %-18s [%s] %s (%s)\n", p.Name, state, p.Path, p.Description)
		}
		fmt.Println()
	case "install":
		if len(args) < 2 {
			fmt.Println("Usage: tertic plugin install <path>")
			return true
		}
		p, err := custom.InstallPlugin(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		} else {
			fmt.Printf("%s✔ Installed plugin %q from %s%s\n", th.Success, p.Name, p.Path, th.Reset)
		}
	case "uninstall":
		if len(args) < 2 {
			fmt.Println("Usage: tertic plugin uninstall <name>")
			return true
		}
		if err := custom.UninstallPlugin(args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		} else {
			fmt.Printf("%s✔ Uninstalled plugin %q%s\n", th.Success, args[1], th.Reset)
		}
	case "enable":
		if len(args) < 2 {
			fmt.Println("Usage: tertic plugin enable <name>")
			return true
		}
		if err := custom.SetPluginEnabled(args[1], true); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		} else {
			fmt.Printf("%s✔ Enabled plugin %q%s\n", th.Success, args[1], th.Reset)
		}
	case "disable":
		if len(args) < 2 {
			fmt.Println("Usage: tertic plugin disable <name>")
			return true
		}
		if err := custom.SetPluginEnabled(args[1], false); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		} else {
			fmt.Printf("%s✔ Disabled plugin %q%s\n", th.Success, args[1], th.Reset)
		}
	default:
		fmt.Println("Usage: tertic plugin [list|install|uninstall|enable|disable]")
	}
	return true
}

func printCLIHelp() {
	fmt.Printf("Tertic %s — Autonomous Terminal Coding Agent (agy-style workflow)\n\n", terticVersion)
	fmt.Println("Usage: tertic [flags] [prompt | subcommand]")
	fmt.Println("\nFlags:")
	fmt.Println("  --add-dir <dir>                  Add directory to sandbox allowlist (repeatable)")
	fmt.Println("  --agent <name>                   Start session with specialized agent persona")
	fmt.Println("  -c, --continue                   Continue most recent conversation")
	fmt.Println("  -r, --resume, --conversation ID  Resume a saved conversation by ID")
	fmt.Println("  --dangerously-skip-permissions   Auto-approve all tool calls without prompting")
	fmt.Println("  --disable-slash-commands         Disable slash/skill expansion in print mode")
	fmt.Println("  --effort <level>                 Reasoning effort: low|medium|high|xhigh|max")
	fmt.Println("  -i, --prompt-interactive <text>  Run initial prompt then continue interactively")
	fmt.Println("  --input-format <fmt>             Print mode input format: text|stream-json")
	fmt.Println("  --output-format <fmt>            Print mode output format: text|json|stream-json")
	fmt.Println("  --json-schema <json|file>        Enforce JSON schema on print mode output")
	fmt.Println("  --mode <mode>                    Execution mode: auto|accept-edits|plan|goal")
	fmt.Println("  --model <id>                     Override active model")
	fmt.Println("  --provider <name>                Override provider (openai-free|openai|openrouter|gemini|groq|mistral|ollama)")
	fmt.Println("  -p, --print, --prompt            Run single prompt non-interactively and exit")
	fmt.Println("  --print-timeout <dur>            Timeout for print mode (e.g. 2m)")
	fmt.Println("  --sandbox                        Enforce workspace/add-dir path sandbox")
	fmt.Println("  --settings <json|file>           Session-only settings.json override")
	fmt.Println("  -h, --help                       Show this help")
	fmt.Println("  -v, --version                    Show version")
	fmt.Println("\nSubcommands:")
	fmt.Println("  agents [status]                  List specialized agents")
	fmt.Println("  models                           Show active model configuration")
	fmt.Println("  config                           Show active settings")
	fmt.Println("  conversations [list|clean|delete] Manage saved conversations")
	fmt.Println("  mcp [list|add|remove|enable|disable] Manage MCP stdio servers")
	fmt.Println("  plugin [list|install|uninstall|enable|disable] Manage local plugins")
	fmt.Println("  usage                            Show cumulative token usage")
	fmt.Println("  changelog                        Show release notes")
}
