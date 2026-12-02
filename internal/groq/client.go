package groq

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Ashed2127/tertic/internal/openrouter"
)

const (
	DefaultModel = "openai/gpt-oss-120b"
	APIBaseURL   = "https://api.groq.com/openai/v1/chat/completions"
)

// FallbackModels rotates across Groq free-tier models when one hits per-model TPM/TPD limits.
var FallbackModels = []string{
	"openai/gpt-oss-120b",
	"openai/gpt-oss-20b",
	"llama-3.3-70b-versatile",
	"llama-3.1-8b-instant",
}

// Client handles requests to Groq Cloud (Free tier, no credit card required)
type Client struct {
	APIKey     string
	Model      string
	BaseURL    string
	HTTPClient *http.Client
}

func NewClient(apiKey string, model string) *Client {
	if model == "" {
		model = DefaultModel
	}
	return &Client{
		APIKey:  apiKey,
		Model:   model,
		BaseURL: APIBaseURL,
		HTTPClient: &http.Client{
			Timeout: 120 * time.Second,
		},
	}
}

func (c *Client) Chat(req openrouter.ChatCompletionRequest) (*openrouter.ChatCompletionResponse, error) {
	candidates := []string{c.Model}
	for _, m := range FallbackModels {
		if m != c.Model {
			candidates = append(candidates, m)
		}
	}

	url := c.BaseURL
	if url == "" {
		url = APIBaseURL
	}

	var lastErr error
	for idx, modelToTry := range candidates {
		req.Model = modelToTry

		reqBytes, err := json.Marshal(req)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request: %w", err)
		}

		httpReq, err := http.NewRequest("POST", url, bytes.NewBuffer(reqBytes))
		if err != nil {
			return nil, fmt.Errorf("failed to build http request: %w", err)
		}

		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)

		resp, err := c.HTTPClient.Do(httpReq)
		if err != nil {
			lastErr = fmt.Errorf("groq http request failed: %w", err)
			continue
		}

		bodyBytes, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = fmt.Errorf("failed to read groq response body: %w", err)
			continue
		}

		var chatResp openrouter.ChatCompletionResponse
		if err := json.Unmarshal(bodyBytes, &chatResp); err != nil {
			lastErr = fmt.Errorf("failed to parse groq response (HTTP %d): %w", resp.StatusCode, err)
			continue
		}

		if chatResp.Error != nil {
			lastErr = fmt.Errorf("Groq API error: %s (code %s)", chatResp.Error.Message, chatResp.Error.Code)
			low := strings.ToLower(chatResp.Error.Message)
			if (resp.StatusCode == 429 || resp.StatusCode == 404 || chatResp.Error.Code.Int() == 429 || strings.Contains(low, "rate") || strings.Contains(low, "limit")) && idx < len(candidates)-1 {
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode >= 400 {
			lastErr = fmt.Errorf("Groq API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
			if (resp.StatusCode == 429 || resp.StatusCode == 404 || resp.StatusCode >= 500) && idx < len(candidates)-1 {
				continue
			}
			return nil, lastErr
		}

		if len(chatResp.Choices) == 0 {
			lastErr = fmt.Errorf("no choices returned from Groq API")
			continue
		}

		return &chatResp, nil
	}

	return nil, lastErr
}
