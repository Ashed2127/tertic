package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ExecutionMode controls how the agent plans and executes turns (matching agy modes).
type ExecutionMode string

const (
	ModeAuto        ExecutionMode = "auto"
	ModeAcceptEdits ExecutionMode = "accept-edits"
	ModePlan        ExecutionMode = "plan"
	ModeGoal        ExecutionMode = "goal"
)

// ToolPermission controls tool approval thresholds.
type ToolPermission string

const (
	PermRequestReview    ToolPermission = "request-review"
	PermAcceptEdits      ToolPermission = "accept-edits"
	PermAuto             ToolPermission = "auto"
	PermProceedInSandbox ToolPermission = "proceed-in-sandbox"
	PermStrict           ToolPermission = "strict"
)

// Settings stores persisted and session-level Tertic CLI configuration (~/.tertic/settings.json).
type Settings struct {
	Provider         string         `json:"provider,omitempty"`
	Model            string         `json:"model,omitempty"`
	Host             string         `json:"host,omitempty"`
	Theme            string         `json:"theme,omitempty"`
	ExecutionMode    ExecutionMode  `json:"executionMode,omitempty"`
	ToolPermission   ToolPermission `json:"toolPermission,omitempty"`
	Effort           string         `json:"effort,omitempty"`
	Verbosity        string         `json:"verbosity,omitempty"`
	ShowTips         *bool          `json:"showTips,omitempty"`
	PickerGrouping   string         `json:"pickerGrouping,omitempty"`
	Sandbox          bool           `json:"sandbox,omitempty"`
	AutoSaveSessions *bool          `json:"autoSaveSessions,omitempty"`
	MaxSteps         int            `json:"maxSteps,omitempty"`
	AdditionalDirs   []string       `json:"additionalDirs,omitempty"`
}

