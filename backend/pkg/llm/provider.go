// Package llm is the provider-agnostic LLM layer: a Provider contract, a
// multi-provider Orchestrator (ordered fallback, PII routing, per-provider
// retry), streaming with a token/done/error protocol, usage and cost
// accounting, per-feature configuration with DB overrides, moderated chat
// sessions, and tool-use validation with schema parity.
//
// The package owns no global state: every collaborator (providers, stores,
// clock) is injected through an explicit configuration struct, so tests can
// substitute fakes and two consumers can coexist in one process.
package llm

import "context"

// Role identifies who produced a chat message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one turn of a chat request.
type Message struct {
	Role    Role
	Content string
	// ToolCalls is set on assistant turns that asked to run a tool.
	ToolCalls []ToolCall
}

// ToolCall is a model request to invoke a tool with JSON arguments.
type ToolCall struct {
	ID        string
	Name      string
	Arguments []byte
}

// Request is one completion request. PII marks a request whose payload carries
// personal data: the Orchestrator never routes it to a provider that does not
// accept PII.
type Request struct {
	// UserID is attributed to the accounted call.
	UserID   string
	Feature  string
	Model    string
	Messages []Message
	Tools    []ToolSchema
	// StructuredOutput, when set, asks the provider for a JSON object matching
	// the schema. The provider maps it to its own structured-output mechanism.
	StructuredOutput *JSONSchema
	Temperature      float64
	MaxTokens        int
	PII              bool
}

// Usage is the token consumption of one completion.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
}

// Total is the billable token count.
func (u Usage) Total() int { return u.PromptTokens + u.CompletionTokens }

// Response is one provider answer together with the provider that produced it
// and its consumption.
type Response struct {
	Provider string
	Model    string
	Output   string
	Usage    Usage
}

// Provider is a single LLM backend. Implementations must be safe for
// concurrent use.
type Provider interface {
	// ID is the stable identifier used in routing and usage records.
	ID() string
	// AcceptsPII reports whether the provider may receive personal data.
	AcceptsPII() bool
	// Complete runs a non-streaming completion.
	Complete(ctx context.Context, req Request) (Response, error)
	// Stream opens a streaming completion. Failure to open the stream is
	// returned here; failures after the first event surface on the Stream.
	Stream(ctx context.Context, req Request) (Stream, error)
}
