package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Ashed2127/tertic/internal/agent"
	"github.com/Ashed2127/tertic/internal/config"
	"github.com/Ashed2127/tertic/internal/custom"
	"github.com/Ashed2127/tertic/internal/mcp"
	"github.com/Ashed2127/tertic/internal/model"
	"github.com/Ashed2127/tertic/internal/orchestrator"
	"github.com/Ashed2127/tertic/internal/session"
	"github.com/Ashed2127/tertic/internal/tools"
)

// PermissionDecision represents the user's response to a tool permission prompt.
type PermissionDecision int

const (
	PermAllowOnce PermissionDecision = iota
	PermAllowSession
	PermDeny
)

// StepItem tracks a checklist step emitted by update_steps.
type StepItem struct {
	Title  string `json:"title"`
	Status string `json:"status"` // pending, in_progress, done, skipped, failed
}

// StreamEvent is emitted for --output-format stream-json.
type StreamEvent struct {
	Type      string      `json:"type"`
	Timestamp string      `json:"timestamp"`
	Content   string      `json:"content,omitempty"`
	Tool      string      `json:"tool,omitempty"`
	Args      interface{} `json:"args,omitempty"`
	Result    string      `json:"result,omitempty"`
	Error     string      `json:"error,omitempty"`
	Usage     interface{} `json:"usage,omitempty"`
}

// TurnOptions customizes a single RunTurn invocation.
type TurnOptions struct {
	ModeOverride       config.ExecutionMode
	ExtraSystemPrompt  string
	JSONSchema         string
	DisableTools       bool
	MaxStepsOverride   int
	SkipAutoSave       bool
}

// Runner is the unified agy-style execution engine for Tertic.
type Runner struct {
	mu sync.Mutex

	WorkDir           string
	Settings          config.Settings
	SkipPermissions   bool
	ActiveAgent       string
	Provider          model.Provider
	ModelRegistry     *model.Registry
	AgentRegistry     *agent.Registry
	Orchestrator      *orchestrator.Engine
	Validator         *tools.ToolValidator
	Custom            *custom.Registry
	MCP               *mcp.Manager
	Session           *session.SavedSession
	History           []model.Message
	ActiveSkills      map[string]string
	Steps             []StepItem
	SessionAllowTools map[string]bool
	Turns             int
	ToolCallsCount    int
	Usage             model.TokenUsage

	// Callbacks
	OnProgress          func(role, status string)
	OnStopProgress      func(finalMsg string)
	OnTokenDelta        func(delta string)
	OnStreamText        func(text string)
	OnToolOutput        func(toolName, output string, err error)
	OnStepsUpdated      func(steps []StepItem)
	OnAskUser           func(question string, options []string) (string, error)
	OnConfirmPermission func(toolName string, args map[string]interface{}) (PermissionDecision, error)
	OnEvent             func(ev StreamEvent)
}

// NewRunner constructs a Runner wired with settings, custom rules/skills/hooks, and validator.
func NewRunner(
	workDir string,
	settings config.Settings,
	provider model.Provider,
	modelReg *model.Registry,
	agentReg *agent.Registry,
	orch *orchestrator.Engine,
) *Runner {
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	v := tools.NewToolValidator()
	v.ConfigureSandbox(settings.Sandbox, workDir, settings.AdditionalDirs)

	sess := &session.SavedSession{
		ID:        session.NewSessionID(),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		Provider:  settings.Provider,
		Model:     settings.Model,
		Mode:      string(settings.ExecutionMode),
		WorkDir:   workDir,
	}

	return &Runner{
		WorkDir:           workDir,
		Settings:          settings,
		Provider:          provider,
		ModelRegistry:     modelReg,
		AgentRegistry:     agentReg,
		Orchestrator:      orch,
		Validator:         v,
		Custom:            custom.Discover(workDir),
		Session:           sess,
		ActiveSkills:      make(map[string]string),
		SessionAllowTools: make(map[string]bool),
	}
}

func (r *Runner) emitEvent(ev StreamEvent) {
	if r.OnEvent != nil {
		if ev.Timestamp == "" {
			ev.Timestamp = time.Now().UTC().Format(time.RFC3339)
		}
		r.OnEvent(ev)
	}
}

