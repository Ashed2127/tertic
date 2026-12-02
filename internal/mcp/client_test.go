package mcp

import (
	"os"
	"testing"
)

func TestMCPConfigCRUD(t *testing.T) {
	tmpHome := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpHome)
	defer os.Setenv("HOME", origHome)

	if err := AddServer("fs", "npx", []string{"-y", "@modelcontextprotocol/server-filesystem", "."}); err != nil {
		t.Fatalf("AddServer failed: %v", err)
	}
	cfg := LoadGlobalConfig()
	if sc, ok := cfg.MCPServers["fs"]; !ok || sc.Command != "npx" {
		t.Fatalf("expected server 'fs' to be saved, got %+v", cfg.MCPServers)
	}

	if err := SetServerEnabled("fs", false); err != nil {
		t.Fatalf("SetServerEnabled failed: %v", err)
	}
	cfg = LoadGlobalConfig()
	if !cfg.MCPServers["fs"].Disabled {
		t.Fatalf("expected server 'fs' to be disabled")
	}

	if err := RemoveServer("fs"); err != nil {
		t.Fatalf("RemoveServer failed: %v", err)
	}
	cfg = LoadGlobalConfig()
	if len(cfg.MCPServers) != 0 {
		t.Fatalf("expected empty servers after remove, got %+v", cfg.MCPServers)
	}
}
