package session

import (
	"os"
	"testing"
	"time"

	"github.com/Ashed2127/tertic/internal/model"
	"github.com/Ashed2127/tertic/internal/openrouter"
)

func TestSessionSaveLoadList(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "tertic_sessions_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	origHome := os.Getenv("HOME")
	os.Setenv("HOME", tempDir)
	defer os.Setenv("HOME", origHome)

	s := &SavedSession{
		ID:        "test-session-123",
		Provider:  "openrouter",
		Model:     "nvidia/nemotron-3.5-lightning:free",
		Mode:      "auto",
		WorkDir:   "/tmp",
		CreatedAt: time.Now(),
		History: []openrouter.Message{
			{Role: "user", Content: "Hello test session"},
			{Role: "assistant", Content: "Hi there!"},
		},
	}

	if err := SaveSession(s); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	loaded, err := LoadSession("test-session-123")
	if err != nil {
		t.Fatalf("LoadSession failed: %v", err)
	}
	if loaded.Title != "Hello test session" {
		t.Errorf("expected title 'Hello test session', got '%s'", loaded.Title)
	}
	if len(loaded.History) != 2 {
		t.Errorf("expected 2 messages, got %d", len(loaded.History))
	}

	forked := ForkSession(loaded, "forked-1")
	if forked.ParentID != "test-session-123" || len(forked.History) != 2 {
		t.Fatalf("unexpected forked session: %+v", forked)
	}
	if err := SaveSession(forked); err != nil {
		t.Fatalf("SaveSession fork failed: %v", err)
	}

	list, err := ListSessions()
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(list))
	}

	latest, err := LoadLatestForWorkDir("/tmp")
	if err != nil {
		t.Fatalf("LoadLatestForWorkDir failed: %v", err)
	}
	if latest.ID != "forked-1" {
		t.Errorf("expected latest id forked-1, got %s", latest.ID)
	}

	removed, err := CleanOldSessions(1)
	if err != nil || removed != 1 {
		t.Fatalf("expected 1 removed session, got %d (err=%v)", removed, err)
	}

	modelHist := OpenRouterToModelHistory(s.History)
	roundTrip := ModelToOpenRouterHistory([]model.Message(modelHist))
	if len(roundTrip) != 2 || roundTrip[0].Content != "Hello test session" {
		t.Fatalf("history round-trip mismatch: %+v", roundTrip)
	}
}