func (r *Runner) notifyProgress(role, msg string) {
	if r.OnProgress != nil {
		r.OnProgress(role, msg)
	}
}

func (r *Runner) stopProgress(msg string) {
	if r.OnStopProgress != nil {
		r.OnStopProgress(msg)
	}
}

// LoadSession restores a saved session into the runner.
func (r *Runner) LoadSession(s *session.SavedSession) {
	if s == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Session = s
	r.History = session.OpenRouterToModelHistory(s.History)
	r.Usage = s.Usage
	if s.Mode != "" && config.IsValidMode(s.Mode) {
		r.Settings.ExecutionMode = config.ExecutionMode(s.Mode)
	}
	if s.Agent != "" {
		r.ActiveAgent = s.Agent
	}
}

// SaveCurrentSession persists the current conversation to disk.
func (r *Runner) SaveCurrentSession() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Session == nil {
		r.Session = &session.SavedSession{ID: session.NewSessionID(), CreatedAt: time.Now()}
	}
	r.Session.Provider = r.Settings.Provider
	r.Session.Model = r.Settings.Model
	r.Session.Mode = string(r.Settings.ExecutionMode)
	r.Session.Agent = r.ActiveAgent
	r.Session.WorkDir = r.WorkDir
	r.Session.Usage = r.Usage
	r.Session.History = session.ModelToOpenRouterHistory(r.History)
	return session.SaveSession(r.Session)
}

// ForkSession clones the active conversation into a new session ID and saves it.
func (r *Runner) ForkSession() (*session.SavedSession, error) {
	if err := r.SaveCurrentSession(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	forked := session.ForkSession(r.Session, "")
	r.Session = forked
	r.mu.Unlock()
	if err := session.SaveSession(forked); err != nil {
		return nil, err
	}
	return forked, nil
}

// ResetSession clears conversation history and starts a fresh session ID.
func (r *Runner) ResetSession() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.History = nil
	r.ActiveSkills = make(map[string]string)
	r.Steps = nil
	r.Turns = 0
	r.ToolCallsCount = 0
	r.Usage = model.TokenUsage{}
	r.Session = &session.SavedSession{
		ID:        session.NewSessionID(),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		Provider:  r.Settings.Provider,
		Model:     r.Settings.Model,
		Mode:      string(r.Settings.ExecutionMode),
		WorkDir:   r.WorkDir,
	}
}

// RefreshCustom reloads hierarchical rules, skills, hooks, and plugins.
func (r *Runner) RefreshCustom() {
	r.Custom = custom.Discover(r.WorkDir)
}

