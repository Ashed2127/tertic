package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsLoadSaveAndOverride(t *testing.T) {
	tmpHome := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpHome)
	defer os.Setenv("HOME", origHome)

	workDir := t.TempDir()

	// Defaults when no files exist
	s := LoadSettings(workDir)
	if s.ExecutionMode != ModeAuto || s.ToolPermission != PermRequestReview {
		t.Fatalf("unexpected defaults: %+v", s)
	}

	// Save global
	s.Verbosity = "high"
	s.Theme = "light"
	if err := SaveGlobalSettings(s); err != nil {
		t.Fatalf("SaveGlobalSettings failed: %v", err)
	}

	// Workspace override
	wsDir := filepath.Join(workDir, ".tertic")
	if err := os.MkdirAll(wsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "settings.json"), []byte(`{"executionMode":"plan","sandbox":true}`), 0644); err != nil {
		t.Fatal(err)
	}

	merged := LoadSettings(workDir)
	if merged.Verbosity != "high" {
		t.Errorf("expected global verbosity 'high', got %q", merged.Verbosity)
	}
	if merged.ExecutionMode != ModePlan {
		t.Errorf("expected workspace mode 'plan', got %q", merged.ExecutionMode)
	}
	if !merged.Sandbox {
		t.Errorf("expected sandbox true")
	}

	// Inline override
	if err := ApplySettingsOverride(&merged, `{"effort":"high","maxSteps":50}`); err != nil {
		t.Fatalf("ApplySettingsOverride failed: %v", err)
	}
	if merged.Effort != "high" || merged.MaxSteps != 50 {
		t.Errorf("unexpected override result: %+v", merged)
	}
}
