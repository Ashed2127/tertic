package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ashed2127/tertic/internal/agent"
	"github.com/Ashed2127/tertic/internal/commands"
	"github.com/Ashed2127/tertic/internal/config"
	"github.com/Ashed2127/tertic/internal/gemini"
	"github.com/Ashed2127/tertic/internal/ollama"
	"github.com/Ashed2127/tertic/internal/openai"
	"github.com/Ashed2127/tertic/internal/openrouter"
	"github.com/Ashed2127/tertic/internal/runtime"
	"github.com/Ashed2127/tertic/internal/session"
	"github.com/Ashed2127/tertic/internal/theme"
	"github.com/Ashed2127/tertic/internal/tools"
	"github.com/Ashed2127/tertic/internal/ui"
	"github.com/Ashed2127/tertic/internal/voice"
)

func runInteractiveLoop(
	reader *bufio.Reader,
	cfg *AgentConfig,
	runner *runtime.Runner,
	agentReg *agent.Registry,
	voiceMgr *voice.Manager,
	onConfigChanged func(),
) {
	showTips := runner.Settings.ShowTips == nil || *runner.Settings.ShowTips
	drawWelcome := func() {
		ui.RenderBannerWithMode(terticVersion, cfg.Provider, cfg.Model, runner.WorkDir, voiceMgr.GetMode(), string(runner.Settings.ExecutionMode), showTips)
	}
	drawWelcome()

	var promptHistory []string

	for {
		currentMode := voiceMgr.GetMode()
		if currentMode == voice.ModeVoice {
			res := ui.StartVoiceInputFlow(context.Background(), reader, voiceMgr)
			if res.ExitMode {
				voiceMgr.SetMode(voice.ModeText)
				continue
			}
			if res.Cancelled || !res.Submitted || res.Text == "" {
				continue
			}
			promptHistory = append(promptHistory, res.Text)
			runInteractiveTurn(runner, res.Text, runtime.TurnOptions{})
			continue
		}

		promptPrefix := ui.RenderInputPrompt(currentMode)
		appState := commands.AppState{
			IsRecording: false,
			IsExecuting: false,
			VoiceActive: currentMode == voice.ModeVoice || currentMode == voice.ModeHybrid,
		}
		input, err := ui.ReadMultilineWithHistory(reader, promptPrefix, appState, promptHistory)
		if err != nil {
			break
		}

		prompt := strings.TrimSpace(input)
		if prompt == "" {
			continue
		}
		promptHistory = append(promptHistory, prompt)

		// Direct shell escape shortcut (!cmd) like agy
		if strings.HasPrefix(prompt, "!") && len(prompt) > 1 {
			cmdLine := strings.TrimSpace(strings.TrimPrefix(prompt, "!"))
			out, bErr := tools.RunBash(cmdLine)
			if bErr != nil {
				fmt.Printf("%sError: %v%s\n\n", theme.Current().Error, bErr, theme.Current().Reset)
			} else {
				fmt.Println(out)
				fmt.Println()
			}
			continue
		}

		// Slash commands
		if strings.HasPrefix(prompt, "/") || strings.EqualFold(prompt, "exit") || strings.EqualFold(prompt, "quit") {
			handled, shouldExit := handleInteractiveCommand(prompt, reader, cfg, runner, agentReg, voiceMgr, drawWelcome, onConfigChanged)
			if shouldExit {
				break
			}
			if handled {
				continue
			}
		}

		runInteractiveTurn(runner, prompt, runtime.TurnOptions{})
		fmt.Println()
	}
}

func runInteractiveTurn(runner *runtime.Runner, prompt string, opts runtime.TurnOptions) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if _, err := runner.RunTurn(ctx, prompt, opts); err != nil {
		fmt.Fprintf(os.Stderr, "%sError: %v%s\n", theme.Current().Error, err, theme.Current().Reset)
	}
}