// RunTurn executes one user turn in agy-style ReAct loop with modes, tools, permissions, hooks, and MCP.
func (r *Runner) RunTurn(ctx context.Context, userPrompt string, opts TurnOptions) (string, error) {
	if strings.TrimSpace(userPrompt) == "" {
		return "", nil
	}

	mode := r.Settings.ExecutionMode
	if opts.ModeOverride != "" {
		mode = opts.ModeOverride
	}

	// Run pre_prompt hooks
	if r.Custom != nil {
		_ = r.Custom.RunHooks(ctx, "pre_prompt", "", custom.HookPayload{Prompt: userPrompt})
	}

	// Expand @file mentions
	expandedPrompt := r.expandAtMentions(userPrompt)

	r.emitEvent(StreamEvent{Type: "turn_start", Content: userPrompt})

	// Determine provider (agent override if configured)
	prov := r.Provider
	if r.ActiveAgent != "" && r.ModelRegistry != nil {
		if ap, err := r.ModelRegistry.Get(r.ActiveAgent); err == nil && ap != nil {
			prov = ap
		}
	}
	if prov == nil {
		return "", fmt.Errorf("no model provider configured")
	}

	// Build system prompt & tool list (compact fast-path for local Ollama models)
	isLocal := prov.Name() == "ollama"
	var sysPrompt string
	var toolDefs []tools.ToolDefinition
	if isLocal {
		sysPrompt = r.buildCompactLocalPrompt(mode, opts)
		if !opts.DisableTools && needsLocalTools(userPrompt, r.History) {
			toolDefs = r.compactLocalTools(mode)
		}
	} else {
		sysPrompt = r.buildSystemPrompt(mode, opts)
		toolDefs = r.allowedToolsForMode(mode, opts.DisableTools)
	}

	// Prepare turn messages without mutating r.History until turn completes cleanly
	workingMsgs := make([]model.Message, 0, len(r.History)+8)
	workingMsgs = append(workingMsgs, model.Message{Role: "system", Content: sysPrompt})
	histStart := 0
	if isLocal && len(r.History) > 6 {
		// Keep local CPU prefill fast by bounding recent context window
		histStart = len(r.History) - 6
	}
	for _, m := range r.History[histStart:] {
		if m.Role == "system" {
			continue
		}
		workingMsgs = append(workingMsgs, m)
	}
	userMsg := model.Message{Role: "user", Content: expandedPrompt}
	workingMsgs = append(workingMsgs, userMsg)

	maxSteps := r.Settings.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 30
	}
	if mode == config.ModeGoal && maxSteps < 50 {
		maxSteps = 50
	}
	if opts.MaxStepsOverride > 0 {
		maxSteps = opts.MaxStepsOverride
	}

	modelOpts := model.ModelOptions{
		Temperature: 0.2,
		Effort:      r.Settings.Effort,
	}

	var finalContent string
	schemaRetried := false

	for step := 1; step <= maxSteps; step++ {
		r.notifyProgress("Thinking", "Thinking...")

		var resp *model.Response
		var err error
		streamedText := false

		if sp, ok := prov.(model.StreamingProvider); ok && r.OnTokenDelta != nil && opts.JSONSchema == "" {
			var leadBuf strings.Builder
			decided := len(toolDefs) == 0
			suppressStream := false
			resp, err = sp.GenerateStream(ctx, workingMsgs, toolDefs, modelOpts, func(tok string) {
				if tok == "" || suppressStream {
					return
				}
				if !decided {
					leadBuf.WriteString(tok)
					trimmed := strings.TrimSpace(leadBuf.String())
					if trimmed == "" {
						return
					}
					decided = true
					if strings.HasPrefix(trimmed, "{") {
						suppressStream = true
						return
					}
					r.stopProgress("")
					r.OnTokenDelta(leadBuf.String())
					streamedText = true
					return
				}
				if !streamedText {
					r.stopProgress("")
					streamedText = true
				}
				r.OnTokenDelta(tok)
			})
		} else {
			resp, err = prov.Generate(ctx, workingMsgs, toolDefs, modelOpts)
		}
		if err != nil {
			r.stopProgress("")
			r.emitEvent(StreamEvent{Type: "error", Error: err.Error()})
			return "", err
		}

		r.Usage.PromptTokens += resp.Usage.PromptTokens
		r.Usage.CompletionTokens += resp.Usage.CompletionTokens
		r.Usage.TotalTokens += resp.Usage.TotalTokens

		// Support raw JSON tool-call fallback for non-native models
		toolCalls := resp.ToolCalls
		if len(toolCalls) == 0 && !opts.DisableTools {
			if name, args, ok := ParseJSONToolCall(resp.Content); ok {
				toolCalls = []model.ToolCallRequest{{
					ID:        fmt.Sprintf("call_%d", step),
					Name:      name,
					Arguments: args,
				}}
			}
		}

		assistantMsg := model.Message{
			Role:      "assistant",
			Content:   resp.Content,
			ToolCalls: toolCalls,
		}
		workingMsgs = append(workingMsgs, assistantMsg)

		if len(toolCalls) == 0 {
			finalContent = resp.Content

			// Enforce --json-schema if requested
			if opts.JSONSchema != "" && !schemaRetried && !isValidJSONString(finalContent) {
				schemaRetried = true
				workingMsgs = append(workingMsgs, model.Message{
					Role:    "user",
					Content: "Your previous response was not valid JSON matching the required schema. Return ONLY raw valid JSON.",
				})
				continue
			}

			r.stopProgress("")
			if finalContent != "" {
				r.emitEvent(StreamEvent{Type: "assistant_message", Content: finalContent, Usage: r.Usage})
				if streamedText {
					if r.OnTokenDelta != nil && !strings.HasSuffix(finalContent, "\n") {
						r.OnTokenDelta("\n")
					}
				} else if r.OnStreamText != nil {
					r.OnStreamText(finalContent)
				}
			}
			break
		}

		// Execute requested tool calls
		for _, tc := range toolCalls {
			r.ToolCallsCount++
			r.emitEvent(StreamEvent{Type: "tool_call", Tool: tc.Name, Args: tc.Arguments})

			toolOut, toolErr := r.executeRuntimeTool(ctx, mode, tc.Name, tc.Arguments)
			if toolErr != nil {
				toolOut = fmt.Sprintf("Error: %v", toolErr)
			}

			r.emitEvent(StreamEvent{Type: "tool_result", Tool: tc.Name, Result: toolOut, Error: errString(toolErr)})

			if r.OnToolOutput != nil {
				r.stopProgress("")
				r.OnToolOutput(tc.Name, toolOut, toolErr)
			}

			callID := tc.ID
			if callID == "" {
				callID = tc.Name
			}
			workingMsgs = append(workingMsgs, model.Message{
				Role:       "tool",
				ToolCallID: callID,
				Content:    toolOut,
			})
		}
	}

	r.stopProgress("")

	// Persist clean user + final assistant turn into session history
	r.Turns++
	r.History = append(r.History, model.Message{Role: "user", Content: userPrompt})
	if finalContent != "" {
		r.History = append(r.History, model.Message{Role: "assistant", Content: finalContent})
	}

	if r.Custom != nil {
		_ = r.Custom.RunHooks(ctx, "post_turn", "", custom.HookPayload{Prompt: userPrompt, Output: finalContent})
	}

	if !opts.SkipAutoSave && (r.Settings.AutoSaveSessions == nil || *r.Settings.AutoSaveSessions) {
		_ = r.SaveCurrentSession()
	}

	r.emitEvent(StreamEvent{Type: "turn_end", Content: finalContent, Usage: r.Usage})
	return finalContent, nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func isValidJSONString(s string) bool {
	trimmed := strings.TrimSpace(s)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)
	var js interface{}
	return json.Unmarshal([]byte(trimmed), &js) == nil
}

