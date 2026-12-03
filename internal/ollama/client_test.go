package ollama

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Ashed2127/tertic/internal/openrouter"
	"github.com/Ashed2127/tertic/internal/tools"
)

func TestOllamaToolsFallback(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req openrouter.ChatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if calls.Add(1) == 1 {
			if len(req.Tools) == 0 {
				t.Fatalf("expected tools in initial request")
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"registry.ollama.ai/library/gemma:2b does not support tools","code":400}}`))
			return
		}
		if len(req.Tools) != 0 {
			t.Fatalf("expected tools stripped on fallback")
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "gemma:2b")
	resp, err := c.Chat(openrouter.ChatCompletionRequest{
		Messages: []openrouter.Message{{Role: "system", Content: "sys"}, {Role: "user", Content: "hi"}},
		Tools:    openrouter.ConvertToolDefinitions(tools.GetToolDefinitions()[:1]),
	})
	if err != nil {
		t.Fatalf("expected fallback to succeed, got %v", err)
	}
	if resp.Choices[0].Message.Content != "ok" {
		t.Fatalf("unexpected content: %q", resp.Choices[0].Message.Content)
	}
}
