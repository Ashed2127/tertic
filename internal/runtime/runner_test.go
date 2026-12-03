package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ashed2127/tertic/internal/agent"
	"github.com/Ashed2127/tertic/internal/config"
	"github.com/Ashed2127/tertic/internal/model"
	"github.com/Ashed2127/tertic/internal/tools"
)

type scriptProvider struct {
	turns []model.Response
	idx   int
	last  []model.Message
}

func (s *scriptProvider) Name() string              { return "script" }
func (s *scriptProvider) ModelID() string           { return "script-1" }
func (s *scriptProvider) SupportsNativeTools() bool { return true }
func (s *scriptProvider) Generate(ctx context.Context, msgs []model.Message, toolDefs []tools.ToolDefinition, opts model.ModelOptions) (*model.Response, error) {
	s.last = msgs
	if s.idx >= len(s.turns) {
		return &model.Response{Content: "done"}, nil
	}
	r := s.turns[s.idx]
	s.idx++
	return &r, nil
}

func TestRunnerToolLoopAndPlanModeAndAtMention(t *testing.T) {
	tmpHome := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpHome)
	defer os.Setenv("HOME", origHome)

	workDir := t.TempDir()
	samplePath := filepath.Join(workDir, "hello.txt")
	if err := os.WriteFile(samplePath, []byte("alpha\nbeta\n"), 0644); err != nil {
		t.Fatal(err)
	}

	prov := &scriptProvider{
		turns: []model.Response{
			{
				ToolCalls: []model.ToolCallRequest{
					{ID: "1", Name: "read_file", Arguments: map[string]interface{}{"path": samplePath}},
				},
				Usage: model.TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
			},
			{
				Content: "Read hello.txt successfully.",
				Usage:   model.TokenUsage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
			},
		},
	}

	settings := config.DefaultSettings()
	settings.Provider = "script"
	settings.Model = "script-1"
	r := NewRunner(workDir, settings, prov, model.NewRegistry(), agent.NewRegistry(), nil)
	r.SkipPermissions = true

	var progress []string
	r.OnProgress = func(role, status string) {
		progress = append(progress, role+":"+status)
	}

	out, err := r.RunTurn(context.Background(), "Inspect @hello.txt", TurnOptions{})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if out != "Read hello.txt successfully." {
		t.Fatalf("unexpected output: %q", out)
	}
	if r.Usage.TotalTokens != 45 || r.ToolCallsCount != 1 {
		t.Fatalf("unexpected usage/tool count: usage=%+v tools=%d", r.Usage, r.ToolCallsCount)
	}
	if len(progress) == 0 {
		t.Fatalf("expected progress events")
	}
	// Verify @hello.txt attachment was included
	foundAttachment := false
	for _, m := range prov.last {
		if m.Role == "user" && strings.Contains(m.Content, "<attached_file") {
			foundAttachment = true
		}
	}
	if !foundAttachment {
		t.Fatalf("expected @hello.txt attachment in prompt")
	}

	// Plan mode blocks mutating tools
	if _, err := r.executeRuntimeTool(context.Background(), config.ModePlan, "write_file", map[string]interface{}{"path": samplePath, "content": "x"}); err == nil {
		t.Fatalf("expected write_file to be blocked in plan mode")
	}
}

type localOllamaStub struct {
	lastToolCount int
	lastSysLen    int
}

func (l *localOllamaStub) Name() string              { return "ollama" }
func (l *localOllamaStub) ModelID() string           { return "qwen2.5-coder:0.5b" }
func (l *localOllamaStub) SupportsNativeTools() bool { return true }
func (l *localOllamaStub) Generate(ctx context.Context, msgs []model.Message, toolDefs []tools.ToolDefinition, opts model.ModelOptions) (*model.Response, error) {
	return l.GenerateStream(ctx, msgs, toolDefs, opts, nil)
}
func (l *localOllamaStub) GenerateStream(ctx context.Context, msgs []model.Message, toolDefs []tools.ToolDefinition, opts model.ModelOptions, onToken func(string)) (*model.Response, error) {
	l.lastToolCount = len(toolDefs)
	if len(msgs) > 0 {
		l.lastSysLen = len(msgs[0].Content)
	}
	if onToken != nil {
		onToken("Hi ")
		onToken("there!")
	}
	return &model.Response{Content: "Hi there!"}, nil
}

func TestOllamaLocalFastPathAndStreaming(t *testing.T) {
	tmpHome := t.TempDir()
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tmpHome)
	defer os.Setenv("HOME", origHome)

	workDir := t.TempDir()
	prov := &localOllamaStub{}
	settings := config.DefaultSettings()
	settings.Provider = "ollama"
	settings.Model = "qwen2.5-coder:0.5b"

	r := NewRunner(workDir, settings, prov, model.NewRegistry(), agent.NewRegistry(), nil)
	var deltas strings.Builder
	r.OnTokenDelta = func(d string) { deltas.WriteString(d) }

	out, err := r.RunTurn(context.Background(), "hey", TurnOptions{})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if out != "Hi there!" {
		t.Fatalf("unexpected out: %q", out)
	}
	if prov.lastToolCount != 0 {
		t.Fatalf("expected 0 tools for conversational local prompt, got %d", prov.lastToolCount)
	}
	if prov.lastSysLen > 300 {
		t.Fatalf("expected compact system prompt <=300 chars, got %d", prov.lastSysLen)
	}
	if !strings.Contains(deltas.String(), "Hi there!") {
		t.Fatalf("expected streamed deltas, got %q", deltas.String())
	}

	// Coding prompt should attach compact 5 tools, not 11+
	_, err = r.RunTurn(context.Background(), "list files in current directory", TurnOptions{})
	if err != nil {
		t.Fatalf("RunTurn coding failed: %v", err)
	}
	if prov.lastToolCount != 5 {
		t.Fatalf("expected 5 compact core tools for local coding prompt, got %d", prov.lastToolCount)
	}
}