func (r *Runner) buildCompactLocalPrompt(mode config.ExecutionMode, opts TurnOptions) string {
	var sb strings.Builder
	sb.WriteString("You are Tertic, an autonomous coding agent in ")
	sb.WriteString(r.WorkDir)
	sb.WriteString(". Never print code blocks in chat. For coding tasks, call write_file/edit_file to save files and execute_bash to run/verify, then reply in 1-2 sentences.")
	if mode == config.ModePlan {
		sb.WriteString(" Mode: PLAN (read-only).")
	}
	if opts.ExtraSystemPrompt != "" {
		sb.WriteString(" " + opts.ExtraSystemPrompt)
	}
	if opts.JSONSchema != "" {
		sb.WriteString(" Output ONLY valid JSON matching: " + opts.JSONSchema)
	}
	return sb.String()
}

func (r *Runner) compactLocalTools(mode config.ExecutionMode) []tools.ToolDefinition {
	all := tools.GetToolDefinitions()
	var out []tools.ToolDefinition
	for _, d := range all {
		switch d.Name {
		case "read_file", "list_dir":
			out = append(out, d)
		case "write_file", "edit_file", "execute_bash":
			if mode != config.ModePlan {
				out = append(out, d)
			}
		}
	}
	return out
}

func needsLocalTools(prompt string, hist []model.Message) bool {
	if len(hist) > 0 {
		for _, m := range hist {
			if len(m.ToolCalls) > 0 || m.Role == "tool" {
				return true
			}
		}
	}
	p := strings.ToLower(prompt)
	if strings.Contains(p, "@") || strings.Contains(p, "/") || strings.Contains(p, ".") {
		return true
	}
	kws := []string{
		"file", "dir", "folder", "read", "write", "edit", "create", "build", "make",
		"run", "exec", "test", "fix", "debug", "compile", "install", "git", "bash",
		"cmd", "command", "code", "script", "app", "server", "list", "ls", "grep", "search",
	}
	for _, kw := range kws {
		if strings.Contains(p, kw) {
			return true
		}
	}
	return false
}

