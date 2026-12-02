package openai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Ashed2127/tertic/internal/openrouter"
)

func TestFreeClientFailover(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
			return
		}
		var req openrouter.ChatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "gpt-oss-20b" {
			t.Fatalf("expected failover to gpt-oss-20b, got %q", req.Model)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	c := NewFreeClient("", DefaultFreeModel)
	c.BaseURL = srv.URL

	resp, err := c.Chat(openrouter.ChatCompletionRequest{
		Messages: []openrouter.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("expected failover to succeed, got %v", err)
	}
	if resp.Choices[0].Message.Content != "ok" {
		t.Fatalf("unexpected content: %q", resp.Choices[0].Message.Content)
	}
	// Primary model property remains preserved so next turn tries gpt-oss-120b again
	if c.Model != DefaultFreeModel {
		t.Fatalf("expected primary model to remain %q, got %q", DefaultFreeModel, c.Model)
	}
}

func TestNormalizeChatURL(t *testing.T) {
	if got := normalizeChatURL("https://api.cerebras.ai/v1"); got != "https://api.cerebras.ai/v1/chat/completions" {
		t.Fatalf("unexpected url: %s", got)
	}
	if got := normalizeChatURL("https://integrate.api.nvidia.com"); got != "https://integrate.api.nvidia.com/v1/chat/completions" {
		t.Fatalf("unexpected url: %s", got)
	}
}
