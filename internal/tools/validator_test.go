package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolValidator(t *testing.T) {
	v := NewToolValidator()

	if err := v.Validate("", nil); err == nil {
		t.Errorf("expected error for empty tool name")
	}
	if err := v.Validate("delete_database", nil); err == nil {
		t.Errorf("expected error for unknown tool")
	}
	if err := v.Validate("write_file", map[string]interface{}{"content": "hello"}); err == nil {
		t.Errorf("expected error for write_file without path")
	}
	if err := v.Validate("write_file", map[string]interface{}{"path": "test.txt", "content": "hello"}); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if err := v.Validate("execute_bash", map[string]interface{}{"command": "rm -rf / --no-preserve-root"}); err == nil {
		t.Errorf("expected error for dangerous command")
	}
	if err := v.Validate("execute_bash", map[string]interface{}{"command": "ls -la"}); err != nil {
		t.Errorf("unexpected error for valid bash: %v", err)
	}
	if err := v.Validate("grep_search", map[string]interface{}{"pattern": "func"}); err != nil {
		t.Errorf("unexpected error for valid grep_search: %v", err)
	}

	ws := t.TempDir()
	outside := t.TempDir()
	v.ConfigureSandbox(true, ws, nil)
	if err := v.Validate("read_file", map[string]interface{}{"path": filepath.Join(outside, "secret.txt")}); err == nil {
		t.Errorf("expected sandbox error for outside path")
	}
	if err := v.Validate("read_file", map[string]interface{}{"path": filepath.Join(ws, "ok.txt")}); err != nil {
		t.Errorf("unexpected sandbox error for workspace path: %v", err)
	}
}

func TestGrepAndFindAndReadRange(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.go")
	content := "package main\nfunc alpha() {}\nfunc beta() {}\n"
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	out, err := ExecuteTool("read_file", map[string]interface{}{"path": p, "start_line": 2, "end_line": 2})
	if err != nil || !strings.Contains(out, "2: func alpha() {}") {
		t.Fatalf("unexpected ReadFileRange output: %q, err=%v", out, err)
	}

	gOut, err := ExecuteTool("grep_search", map[string]interface{}{"pattern": "beta", "path": dir})
	if err != nil || !strings.Contains(gOut, "sample.go:3:") {
		t.Fatalf("unexpected grep output: %q, err=%v", gOut, err)
	}

	fOut, err := ExecuteTool("find_files", map[string]interface{}{"pattern": "*.go", "path": dir})
	if err != nil || !strings.Contains(fOut, "sample.go") {
		t.Fatalf("unexpected find_files output: %q, err=%v", fOut, err)
	}
}
