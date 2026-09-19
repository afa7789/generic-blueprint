package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/llm"
)

// The tool catalog the assistant ships with. Every tool declares its schema
// literally and binds a typed handler whose argument struct is the source of
// truth the parity test compares the declaration against
// (llm.CheckToolParity), so the model's arguments and the Go type cannot drift
// apart unnoticed.

// listBlogPostsArgs are the arguments of list_blog_posts. Both fields are
// optional.
type listBlogPostsArgs struct {
	Status string `json:"status,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// deleteBlogPostArgs are the arguments of delete_blog_post.
type deleteBlogPostArgs struct {
	ID string `json:"id"`
}

// blogToolset binds the blog repository to the assistant's blog tools. Its
// methods have the signature the parity check understands:
// func(context.Context, T) (string, error).
type blogToolset struct {
	posts domain.BlogRepository
}

// ListBlogPosts renders a compact line per post: the caller is a model reading
// text, not a table.
func (s blogToolset) ListBlogPosts(ctx context.Context, args listBlogPostsArgs) (string, error) {
	limit := args.Limit
	if limit <= 0 || limit > maxBlogPostsPerCall {
		limit = maxBlogPostsPerCall
	}
	posts, total, err := s.posts.List(ctx, args.Status, 0, limit)
	if err != nil {
		return "", err
	}
	if len(posts) == 0 {
		return fmt.Sprintf("no blog posts (total %d)", total), nil
	}

	var out strings.Builder
	fmt.Fprintf(&out, "%d of %d blog post(s):\n", len(posts), total)
	for _, post := range posts {
		fmt.Fprintf(&out, "- %s [%s] %q\n", post.ID, post.Status, post.Title)
	}
	return out.String(), nil
}

// DeleteBlogPost removes a post by id. It is destructive and therefore only
// runs after the user confirms the proposal the envelope made.
func (s blogToolset) DeleteBlogPost(ctx context.Context, args deleteBlogPostArgs) (string, error) {
	if err := s.posts.Delete(ctx, args.ID); err != nil {
		return "", err
	}
	return "deleted blog post " + args.ID, nil
}

// maxBlogPostsPerCall caps how many posts one listing hands to the model.
const maxBlogPostsPerCall = 20

// NewBlogAssistantTools is the blog catalog: a read tool for staff and a
// destructive delete reserved to admins.
func NewBlogAssistantTools(posts domain.BlogRepository) []AssistantTool {
	set := blogToolset{posts: posts}
	return []AssistantTool{
		{
			Tool: llm.Tool{
				Schema: llm.ToolSchema{
					Name:        "list_blog_posts",
					Description: "List blog posts, optionally filtered by status (draft, published).",
					Parameters: llm.JSONSchema{
						Type: "object",
						Properties: map[string]llm.JSONSchema{
							"status": {Type: "string", Description: "draft or published; empty lists every status"},
							"limit":  {Type: "integer", Description: "maximum posts to return (default 20)"},
						},
						AdditionalProperties: boolPtr(false),
					},
				},
				Handler: toolHandler(set.ListBlogPosts),
			},
			Roles: []string{"admin", "operator"},
		},
		{
			Tool: llm.Tool{
				Schema: llm.ToolSchema{
					Name:        "delete_blog_post",
					Description: "Permanently delete a blog post by id. This cannot be undone.",
					Parameters: llm.JSONSchema{
						Type: "object",
						Properties: map[string]llm.JSONSchema{
							"id": {Type: "string", Description: "id of the post to delete"},
						},
						Required:             []string{"id"},
						AdditionalProperties: boolPtr(false),
					},
				},
				Handler: toolHandler(set.DeleteBlogPost),
			},
			Roles:       []string{"admin"},
			Destructive: true,
		},
	}
}

// toolHandler adapts a typed tool handler to the raw-argument handler the
// registry invokes. Arguments that do not fit the type are invalid, so the
// handler never runs on a payload it cannot read.
func toolHandler[T any](handle func(context.Context, T) (string, error)) llm.ToolHandler {
	return func(ctx context.Context, raw json.RawMessage) (string, error) {
		var args T
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("%w: %w", llm.ErrInvalidToolArgs, err)
		}
		return handle(ctx, args)
	}
}

// boolPtr is the address of b, for the schema flags that have no literal form.
func boolPtr(b bool) *bool { return &b }