func (r *Runner) buildSystemPrompt(mode config.ExecutionMode, opts TurnOptions) string {
	var sb strings.Builder

	sb.WriteString(`You are Tertic, an autonomous AI software engineering agent running in the terminal (Termux/Linux) with an interactive tool-calling workflow.
Deliver working, verified results with minimum wasted steps.

CORE PRINCIPLES:
1. Action over narration: Call tools immediately instead of dumping large code blocks or hypothetical steps in chat.
2. Smallest viable change: Prefer read_file (with line ranges), grep_search, find_files, and edit_file over rewriting large files.
3. No placeholders: Never leave "// TODO", "// implement later", or stubbed functions. Write complete, working code.
4. Verification over claims: Run tests, builds, or checks with execute_bash after making edits and verify passing output before concluding.
5. Open files on Android when asked: Use execute_bash with "termux-open <file>" or "xdg-open <file>".
6. Conciseness: Keep explanations clear and concise.`)

	sb.WriteString(fmt.Sprintf("\n\nWorkspace: %s", r.WorkDir))
	if r.Settings.Sandbox {
		sb.WriteString(" (Sandbox enforced: stay within workspace and allowed directories)")
	}
	if r.Settings.Effort != "" {
		sb.WriteString(fmt.Sprintf("\nReasoning Effort: %s", r.Settings.Effort))
	}

	switch mode {
	case config.ModePlan:
		sb.WriteString("\n\nACTIVE MODE: PLAN (READ-ONLY)\nDo NOT modify files or execute mutating shell commands. Inspect the codebase using read_file, grep_search, find_files, list_dir, and produce a clear step-by-step plan (using update_steps if helpful) for user approval.")
	case config.ModeAcceptEdits:
		sb.WriteString("\n\nACTIVE MODE: ACCEPT-EDITS\nFile edits are pre-approved; shell commands still require review unless permitted.")
	case config.ModeGoal:
		sb.WriteString("\n\nACTIVE MODE: GOAL (AUTONOMOUS PERSISTENCE)\nWork persistently through all steps, fix errors automatically, and verify tests/builds pass before concluding.")
	}

	if r.ActiveAgent != "" && r.AgentRegistry != nil {
		if ag, ok := r.AgentRegistry.Get(r.ActiveAgent); ok {
			sb.WriteString(fmt.Sprintf("\n\nACTIVE AGENT PERSONA (%s):\n%s", ag.Role(), ag.Instructions()))
		}
	}

	if r.Custom != nil {
		if ctxStr := r.Custom.BuildSystemContext(); ctxStr != "" {
			sb.WriteString("\n" + ctxStr)
		}
	}

	if len(r.ActiveSkills) > 0 {
		sb.WriteString("\n\n<activated_skills>")
		for name, body := range r.ActiveSkills {
			sb.WriteString(fmt.Sprintf("\n<skill name=%q>\n%s\n</skill>\n", name, body))
		}
		sb.WriteString("</activated_skills>")
	}

	if opts.ExtraSystemPrompt != "" {
		sb.WriteString("\n\n" + opts.ExtraSystemPrompt)
	}

	if opts.JSONSchema != "" {
		sb.WriteString("\n\nOUTPUT REQUIREMENT: Respond with ONLY valid JSON matching this schema:\n" + opts.JSONSchema)
	}

	return sb.String()
}