func handleInteractiveCommand(
	raw string,
	reader *bufio.Reader,
	cfg *AgentConfig,
	runner *runtime.Runner,
	agentReg *agent.Registry,
	voiceMgr *voice.Manager,
	drawWelcome func(),
	onConfigChanged func(),
) (handled bool, shouldExit bool) {
	th := theme.Current()
	parts := strings.SplitN(strings.TrimSpace(raw), " ", 2)
	cmd := strings.ToLower(parts[0])
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(parts[1])
	}

	switch cmd {
	case "exit", "quit", "/exit":
		fmt.Printf("%sGoodbye!%s\n", th.Primary, th.Reset)
		return true, true

	case "/help":
		ui.RenderHelp()
		return true, false

	case "/clear":
		fmt.Print("\033[H\033[2J")
		drawWelcome()
		return true, false

	case "/new":
		runner.ResetSession()
		fmt.Printf("%s✔ Started new conversation (%s)%s\n\n", th.Success, runner.Session.ID, th.Reset)
		return true, false

	case "/plan", "/planning":
		if arg == "" {
			if runner.Settings.ExecutionMode == config.ModePlan {
				runner.Settings.ExecutionMode = config.ModeAuto
				fmt.Printf("%s✔ Switched execution mode back to AUTO%s\n\n", th.Success, th.Reset)
			} else {
				runner.Settings.ExecutionMode = config.ModePlan
				fmt.Printf("%s✔ Switched to PLAN mode (read-only analysis). Use /plan again or /fast to exit.%s\n\n", th.Primary, th.Reset)
			}
			return true, false
		}
		runInteractiveTurn(runner, arg, runtime.TurnOptions{ModeOverride: config.ModePlan})
		fmt.Println()
		return true, false

	case "/goal":
		if arg == "" {
			runner.Settings.ExecutionMode = config.ModeGoal
			fmt.Printf("%s✔ Switched to GOAL mode (autonomous verification loop)%s\n\n", th.Success, th.Reset)
			return true, false
		}
		runInteractiveTurn(runner, arg, runtime.TurnOptions{ModeOverride: config.ModeGoal})
		fmt.Println()
		return true, false

	case "/fast":
		runner.Settings.ExecutionMode = config.ModeAuto
		if arg == "" {
			fmt.Printf("%s✔ Switched to FAST/AUTO execution mode%s\n\n", th.Success, th.Reset)
			return true, false
		}
		runInteractiveTurn(runner, arg, runtime.TurnOptions{ModeOverride: config.ModeAuto})
		fmt.Println()
		return true, false

	case "/mode":
		if arg != "" && config.IsValidMode(arg) {
			runner.Settings.ExecutionMode = config.ExecutionMode(strings.ToLower(arg))
			fmt.Printf("%s✔ Active mode: %s%s\n\n", th.Success, strings.ToUpper(string(runner.Settings.ExecutionMode)), th.Reset)
			return true, false
		}
		modeOpts := []string{
			"auto         (Default: read-only auto, prompt on edits/bash)",
			"accept-edits (Auto-approve file edits, prompt on bash)",
			"plan         (Read-only inspection and planning)",
			"goal         (Persistent autonomous execution & verification)",
		}
		idx := ui.SelectInteractiveWithTheme("Select Execution Mode:", modeOpts)
		modes := []config.ExecutionMode{config.ModeAuto, config.ModeAcceptEdits, config.ModePlan, config.ModeGoal}
		if idx >= 0 && idx < len(modes) {
			runner.Settings.ExecutionMode = modes[idx]
			_ = config.SaveGlobalSettings(runner.Settings)
			fmt.Printf("%s✔ Active mode: %s%s\n\n", th.Success, strings.ToUpper(string(runner.Settings.ExecutionMode)), th.Reset)
		}
		return true, false

	case "/grill-me", "/grill":
		topic := arg
		if topic == "" {
			fmt.Print("What feature or design do you want to plan/clarify? ")
			line, _ := reader.ReadString('\n')
			topic = strings.TrimSpace(line)
		}
		if topic == "" {
			return true, false
		}
		grillPrompt := "Interview me interactively about this idea using the ask_user tool (one focused question at a time) to clarify requirements, architecture, and edge cases before implementing: " + topic
		runInteractiveTurn(runner, grillPrompt, runtime.TurnOptions{ModeOverride: config.ModePlan})
		fmt.Println()
		return true, false

	case "/teamwork":
		if arg == "" {
			fmt.Println("Usage: /teamwork <objective>")
			return true, false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		out, err := runner.Orchestrator.ExecuteWorkflow(ctx, arg)
		runner.OnStopProgress("")
		if err != nil {
			fmt.Fprintf(os.Stderr, "%sWorkflow Error: %v%s\n\n", th.Error, err, th.Reset)
		} else {
			ui.StreamTypewriter(out)
			fmt.Println()
		}
		return true, false

	case "/model", "/models", "/provider":
		switchModelInteractive(cfg)
		onConfigChanged()
		return true, false

	case "/agents":
		fmt.Printf("\n%sAvailable Specialized Agents:%s\n", th.Bold, th.Reset)
		for _, ag := range agentReg.List() {
			activeTag := ""
			if runner.ActiveAgent == ag.Name() {
				activeTag = fmt.Sprintf(" %s[ACTIVE]%s", th.Success, th.Reset)
			}
			fmt.Printf(" • %s%-12s%s ─ %s%s\n", th.Bold, ag.Role(), th.Reset, ag.Description(), activeTag)
		}
		if arg != "" {
			if arg == "default" || arg == "none" {
				runner.ActiveAgent = ""
				fmt.Printf("%s✔ Cleared active agent persona.%s\n", th.Success, th.Reset)
			} else if _, ok := agentReg.Get(strings.ToLower(arg)); ok {
				runner.ActiveAgent = strings.ToLower(arg)
				fmt.Printf("%s✔ Active agent persona set to: %s%s\n", th.Success, runner.ActiveAgent, th.Reset)
			}
		}
		fmt.Println()
		return true, false

	case "/status":
		fmt.Printf("\n%sTertic System Status:%s\n", th.Bold, th.Reset)
		fmt.Printf(" Session ID:  %s\n Mode:        %s\n Permission:  %s\n Sandbox:     %v\n",
			runner.Session.ID, runner.Settings.ExecutionMode, runner.Settings.ToolPermission, runner.Settings.Sandbox)
		for _, ag := range agentReg.List() {
			fmt.Printf(" • %-12s [%-12s] Status: %sREADY%s │ Tools: %v\n", ag.Name(), ag.Role(), th.Success, th.Reset, ag.AllowedTools())
		}
		fmt.Println()
		fmt.Println(voiceMgr.StatusReport())
		return true, false

	case "/theme":
		thOpts := []string{
			"dark",
			"light",
			"monochrome",
			"high-contrast",
		}
		tChoice := ui.SelectInteractiveWithTheme("Theme:", thOpts)
		themes := theme.AvailableThemes()
		if tChoice >= 0 && tChoice < len(themes) {
			theme.SetTheme(themes[tChoice])
			runner.Settings.Theme = themes[tChoice]
			_ = config.SaveGlobalSettings(runner.Settings)
			fmt.Printf("%s✔%s theme: %s\n\n", theme.Current().Success, theme.Current().Reset, themes[tChoice])
		}
		return true, false

	case "/voice":
		voiceMgr.SetMode(voice.ModeVoice)
		fmt.Printf("%s✔ Switched to Voice Input Mode (use /text to return)%s\n\n", th.RecordColor, th.Reset)
		return true, false

	case "/text":
		voiceMgr.SetMode(voice.ModeText)
		fmt.Printf("%s✔ Switched to Keyboard Text Mode%s\n\n", th.Success, th.Reset)
		return true, false

	case "/input":
		inputOpts := []string{
			"1) Text Mode (Traditional keyboard input - Default)",
			"2) Voice Mode (Direct spoken instructions)",
			"3) Hybrid Mode (Keyboard + voice shortcuts)",
		}
		choice := ui.SelectInteractiveWithTheme("Select Active Input Mode:", inputOpts)
		switch choice {
		case 0:
			voiceMgr.SetMode(voice.ModeText)
		case 1:
			voiceMgr.SetMode(voice.ModeVoice)
		case 2:
			voiceMgr.SetMode(voice.ModeHybrid)
		}
		fmt.Printf("%sActive Input Mode: %s%s\n\n", th.Success, strings.ToUpper(string(voiceMgr.GetMode())), th.Reset)
		return true, false

	case "/listen", "/stop", "/transcribe":
		res := ui.StartVoiceInputFlow(context.Background(), reader, voiceMgr)
		if res.Cancelled || !res.Submitted || res.Text == "" {
			return true, false
		}
		runInteractiveTurn(runner, res.Text, runtime.TurnOptions{})
		fmt.Println()
		return true, false

	case "/verbose", "/process":
		verboseProcess = !verboseProcess
		if verboseProcess {
			runner.Settings.Verbosity = "high"
			fmt.Printf("%s✔%s verbose: on\n\n", th.Success, th.Reset)
		} else {
			runner.Settings.Verbosity = "normal"
			fmt.Printf("%s✔%s verbose: off\n\n", th.Muted, th.Reset)
		}
		_ = config.SaveGlobalSettings(runner.Settings)
		return true, false

	case "/config", "/settings":
		configureSettingsInteractive(cfg, runner)
		return true, false

	case "/permissions", "/perm":
		configurePermissionsInteractive(runner)
		return true, false

	case "/keybindings":
		kbs := config.LoadKeybindings()
		fmt.Printf("\n%sKeyboard Shortcuts (%s):%s\n", th.Bold, config.KeybindingsPath(), th.Reset)
		for _, kb := range kbs {
			fmt.Printf("  %s%-12s%s │ %-20s │ %s\n", th.Primary, kb.Key, th.Reset, kb.Action, kb.Description)
		}
		fmt.Println()
		return true, false

	case "/history":
		fmt.Printf("\n%sConversation History (%d messages):%s\n", th.Bold, len(runner.History), th.Reset)
		for i, m := range runner.History {
			preview := m.Content
			if len(preview) > 160 {
				preview = preview[:157] + "..."
			}
			fmt.Printf(" [%d] %s%s%s: %s\n", i+1, th.Primary, m.Role, th.Reset, preview)
		}
		fmt.Println()
		return true, false

	case "/usage":
		fmt.Printf("\n%sSession Usage:%s\n", th.Bold, th.Reset)
		fmt.Printf(" Turns:             %d\n Tool Calls:        %d\n Prompt Tokens:     %d\n Completion Tokens: %d\n Total Tokens:      %d\n\n",
			runner.Turns, runner.ToolCallsCount, runner.Usage.PromptTokens, runner.Usage.CompletionTokens, runner.Usage.TotalTokens)
		return true, false

	case "/compact":
		summary, err := runner.CompactHistory(context.Background())
		if err != nil {
			fmt.Printf("%sCompact failed: %v%s\n\n", th.Error, err, th.Reset)
		} else {
			fmt.Printf("%s✔ Conversation compacted.%s\n%s\n\n", th.Success, th.Reset, summary)
		}
		return true, false

	case "/fork", "/branch":
		forked, err := runner.ForkSession()
		if err != nil {
			fmt.Printf("%sFork failed: %v%s\n\n", th.Error, err, th.Reset)
		} else {
			fmt.Printf("%s✔ Forked conversation to %s (parent: %s)%s\n\n", th.Success, forked.ID, forked.ParentID, th.Reset)
		}
		return true, false

	case "/context":
		fmt.Printf("\n%sWorkspace Context (%s):%s\n", th.Bold, runner.WorkDir, th.Reset)
		fmt.Printf(" Rules loaded: %d │ Skills discovered: %d │ Hooks: %d\n",
			len(runner.Custom.Rules), len(runner.Custom.Skills), len(runner.Custom.Hooks))
		out, _ := tools.ExecuteTool("list_dir", map[string]interface{}{"path": "."})
		fmt.Println(out)
		fmt.Println()
		return true, false

	case "/skills":
		runner.RefreshCustom()
		if len(runner.Custom.Skills) == 0 {
			fmt.Printf("%sNo skills found. Add .agents/skills/<name>/SKILL.md or ~/.tertic/skills/<name>/SKILL.md.%s\n\n", th.Warning, th.Reset)
			return true, false
		}
		fmt.Printf("\n%sDiscovered Skills (invoke with /<skill-name>):%s\n", th.Bold, th.Reset)
		for _, s := range runner.Custom.Skills {
			fmt.Printf(" • %s/%-16s%s (%s) ─ %s\n", th.Primary, s.Name, th.Reset, s.Source, s.Description)
		}
		fmt.Println()
		return true, false

	case "/rules":
		runner.RefreshCustom()
		if len(runner.Custom.Rules) == 0 {
			fmt.Printf("%sNo rules loaded (AGENTS.md, GEMINI.md, TERTIC.md, .agents/rules/*.md).%s\n\n", th.Warning, th.Reset)
			return true, false
		}
		fmt.Printf("\n%sLoaded Hierarchical Rules:%s\n", th.Bold, th.Reset)
		for _, r := range runner.Custom.Rules {
			fmt.Printf(" • %-18s [%s / %s] %s\n", r.Name, r.Source, r.Trigger, r.Path)
		}
		fmt.Println()
		return true, false

	case "/hooks":
		runner.RefreshCustom()
		if len(runner.Custom.Hooks) == 0 {
			fmt.Printf("%sNo hooks configured in .agents/hooks.json or ~/.tertic/hooks.json.%s\n\n", th.Warning, th.Reset)
			return true, false
		}
		fmt.Printf("\n%sConfigured Lifecycle Hooks:%s\n", th.Bold, th.Reset)
		for _, h := range runner.Custom.Hooks {
			fmt.Printf(" • %-10s matcher=%-14s cmd=%s\n", h.Event, h.Matcher, h.Command)
		}
		fmt.Println()
		return true, false

	case "/mcp":
		if runner.MCP == nil {
			fmt.Println("MCP manager not initialized.")
			return true, false
		}
		servers := runner.MCP.ListConfigured()
		mcpTools := runner.MCP.ToolDefinitions()
		fmt.Printf("\n%sMCP Servers (%d configured, %d tools active):%s\n", th.Bold, len(servers), len(mcpTools), th.Reset)
		for name, sc := range servers {
			state := "ACTIVE"
			if sc.Disabled {
				state = "DISABLED"
			}
			fmt.Printf(" • %-16s [%s] %s %v\n", name, state, sc.Command, sc.Args)
		}
		for _, td := range mcpTools {
			fmt.Printf("   └─ %s%s%s: %s\n", th.Primary, td.Name, th.Reset, td.Description)
		}
		fmt.Println()
		return true, false

	case "/learn":
		ruleText := arg
		if ruleText == "" {
			fmt.Print("Enter rule/learning to append to AGENTS.md: ")
			line, _ := reader.ReadString('\n')
			ruleText = strings.TrimSpace(line)
		}
		if ruleText == "" {
			return true, false
		}
		agentsPath := filepath.Join(runner.WorkDir, "AGENTS.md")
		f, err := os.OpenFile(agentsPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			fmt.Printf("%sFailed to update AGENTS.md: %v%s\n\n", th.Error, err, th.Reset)
		} else {
			_, _ = f.WriteString("\n- " + ruleText + "\n")
			_ = f.Close()
			runner.RefreshCustom()
			fmt.Printf("%s✔ Learned & persisted to %s%s\n\n", th.Success, agentsPath, th.Reset)
		}
		return true, false

	case "/save":
		if err := runner.SaveCurrentSession(); err != nil {
			fmt.Printf("%sFailed to save session: %v%s\n\n", th.Error, err, th.Reset)
		} else {
			fmt.Printf("%s✔ Session saved (%s)%s\n\n", th.Success, runner.Session.ID, th.Reset)
		}
		return true, false

	case "/resume", "/switch", "/conversation", "/sessions", "/session":
		resumeSessionInteractive(cfg, runner, onConfigChanged)
		return true, false
	}

	// Dynamic skill invocation via /<skill-name>
	if strings.HasPrefix(cmd, "/") && runner.Custom != nil {
		if sk, ok := runner.Custom.GetSkill(cmd); ok {
			runner.ActiveSkills[sk.Name] = sk.Body
			fmt.Printf("%s✔ Activated skill: %s%s\n", th.Success, sk.Name, th.Reset)
			taskPrompt := arg
			if taskPrompt == "" {
				taskPrompt = "Follow the instructions in the activated skill: " + sk.Name
			}
			runInteractiveTurn(runner, taskPrompt, runtime.TurnOptions{})
			fmt.Println()
			return true, false
		}
	}

	return false, false
}

