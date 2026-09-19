package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// ToolSchema is the declaration a model receives for one tool.
type ToolSchema struct {
	Name        string
	Description string
	Parameters  JSONSchema
}

// ToolHandler executes a validated tool call. Its args have already been
// checked against the schema before the handler runs.
type ToolHandler func(ctx context.Context, args json.RawMessage) (string, error)

// Tool binds a schema to its handler.
type Tool struct {
	Schema  ToolSchema
	Handler ToolHandler
}

// Invoke validates args against the schema and only then runs the handler. An
// invalid call returns ErrInvalidToolArgs and the handler is never executed.
func (t Tool) Invoke(ctx context.Context, args json.RawMessage) (string, error) {
	if err := ValidateToolArgs(t.Schema, args); err != nil {
		return "", err
	}
	return t.Handler(ctx, args)
}

// ValidateToolArgs checks args against the tool schema: the payload must be a
// JSON object, carry every required property with the declared type, and — when
// the schema forbids them — no additional property.
func ValidateToolArgs(schema ToolSchema, args json.RawMessage) error {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(args, &obj); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrInvalidToolArgs, schema.Name, err)
	}
	for _, name := range schema.Parameters.Required {
		if _, ok := obj[name]; !ok {
			return fmt.Errorf("%w: %s: missing required property %q", ErrInvalidToolArgs, schema.Name, name)
		}
	}
	additionalAllowed := schema.Parameters.AdditionalProperties == nil || *schema.Parameters.AdditionalProperties
	for name, raw := range obj {
		prop, declared := schema.Parameters.Properties[name]
		if !declared {
			if !additionalAllowed {
				return fmt.Errorf("%w: %s: unexpected property %q", ErrInvalidToolArgs, schema.Name, name)
			}
			continue
		}
		if err := validateType(schema.Name, name, prop, raw); err != nil {
			return err
		}
	}
	return nil
}

func validateType(tool, prop string, schema JSONSchema, raw json.RawMessage) error {
	if len(schema.Enum) > 0 {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return fmt.Errorf("%w: %s.%s must be one of %v", ErrInvalidToolArgs, tool, prop, schema.Enum)
		}
		for _, allowed := range schema.Enum {
			if value == allowed {
				return nil
			}
		}
		return fmt.Errorf("%w: %s.%s %q is not one of %v", ErrInvalidToolArgs, tool, prop, value, schema.Enum)
	}
	switch schema.Type {
	case "", "any":
		return nil
	case "string":
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return typeError(tool, prop, "string")
		}
	case "boolean":
		var value bool
		if err := json.Unmarshal(raw, &value); err != nil {
			return typeError(tool, prop, "boolean")
		}
	case "number":
		var value float64
		if err := json.Unmarshal(raw, &value); err != nil {
			return typeError(tool, prop, "number")
		}
	case "integer":
		var value int64
		if err := json.Unmarshal(raw, &value); err != nil {
			return typeError(tool, prop, "integer")
		}
	case "array":
		var value []json.RawMessage
		if err := json.Unmarshal(raw, &value); err != nil {
			return typeError(tool, prop, "array")
		}
	case "object":
		var value map[string]json.RawMessage
		if err := json.Unmarshal(raw, &value); err != nil {
			return typeError(tool, prop, "object")
		}
	}
	return nil
}

func typeError(tool, prop, want string) error {
	return fmt.Errorf("%w: %s.%s must be a %s", ErrInvalidToolArgs, tool, prop, want)
}

// HandlerSchema derives the tool schema from a handler whose signature is
// func(context.Context, T) (string, error). T's exported fields define the
// parameters: the json tag is the property name, a missing `omitempty` marks
// the property required. This is the source of truth the parity check compares
// a declared ToolSchema against.
func HandlerSchema(name, description string, handler any) (ToolSchema, error) {
	params, err := schemaFromHandler(handler)
	if err != nil {
		return ToolSchema{}, err
	}
	return ToolSchema{Name: name, Description: description, Parameters: params}, nil
}