func (r *Runner) allowedToolsForMode(mode config.ExecutionMode, disabled bool) []tools.ToolDefinition {
	if disabled {
		return nil
	}

	base := tools.GetToolDefinitions()
	var defs []tools.ToolDefinition
	for _, d := range base {
		if mode == config.ModePlan && !tools.IsReadOnlyTool(d.Name) {
			continue
		}
		defs = append(defs, d)
	}

	// Meta-tools matching agy
	defs = append(defs,
		tools.ToolDefinition{
			Name:        "update_steps",
			Description: "Show or update a live checklist of steps for multi-step work.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"steps": map[string]interface{}{
						"type": "array",
						"items": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"title":  map[string]interface{}{"type": "string"},
								"status": map[string]interface{}{"type": "string", "enum": []string{"pending", "in_progress", "done", "skipped", "failed"}},
							},
							"required": []string{"title", "status"},
						},
					},
				},
				"required": []string{"steps"},
			},
		},
		tools.ToolDefinition{
			Name:        "ask_user",
			Description: "Ask the user a clarifying question (optionally with multiple-choice options) and wait for their answer.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"question": map[string]interface{}{"type": "string", "description": "Question to ask the user."},
					"options": map[string]interface{}{
						"type":        "array",
						"items":       map[string]interface{}{"type": "string"},
						"description": "Optional answer choices.",
					},
				},
				"required": []string{"question"},
			},
		},
	)

	if mode != config.ModePlan {
		defs = append(defs, tools.ToolDefinition{
			Name:        "invoke_subagent",
			Description: "Delegate a focused subtask to a specialized agent (researcher, planner, developer, reviewer, coordinator).",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"agent": map[string]interface{}{
						"type": "string",
						"enum": []string{"researcher", "planner", "developer", "reviewer", "coordinator"},
					},
					"task": map[string]interface{}{"type": "string", "description": "Clear, actionable task description."},
				},
				"required": []string{"agent", "task"},
			},
		})
	}

	if r.Custom != nil && len(r.Custom.Skills) > 0 {
		defs = append(defs, tools.ToolDefinition{
			Name:        "activate_skill",
			Description: "Load full instructions for a discovered skill by exact name.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"name": map[string]interface{}{"type": "string", "description": "Exact skill name from <available_skills>."},
				},
				"required": []string{"name"},
			},
		})
	}

	if r.MCP != nil && mode != config.ModePlan {
		defs = append(defs, r.MCP.ToolDefinitions()...)
	}

	return defs
}

func (r *Runner) executeRuntimeTool(ctx context.Context, mode config.ExecutionMode, name string, args map[string]interface{}) (string, error) {
	if args == nil {
		args = make(map[string]interface{})
	}

	// Plan mode enforcement
	if mode == config.ModePlan && !tools.IsReadOnlyTool(name) {
		return "", fmt.Errorf("tool %s is blocked in plan mode (read-only)", name)
	}

	// Validate arguments & sandbox
	if err := r.Validator.Validate(name, args); err != nil {
		return "", err
	}

	// Permission check
	if err := r.checkAndConfirmPermission(name, args); err != nil {
		return "", err
	}

	// pre_tool hooks
	if r.Custom != nil {
		if err := r.Custom.RunHooks(ctx, "pre_tool", name, custom.HookPayload{Args: args}); err != nil {
			return "", err
		}
	}

	r.notifyProgress("Action", FormatToolAction(name, args))

	var out string
	var execErr error

	switch name {
	case "update_steps":
		out, execErr = r.handleUpdateSteps(args)
	case "ask_user":
		out, execErr = r.handleAskUser(args)
	case "activate_skill":
		out, execErr = r.handleActivateSkill(args)
	case "invoke_subagent":
		out, execErr = r.handleInvokeSubagent(ctx, args)
	default:
		if r.MCP != nil && r.MCP.HasTool(name) {
			out, execErr = r.MCP.CallTool(ctx, name, args)
		} else {
			out, execErr = tools.ExecuteTool(name, args)
		}
	}

	// post_tool hooks
	if r.Custom != nil {
		_ = r.Custom.RunHooks(ctx, "post_tool", name, custom.HookPayload{Args: args, Output: out})
	}

	return out, execErr
}

