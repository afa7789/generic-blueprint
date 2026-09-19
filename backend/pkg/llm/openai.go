package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/afa/blueprint/backend/pkg/httpx"
)

// DefaultOpenAIBaseURL is the production OpenAI endpoint. It is a default, not
// a hardcoded call site: every provider is built from an explicit config, so a
// test or a proxy deployment substitutes BaseURL.
const DefaultOpenAIBaseURL = "https://api.openai.com/v1"

// OpenAIProviderConfig configures an OpenAI-compatible provider. The HTTP
// envelope is injected (so tests substitute httpx.Options.Transport); when
// Client is nil a production envelope with a circuit breaker is built.
type OpenAIProviderConfig struct {
	// Name is the provider ID. Empty means "openai".
	Name string
	// BaseURL is the API root, e.g. https://api.openai.com/v1. Empty means
	// DefaultOpenAIBaseURL.
	BaseURL string
	// APIKey is sent as the Bearer token.
	APIKey string
	// Model is the default model when a Request does not name one.
	Model string
	// AcceptsPII allows the provider to receive requests marked PII.
	AcceptsPII bool
	// Client is the HTTP envelope. Nil builds one with a 45s timeout and
	// breaker threshold 5.
	Client *httpx.Client
	// ClientOptions override the envelope built when Client is nil. Transport
	// here is the seam tests use to replay a recorded provider.
	ClientOptions httpx.Options
}

// OpenAIProvider speaks the OpenAI chat-completions API, including SSE
// streaming. It is the concrete provider behind the blog generator.
type OpenAIProvider struct {
	name       string
	baseURL    string
	apiKey     string
	model      string
	acceptsPII bool
	client     *httpx.Client
}

// NewOpenAIProvider builds a provider. A nil Client builds the production
// envelope; tests inject httpx.Options{Transport: fake}.
func NewOpenAIProvider(cfg OpenAIProviderConfig) *OpenAIProvider {
	name := cfg.Name
	if name == "" {
		name = "openai"
	}
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = DefaultOpenAIBaseURL
	}
	client := cfg.Client
	if client == nil {
		opts := cfg.ClientOptions
		if opts.Name == "" {
			opts.Name = name
		}
		if opts.Timeout <= 0 {
			opts.Timeout = 45 * time.Second
		}
		if opts.Breaker.FailureThreshold == 0 {
			opts.Breaker = httpx.BreakerConfig{FailureThreshold: 5, OpenTimeout: time.Minute}
		}
		client = httpx.New(opts)
	}
	return &OpenAIProvider{
		name:       name,
		baseURL:    baseURL,
		apiKey:     cfg.APIKey,
		model:      cfg.Model,
		acceptsPII: cfg.AcceptsPII,
		client:     client,
	}
}

// ID implements Provider.
func (p *OpenAIProvider) ID() string { return p.name }

// AcceptsPII implements Provider.
func (p *OpenAIProvider) AcceptsPII() bool { return p.acceptsPII }

type openAIMessage struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	ToolCalls []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAIToolCall struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

// chatRequest is the wire payload. ResponseFormat and Stream are only set when
// the caller asked for them, so a plain completion stays a plain completion.
type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []openAIMessage `json:"messages"`
	Temperature    float64         `json:"temperature,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	Tools          []openAITool    `json:"tools,omitempty"`
	ResponseFormat json.RawMessage `json:"response_format,omitempty"`
	Stream         bool            `json:"stream,omitempty"`
	StreamOptions  *streamOptions  `json:"stream_options,omitempty"`
}

type openAITool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string     `json:"name"`
		Description string     `json:"description,omitempty"`
		Parameters  JSONSchema `json:"parameters"`
	} `json:"function"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

