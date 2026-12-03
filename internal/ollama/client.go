package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Ashed2127/tertic/internal/openrouter"
)

const DefaultHost = "http://localhost:11434"

type LocalModelInfo struct {
	ID          string
	Name        string
	Size        string
	Description string
}

var AvailableLocalModels = []LocalModelInfo{
	{ID: "qwen2.5-coder:0.5b", Name: "Qwen 2.5 Coder 0.5B", Size: "397MB", Description: "Ultra-lightweight, fastest on any phone"},
	{ID: "llama3.2:1b", Name: "Meta Llama 3.2 1B", Size: "1.3GB", Description: "Fast general instruction model for mobile"},
	{ID: "deepseek-coder:1.3b", Name: "DeepSeek Coder 1.3B", Size: "776MB", Description: "Fast code synthesis, low RAM"},
	{ID: "qwen2.5-coder:1.5b", Name: "Qwen 2.5 Coder 1.5B", Size: "986MB", Description: "Balanced speed & accuracy"},
	{ID: "deepseek-r1:1.5b", Name: "DeepSeek R1 1.5B", Size: "1.1GB", Description: "Local reasoning & step-by-step logic"},
	{ID: "gemma:2b", Name: "Google Gemma 2B", Size: "1.7GB", Description: "Google lightweight instruction model"},
	{ID: "qwen2.5-coder:3b", Name: "Qwen 2.5 Coder 3B", Size: "1.9GB", Description: "High accuracy, best for 6GB+ RAM"},
}

type Client struct {
	BaseURL    string
	Model      string
	HTTPClient *http.Client
}

func NewClient(baseURL, model string) *Client {
	if baseURL == "" {
		baseURL = DefaultHost
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Model:   model,
		HTTPClient: &http.Client{
			Timeout: 180 * time.Second,
		},
	}
}

