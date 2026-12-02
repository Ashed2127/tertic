package groq

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Ashed2127/tertic/internal/openrouter"
)

func TestNewClient(t *testing.T) {
	c := NewClient("test-key", "")
	if c.Model != DefaultModel {
		t.Errorf("expected %s, got %s", DefaultModel, c.Model)
	}
}

func TestGroqFailoverOn429(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"Rate limit reached","code":429}}`))
			return
		}
		var req openrouter.ChatCompletionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "openai/gpt-oss-20b" {
			t.Fatalf("expected failover to openai/gpt-oss-20b, got %q", req.Model)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	c := NewClient("test-key", DefaultModel)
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
}

func TestGroqStringErrorCode401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Invalid API Key","type":"invalid_request_error","code":"invalid_api_key"}}`))
	}))
	defer srv.Close()

	c := NewClient("bad", DefaultModel)
	c.BaseURL = srv.URL

	_, err := c.Chat(openrouter.ChatCompletionRequest{
		Messages: []openrouter.Message{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatalf("expected error")
	}
	if got := err.Error(); got != "Groq API error: Invalid API Key (code invalid_api_key)" {
		t.Fatalf("unexpected error string: %q", got)
	}
}