func schemaFromHandler(handler any) (JSONSchema, error) {
	t := reflect.TypeOf(handler)
	if t == nil || t.Kind() != reflect.Func {
		return JSONSchema{}, fmt.Errorf("llm: handler must be a func, got %T", handler)
	}
	if t.NumIn() != 2 || t.NumOut() != 2 {
		return JSONSchema{}, fmt.Errorf("llm: handler must be func(context.Context, T) (string, error)")
	}
	if !t.In(0).Implements(reflect.TypeOf((*context.Context)(nil)).Elem()) {
		return JSONSchema{}, fmt.Errorf("llm: handler first argument must be context.Context")
	}
	args := t.In(1)
	if args.Kind() != reflect.Struct {
		return JSONSchema{}, fmt.Errorf("llm: handler argument must be a struct, got %s", args.Kind())
	}
	schema := JSONSchema{Type: "object", Properties: map[string]JSONSchema{}, AdditionalProperties: boolPtr(false)}
	for i := 0; i < args.NumField(); i++ {
		field := args.Field(i)
		if field.PkgPath != "" { // unexported
			continue
		}
		tag := field.Tag.Get("json")
		parts := strings.Split(tag, ",")
		name := parts[0]
		if name == "" || name == "-" {
			name = field.Name
		}
		optional := false
		for _, opt := range parts[1:] {
			if opt == "omitempty" {
				optional = true
			}
		}
		prop, err := schemaFromType(field.Type)
		if err != nil {
			return JSONSchema{}, fmt.Errorf("llm: field %s: %w", field.Name, err)
		}
		schema.Properties[name] = prop
		if !optional {
			schema.Required = append(schema.Required, name)
		}
	}
	sort.Strings(schema.Required)
	return schema, nil
}

func schemaFromType(t reflect.Type) (JSONSchema, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return JSONSchema{Type: "string"}, nil
	case reflect.Bool:
		return JSONSchema{Type: "boolean"}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return JSONSchema{Type: "integer"}, nil
	case reflect.Float32, reflect.Float64:
		return JSONSchema{Type: "number"}, nil
	case reflect.Slice, reflect.Array:
		item, err := schemaFromType(t.Elem())
		if err != nil {
			return JSONSchema{}, err
		}
		return JSONSchema{Type: "array", Items: &item}, nil
	case reflect.Map, reflect.Struct:
		if t.Kind() == reflect.Struct {
			schema := JSONSchema{Type: "object", Properties: map[string]JSONSchema{}}
			for i := 0; i < t.NumField(); i++ {
				field := t.Field(i)
				if field.PkgPath != "" {
					continue
				}
				name := strings.Split(field.Tag.Get("json"), ",")[0]
				if name == "" || name == "-" {
					name = field.Name
				}
				prop, err := schemaFromType(field.Type)
				if err != nil {
					return JSONSchema{}, err
				}
				schema.Properties[name] = prop
			}
			return schema, nil
		}
		return JSONSchema{Type: "object"}, nil
	default:
		return JSONSchema{}, fmt.Errorf("unsupported type %s", t)
	}
}

// CheckToolParity fails when the declared schema diverges from the typed
// handler that defines the tool's real arguments (func(context.Context, T)
// (string, error)): differing property sets, required lists or types.
func CheckToolParity(schema ToolSchema, handler any) error {
	derived, err := schemaFromHandler(handler)
	if err != nil {
		return err
	}
	declared := schema.Parameters
	if declared.Type != "" && declared.Type != derived.Type {
		return fmt.Errorf("llm: tool %s: schema type %q but handler takes %q", schema.Name, declared.Type, derived.Type)
	}
	for name, want := range derived.Properties {
		got, ok := declared.Properties[name]
		if !ok {
			return fmt.Errorf("llm: tool %s: handler field %q missing from schema", schema.Name, name)
		}
		if got.Type != want.Type {
			return fmt.Errorf("llm: tool %s: property %q is %q in schema but %q in handler", schema.Name, name, got.Type, want.Type)
		}
	}
	for name := range declared.Properties {
		if _, ok := derived.Properties[name]; !ok {
			return fmt.Errorf("llm: tool %s: schema property %q has no handler field", schema.Name, name)
		}
	}
	wantRequired := strings.Join(derived.Required, ",")
	gotRequired := append([]string(nil), declared.Required...)
	sort.Strings(gotRequired)
	if strings.Join(gotRequired, ",") != wantRequired {
		return fmt.Errorf("llm: tool %s: required %v but handler requires %v", schema.Name, gotRequired, derived.Required)
	}
	return nil
}

func boolPtr(b bool) *bool { return &b }
