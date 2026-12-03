package model

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Ashed2127/tertic/internal/gemini"
	"github.com/Ashed2127/tertic/internal/groq"
	"github.com/Ashed2127/tertic/internal/mistral"
	"github.com/Ashed2127/tertic/internal/ollama"
	"github.com/Ashed2127/tertic/internal/openai"
	"github.com/Ashed2127/tertic/internal/openrouter"
	"github.com/Ashed2127/tertic/internal/tools"
)

// Message is a unified chat message across model providers
type Message struct {
	Role       string            `json:"role"` // system, user, assistant, tool
	Content    string            `json:"content"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCallRequest `json:"tool_calls,omitempty"`
}

// ToolCallRequest represents a requested tool invocation
type ToolCallRequest struct {
	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

// ModelOptions represents per-invocation or per-agent configuration
type ModelOptions struct {
	Temperature float64       `json:"temperature,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Timeout     time.Duration `json:"timeout,omitempty"`
	Effort      string        `json:"effort,omitempty"`
}

// TokenUsage reports token consumption for a response.
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Response is the unified model output
type Response struct {
	Content      string            `json:"content"`
	ToolCalls    []ToolCallRequest `json:"tool_calls,omitempty"`
	FinishReason string            `json:"finish_reason,omitempty"`
	Usage        TokenUsage        `json:"usage,omitempty"`
}

// Provider is the modular interface implemented by all model backends
type Provider interface {
	Name() string
	ModelID() string
	Generate(ctx context.Context, messages []Message, toolDefs []tools.ToolDefinition, opts ModelOptions) (*Response, error)
	SupportsNativeTools() bool
}

// StreamingProvider is an optional interface for providers supporting live token streaming.
type StreamingProvider interface {
	Provider
	GenerateStream(ctx context.Context, messages []Message, toolDefs []tools.ToolDefinition, opts ModelOptions, onToken func(string)) (*Response, error)
}

// chatBackend abstracts any OpenAI-compatible chat client (OpenRouter, Ollama, Groq, Mistral).
type chatBackend interface {
	Chat(req openrouter.ChatCompletionRequest) (*openrouter.ChatCompletionResponse, error)
}

type openAICompatProvider struct {
	providerName string
	model        string
	backend      chatBackend
}

func (p *openAICompatProvider) Name() string              { return p.providerName }
func (p *openAICompatProvider) ModelID() string           { return p.model }
func (p *openAICompatProvider) SupportsNativeTools() bool { return true }

func toOpenRouterRequest(modelID string, messages []Message, toolDefs []tools.ToolDefinition) openrouter.ChatCompletionRequest {
	var orMsgs []openrouter.Message
	for _, m := range messages {
		var tcs []openrouter.ToolCall
		for _, tc := range m.ToolCalls {
			argsBytes, _ := tools.MarshalJSON(tc.Arguments)
			tcs = append(tcs, openrouter.ToolCall{
				ID:   tc.ID,
				Type: "function",
				Function: openrouter.FunctionCall{
					Name:      tc.Name,
					Arguments: string(argsBytes),
				},
			})
		}
		orMsgs = append(orMsgs, openrouter.Message{
			Role:       m.Role,
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
			ToolCalls:  tcs,
		})
	}

	req := openrouter.ChatCompletionRequest{
		Model:    modelID,
		Messages: orMsgs,
	}
	if len(toolDefs) > 0 {
		req.Tools = openrouter.ConvertToolDefinitions(toolDefs)
	}
	return req
}

func fromOpenRouterResponse(providerName string, resp *openrouter.ChatCompletionResponse) (*Response, error) {
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("no response choices returned from %s", providerName)
	}
	choice := resp.Choices[0]
	res := &Response{
		Content:      choice.Message.Content,
		FinishReason: choice.FinishReason,
	}
	if resp.Usage != nil {
		res.Usage = TokenUsage{
			PromptTokens:     resp.Usage.PromptTokens,
			CompletionTokens: resp.Usage.CompletionTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		}
	}
	for _, tc := range choice.Message.ToolCalls {
		var args map[string]interface{}
		_ = tools.UnmarshalJSON([]byte(tc.Function.Arguments), &args)
		res.ToolCalls = append(res.ToolCalls, ToolCallRequest{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: args,
		})
	}
	return res, nil
}

