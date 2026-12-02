package commands

import (
	"sort"
	"strings"
)

// Category represents a logical grouping of slash commands
type Category string

const (
	CategoryGeneral    Category = "General"
	CategoryWorkflow   Category = "Workflow and Modes"
	CategoryModels     Category = "Models and Providers"
	CategoryAgents     Category = "Agents"
	CategoryVoice      Category = "Voice and Input"
	CategoryConfig     Category = "Configuration"
	CategorySession    Category = "Session Management"
	CategoryExtensions Category = "Extensions and Rules"
	CategoryDeveloper  Category = "Developer Tools"
)

// AppState represents the current state of Tertic for context-aware filtering
type AppState struct {
	IsRecording bool
	IsExecuting bool
	VoiceActive bool
}

// Command defines a slash command in the centralized registry
type Command struct {
	Name        string                 // e.g. "/help"
	Aliases     []string               // e.g. ["help"]
	Description string                 // Short 1-line description
	Category    Category               // Logical category
	Priority    int                    // Higher number = higher ranking when suggested
	IsAvailable func(state AppState) bool // Optional context-aware filter
}

// Registry stores and queries all registered slash commands
type Registry struct {
	commands map[string]Command
	ordered  []string
}

// Global default registry
var defaultRegistry = NewRegistry()

// NewRegistry creates a new Command registry
func NewRegistry() *Registry {
	r := &Registry{
		commands: make(map[string]Command),
		ordered:  make([]string, 0),
	}
	r.registerDefaults()
	return r
}

// Default returns the default global command registry
func Default() *Registry {
	return defaultRegistry
}

// Register adds a command to the registry
func (r *Registry) Register(cmd Command) {
	if !strings.HasPrefix(cmd.Name, "/") {
		cmd.Name = "/" + cmd.Name
	}
	r.commands[cmd.Name] = cmd
	r.ordered = append(r.ordered, cmd.Name)
}

// ListAll returns all registered commands in registration order
func (r *Registry) ListAll() []Command {
	list := make([]Command, 0, len(r.commands))
	seen := make(map[string]bool)
	for _, name := range r.ordered {
		if !seen[name] {
			seen[name] = true
			if cmd, ok := r.commands[name]; ok {
				list = append(list, cmd)
			}
		}
	}
	return list
}

// Filter returns matching commands given an entered query and current application state
func (r *Registry) Filter(query string, state AppState) []Command {
	query = strings.TrimSpace(query)
	cleanQuery := strings.ToLower(query)
	if !strings.HasPrefix(cleanQuery, "/") && cleanQuery != "" {
		cleanQuery = "/" + cleanQuery
	}

	var matches []Command
	for _, cmd := range r.ListAll() {
		if cmd.IsAvailable != nil && !cmd.IsAvailable(state) {
			continue
		}

		cmdLower := strings.ToLower(cmd.Name)
		if cleanQuery == "" || cleanQuery == "/" {
			matches = append(matches, cmd)
			continue
		}

		if strings.HasPrefix(cmdLower, cleanQuery) {
			matches = append(matches, cmd)
			continue
		}

		aliasMatched := false
		trimmedQuery := strings.TrimPrefix(cleanQuery, "/")
		for _, alias := range cmd.Aliases {
			if strings.HasPrefix(strings.ToLower(alias), trimmedQuery) {
				matches = append(matches, cmd)
				aliasMatched = true
				break
			}
		}
		if aliasMatched {
			continue
		}

		if strings.Contains(cmdLower, cleanQuery) || strings.Contains(strings.ToLower(cmd.Description), trimmedQuery) {
			matches = append(matches, cmd)
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		if state.IsRecording {
			if matches[i].Name == "/stop" {
				return true
			}
			if matches[j].Name == "/stop" {
				return false
			}
		}
		if cleanQuery != "" && cleanQuery != "/" {
			iPrefix := strings.HasPrefix(strings.ToLower(matches[i].Name), cleanQuery)
			jPrefix := strings.HasPrefix(strings.ToLower(matches[j].Name), cleanQuery)
			if iPrefix != jPrefix {
				return iPrefix
			}
		}
		if matches[i].Priority != matches[j].Priority {
			return matches[i].Priority > matches[j].Priority
		}
		return matches[i].Name < matches[j].Name
	})

	return matches
}

