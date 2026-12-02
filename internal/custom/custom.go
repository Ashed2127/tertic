package custom

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Rule represents a discovered instruction file (AGENTS.md, GEMINI.md, TERTIC.md, .agents/rules/*.md).
type Rule struct {
	Name        string
	Path        string
	Source      string // "workspace", "global", "plugin"
	Trigger     string // "always_on" or "model_decision"
	Description string
	Content     string
}

// Skill represents a discovered SKILL.md bundle with progressive disclosure metadata.
type Skill struct {
	Name        string
	Description string
	Path        string
	Source      string
	Body        string
}

// HookEntry defines a single shell hook for an agent lifecycle event.
type HookEntry struct {
	Event   string `json:"event"`             // pre_tool, post_tool, pre_prompt, post_turn
	Matcher string `json:"matcher,omitempty"` // optional tool name or "*"
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"` // seconds, default 10
}

// Plugin represents an installed extension bundle.
type Plugin struct {
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
	Enabled     bool   `json:"enabled"`
}

// Registry holds all discovered rules, skills, hooks, and plugins for the active workspace.
type Registry struct {
	WorkDir string
	Rules   []Rule
	Skills  []Skill
	Hooks   []HookEntry
	Plugins []Plugin
}

// Discover scans workspace hierarchy (CWD up to git root), global ~/.tertic/, and enabled plugins.
func Discover(workDir string) *Registry {
	if workDir == "" {
		workDir, _ = os.Getwd()
	}
	reg := &Registry{WorkDir: workDir}
	seenPaths := make(map[string]bool)

	// 1. Collect ancestor directories from repo root down to workDir (so closer files come last / override).
	ancestors := collectAncestors(workDir)

	for _, dir := range ancestors {
		// Standard rule files
		for _, fname := range []string{"AGENTS.md", "GEMINI.md", "TERTIC.md"} {
			reg.addRuleFile(filepath.Join(dir, fname), "workspace", seenPaths)
		}
		// Custom dirs (.agents, .agent, .tertic)
		for _, sub := range []string{".agents", ".agent", ".tertic"} {
			base := filepath.Join(dir, sub)
			reg.scanRulesDir(filepath.Join(base, "rules"), "workspace", seenPaths)
			reg.scanSkillsDir(filepath.Join(base, "skills"), "workspace", seenPaths)
			reg.loadHooksFile(filepath.Join(base, "hooks.json"))
		}
	}

	// 2. Global ~/.tertic/ rules, skills, hooks
	home, _ := os.UserHomeDir()
	if home != "" {
		globalBase := filepath.Join(home, ".tertic")
		reg.scanRulesDir(filepath.Join(globalBase, "rules"), "global", seenPaths)
		reg.scanSkillsDir(filepath.Join(globalBase, "skills"), "global", seenPaths)
		reg.loadHooksFile(filepath.Join(globalBase, "hooks.json"))
	}

	// 3. Enabled plugins
	reg.Plugins = LoadPlugins(workDir)
	for _, p := range reg.Plugins {
		if !p.Enabled || p.Path == "" {
			continue
		}
		reg.scanRulesDir(filepath.Join(p.Path, "rules"), "plugin:"+p.Name, seenPaths)
		reg.scanSkillsDir(filepath.Join(p.Path, "skills"), "plugin:"+p.Name, seenPaths)
		reg.loadHooksFile(filepath.Join(p.Path, "hooks.json"))
	}

	sort.Slice(reg.Skills, func(i, j int) bool {
		return reg.Skills[i].Name < reg.Skills[j].Name
	})

	return reg
}

func collectAncestors(workDir string) []string {
	abs, err := filepath.Abs(workDir)
	if err != nil {
		return []string{workDir}
	}
	var chain []string
	cur := abs
	for {
		chain = append(chain, cur)
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	// Reverse so repo root comes first and CWD comes last.
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

func canonicalPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

func (r *Registry) addRuleFile(path, source string, seen map[string]bool) {
	cp := canonicalPath(path)
	if seen[cp] {
		return
	}
	data, err := os.ReadFile(cp)
	if err != nil {
		return
	}
	seen[cp] = true

	meta, body := parseFrontmatter(string(data))
	trigger := strings.ToLower(strings.TrimSpace(meta["trigger"]))
	if trigger == "" {
		trigger = "always_on"
	}
	name := meta["name"]
	if name == "" {
		name = filepath.Base(cp)
	}
	r.Rules = append(r.Rules, Rule{
		Name:        name,
		Path:        cp,
		Source:      source,
		Trigger:     trigger,
		Description: meta["description"],
		Content:     strings.TrimSpace(body),
	})
}

func (r *Registry) scanRulesDir(dir, source string, seen map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			r.addRuleFile(filepath.Join(dir, e.Name()), source, seen)
		}
	}
}

func (r *Registry) scanSkillsDir(dir, source string, seen map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		skillFile := filepath.Join(dir, e.Name(), "SKILL.md")
		cp := canonicalPath(skillFile)
		if seen[cp] {
			continue
		}
		data, err := os.ReadFile(cp)
		if err != nil {
			continue
		}
		seen[cp] = true
		meta, body := parseFrontmatter(string(data))
		name := strings.TrimSpace(meta["name"])
		if name == "" {
			name = e.Name()
		}
		desc := strings.TrimSpace(meta["description"])
		if desc == "" {
			desc = "Custom workspace skill"
		}
		// Workspace skill overrides earlier lower-priority skill with same name
		replaced := false
		for i, existing := range r.Skills {
			if existing.Name == name {
				r.Skills[i] = Skill{
					Name:        name,
					Description: desc,
					Path:        cp,
					Source:      source,
					Body:        strings.TrimSpace(body),
				}
				replaced = true
				break
			}
		}
		if !replaced {
			r.Skills = append(r.Skills, Skill{
				Name:        name,
				Description: desc,
				Path:        cp,
				Source:      source,
				Body:        strings.TrimSpace(body),
			})
		}
	}
}

func (r *Registry) loadHooksFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	// Support either array of HookEntry or {"hooks": [...]}
	var arr []HookEntry
	if err := json.Unmarshal(data, &arr); err == nil && len(arr) > 0 {
		r.Hooks = append(r.Hooks, arr...)
		return
	}
	var wrapped struct {
		Hooks []HookEntry `json:"hooks"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil {
		r.Hooks = append(r.Hooks, wrapped.Hooks...)
	}
}

// parseFrontmatter extracts simple YAML frontmatter key: value pairs between leading --- lines.
func parseFrontmatter(raw string) (map[string]string, string) {
	meta := make(map[string]string)
	trimmed := strings.TrimPrefix(raw, "\ufeff")
	if !strings.HasPrefix(trimmed, "---\n") && !strings.HasPrefix(trimmed, "---\r\n") {
		return meta, raw
	}
	lines := strings.Split(trimmed, "\n")
	endIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			endIdx = i
			break
		}
	}
	if endIdx == -1 {
		return meta, raw
	}
	for _, line := range lines[1:endIdx] {
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(line[:idx]))
		v := strings.TrimSpace(line[idx+1:])
		v = strings.Trim(v, `"'`)
		if k != "" && v != "" && v != ">-" && v != "|" {
			meta[k] = v
		}
	}
	body := strings.Join(lines[endIdx+1:], "\n")
	return meta, body
}

// GetSkill finds a skill by name (case-insensitive).
func (r *Registry) GetSkill(name string) (Skill, bool) {
	target := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/"))
	for _, s := range r.Skills {
		if strings.ToLower(s.Name) == target {
			return s, true
		}
	}
	return Skill{}, false
}

// BuildSystemContext formats always-on rules and progressive-disclosure skill summaries for system prompts.
func (r *Registry) BuildSystemContext() string {
	if r == nil {
		return ""
	}
	var sb strings.Builder
	for _, rule := range r.Rules {
		if rule.Trigger != "always_on" || rule.Content == "" {
			continue
		}
		sb.WriteString(fmt.Sprintf("\n<rule source=%q path=%q>\n%s\n</rule>\n", rule.Source, rule.Path, rule.Content))
	}
	if len(r.Skills) > 0 {
		sb.WriteString("\n<available_skills>\nTo follow a skill, call activate_skill with its exact name:\n")
		for _, s := range r.Skills {
			sb.WriteString(fmt.Sprintf("- %s: %s\n", s.Name, s.Description))
		}
		sb.WriteString("</available_skills>\n")
	}
	return sb.String()
}

// HookPayload is sent to hook commands on stdin as JSON.
type HookPayload struct {
	Event    string                 `json:"event"`
	ToolName string                 `json:"tool_name,omitempty"`
	Args     map[string]interface{} `json:"args,omitempty"`
	Prompt   string                 `json:"prompt,omitempty"`
	Output   string                 `json:"output,omitempty"`
}

// RunHooks executes matching hooks for an event. A non-zero exit on pre_tool returns an error blocking the tool.
func (r *Registry) RunHooks(ctx context.Context, event, toolName string, payload HookPayload) error {
	if r == nil || len(r.Hooks) == 0 {
		return nil
	}
	payload.Event = event
	payload.ToolName = toolName
	jsonBytes, _ := json.Marshal(payload)

	for _, h := range r.Hooks {
		if !strings.EqualFold(h.Event, event) {
			continue
		}
		if h.Matcher != "" && h.Matcher != "*" && h.Matcher != toolName {
			continue
		}
		timeout := time.Duration(h.Timeout) * time.Second
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		hCtx, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(hCtx, "bash", "-c", h.Command)
		cmd.Dir = r.WorkDir
		cmd.Stdin = bytes.NewReader(jsonBytes)
		cmd.Env = append(os.Environ(),
			"TERTIC_HOOK_EVENT="+event,
			"TERTIC_TOOL_NAME="+toolName,
		)
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			if event == "pre_tool" {
				return fmt.Errorf("blocked by pre_tool hook (%s): %s", h.Command, msg)
			}
		}
	}
	return nil
}

// PluginsPath returns ~/.tertic/plugins.json.
func PluginsPath() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		home = "."
	}
	dir := filepath.Join(home, ".tertic")
	_ = os.MkdirAll(dir, 0755)
	return filepath.Join(dir, "plugins.json")
}

// LoadPlugins reads registered plugins from ~/.tertic/plugins.json (and workspace .agents/plugins.json).
func LoadPlugins(workDir string) []Plugin {
	var all []Plugin
	seen := make(map[string]bool)
	paths := []string{PluginsPath()}
	if workDir != "" {
		paths = append(paths, filepath.Join(workDir, ".agents", "plugins.json"))
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var list []Plugin
		if err := json.Unmarshal(data, &list); err == nil {
			for _, item := range list {
				if !seen[item.Name] {
					seen[item.Name] = true
					all = append(all, item)
				}
			}
		}
	}
	return all
}

// SavePlugins saves global plugin registry to ~/.tertic/plugins.json.
func SavePlugins(plugins []Plugin) error {
	data, err := json.MarshalIndent(plugins, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(PluginsPath(), data, 0600)
}

// InstallPlugin registers a local plugin directory (reading optional plugin.json metadata).
func InstallPlugin(pluginDir string) (*Plugin, error) {
	abs, err := filepath.Abs(pluginDir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("plugin directory not found: %s", abs)
	}
	p := Plugin{
		Name:    filepath.Base(abs),
		Path:    abs,
		Enabled: true,
	}
	if metaBytes, err := os.ReadFile(filepath.Join(abs, "plugin.json")); err == nil {
		var meta Plugin
		if json.Unmarshal(metaBytes, &meta) == nil {
			if meta.Name != "" {
				p.Name = meta.Name
			}
			p.Version = meta.Version
			p.Description = meta.Description
		}
	}
	existing := LoadPlugins("")
	updated := false
	for i := range existing {
		if existing[i].Name == p.Name {
			existing[i] = p
			updated = true
			break
		}
	}
	if !updated {
		existing = append(existing, p)
	}
	if err := SavePlugins(existing); err != nil {
		return nil, err
	}
	return &p, nil
}

// SetPluginEnabled enables or disables an installed plugin by name.
func SetPluginEnabled(name string, enabled bool) error {
	list := LoadPlugins("")
	found := false
	for i := range list {
		if list[i].Name == name {
			list[i].Enabled = enabled
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("plugin not found: %s", name)
	}
	return SavePlugins(list)
}

// UninstallPlugin removes a plugin from ~/.tertic/plugins.json.
func UninstallPlugin(name string) error {
	list := LoadPlugins("")
	var filtered []Plugin
	found := false
	for _, p := range list {
		if p.Name == name {
			found = true
			continue
		}
		filtered = append(filtered, p)
	}
	if !found {
		return fmt.Errorf("plugin not found: %s", name)
	}
	return SavePlugins(filtered)
}