func (p *openAICompatProvider) Generate(ctx context.Context, messages []Message, toolDefs []tools.ToolDefinition, opts ModelOptions) (*Response, error) {
	req := toOpenRouterRequest(p.model, messages, toolDefs)
	resp, err := p.backend.Chat(req)
	if err != nil {
		return nil, err
	}
	return fromOpenRouterResponse(p.providerName, resp)
}

// OpenAIFreeProvider wraps OVHcloud's keyless OpenAI-compatible free endpoint (gpt-oss-120b, gpt-oss-20b, etc.).
type OpenAIFreeProvider struct{ *openAICompatProvider }

func NewOpenAIFreeProvider(apiKey, model string) *OpenAIFreeProvider {
	if model == "" {
		model = openai.DefaultFreeModel
	}
	return &OpenAIFreeProvider{
		openAICompatProvider: &openAICompatProvider{
			providerName: "openai-free",
			model:        model,
			backend:      openai.NewFreeClient(apiKey, model),
		},
	}
}

// NewNvidiaProvider wraps NVIDIA NIM's free OpenAI-compatible endpoint (build.nvidia.com).
func NewNvidiaProvider(apiKey, model string) *OpenAIProvider {
	if model == "" {
		model = openai.DefaultNIMModel
	}
	return &OpenAIProvider{
		openAICompatProvider: &openAICompatProvider{
			providerName: "nvidia",
			model:        model,
			backend:      openai.NewClient(openai.NvidiaNIMBaseURL, apiKey, model),
		},
	}
}

// OpenAIProvider wraps OpenAI or any custom OpenAI-compatible API endpoint.
type OpenAIProvider struct{ *openAICompatProvider }

func NewOpenAIProvider(baseURL, apiKey, model string) *OpenAIProvider {
	if model == "" {
		model = openai.DefaultOpenAIModel
	}
	return &OpenAIProvider{
		openAICompatProvider: &openAICompatProvider{
			providerName: "openai",
			model:        model,
			backend:      openai.NewClient(baseURL, apiKey, model),
		},
	}
}

// OpenRouterProvider wraps OpenRouter API
type OpenRouterProvider struct{ *openAICompatProvider }

func NewOpenRouterProvider(apiKey, model string) *OpenRouterProvider {
	if model == "" {
		model = openrouter.DefaultModel
	}
	return &OpenRouterProvider{
		openAICompatProvider: &openAICompatProvider{
			providerName: "openrouter",
			model:        model,
			backend:      openrouter.NewClient(apiKey, model),
		},
	}
}

// OllamaProvider wraps local Ollama models with native streaming support.
type OllamaProvider struct {
	*openAICompatProvider
	olClient *ollama.Client
}

func NewOllamaProvider(baseURL, model string) *OllamaProvider {
	if baseURL == "" {
		baseURL = ollama.DefaultHost
	}
	c := ollama.NewClient(baseURL, model)
	return &OllamaProvider{
		openAICompatProvider: &openAICompatProvider{
			providerName: "ollama",
			model:        model,
			backend:      c,
		},
		olClient: c,
	}
}

func (p *OllamaProvider) GenerateStream(ctx context.Context, messages []Message, toolDefs []tools.ToolDefinition, opts ModelOptions, onToken func(string)) (*Response, error) {
	req := toOpenRouterRequest(p.model, messages, toolDefs)
	resp, err := p.olClient.StreamChat(ctx, req, onToken)
	if err != nil {
		return nil, err
	}
	return fromOpenRouterResponse(p.providerName, resp)
}

// GroqProvider wraps Groq Cloud API
type GroqProvider struct{ *openAICompatProvider }

func NewGroqProvider(apiKey, model string) *GroqProvider {
	if model == "" {
		model = groq.DefaultModel
	}
	return &GroqProvider{
		openAICompatProvider: &openAICompatProvider{
			providerName: "groq",
			model:        model,
			backend:      groq.NewClient(apiKey, model),
		},
	}
}

// MistralProvider wraps Mistral AI API
type MistralProvider struct{ *openAICompatProvider }