func (r *Registry) registerDefaults() {
	cmds := []Command{
		// General
		{
			Name:        "/help",
			Aliases:     []string{"h", "?"},
			Description: "Show help and available commands",
			Category:    CategoryGeneral,
			Priority:    10,
		},
		{
			Name:        "/clear",
			Aliases:     []string{"cls"},
			Description: "Clear terminal",
			Category:    CategoryGeneral,
			Priority:    5,
		},
		{
			Name:        "/exit",
			Aliases:     []string{"quit", "q"},
			Description: "Exit Tertic",
			Category:    CategoryGeneral,
			Priority:    1,
		},

		// Workflow and Modes (agy style)
		{
			Name:        "/plan",
			Aliases:     []string{"planning"},
			Description: "Enter read-only Plan mode or plan a prompt",
			Category:    CategoryWorkflow,
			Priority:    11,
		},
		{
			Name:        "/goal",
			Description: "Run autonomous goal loop until verified",
			Category:    CategoryWorkflow,
			Priority:    10,
		},
		{
			Name:        "/fast",
			Description: "Switch to fast direct auto mode",
			Category:    CategoryWorkflow,
			Priority:    9,
		},
		{
			Name:        "/mode",
			Description: "Switch execution mode (auto/accept-edits/plan/goal)",
			Category:    CategoryWorkflow,
			Priority:    9,
		},
		{
			Name:        "/grill-me",
			Aliases:     []string{"grill"},
			Description: "Interactive requirements interview before coding",
			Category:    CategoryWorkflow,
			Priority:    8,
		},
		{
			Name:        "/teamwork",
			Description: "Run full 5-agent coordinated pipeline on a task",
			Category:    CategoryWorkflow,
			Priority:    8,
		},

		// Models and Providers
		{
			Name:        "/model",
			Aliases:     []string{"m"},
			Description: "Switch AI model",
			Category:    CategoryModels,
			Priority:    9,
		},
		{
			Name:        "/models",
			Description: "List configured models",
			Category:    CategoryModels,
			Priority:    8,
		},
		{
			Name:        "/provider",
			Aliases:     []string{"p"},
			Description: "Switch AI provider (OpenRouter/Gemini/Groq/Mistral/Ollama)",
			Category:    CategoryModels,
			Priority:    8,
		},

		// Agents
		{
			Name:        "/agents",
			Aliases:     []string{"ag"},
			Description: "List or select AI agents",
			Category:    CategoryAgents,
			Priority:    8,
		},
		{
			Name:        "/status",
			Description: "Show session, agent mesh, and voice status",
			Category:    CategoryAgents,
			Priority:    8,
		},

		// Voice and Input
		{
			Name:        "/voice",
			Aliases:     []string{"v"},
			Description: "Activate voice input",
			Category:    CategoryVoice,
			Priority:    7,
		},
		{
			Name:        "/text",
			Description: "Switch to text input",
			Category:    CategoryVoice,
			Priority:    6,
		},
		{
			Name:        "/input",
			Description: "Change input mode",
			Category:    CategoryVoice,
			Priority:    6,
		},
		{
			Name:        "/listen",
			Aliases:     []string{"record"},
			Description: "Start voice recording",
			Category:    CategoryVoice,
			Priority:    7,
			IsAvailable: func(s AppState) bool {
				return !s.IsRecording
			},
		},
		{
			Name:        "/stop",
			Description: "Stop recording",
			Category:    CategoryVoice,
			Priority:    15,
			IsAvailable: func(s AppState) bool {
				return true
			},
		},

		// Configuration
		{
			Name:        "/config",
			Aliases:     []string{"cfg", "settings"},
			Description: "View or modify settings.json",
			Category:    CategoryConfig,
			Priority:    7,
		},
		{
			Name:        "/permissions",
			Aliases:     []string{"perm"},
			Description: "Manage tool execution permission policy",
			Category:    CategoryConfig,
			Priority:    7,
		},
		{
			Name:        "/theme",
			Description: "Change terminal theme",
			Category:    CategoryConfig,
			Priority:    6,
		},
		{
			Name:        "/keybindings",
			Description: "View keyboard shortcuts",
			Category:    CategoryConfig,
			Priority:    4,
		},

		// Session Management
		{
			Name:        "/new",
			Description: "Start a fresh conversation context",
			Category:    CategorySession,
			Priority:    9,
		},
		{
			Name:        "/resume",
			Aliases:     []string{"switch", "conversation", "sessions", "session"},
			Description: "Resume a saved conversation session",
			Category:    CategorySession,
			Priority:    8,
		},
		{
			Name:        "/fork",
			Aliases:     []string{"branch"},
			Description: "Clone current conversation into a new branch",
			Category:    CategorySession,
			Priority:    7,
		},
		{
			Name:        "/compact",
			Description: "Summarize older turns to compact context",
			Category:    CategorySession,
			Priority:    7,
		},
		{
			Name:        "/save",
			Description: "Save current conversation session",
			Category:    CategorySession,
			Priority:    5,
		},
		{
			Name:        "/history",
			Description: "View conversation history",
			Category:    CategorySession,
			Priority:    5,
		},
		{
			Name:        "/usage",
			Description: "Show token & tool usage for this session",
			Category:    CategorySession,
			Priority:    6,
		},
		{
			Name:        "/context",
			Description: "View workspace, rules, and skills context",
			Category:    CategorySession,
			Priority:    5,
		},

		// Extensions & Customizations
		{
			Name:        "/skills",
			Description: "List discovered SKILL.md skills",
			Category:    CategoryExtensions,
			Priority:    6,
		},
		{
			Name:        "/rules",
			Description: "Show loaded AGENTS.md / GEMINI.md / TERTIC.md rules",
			Category:    CategoryExtensions,
			Priority:    5,
		},
		{
			Name:        "/hooks",
			Description: "Show configured lifecycle hooks",
			Category:    CategoryExtensions,
			Priority:    4,
		},
		{
			Name:        "/mcp",
			Description: "Show connected MCP servers and tools",
			Category:    CategoryExtensions,
			Priority:    5,
		},
		{
			Name:        "/learn",
			Description: "Save a reusable rule into AGENTS.md or .agents/rules/",
			Category:    CategoryExtensions,
			Priority:    5,
		},

		// Developer Tools
		{
			Name:        "/verbose",
			Aliases:     []string{"process"},
			Description: "Toggle detailed tool output",
			Category:    CategoryDeveloper,
			Priority:    4,
		},
	}

	for _, c := range cmds {
		r.Register(c)
	}
}
