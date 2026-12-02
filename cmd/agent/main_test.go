package main

import (
	"testing"
	"time"
)

func TestParseCLIOptions(t *testing.T) {
	args := []string{
		"--add-dir", "/tmp/extra",
		"--mode", "plan",
		"--effort=high",
		"--dangerously-skip-permissions",
		"--sandbox",
		"--output-format", "stream-json",
		"--print-timeout", "30s",
		"-p", "summarize codebase",
	}
	opts, err := parseCLIOptions(args)
	if err != nil {
		t.Fatalf("parseCLIOptions failed: %v", err)
	}
	if len(opts.AddDirs) != 1 || opts.AddDirs[0] != "/tmp/extra" {
		t.Errorf("unexpected AddDirs: %v", opts.AddDirs)
	}
	if opts.Mode != "plan" || opts.Effort != "high" {
		t.Errorf("unexpected mode/effort: %s / %s", opts.Mode, opts.Effort)
	}
	if !opts.SkipPermissions || !opts.Sandbox || !opts.PrintMode {
		t.Errorf("expected SkipPermissions, Sandbox, PrintMode true")
	}
	if opts.OutputFormat != "stream-json" || opts.PrintTimeout != 30*time.Second {
		t.Errorf("unexpected outputFormat/timeout: %s / %v", opts.OutputFormat, opts.PrintTimeout)
	}
	if len(opts.Positional) != 1 || opts.Positional[0] != "summarize codebase" {
		t.Errorf("unexpected positional args: %v", opts.Positional)
	}
}
