package custom

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverRulesSkillsAndHooks(t *testing.T) {
	tmpHome := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpHome)
	defer os.Setenv("HOME", origHome)

	workDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workDir, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "AGENTS.md"), []byte("# Rule\nAlways run go test."), 0644); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(workDir, ".agents", "skills", "deploy-check")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatal(err)
	}
	skillContent := "---\nname: deploy-check\ndescription: Verify deployment readiness\n---\nRun go vet and go test.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillContent), 0644); err != nil {
		t.Fatal(err)
	}

	hooksJSON := `[{"event":"pre_tool","matcher":"execute_bash","command":"exit 1"}]`
	if err := os.WriteFile(filepath.Join(workDir, ".agents", "hooks.json"), []byte(hooksJSON), 0644); err != nil {
		t.Fatal(err)
	}

	reg := Discover(workDir)
	if len(reg.Rules) != 1 {
		t.Fatalf("expected 1 rule, got %d", len(reg.Rules))
	}
	if len(reg.Skills) != 1 || reg.Skills[0].Name != "deploy-check" {
		t.Fatalf("expected deploy-check skill, got %+v", reg.Skills)
	}

	sysCtx := reg.BuildSystemContext()
	if !strings.Contains(sysCtx, "Always run go test.") || !strings.Contains(sysCtx, "deploy-check") {
		t.Fatalf("unexpected system context: %s", sysCtx)
	}

	if err := reg.RunHooks(context.Background(), "pre_tool", "execute_bash", HookPayload{}); err == nil {
		t.Fatalf("expected pre_tool hook to block execute_bash")
	}
	if err := reg.RunHooks(context.Background(), "pre_tool", "read_file", HookPayload{}); err != nil {
		t.Fatalf("expected read_file not to be blocked, got %v", err)
	}
}
