package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ashed2127/tertic/internal/openrouter"
	"github.com/Ashed2127/tertic/internal/tools"
)

func TestOllamaToolsFallbackAndStreaming(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ollamaChatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.KeepAlive != "30m" {
			t.Fatalf("expected keep_alive 30m, got %q", req.KeepAlive)
		}
		if calls.Add(1) == 1 {
			if len(req.Tools) == 0 {
				t.Fatalf("expected tools in initial request")
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"registry.ollama.ai/library/gemma:2b does not support tools"}`))
			return
		}
		if len(req.Tools) != 0 {
			t.Fatalf("expected tools stripped on fallback")
		}
		_, _ = w.Write([]byte("{\"message\":{\"role\":\"assistant\",\"content\":\"hello \"},\"done\":false}\n" +
			"{\"message\":{\"role\":\"assistant\",\"content\":\"world\"},\"done\":true,\"prompt_eval_count\":12,\"eval_count\":4}\n"))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "gemma:2b")
	var streamed strings.Builder
	resp, err := c.StreamChat(context.Background(), openrouter.ChatCompletionRequest{
		Messages: []openrouter.Message{{Role: "system", Content: "sys"}, {Role: "user", Content: "hi"}},
		Tools:    openrouter.ConvertToolDefinitions(tools.GetToolDefinitions()[:1]),
	}, func(tok string) {
		streamed.WriteString(tok)
	})
	if err != nil {
		t.Fatalf("expected fallback streaming to succeed, got %v", err)
	}
	if streamed.String() != "hello world" {
		t.Fatalf("expected streamed 'hello world', got %q", streamed.String())
	}
	if resp.Choices[0].Message.Content != "hello world" {
		t.Fatalf("unexpected content: %q", resp.Choices[0].Message.Content)
	}
	if resp.Usage == nil || resp.Usage.TotalTokens != 16 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
}