// GetDownloadedModels queries the local Ollama daemon for currently installed models
func GetDownloadedModels(baseURL string) ([]string, error) {
	if baseURL == "" {
		baseURL = DefaultHost
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(strings.TrimRight(baseURL, "/") + "/api/tags")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var data struct {
		Models []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"models"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	var names []string
	for _, m := range data.Models {
		sizeMB := float64(m.Size) / (1024 * 1024)
		if sizeMB >= 1000 {
			names = append(names, fmt.Sprintf("%-30s (%.1f GB)", m.Name, sizeMB/1024))
		} else {
			names = append(names, fmt.Sprintf("%-30s (%.0f MB)", m.Name, sizeMB))
		}
	}
	return names, nil
}

// IsOllamaRunning checks if the Ollama daemon is reachable
func (c *Client) IsOllamaRunning() bool {
	resp, err := c.HTTPClient.Get(c.BaseURL + "/api/tags")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// EnsureOllamaRunning tries to start ollama serve in background if not running
func EnsureOllamaRunning() {
	client := &http.Client{Timeout: 1 * time.Second}
	resp, err := client.Get(DefaultHost + "/api/tags")
	if err == nil && resp.StatusCode == http.StatusOK {
		resp.Body.Close()
		return
	}

	if _, err := exec.LookPath("ollama"); err == nil {
		cmd := exec.Command("ollama", "serve")
		_ = cmd.Start()
		time.Sleep(2 * time.Second)
	}
}

// WarmModel pre-loads the model into RAM with keep_alive so the first prompt has zero cold-start lag.
func WarmModel(baseURL, model string) {
	if model == "" {
		return
	}
	if baseURL == "" {
		baseURL = DefaultHost
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"model":      model,
		"keep_alive": "30m",
	})
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Post(strings.TrimRight(baseURL, "/")+"/api/generate", "application/json", bytes.NewBuffer(payload))
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

// PullModel executes `ollama pull <model>`
func PullModel(model string) error {
	cmd := exec.Command("ollama", "pull", model)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}

// native Ollama /api/chat structs
type ollamaChatMessage struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	ToolCalls []ollamaToolCall `json:"tool_calls,omitempty"`
}

type ollamaToolCall struct {
	Function ollamaToolFunc `json:"function"`
}

type ollamaToolFunc struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type ollamaChatRequest struct {
	Model     string                      `json:"model"`
	Messages  []ollamaChatMessage         `json:"messages"`
	Tools     []openrouter.OpenRouterTool `json:"tools,omitempty"`
	Stream    bool                        `json:"stream"`
	KeepAlive string                      `json:"keep_alive,omitempty"`
	Options   map[string]interface{}      `json:"options,omitempty"`
}

type ollamaStreamChunk struct {
	Message         ollamaChatMessage `json:"message"`
	Done            bool              `json:"done"`
	DoneReason      string            `json:"done_reason,omitempty"`
	PromptEvalCount int               `json:"prompt_eval_count,omitempty"`
	EvalCount       int               `json:"eval_count,omitempty"`
	Error           string            `json:"error,omitempty"`
}

func defaultOllamaOptions() map[string]interface{} {
	numCtx := 4096
	if v, err := strconv.Atoi(os.Getenv("OLLAMA_NUM_CTX")); err == nil && v > 0 {
		numCtx = v
	}
	numPredict := 1024
	if v, err := strconv.Atoi(os.Getenv("OLLAMA_NUM_PREDICT")); err == nil && v > 0 {
		numPredict = v
	}
	threads := runtime.NumCPU()
	if v, err := strconv.Atoi(os.Getenv("OLLAMA_NUM_THREAD")); err == nil && v > 0 {
		threads = v
	}
	return map[string]interface{}{
		"num_ctx":     numCtx,
		"num_predict": numPredict,
		"num_thread":  threads,
	}
}

// Chat sends a non-streaming request via native /api/chat with keep_alive and mobile-tuned options.
func (c *Client) Chat(req openrouter.ChatCompletionRequest) (*openrouter.ChatCompletionResponse, error) {
	return c.StreamChat(context.Background(), req, nil)
}

// StreamChat streams tokens via Ollama's native /api/chat endpoint with keep_alive & tuned CPU options,
// falling back automatically to prompt-based tools if the local model does not support native tools.
func (c *Client) StreamChat(ctx context.Context, req openrouter.ChatCompletionRequest, onToken func(string)) (*openrouter.ChatCompletionResponse, error) {
	req.Model = c.Model
	resp, err := c.doNativeChat(ctx, req, onToken)
	if err != nil && len(req.Tools) > 0 && strings.Contains(strings.ToLower(err.Error()), "does not support tools") {
		reqNoTools := req
		reqNoTools.Tools = nil
		var names []string
		for _, t := range req.Tools {
			names = append(names, t.Function.Name)
		}
		hint := fmt.Sprintf("\nTools (%s). Call with JSON: {\"name\":\"tool\",\"arguments\":{...}}", strings.Join(names, ", "))
		msgsCopy := make([]openrouter.Message, len(req.Messages))
		copy(msgsCopy, req.Messages)
		if len(msgsCopy) > 0 && msgsCopy[0].Role == "system" {
			msgsCopy[0].Content += hint
		}
		reqNoTools.Messages = msgsCopy
		return c.doNativeChat(ctx, reqNoTools, onToken)
	}
	return resp, err
}

func (c *Client) doNativeChat(ctx context.Context, req openrouter.ChatCompletionRequest, onToken func(string)) (*openrouter.ChatCompletionResponse, error) {
	oMsgs := make([]ollamaChatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		var tcs []ollamaToolCall
		for _, tc := range m.ToolCalls {
			rawArgs := json.RawMessage("{}")
			if strings.TrimSpace(tc.Function.Arguments) != "" {
				rawArgs = json.RawMessage(tc.Function.Arguments)
			}
			tcs = append(tcs, ollamaToolCall{
				Function: ollamaToolFunc{
					Name:      tc.Function.Name,
					Arguments: rawArgs,
				},
			})
		}
		oMsgs = append(oMsgs, ollamaChatMessage{
			Role:      m.Role,
			Content:   m.Content,
			ToolCalls: tcs,
		})
	}

	stream := onToken != nil
	nativeReq := ollamaChatRequest{
		Model:     c.Model,
		Messages:  oMsgs,
		Tools:     req.Tools,
		Stream:    stream,
		KeepAlive: "30m",
		Options:   defaultOllamaOptions(),
	}

	reqBytes, err := json.Marshal(nativeReq)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	url := c.BaseURL + "/api/chat"
	httpReq, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(reqBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to build http request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("Ollama connection error (make sure 'ollama serve' is running): %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		var errObj struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(bodyBytes, &errObj)
		if errObj.Error != "" {
			return nil, fmt.Errorf("Ollama error: %s", errObj.Error)
		}
		return nil, fmt.Errorf("Ollama error (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	var fullContent strings.Builder
	var collectedCalls []openrouter.ToolCall
	var promptTokens, evalTokens int
	finishReason := "stop"

	if !stream {
		bodyBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to read response: %w", err)
		}
		var chunk ollamaStreamChunk
		if err := json.Unmarshal(bodyBytes, &chunk); err != nil {
			return nil, fmt.Errorf("failed to parse json response: %w", err)
		}
		if chunk.Error != "" {
			return nil, fmt.Errorf("Ollama error: %s", chunk.Error)
		}
		fullContent.WriteString(chunk.Message.Content)
		collectedCalls = convertOllamaToolCalls(chunk.Message.ToolCalls)
		promptTokens = chunk.PromptEvalCount
		evalTokens = chunk.EvalCount
		if chunk.DoneReason != "" {
			finishReason = chunk.DoneReason
		}
	} else {
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var chunk ollamaStreamChunk
			if err := json.Unmarshal([]byte(line), &chunk); err != nil {
				continue
			}
			if chunk.Error != "" {
				return nil, fmt.Errorf("Ollama error: %s", chunk.Error)
			}
			if chunk.Message.Content != "" {
				fullContent.WriteString(chunk.Message.Content)
				onToken(chunk.Message.Content)
			}
			if len(chunk.Message.ToolCalls) > 0 {
				collectedCalls = append(collectedCalls, convertOllamaToolCalls(chunk.Message.ToolCalls)...)
			}
			if chunk.Done {
				promptTokens = chunk.PromptEvalCount
				evalTokens = chunk.EvalCount
				if chunk.DoneReason != "" {
					finishReason = chunk.DoneReason
				}
			}
		}
		if sErr := scanner.Err(); sErr != nil {
			return nil, fmt.Errorf("ollama stream error: %w", sErr)
		}
	}

	out := &openrouter.ChatCompletionResponse{
		Choices: []struct {
			Message      openrouter.Message `json:"message"`
			FinishReason string             `json:"finish_reason"`
		}{
			{
				Message: openrouter.Message{
					Role:      "assistant",
					Content:   fullContent.String(),
					ToolCalls: collectedCalls,
				},
				FinishReason: finishReason,
			},
		},
		Usage: &openrouter.Usage{
			PromptTokens:     promptTokens,
			CompletionTokens: evalTokens,
			TotalTokens:      promptTokens + evalTokens,
		},
	}
	return out, nil
}

func convertOllamaToolCalls(calls []ollamaToolCall) []openrouter.ToolCall {
	var out []openrouter.ToolCall
	for idx, tc := range calls {
		argsStr := strings.TrimSpace(string(tc.Function.Arguments))
		// Handle if Ollama returned JSON-encoded string vs object
		if strings.HasPrefix(argsStr, `"`) {
			var unq string
			if json.Unmarshal(tc.Function.Arguments, &unq) == nil {
				argsStr = unq
			}
		}
		if argsStr == "" {
			argsStr = "{}"
		}
		out = append(out, openrouter.ToolCall{
			ID:   fmt.Sprintf("call_%d", idx+1),
			Type: "function",
			Function: openrouter.FunctionCall{
				Name:      tc.Function.Name,
				Arguments: argsStr,
			},
		})
	}
	return out
}
