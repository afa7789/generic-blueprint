package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/afa/blueprint/backend/pkg/llm"
)

// searchArgs is the handler argument struct the schema is derived from.
type searchArgs struct {
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}

func searchHandler(context.Context, searchArgs) (string, error) { return "hit", nil }

func searchTool() llm.Tool {
	return llm.Tool{
		Schema: llm.ToolSchema{
			Name:        "search",
			Description: "search the catalog",
			Parameters: llm.JSONSchema{
				Type: "object",
				Properties: map[string]llm.JSONSchema{
					"query": {Type: "string"},
					"limit": {Type: "integer"},
				},
				Required:             []string{"query"},
				AdditionalProperties: boolPtr(false),
			},
		},
		Handler: func(_ context.Context, args json.RawMessage) (string, error) {
			var parsed searchArgs
			if err := json.Unmarshal(args, &parsed); err != nil {
				return "", err
			}
			return "hit:" + parsed.Query, nil
		},
	}
}

func boolPtr(b bool) *bool { return &b }

func TestTool_InvalidArgumentsAreRejectedBeforeTheHandlerRuns(t *testing.T) {
	ran := false
	tool := searchTool()
	tool.Handler = func(_ context.Context, _ json.RawMessage) (string, error) {
		ran = true
		return "ok", nil
	}

	cases := map[string]string{
		"missing required": `{"limit":5}`,
		"wrong type":       `{"query":42}`,
		"extra property":   `{"query":"a","unexpected":1}`,
		"not an object":    `["a"]`,
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			ran = false
			if _, err := tool.Invoke(context.Background(), json.RawMessage(args)); !errors.Is(err, llm.ErrInvalidToolArgs) {
				t.Fatalf("expected ErrInvalidToolArgs, got %v", err)
			}
			if ran {
				t.Fatal("the handler ran despite invalid arguments")
			}
		})
	}

	if _, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"a"}`)); err != nil {
		t.Fatalf("valid arguments were rejected: %v", err)
	}
	if !ran {
		t.Fatal("the handler did not run for valid arguments")
	}
}

func TestCheckToolParity_AcceptsADerivedSchema(t *testing.T) {
	schema, err := llm.HandlerSchema("search", "search the catalog", searchHandler)
	if err != nil {
		t.Fatalf("derive schema: %v", err)
	}
	tool := llm.Tool{Schema: schema, Handler: func(context.Context, json.RawMessage) (string, error) { return "", nil }}
	if err := llm.CheckToolParity(tool.Schema, searchHandler); err != nil {
		t.Fatalf("a derived schema must be in parity: %v", err)
	}
}

func TestCheckToolParity_FailsWhenSchemaDivergesFromHandler(t *testing.T) {
	cases := map[string]func(llm.ToolSchema) llm.ToolSchema{
		"renamed property": func(s llm.ToolSchema) llm.ToolSchema {
			s.Parameters.Properties["q"] = s.Parameters.Properties["query"]
			delete(s.Parameters.Properties, "query")
			return s
		},
		"wrong type": func(s llm.ToolSchema) llm.ToolSchema {
			s.Parameters.Properties["query"] = llm.JSONSchema{Type: "integer"}
			return s
		},
		"missing required": func(s llm.ToolSchema) llm.ToolSchema {
			s.Parameters.Required = nil
			return s
		},
		"extra property": func(s llm.ToolSchema) llm.ToolSchema {
			s.Parameters.Properties["bogus"] = llm.JSONSchema{Type: "string"}
			return s
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Derive a fresh schema per case: Properties is a map and the
			// mutators share it, so reusing one snapshot would leak.
			schema, err := llm.HandlerSchema("search", "search the catalog", searchHandler)
			if err != nil {
				t.Fatalf("derive schema: %v", err)
			}
			if err := llm.CheckToolParity(mutate(schema), searchHandler); err == nil {
				t.Fatalf("parity check passed for a %s schema", name)
			}
		})
	}
}