func configurePermissionsInteractive(runner *runtime.Runner) {
	th := theme.Current()
	opts := []string{
		"request-review    (Ask before file edits & bash - Default)",
		"accept-edits      (Auto-approve edits, ask before bash)",
		"proceed-in-sandbox (Auto-approve edits inside sandbox)",
		"auto              (Auto-approve all tool calls)",
		"strict            (Ask before every mutating or shell tool)",
	}
	idx := ui.SelectInteractiveWithTheme("Select Tool Permission Policy:", opts)
	perms := []config.ToolPermission{
		config.PermRequestReview,
		config.PermAcceptEdits,
		config.PermProceedInSandbox,
		config.PermAuto,
		config.PermStrict,
	}
	if idx >= 0 && idx < len(perms) {
		runner.Settings.ToolPermission = perms[idx]
		runner.SkipPermissions = (perms[idx] == config.PermAuto)
		_ = config.SaveGlobalSettings(runner.Settings)
		fmt.Printf("%s✔ Tool permission policy set to: %s%s\n\n", th.Success, perms[idx], th.Reset)
	}
}

func configureSettingsInteractive(cfg *AgentConfig, runner *runtime.Runner) {
	th := theme.Current()
	fmt.Printf("\n%sActive Settings (%s):%s\n", th.Bold, config.GlobalSettingsPath(), th.Reset)
	fmt.Printf(" Provider: %s │ Model: %s\n", cfg.Provider, cfg.Model)
	fmt.Printf(" Mode: %s │ Permission: %s │ Effort: %s │ Sandbox: %v\n\n",
		runner.Settings.ExecutionMode, runner.Settings.ToolPermission, runner.Settings.Effort, runner.Settings.Sandbox)

	opts := []string{
		"1) Change Execution Mode (auto / accept-edits / plan / goal)",
		"2) Change Tool Permissions",
		"3) Toggle Sandbox Workspace Restriction",
		"4) Change Reasoning Effort (low / medium / high / xhigh / max)",
		"5) Done",
	}
	choice := ui.SelectInteractiveWithTheme("Configure Settings:", opts)
	switch choice {
	case 0:
		modes := []config.ExecutionMode{config.ModeAuto, config.ModeAcceptEdits, config.ModePlan, config.ModeGoal}
		mIdx := ui.SelectInteractiveWithTheme("Execution Mode:", []string{"auto", "accept-edits", "plan", "goal"})
		if mIdx >= 0 && mIdx < len(modes) {
			runner.Settings.ExecutionMode = modes[mIdx]
		}
	case 1:
		configurePermissionsInteractive(runner)
		return
	case 2:
		runner.Settings.Sandbox = !runner.Settings.Sandbox
		runner.Validator.ConfigureSandbox(runner.Settings.Sandbox, runner.WorkDir, runner.Settings.AdditionalDirs)
	case 3:
		efforts := []string{"low", "medium", "high", "xhigh", "max"}
		eIdx := ui.SelectInteractiveWithTheme("Reasoning Effort:", efforts)
		if eIdx >= 0 && eIdx < len(efforts) {
			runner.Settings.Effort = efforts[eIdx]
		}
	default:
		return
	}
	_ = config.SaveGlobalSettings(runner.Settings)
	fmt.Printf("%s✔ Settings saved to %s%s\n\n", th.Success, config.GlobalSettingsPath(), th.Reset)
}

