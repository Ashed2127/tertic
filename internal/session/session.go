package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Ashed2127/tertic/internal/model"
	"github.com/Ashed2127/tertic/internal/openrouter"
)

type SavedSession struct {
	ID        string               `json:"id"`
	ParentID  string               `json:"parent_id,omitempty"`
	Title     string               `json:"title"`
	CreatedAt time.Time            `json:"created_at"`
	UpdatedAt time.Time            `json:"updated_at"`
	Provider  string               `json:"provider"`
	Model     string               `json:"model"`
	Mode      string               `json:"mode,omitempty"`
	Agent     string               `json:"agent,omitempty"`
	WorkDir   string               `json:"work_dir"`
	Usage     model.TokenUsage     `json:"usage,omitempty"`
	History   []openrouter.Message `json:"history"`
}

func GetSessionsDir() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		home = "."
	}
	dir := filepath.Join(home, ".tertic", "sessions")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

func NewSessionID() string {
	return fmt.Sprintf("conv-%d", time.Now().UnixNano()/1e6)
}

// ModelToOpenRouterHistory converts unified model.Message slice to openrouter.Message slice for storage.
func ModelToOpenRouterHistory(msgs []model.Message) []openrouter.Message {
	out := make([]openrouter.Message, 0, len(msgs))
	for _, m := range msgs {
		var tcs []openrouter.ToolCall
		for _, tc := range m.ToolCalls {
			argsBytes, _ := json.Marshal(tc.Arguments)
			tcs = append(tcs, openrouter.ToolCall{
				ID:   tc.ID,
				Type: "function",
				Function: openrouter.FunctionCall{
					Name:      tc.Name,
					Arguments: string(argsBytes),
				},
			})
		}
		out = append(out, openrouter.Message{
			Role:       m.Role,
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
			ToolCalls:  tcs,
		})
	}
	return out
}

// OpenRouterToModelHistory converts stored openrouter.Message slice back to unified model.Message slice.
func OpenRouterToModelHistory(msgs []openrouter.Message) []model.Message {
	out := make([]model.Message, 0, len(msgs))
	for _, m := range msgs {
		var tcs []model.ToolCallRequest
		for _, tc := range m.ToolCalls {
			var args map[string]interface{}
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
			tcs = append(tcs, model.ToolCallRequest{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: args,
			})
		}
		out = append(out, model.Message{
			Role:       m.Role,
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
			ToolCalls:  tcs,
		})
	}
	return out
}

func SaveSession(s *SavedSession) error {
	if s == nil || s.ID == "" {
		return fmt.Errorf("invalid session")
	}
	s.UpdatedAt = time.Now()
	if s.CreatedAt.IsZero() {
		s.CreatedAt = s.UpdatedAt
	}
	if s.Title == "" {
		for _, m := range s.History {
			if m.Role == "user" && m.Content != "" {
				s.Title = strings.TrimSpace(m.Content)
				if i := strings.IndexByte(s.Title, '\n'); i != -1 {
					s.Title = s.Title[:i]
				}
				if len(s.Title) > 48 {
					s.Title = s.Title[:45] + "..."
				}
				break
			}
		}
		if s.Title == "" {
			s.Title = "Session " + s.ID
		}
	}

	path := filepath.Join(GetSessionsDir(), s.ID+".json")
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func LoadSession(id string) (*SavedSession, error) {
	if !strings.HasSuffix(id, ".json") {
		id += ".json"
	}
	path := filepath.Join(GetSessionsDir(), id)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s SavedSession
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func LoadLatestSession() (*SavedSession, error) {
	list, err := ListSessions()
	if err != nil || len(list) == 0 {
		return nil, fmt.Errorf("no existing sessions found")
	}
	return LoadSession(list[0].ID)
}

// LoadLatestForWorkDir finds the most recent session matching workDir, falling back to overall latest.
func LoadLatestForWorkDir(workDir string) (*SavedSession, error) {
	list, err := ListSessions()
	if err != nil || len(list) == 0 {
		return nil, fmt.Errorf("no existing sessions found")
	}
	if workDir != "" {
		for _, s := range list {
			if s.WorkDir == workDir {
				return LoadSession(s.ID)
			}
		}
	}
	return LoadSession(list[0].ID)
}

func ListSessions() ([]SavedSession, error) {
	dir := GetSessionsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var list []SavedSession
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var s SavedSession
		if err := json.Unmarshal(data, &s); err == nil && s.ID != "" {
			list = append(list, s)
		}
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].UpdatedAt.After(list[j].UpdatedAt)
	})

	return list, nil
}

// ForkSession clones an existing session under a new ID and records ParentID.
func ForkSession(src *SavedSession, newID string) *SavedSession {
	if newID == "" {
		newID = NewSessionID()
	}
	histCopy := make([]openrouter.Message, len(src.History))
	copy(histCopy, src.History)
	now := time.Now()
	title := src.Title
	if title != "" && !strings.HasPrefix(title, "[fork]") {
		title = "[fork] " + title
	}
	return &SavedSession{
		ID:        newID,
		ParentID:  src.ID,
		Title:     title,
		CreatedAt: now,
		UpdatedAt: now,
		Provider:  src.Provider,
		Model:     src.Model,
		Mode:      src.Mode,
		Agent:     src.Agent,
		WorkDir:   src.WorkDir,
		Usage:     src.Usage,
		History:   histCopy,
	}
}

// DeleteSession deletes a saved session JSON file.
func DeleteSession(id string) error {
	if !strings.HasSuffix(id, ".json") {
		id += ".json"
	}
	return os.Remove(filepath.Join(GetSessionsDir(), id))
}

// CleanOldSessions deletes all but the keepLatest most recently updated sessions.
func CleanOldSessions(keepLatest int) (int, error) {
	list, err := ListSessions()
	if err != nil {
		return 0, err
	}
	if keepLatest < 0 {
		keepLatest = 0
	}
	removed := 0
	for i := keepLatest; i < len(list); i++ {
		if err := DeleteSession(list[i].ID); err == nil {
			removed++
		}
	}
	return removed, nil
}
