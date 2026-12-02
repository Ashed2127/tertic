package openai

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
	// FreeKeylessBaseURL is OVHcloud AI Endpoints' anonymous gateway (strictly rate-limited without key).
	FreeKeylessBaseURL = "https://oai.endpoints.kepler.ai.cloud.ovh.net/v1/chat/completions"
	NvidiaNIMBaseURL   = "https://integrate.api.nvidia.com/v1/chat/completions"
	DefaultOpenAIBase  = "https://api.openai.com/v1/chat/completions"
	DefaultFreeModel   = "gpt-oss-120b"
	DefaultNIMModel    = "openai/gpt-oss-120b"
	DefaultOpenAIModel = "gpt-4o-mini"
)

// FallbackFreeModels rotates across OVHcloud's keyless free models (including OpenAI gpt-oss-120b & gpt-oss-20b)
// when an individual model hits per-model anonymous rate limits (2 RPM per IP per model).
var FallbackFreeModels = []string{
	"gpt-oss-120b",
	"gpt-oss-20b",
	"Qwen3.5-397B-A17B",
	"DeepSeek-V4.1-Flash-1017",
	"Qwen3.6-27B",
	"Meta-Llama-3_3-70B-Instruct",
	"Mistral-Small-3.2-24B-Instruct-2506",
}

// Client talks to any OpenAI-compatible /v1/chat/completions endpoint,
// including the built-in keyless OVHcloud free OpenAI model gateway.
type Client struct {
	BaseURL      string
	APIKey       string
	Model        string
	EnableFreeFB bool
	HTTPClient   *http.Client
}

// NewFreeClient creates a keyless client targeting OVHcloud AI Endpoints with OpenAI gpt-oss-120b default and failover.
func NewFreeClient(apiKey, model string) *Client {
	if model == "" {
		model = DefaultFreeModel
	}
	return &Client{
		BaseURL:      FreeKeylessBaseURL,
		APIKey:       strings.TrimSpace(apiKey),
		Model:        model,
		EnableFreeFB: true,
		HTTPClient: &http.Client{
			Timeout: 120 * time.Second,
		},
	}
}

// NewClient creates a standard OpenAI-compatible client for custom endpoints or official OpenAI.
func NewClient(baseURL, apiKey, model string) *Client {
	url := normalizeChatURL(baseURL)
	if model == "" {
		model = DefaultOpenAIModel
	}
	return &Client{
		BaseURL:      url,
		APIKey:       strings.TrimSpace(apiKey),
		Model:        model,
		EnableFreeFB: false,
		HTTPClient: &http.Client{
			Timeout: 120 * time.Second,
		},
	}
}

func normalizeChatURL(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u == "" {
		return DefaultOpenAIBase
	}
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	if strings.HasSuffix(u, "/v1") || strings.HasSuffix(u, "/inference") {
		return u + "/chat/completions"
	}
	return u + "/v1/chat/completions"
}

func (c *Client) Chat(req openrouter.ChatCompletionRequest) (*openrouter.ChatCompletionResponse, error) {
	candidates := []string{c.Model}
	if c.EnableFreeFB {
		for _, m := range FallbackFreeModels {
			if m != c.Model {
				candidates = append(candidates, m)
			}
		}
	}

	var lastErr error
	for idx, modelToTry := range candidates {
		req.Model = modelToTry

		reqBytes, err := json.Marshal(req)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request: %w", err)
		}

		httpReq, err := http.NewRequest("POST", c.BaseURL, bytes.NewBuffer(reqBytes))
		if err != nil {
			return nil, fmt.Errorf("failed to build http request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if c.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
		}

		resp, err := c.HTTPClient.Do(httpReq)
		if err != nil {
			lastErr = fmt.Errorf("openai http request failed: %w", err)
			if idx < len(candidates)-1 {
				continue
			}
			return nil, lastErr
		}

		bodyBytes, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = fmt.Errorf("failed to read response body: %w", err)
			if idx < len(candidates)-1 {
				continue
			}
			return nil, lastErr
		}

		// Handle non-OpenAI-shaped gateway error payloads (e.g., {"message":"API rate limit exceeded"})
		var gatewayErr struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(bodyBytes, &gatewayErr)

		var chatResp openrouter.ChatCompletionResponse
		if err := json.Unmarshal(bodyBytes, &chatResp); err != nil {
			lastErr = fmt.Errorf("failed to parse json response (status %d): %w", resp.StatusCode, err)
			if idx < len(candidates)-1 {
				continue
			}
			return nil, lastErr
		}

		if chatResp.Error != nil {
			lastErr = fmt.Errorf("API error: %s (code %s)", chatResp.Error.Message, chatResp.Error.Code)
			if shouldFailover(resp.StatusCode, chatResp.Error.Code.Int(), chatResp.Error.Message) && idx < len(candidates)-1 {
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode >= 400 {
			msg := gatewayErr.Message
			if msg == "" {
				msg = strings.TrimSpace(string(bodyBytes))
			}
			lastErr = fmt.Errorf("API error (HTTP %d): %s", resp.StatusCode, msg)
			if shouldFailover(resp.StatusCode, resp.StatusCode, msg) && idx < len(candidates)-1 {
				continue
			}
			return nil, lastErr
		}

		if len(chatResp.Choices) == 0 {
			lastErr = fmt.Errorf("no choices returned from model %s", modelToTry)
			if idx < len(candidates)-1 {
				continue
			}
			return nil, lastErr
		}

		return &chatResp, nil
	}

	return nil, lastErr
}

func shouldFailover(httpCode, apiCode int, msg string) bool {
	if httpCode == 429 || httpCode == 404 || httpCode == 503 || httpCode == 502 {
		return true
	}
	if apiCode == 429 || apiCode == 404 || apiCode == 400 {
		return true
	}
	low := strings.ToLower(msg)
	return strings.Contains(low, "rate limit") || strings.Contains(low, "rate-limit") || strings.Contains(low, "overloaded") || strings.Contains(low, "not found")
}