func resumeSessionInteractive(cfg *AgentConfig, runner *runtime.Runner, onConfigChanged func()) {
	th := theme.Current()
	sessions, err := session.ListSessions()
	if err != nil || len(sessions) == 0 {
		fmt.Printf("%sNo saved sessions found in %s%s\n\n", th.Warning, session.GetSessionsDir(), th.Reset)
		return
	}

	// Prioritize current workspace sessions when pickerGrouping == "grouped"
	if runner.Settings.PickerGrouping == "grouped" {
		var ws, other []session.SavedSession
		for _, s := range sessions {
			if s.WorkDir == runner.WorkDir {
				ws = append(ws, s)
			} else {
				other = append(other, s)
			}
		}
		sessions = append(ws, other...)
	}

	var sessOpts []string
	for _, s := range sessions {
		wsTag := filepath.Base(s.WorkDir)
		if s.WorkDir == runner.WorkDir {
			wsTag = "*" + wsTag
		}
		sessOpts = append(sessOpts, fmt.Sprintf("%-18s │ %-12s │ %-12s │ %s", s.ID, s.UpdatedAt.Format("15:04 Jan 02"), wsTag, s.Title))
	}
	sessOpts = append(sessOpts, "Cancel")
	idx := ui.SelectInteractiveWithTheme("Select a Session to Resume:", sessOpts)
	if idx >= 0 && idx < len(sessions) {
		selected := sessions[idx]
		runner.LoadSession(&selected)
		if selected.Provider != "" {
			cfg.Provider = selected.Provider
		}
		if selected.Model != "" {
			cfg.Model = selected.Model
		}
		onConfigChanged()
		fmt.Printf("%s✔ Resumed session: %s (%d messages loaded)%s\n\n", th.Success, selected.ID, len(runner.History), th.Reset)
	}
}