func (r *Runner) checkAndConfirmPermission(name string, args map[string]interface{}) error {
	if tools.IsReadOnlyTool(name) || r.SkipPermissions || r.Settings.ToolPermission == config.PermAuto {
		return nil
	}
	if r.SessionAllowTools[name] {
		return nil
	}
	if (r.Settings.ExecutionMode == config.ModeAcceptEdits || r.Settings.ToolPermission == config.PermAcceptEdits) && tools.IsEditTool(name) {
		return nil
	}
	if r.Settings.ToolPermission == config.PermProceedInSandbox && r.Settings.Sandbox && tools.IsEditTool(name) {
		return nil
	}
	if r.OnConfirmPermission == nil {
		return nil
	}

	r.stopProgress("")
	decision, err := r.OnConfirmPermission(name, args)
	if err != nil {
		return err
	}
	switch decision {
	case PermAllowSession:
		r.SessionAllowTools[name] = true
		return nil
	case PermAllowOnce:
		return nil
	default:
		return fmt.Errorf("tool %s denied by user", name)
	}
}

func (r *Runner) handleUpdateSteps(args map[string]interface{}) (string, error) {
	raw, _ := json.Marshal(args["steps"])
	var steps []StepItem
	if err := json.Unmarshal(raw, &steps); err != nil {
		return "", fmt.Errorf("invalid steps payload: %w", err)
	}
	r.Steps = steps
	if r.OnStepsUpdated != nil {
		r.stopProgress("")
		r.OnStepsUpdated(steps)
	}
	return fmt.Sprintf("Updated checklist (%d steps).", len(steps)), nil
}

func (r *Runner) handleAskUser(args map[string]interface{}) (string, error) {
	q, _ := args["question"].(string)
	if strings.TrimSpace(q) == "" {
		return "", fmt.Errorf("question is required")
	}
	var opts []string
	if rawOpts, ok := args["options"].([]interface{}); ok {
		for _, item := range rawOpts {
			if s, ok := item.(string); ok && s != "" {
				opts = append(opts, s)
			}
		}
	}
	if r.OnAskUser == nil {
		return "", fmt.Errorf("interactive user prompting is unavailable in this mode")
	}
	r.stopProgress("")
	ans, err := r.OnAskUser(q, opts)
	if err != nil {
		return "", err
	}
	return "User answer: " + ans, nil
}

func (r *Runner) handleActivateSkill(args map[string]interface{}) (string, error) {
	name, _ := args["name"].(string)
	if r.Custom == nil {
		return "", fmt.Errorf("no skills registry available")
	}
	sk, ok := r.Custom.GetSkill(name)
	if !ok {
		return "", fmt.Errorf("skill %q not found", name)
	}
	r.ActiveSkills[sk.Name] = sk.Body
	return fmt.Sprintf("Skill %q loaded:\n\n%s", sk.Name, sk.Body), nil
}

func (r *Runner) handleInvokeSubagent(ctx context.Context, args map[string]interface{}) (string, error) {
	if r.AgentRegistry == nil || r.Orchestrator == nil {
		return "", fmt.Errorf("subagent registry is not configured")
	}
	agName, _ := args["agent"].(string)
	taskDesc, _ := args["task"].(string)
	ag, ok := r.AgentRegistry.Get(strings.ToLower(strings.TrimSpace(agName)))
	if !ok {
		return "", fmt.Errorf("unknown subagent: %s", agName)
	}
	res, err := ag.Execute(ctx, r.Orchestrator, taskDesc, nil)
	if err != nil {
		return "", err
	}
	if res == nil {
		return "Subagent completed with empty result.", nil
	}
	return res.Summary, nil
}

// CompactHistory summarizes older conversation turns to free context window space (/compact).
func (r *Runner) CompactHistory(ctx context.Context) (string, error) {
	if len(r.History) < 4 {
		return "History is already short; nothing to compact.", nil
	}
	if r.Provider == nil {
		return "", fmt.Errorf("no model provider configured")
	}

	keepTail := 4
	older := r.History[:len(r.History)-keepTail]
	tail := r.History[len(r.History)-keepTail:]

	var transcript strings.Builder
	for _, m := range older {
		transcript.WriteString(fmt.Sprintf("%s: %s\n", m.Role, m.Content))
	}

	msgs := []model.Message{
		{Role: "system", Content: "Summarize the following conversation history concisely, preserving key decisions, file paths, and pending goals."},
		{Role: "user", Content: transcript.String()},
	}
	r.notifyProgress("Thinking", "Thinking...")
	resp, err := r.Provider.Generate(ctx, msgs, nil, model.ModelOptions{Temperature: 0.1})
	r.stopProgress("")
	if err != nil {
		return "", err
	}

	compacted := []model.Message{
		{Role: "assistant", Content: "[Compacted Context Summary]\n" + resp.Content},
	}
	compacted = append(compacted, tail...)
	r.History = compacted
	_ = r.SaveCurrentSession()
	return resp.Content, nil
}

