package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ashed2127/tertic/internal/tools"
)

// ServerConfig configures a single stdio MCP server in mcp_config.json.
type ServerConfig struct {
	Command  string            `json:"command"`
	Args     []string          `json:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
}

// ConfigFile represents mcp_config.json.
type ConfigFile struct {
	MCPServers map[string]ServerConfig `json:"mcpServers"`
}

// GlobalConfigPath returns ~/.tertic/mcp_config.json.
func GlobalConfigPath() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		home = "."
	}
	dir := filepath.Join(home, ".tertic")
	_ = os.MkdirAll(dir, 0755)
	return filepath.Join(dir, "mcp_config.json")
}

// LoadMergedConfig merges global ~/.tertic/mcp_config.json and workspace .agents/mcp_config.json.
func LoadMergedConfig(workDir string) ConfigFile {
	merged := ConfigFile{MCPServers: make(map[string]ServerConfig)}
	paths := []string{GlobalConfigPath()}
	if workDir != "" {
		paths = append(paths,
			filepath.Join(workDir, ".agents", "mcp_config.json"),
			filepath.Join(workDir, ".tertic", "mcp_config.json"),
		)
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cfg ConfigFile
		if json.Unmarshal(data, &cfg) == nil {
			for name, sc := range cfg.MCPServers {
				merged.MCPServers[name] = sc
			}
		}
	}
	return merged
}

// LoadGlobalConfig loads ~/.tertic/mcp_config.json.
func LoadGlobalConfig() ConfigFile {
	cfg := ConfigFile{MCPServers: make(map[string]ServerConfig)}
	data, err := os.ReadFile(GlobalConfigPath())
	if err == nil {
		_ = json.Unmarshal(data, &cfg)
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = make(map[string]ServerConfig)
	}
	return cfg
}

// SaveGlobalConfig persists ~/.tertic/mcp_config.json.
func SaveGlobalConfig(cfg ConfigFile) error {
	if cfg.MCPServers == nil {
		cfg.MCPServers = make(map[string]ServerConfig)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(GlobalConfigPath(), data, 0600)
}

func AddServer(name, command string, args []string) error {
	cfg := LoadGlobalConfig()
	cfg.MCPServers[name] = ServerConfig{Command: command, Args: args}
	return SaveGlobalConfig(cfg)
}

func RemoveServer(name string) error {
	cfg := LoadGlobalConfig()
	if _, ok := cfg.MCPServers[name]; !ok {
		return fmt.Errorf("MCP server %q not found", name)
	}
	delete(cfg.MCPServers, name)
	return SaveGlobalConfig(cfg)
}

func SetServerEnabled(name string, enabled bool) error {
	cfg := LoadGlobalConfig()
	sc, ok := cfg.MCPServers[name]
	if !ok {
		return fmt.Errorf("MCP server %q not found", name)
	}
	sc.Disabled = !enabled
	cfg.MCPServers[name] = sc
	return SaveGlobalConfig(cfg)
}

// RemoteTool describes a tool discovered from an MCP server.
type RemoteTool struct {
	ServerName  string
	RemoteName  string
	ExposedName string // mcp_<server>_<tool>
	Description string
	InputSchema map[string]interface{}
}

type jsonRPCRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int64       `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type serverConn struct {
	name   string
	cfg    ServerConfig
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	mu     sync.Mutex
	nextID atomic.Int64
	tools  []RemoteTool
}

// Manager manages active stdio MCP connections and routes tool calls.
type Manager struct {
	mu      sync.RWMutex
	conns   map[string]*serverConn
	toolMap map[string]RemoteTool
	configs map[string]ServerConfig
}

func NewManager(workDir string) *Manager {
	cfg := LoadMergedConfig(workDir)
	return &Manager{
		conns:   make(map[string]*serverConn),
		toolMap: make(map[string]RemoteTool),
		configs: cfg.MCPServers,
	}
}

// ConnectAll starts all enabled MCP servers and discovers their tools. Errors per server are returned as warnings.
func (m *Manager) ConnectAll(ctx context.Context) []string {
	var warnings []string
	for name, sc := range m.configs {
		if sc.Disabled || strings.TrimSpace(sc.Command) == "" {
			continue
		}
		if err := m.connectServer(ctx, name, sc); err != nil {
			warnings = append(warnings, fmt.Sprintf("mcp %s: %v", name, err))
		}
	}
	return warnings
}

func (m *Manager) connectServer(ctx context.Context, name string, sc ServerConfig) error {
	cmd := exec.Command(sc.Command, sc.Args...)
	if len(sc.Env) > 0 {
		env := os.Environ()
		for k, v := range sc.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	scConn := &serverConn{
		name:   name,
		cfg:    sc,
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReader(stdoutPipe),
	}

	initParams := map[string]interface{}{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]interface{}{},
		"clientInfo": map[string]string{
			"name":    "tertic",
			"version": "2.2.0",
		},
	}
	if _, err := scConn.call(ctx, "initialize", initParams); err != nil {
		_ = cmd.Process.Kill()
		return fmt.Errorf("initialize failed: %w", err)
	}
	_ = scConn.notify("notifications/initialized", map[string]interface{}{})

	rawTools, err := scConn.call(ctx, "tools/list", map[string]interface{}{})
	if err != nil {
		_ = cmd.Process.Kill()
		return fmt.Errorf("tools/list failed: %w", err)
	}

	var parsed struct {
		Tools []struct {
			Name        string                 `json:"name"`
			Description string                 `json:"description"`
			InputSchema map[string]interface{} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rawTools, &parsed); err != nil {
		_ = cmd.Process.Kill()
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.conns[name] = scConn
	for _, t := range parsed.Tools {
		exposed := sanitizeToolName(fmt.Sprintf("mcp_%s_%s", name, t.Name))
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
		}
		rt := RemoteTool{
			ServerName:  name,
			RemoteName:  t.Name,
			ExposedName: exposed,
			Description: fmt.Sprintf("[MCP:%s] %s", name, t.Description),
			InputSchema: schema,
		}
		scConn.tools = append(scConn.tools, rt)
		m.toolMap[exposed] = rt
	}
	return nil
}

func sanitizeToolName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func (c *serverConn) notify(method string, params interface{}) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	req := jsonRPCRequest{JSONRPC: "2.0", Method: method, Params: params}
	data, _ := json.Marshal(req)
	_, err := c.stdin.Write(append(data, '\n'))
	return err
}

func (c *serverConn) call(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	id := c.nextID.Add(1)
	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := c.stdin.Write(append(data, '\n')); err != nil {
		return nil, err
	}

	type readResult struct {
		line string
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		for {
			line, err := c.stdout.ReadString('\n')
			if err != nil {
				ch <- readResult{err: err}
				return
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			var probe jsonRPCResponse
			if json.Unmarshal([]byte(trimmed), &probe) == nil && probe.ID == id {
				ch <- readResult{line: trimmed}
				return
			}
		}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(15 * time.Second):
		return nil, fmt.Errorf("MCP call %s timed out", method)
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		var resp jsonRPCResponse
		if err := json.Unmarshal([]byte(res.line), &resp); err != nil {
			return nil, err
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("MCP error (%d): %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

// ToolDefinitions returns all discovered MCP tools as tools.ToolDefinition.
func (m *Manager) ToolDefinitions() []tools.ToolDefinition {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var defs []tools.ToolDefinition
	for _, rt := range m.toolMap {
		defs = append(defs, tools.ToolDefinition{
			Name:        rt.ExposedName,
			Description: rt.Description,
			Parameters:  rt.InputSchema,
		})
	}
	return defs
}

// HasTool returns true if exposedName belongs to a connected MCP server.
func (m *Manager) HasTool(exposedName string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.toolMap[exposedName]
	return ok
}

// CallTool invokes a remote MCP tool via JSON-RPC tools/call.
func (m *Manager) CallTool(ctx context.Context, exposedName string, args map[string]interface{}) (string, error) {
	m.mu.RLock()
	rt, ok := m.toolMap[exposedName]
	conn := m.conns[rt.ServerName]
	m.mu.RUnlock()
	if !ok || conn == nil {
		return "", fmt.Errorf("MCP tool not available: %s", exposedName)
	}

	raw, err := conn.call(ctx, "tools/call", map[string]interface{}{
		"name":      rt.RemoteName,
		"arguments": args,
	})
	if err != nil {
		return "", err
	}

	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return string(raw), nil
	}
	var parts []string
	for _, c := range parsed.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	out := strings.Join(parts, "\n")
	if parsed.IsError {
		return "", fmt.Errorf("MCP tool error: %s", out)
	}
	if out == "" {
		return string(raw), nil
	}
	return out, nil
}

// ListConfigured returns configured server names and states.
func (m *Manager) ListConfigured() map[string]ServerConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]ServerConfig, len(m.configs))
	for k, v := range m.configs {
		out[k] = v
	}
	return out
}

// Close terminates all spawned MCP server subprocesses.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.conns {
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
			_, _ = c.cmd.Process.Wait()
		}
	}
	m.conns = make(map[string]*serverConn)
}