func (p *OpenAIProvider) payload(req Request, stream bool) (chatRequest, error) {
	model := req.Model
	if model == "" {
		model = p.model
	}
	msgs := make([]openAIMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		wire := openAIMessage{Role: string(m.Role), Content: m.Content}
		for _, tc := range m.ToolCalls {
			call := openAIToolCall{ID: tc.ID, Type: "function"}
			call.Function.Name = tc.Name
			call.Function.Arguments = string(tc.Arguments)
			wire.ToolCalls = append(wire.ToolCalls, call)
		}
		msgs = append(msgs, wire)
	}
	out := chatRequest{
		Model:       model,
		Messages:    msgs,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
		Stream:      stream,
	}
	if stream {
		out.StreamOptions = &streamOptions{IncludeUsage: true}
	}
	for _, t := range req.Tools {
		var tool openAITool
		tool.Type = "function"
		tool.Function.Name = t.Name
		tool.Function.Description = t.Description
		tool.Function.Parameters = t.Parameters
		out.Tools = append(out.Tools, tool)
	}
	if req.StructuredOutput != nil {
		format, err := json.Marshal(map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "response",
				"strict": true,
				"schema": req.StructuredOutput,
			},
		})
		if err != nil {
			return chatRequest{}, fmt.Errorf("llm: encode response format: %w", err)
		}
		out.ResponseFormat = format
	}
	return out, nil
}

func (p *OpenAIProvider) newRequest(ctx context.Context, req Request, stream bool) (*http.Request, error) {
	payload, err := p.payload(req, stream)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("llm: encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("llm: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	if stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}
	return httpReq, nil
}

// Complete implements Provider.
func (p *OpenAIProvider) Complete(ctx context.Context, req Request) (Response, error) {
	httpReq, err := p.newRequest(ctx, req, false)
	if err != nil {
		return Response{}, err
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, fmt.Errorf("llm: read %s response: %w", p.name, err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return Response{}, fmt.Errorf("llm: %s returned status %d: %s", p.name, resp.StatusCode, truncate(raw, 256))
	}

	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage openAIUsage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Response{}, fmt.Errorf("llm: decode %s response: %w", p.name, err)
	}
	var text string
	if len(parsed.Choices) > 0 {
		text = strings.TrimSpace(parsed.Choices[0].Message.Content)
	}
	model := parsed.Model
	if model == "" {
		model = req.Model
	}
	return Response{
		Provider: p.name,
		Model:    model,
		Output:   text,
		Usage: Usage{
			PromptTokens:     parsed.Usage.PromptTokens,
			CompletionTokens: parsed.Usage.CompletionTokens,
		},
	}, nil
}

// Stream implements Provider. The returned Stream reads the SSE body lazily:
// each Recv blocks on the next line, so a chunk is delivered as soon as the
// provider flushes it. An error after the first token terminates the stream
// with EventError; the provider never resends text.
func (p *OpenAIProvider) Stream(ctx context.Context, req Request) (Stream, error) {
	httpReq, err := p.newRequest(ctx, req, true)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= http.StatusBadRequest {
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("llm: %s returned status %d: %s", p.name, resp.StatusCode, truncate(raw, 256))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var usage Usage
	sawToken := false

	next := func() (Event, error) {
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, ":") {
				continue
			}
			data, ok := strings.CutPrefix(line, "data:")
			if !ok {
				continue
			}
			data = strings.TrimSpace(data)
			if data == "[DONE]" {
				return Event{Type: EventDone, Usage: usage}, nil
			}
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content string `json:"content"`
					} `json:"delta"`
				} `json:"choices"`
				Usage *openAIUsage `json:"usage"`
			}
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				return Event{Type: EventError, Err: fmt.Errorf("llm: decode %s stream: %w", p.name, err)}, nil
			}
			if chunk.Usage != nil {
				usage = Usage{PromptTokens: chunk.Usage.PromptTokens, CompletionTokens: chunk.Usage.CompletionTokens}
			}
			if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
				sawToken = true
				return Event{Type: EventToken, Text: chunk.Choices[0].Delta.Content}, nil
			}
		}
		if err := scanner.Err(); err != nil {
			return Event{Type: EventError, Err: fmt.Errorf("llm: read %s stream: %w", p.name, err)}, nil
		}
		if !sawToken {
			return Event{Type: EventError, Err: fmt.Errorf("llm: %s closed the stream before any token", p.name)}, nil
		}
		return Event{Type: EventDone, Usage: usage}, nil
	}

	return NewEmit(next, resp.Body.Close), nil
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "…"
}