// expandAtMentions attaches referenced workspace files when the user writes @path/to/file.
var atMentionRe = regexp.MustCompile(`(?:^|\s)@([A-Za-z0-9_./\\-]+)`)

func (r *Runner) expandAtMentions(prompt string) string {
	matches := atMentionRe.FindAllStringSubmatch(prompt, 5)
	if len(matches) == 0 {
		return prompt
	}
	var attachments []string
	seen := make(map[string]bool)
	for _, m := range matches {
		rel := m[1]
		if seen[rel] {
			continue
		}
		seen[rel] = true
		candidate := rel
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(r.WorkDir, rel)
		}
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() || info.Size() > 32*1024 {
			continue
		}
		if err := r.Validator.Validate("read_file", map[string]interface{}{"path": candidate}); err != nil {
			continue
		}
		data, err := os.ReadFile(candidate)
		if err != nil {
			continue
		}
		attachments = append(attachments, fmt.Sprintf("<attached_file path=%q>\n%s\n</attached_file>", rel, string(data)))
	}
	if len(attachments) == 0 {
		return prompt
	}
	return prompt + "\n\n" + strings.Join(attachments, "\n")
}

// FormatToolAction produces Devin-style live action labels.
func FormatToolAction(toolName string, args map[string]interface{}) string {
	path, _ := args["path"].(string)
	cmd, _ := args["command"].(string)
	if i := strings.IndexByte(cmd, '\n'); i != -1 {
		cmd = cmd[:i]
	}
	if len(cmd) > 65 {
		cmd = cmd[:62] + "..."
	}
	switch toolName {
	case "execute_bash":
		if cmd != "" {
			return "Running: " + cmd
		}
		return "Running command..."
	case "write_file", "edit_file":
		if path != "" {
			return "Editing: " + path
		}
		return "Editing file..."
	case "read_file":
		if path != "" {
			return "Reading: " + path
		}
		return "Reading file..."
	case "grep_search":
		if pat, _ := args["pattern"].(string); pat != "" {
			return "Searching: " + pat
		}
		return "Searching files..."
	case "find_files":
		if pat, _ := args["pattern"].(string); pat != "" {
			return "Finding: " + pat
		}
		return "Finding files..."
	case "list_dir":
		return "Listing directory..."
	case "invoke_subagent":
		if ag, _ := args["agent"].(string); ag != "" {
			return "Running subagent: " + ag
		}
		return "Running subagent..."
	default:
		return "Running: " + toolName
	}
}

// ParseJSONToolCall extracts a raw JSON {"name": ..., "arguments": ...} call from non-native model output.
func ParseJSONToolCall(content string) (string, map[string]interface{}, bool) {
	s := strings.TrimSpace(content)
	start := strings.Index(s, `{"name":`)
	if start == -1 {
		start = strings.Index(s, `{"name" :`)
	}
	if start == -1 {
		start = strings.Index(s, "{\n  \"name\":")
	}
	if start == -1 {
		start = strings.Index(s, "{\n \"name\":")
	}
	if start == -1 {
		return "", nil, false
	}

	depth := 0
	end := -1
	inStr := false
	escaped := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && inStr {
			escaped = true
			continue
		}
		if c == '"' {
			inStr = !inStr
			continue
		}
		if inStr {
			continue
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth == 0 {
				end = i + 1
				break
			}
		}
	}
	if end == -1 {
		return "", nil, false
	}

	var data map[string]interface{}
	if err := json.Unmarshal([]byte(s[start:end]), &data); err != nil {
		return "", nil, false
	}
	name, ok1 := data["name"].(string)
	args, ok2 := data["arguments"].(map[string]interface{})
	if ok1 && ok2 {
		return name, args, true
	}
	return "", nil, false
}