func NewMistralProvider(apiKey, model string) *MistralProvider {
	if model == "" {
		model = mistral.DefaultModel
	}
	return &MistralProvider{
		openAICompatProvider: &openAICompatProvider{
			providerName: "mistral",
			model:        model,
			backend:      mistral.NewClient(apiKey, model),
		},
	}
}

// GeminiProvider wraps Google Gemini API
type GeminiProvider struct {
	client *gemini.Client
	model  string
}

func NewGeminiProvider(apiKey, model string) *GeminiProvider {
	if model == "" {
		model = gemini.DefaultModel
	}
	return &GeminiProvider{
		client: gemini.NewClient(apiKey, model),
		model:  model,
	}
}

func (p *GeminiProvider) Name() string              { return "gemini" }
func (p *GeminiProvider) ModelID() string           { return p.model }
func (p *GeminiProvider) SupportsNativeTools() bool { return true }

func (p *GeminiProvider) Generate(ctx context.Context, messages []Message, toolDefs []tools.ToolDefinition, opts ModelOptions) (*Response, error) {
	var gemContents []gemini.Content
	var systemText string

	for _, m := range messages {
		if m.Role == "system" {
			systemText += m.Content + "\n"
			continue
		}

		var parts []gemini.Part
		if m.Content != "" {
			parts = append(parts, gemini.Part{Text: m.Content})
		}
		for _, tc := range m.ToolCalls {
			parts = append(parts, gemini.Part{
				FunctionCall: &gemini.FunctionCall{
					ID:   tc.ID,
					Name: tc.Name,
					Args: tc.Arguments,
				},
			})
		}

		role := m.Role
		if role == "assistant" {
			role = "model"
		}
		if role == "tool" {
			role = "user"
			parts = []gemini.Part{{
				FunctionResponse: &gemini.FunctionResponse{
					Name:     m.ToolCallID,
					Response: map[string]interface{}{"result": m.Content},
				},
			}}
		}

		gemContents = append(gemContents, gemini.Content{
			Role:  role,
			Parts: parts,
		})
	}

	req := gemini.GenerateContentRequest{
		Contents: gemContents,
	}
	if strings.TrimSpace(systemText) != "" {
		req.SystemInstruction = &gemini.SystemInstruction{
			Parts: []gemini.Part{{Text: strings.TrimSpace(systemText)}},
		}
	}
	if len(toolDefs) > 0 {
		req.Tools = []gemini.ToolDeclarationWrapper{
			{FunctionDeclarations: toolDefs},
		}
	}

	resp, err := p.client.Generate(req)
	if err != nil {
		return nil, err
	}
	if len(resp.Candidates) == 0 {
		return nil, fmt.Errorf("no candidates returned from gemini")
	}

	cand := resp.Candidates[0]
	res := &Response{}

	for _, part := range cand.Content.Parts {
		if part.Text != "" {
			res.Content += part.Text
		}
		if part.FunctionCall != nil {
			res.ToolCalls = append(res.ToolCalls, ToolCallRequest{
				ID:        part.FunctionCall.ID,
				Name:      part.FunctionCall.Name,
				Arguments: part.FunctionCall.Args,
			})
		}
	}

	return res, nil
}

// Registry maintains active model providers
type Registry struct {
	providers map[string]Provider
	defaultP  Provider
}

func NewRegistry() *Registry {
	return &Registry{
		providers: make(map[string]Provider),
	}
}

func (r *Registry) Register(name string, p Provider) {
	r.providers[name] = p
	if r.defaultP == nil {
		r.defaultP = p
	}
}

func (r *Registry) SetDefault(p Provider) {
	r.defaultP = p
}

func (r *Registry) Get(name string) (Provider, error) {
	if p, ok := r.providers[name]; ok {
		return p, nil
	}
	if r.defaultP != nil {
		return r.defaultP, nil
	}
	return nil, fmt.Errorf("no model provider configured for %s", name)
}

func (r *Registry) List() []string {
	var list []string
	for k, p := range r.providers {
		list = append(list, fmt.Sprintf("%s (%s - %s)", k, p.Name(), p.ModelID()))
	}
	return list
}