func switchModelInteractive(cfg *AgentConfig) {
	th := theme.Current()
	fmt.Println()
	categoryOpts := []string{
		"Cloud Models (Groq / NVIDIA / OpenRouter / Gemini)",
		"Local Models (Ollama - Offline)",
		"Set API Key / Custom Endpoint",
	}

	catChoice := ui.SelectInteractiveWithTheme("Provider:", categoryOpts)

	prev := *cfg

	switch catChoice {
	case 0:
		cloudOpts := []string{
			"Groq: openai/gpt-oss-120b [needs key]",
			"NVIDIA: openai/gpt-oss-120b [needs key]",
			"OpenRouter: Nemotron 3.5 Lightning (free)",
			"OpenRouter: Gemma 4 31B (free)",
			"OpenRouter: Gemma 4 26B (free)",
			"Gemini: 3.1 Flash-Lite [needs key]",
			"Gemini: 3.8 Flash [needs key]",
			"Gemini: 4 Hydrogen [needs key]",
		}
		cIdx := ui.SelectInteractiveWithTheme("Model:", cloudOpts)
		switch cIdx {
		case 0:
			cfg.Provider = "groq"
			cfg.Model = "openai/gpt-oss-120b"
			cfg.APIKey = envKeyForProvider("groq")
			if cfg.APIKey == "" {
				fmt.Print("Groq API Key (free at console.groq.com): ")
				k, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				cfg.APIKey = strings.TrimSpace(k)
			}
		case 1:
			cfg.Provider = "nvidia"
			cfg.Model = openai.DefaultNIMModel
			cfg.Host = openai.NvidiaNIMBaseURL
			cfg.APIKey = envKeyForProvider("nvidia")
			if cfg.APIKey == "" {
				fmt.Print("NVIDIA API Key (free at build.nvidia.com): ")
				k, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				cfg.APIKey = strings.TrimSpace(k)
			}
		case 2:
			cfg.Provider = "openrouter"
			cfg.Model = "nvidia/nemotron-3.5-lightning:free"
			cfg.APIKey = envKeyForProvider("openrouter")
		case 3:
			cfg.Provider = "openrouter"
			cfg.Model = "google/gemma-4-31b-it:free"
			cfg.APIKey = envKeyForProvider("openrouter")
		case 4:
			cfg.Provider = "openrouter"
			cfg.Model = "google/gemma-4-26b-a4b-it:free"
			cfg.APIKey = envKeyForProvider("openrouter")
		case 5:
			cfg.Provider = "gemini"
			cfg.Model = "gemini-3.1-flash-lite"
			cfg.APIKey = envKeyForProvider("gemini")
		case 6:
			cfg.Provider = "gemini"
			cfg.Model = "gemini-3.8-flash"
			cfg.APIKey = envKeyForProvider("gemini")
		case 7:
			cfg.Provider = "gemini"
			cfg.Model = "gemini-4-hydrogen"
			cfg.APIKey = envKeyForProvider("gemini")
		}
		if cfg.Provider == "gemini" && cfg.APIKey == "" {
			fmt.Print("Gemini API Key (free at aistudio.google.com): ")
			k, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			cfg.APIKey = strings.TrimSpace(k)
		}
		if cfg.Provider != "ollama" && cfg.Provider != "openrouter" && strings.TrimSpace(cfg.APIKey) == "" {
			*cfg = prev
			fmt.Printf("%sCancelled:%s API key is required for %s.\n\n", th.Warning, th.Reset, cloudOpts[cIdx])
			return
		}

	case 1:
		cfg.Provider = "ollama"
		if cfg.Host == "" {
			cfg.Host = ollama.DefaultHost
		}
		models, err := ollama.GetDownloadedModels(cfg.Host)
		if err != nil || len(models) == 0 {
			fmt.Printf("%s[Info] No downloaded models found. Choose one to pull:%s\n", theme.Current().Warning, theme.Current().Reset)
			var opts []string
			for _, m := range ollama.AvailableLocalModels {
				opts = append(opts, fmt.Sprintf("%-22s [%-6s]", m.ID, m.Size))
			}
			idx := ui.SelectInteractiveWithTheme("Download Model:", opts)
			chosen := ollama.AvailableLocalModels[idx].ID
			indicator := ui.NewIndicator("Pulling " + chosen)
			indicator.Start()
			_ = exec.Command("ollama", "pull", chosen).Run()
			indicator.StopSuccess(chosen)
			cfg.Model = chosen
		} else {
			opts := append(models, "+ Download model...")
			idx := ui.SelectInteractiveWithTheme("Local Model:", opts)
			if idx == len(models) {
				var newOpts []string
				for _, m := range ollama.AvailableLocalModels {
					newOpts = append(newOpts, fmt.Sprintf("%-22s [%-6s]", m.ID, m.Size))
				}
				newIdx := ui.SelectInteractiveWithTheme("Download Model:", newOpts)
				chosen := ollama.AvailableLocalModels[newIdx].ID
				indicator := ui.NewIndicator("Pulling " + chosen)
				indicator.Start()
				_ = exec.Command("ollama", "pull", chosen).Run()
				indicator.StopSuccess(chosen)
				cfg.Model = chosen
			} else {
				parts := strings.Fields(models[idx])
				if len(parts) > 0 {
					cfg.Model = parts[0]
				}
			}
		}

	default:
		keyOpts := []string{
			"Groq Free Tier (openai/gpt-oss-120b)",
			"NVIDIA NIM Free (openai/gpt-oss-120b)",
			"OpenAI-Compatible (Custom URL + Key)",
			"Google Gemini",
			"OpenRouter",
			"Mistral",
		}
		kIdx := ui.SelectInteractiveWithTheme("API Key Provider:", keyOpts)
		reader := bufio.NewReader(os.Stdin)
		switch kIdx {
		case 0:
			fmt.Print("Groq API Key (console.groq.com): ")
			k, _ := reader.ReadString('\n')
			cfg.APIKey = strings.TrimSpace(k)
			cfg.Provider = "groq"
			cfg.Model = "openai/gpt-oss-120b"
		case 1:
			fmt.Print("NVIDIA NIM API Key (build.nvidia.com): ")
			k, _ := reader.ReadString('\n')
			cfg.APIKey = strings.TrimSpace(k)
			cfg.Provider = "nvidia"
			cfg.Model = openai.DefaultNIMModel
			cfg.Host = openai.NvidiaNIMBaseURL
		case 2:
			fmt.Print("Base URL (blank for api.openai.com/v1): ")
			base, _ := reader.ReadString('\n')
			cfg.Host = strings.TrimSpace(base)
			fmt.Print("API Key: ")
			k, _ := reader.ReadString('\n')
			cfg.APIKey = strings.TrimSpace(k)
			fmt.Print("Model ID (default gpt-4o-mini): ")
			m, _ := reader.ReadString('\n')
			m = strings.TrimSpace(m)
			if m == "" {
				m = openai.DefaultOpenAIModel
			}
			cfg.Provider = "openai"
			cfg.Model = m
		case 3:
			fmt.Print("Gemini API Key: ")
			k, _ := reader.ReadString('\n')
			cfg.APIKey = strings.TrimSpace(k)
			cfg.Provider = "gemini"
			cfg.Model = gemini.DefaultModel
		case 4:
			fmt.Print("OpenRouter API Key: ")
			k, _ := reader.ReadString('\n')
			cfg.APIKey = strings.TrimSpace(k)
			cfg.Provider = "openrouter"
			cfg.Model = openrouter.DefaultModel
		default:
			fmt.Print("Mistral API Key: ")
			k, _ := reader.ReadString('\n')
			cfg.APIKey = strings.TrimSpace(k)
			cfg.Provider = "mistral"
			cfg.Model = "mistral-small-latest"
		}
		if cfg.APIKey == "" && cfg.Host == "" {
			*cfg = prev
			fmt.Printf("%sCancelled:%s API key cannot be empty.\n\n", th.Warning, th.Reset)
			return
		}
	}

	saveConfigEnv(cfg)
	fmt.Printf("%s✔%s %s/%s\n\n", th.Success, th.Reset, cfg.Provider, cfg.Model)
}