// Keybinding defines a custom CLI keybinding entry (~/.tertic/keybindings.json).
type Keybinding struct {
	Key         string `json:"key"`
	Action      string `json:"action"`
	Description string `json:"description,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

// DefaultSettings returns default agy-compatible CLI settings.
func DefaultSettings() Settings {
	return Settings{
		Theme:            "dark",
		ExecutionMode:    ModeAuto,
		ToolPermission:   PermRequestReview,
		Effort:           "medium",
		Verbosity:        "normal",
		ShowTips:         boolPtr(true),
		PickerGrouping:   "grouped",
		Sandbox:          false,
		AutoSaveSessions: boolPtr(true),
		MaxSteps:         30,
	}
}

// TerticDir returns ~/.tertic (creating it if possible).
func TerticDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		home = "."
	}
	dir := filepath.Join(home, ".tertic")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

// GlobalSettingsPath returns ~/.tertic/settings.json.
func GlobalSettingsPath() string {
	return filepath.Join(TerticDir(), "settings.json")
}

// WorkspaceSettingsPath returns <workDir>/.tertic/settings.json.
func WorkspaceSettingsPath(workDir string) string {
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	return filepath.Join(workDir, ".tertic", "settings.json")
}

// KeybindingsPath returns ~/.tertic/keybindings.json.
func KeybindingsPath() string {
	return filepath.Join(TerticDir(), "keybindings.json")
}

// LoadSettings loads defaults, merges global ~/.tertic/settings.json, then workspace .tertic/settings.json.
func LoadSettings(workDir string) Settings {
	s := DefaultSettings()
	mergeSettingsFile(&s, GlobalSettingsPath())
	if workDir != "" {
		mergeSettingsFile(&s, WorkspaceSettingsPath(workDir))
	}
	normalizeSettings(&s)
	return s
}

func mergeSettingsFile(dst *Settings, path string) {
	data, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		return
	}
	var src Settings
	if err := json.Unmarshal(data, &src); err != nil {
		return
	}
	MergeSettings(dst, src)
}

// ApplySettingsOverride parses either a file path or inline JSON string and merges it into dst.
func ApplySettingsOverride(dst *Settings, rawOrPath string) error {
	rawOrPath = strings.TrimSpace(rawOrPath)
	if rawOrPath == "" {
		return nil
	}
	data := []byte(rawOrPath)
	if !strings.HasPrefix(rawOrPath, "{") {
		fileBytes, err := os.ReadFile(rawOrPath)
		if err != nil {
			return fmt.Errorf("failed to read settings override %q: %w", rawOrPath, err)
		}
		data = fileBytes
	}
	var src Settings
	if err := json.Unmarshal(data, &src); err != nil {
		return fmt.Errorf("invalid settings JSON: %w", err)
	}
	MergeSettings(dst, src)
	normalizeSettings(dst)
	return nil
}

// MergeSettings overlays non-zero fields from src onto dst.
func MergeSettings(dst *Settings, src Settings) {
	if src.Provider != "" {
		dst.Provider = src.Provider
	}
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.Host != "" {
		dst.Host = src.Host
	}
	if src.Theme != "" {
		dst.Theme = src.Theme
	}
	if src.ExecutionMode != "" {
		dst.ExecutionMode = src.ExecutionMode
	}
	if src.ToolPermission != "" {
		dst.ToolPermission = src.ToolPermission
	}
	if src.Effort != "" {
		dst.Effort = src.Effort
	}
	if src.Verbosity != "" {
		dst.Verbosity = src.Verbosity
	}
	if src.ShowTips != nil {
		dst.ShowTips = boolPtr(*src.ShowTips)
	}
	if src.PickerGrouping != "" {
		dst.PickerGrouping = src.PickerGrouping
	}
	if src.Sandbox {
		dst.Sandbox = true
	}
	if src.AutoSaveSessions != nil {
		dst.AutoSaveSessions = boolPtr(*src.AutoSaveSessions)
	}
	if src.MaxSteps > 0 {
		dst.MaxSteps = src.MaxSteps
	}
	if len(src.AdditionalDirs) > 0 {
		dst.AdditionalDirs = append(dst.AdditionalDirs, src.AdditionalDirs...)
	}
}

func normalizeSettings(s *Settings) {
	if s.Theme == "" {
		s.Theme = "dark"
	}
	if s.ExecutionMode == "" {
		s.ExecutionMode = ModeAuto
	}
	if s.ToolPermission == "" {
		s.ToolPermission = PermRequestReview
	}
	if s.Effort == "" {
		s.Effort = "medium"
	}
	if s.Verbosity == "" {
		s.Verbosity = "normal"
	}
	if s.PickerGrouping == "" {
		s.PickerGrouping = "grouped"
	}
	if s.ShowTips == nil {
		s.ShowTips = boolPtr(true)
	}
	if s.AutoSaveSessions == nil {
		s.AutoSaveSessions = boolPtr(true)
	}
	if s.MaxSteps <= 0 {
		s.MaxSteps = 30
	}
}

// SaveGlobalSettings persists settings to ~/.tertic/settings.json.
func SaveGlobalSettings(s Settings) error {
	normalizeSettings(&s)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(GlobalSettingsPath(), data, 0600)
}

// DefaultKeybindings returns built-in terminal keybindings.
func DefaultKeybindings() []Keybinding {
	return []Keybinding{
		{Key: "Enter", Action: "submit_or_select", Description: "Submit prompt or execute selected slash command"},
		{Key: "Tab", Action: "autocomplete", Description: "Autocomplete selected slash command or @path"},
		{Key: "Up / Down", Action: "navigate_or_history", Description: "Navigate slash menu or cycle prompt history"},
		{Key: "Esc", Action: "close_or_clear", Description: "Close command menu or clear current input line"},
		{Key: "Ctrl+C", Action: "interrupt", Description: "Clear line or cancel active operation"},
		{Key: "Ctrl+D", Action: "exit_empty", Description: "Exit when input buffer is empty"},
		{Key: `""" or \`, Action: "multiline", Description: "Enter multiline prompt block"},
		{Key: "!<cmd>", Action: "shell_shortcut", Description: "Execute shell command directly from prompt"},
	}
}

// LoadKeybindings loads custom keybindings or falls back to defaults.
func LoadKeybindings() []Keybinding {
	data, err := os.ReadFile(KeybindingsPath())
	if err != nil {
		return DefaultKeybindings()
	}
	var kb []Keybinding
	if err := json.Unmarshal(data, &kb); err != nil || len(kb) == 0 {
		return DefaultKeybindings()
	}
	return kb
}

// SaveKeybindings writes keybindings to ~/.tertic/keybindings.json.
func SaveKeybindings(kb []Keybinding) error {
	data, err := json.MarshalIndent(kb, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(KeybindingsPath(), data, 0600)
}

// IsValidMode checks if a string is a supported execution mode.
func IsValidMode(m string) bool {
	switch ExecutionMode(strings.ToLower(strings.TrimSpace(m))) {
	case ModeAuto, ModeAcceptEdits, ModePlan, ModeGoal:
		return true
	default:
		return false
	}
}

// IsValidEffort checks if an effort string is valid.
func IsValidEffort(e string) bool {
	switch strings.ToLower(strings.TrimSpace(e)) {
	case "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}
