package handlers

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/httpx"
	"github.com/afa/blueprint/backend/pkg/llm"
	"github.com/gofiber/fiber/v2"
)

var nonAlphanumHyphen = regexp.MustCompile(`[^a-z0-9-]`)
var multipleHyphens = regexp.MustCompile(`-+`)

type BlogHandler struct {
	blog    domain.BlogRepository
	cfg     *config.Config
	storage domain.Storage
	// ai is the LLM provider behind AdminAIGenerate, built from the OpenAI API
	// key at construction time. Nil means the boundary is not configured and
	// the route answers 503.
	ai llm.Provider
}

// defaultBlogModel is the model the blog generator asks the provider for.
const defaultBlogModel = "gpt-4o-mini"

type blogAIResponse struct {
	Title   string `json:"title"`
	Slug    string `json:"slug"`
	Excerpt string `json:"excerpt"`
	Content string `json:"content"`
}

type rssGUID struct {
	XMLName     xml.Name `xml:"guid"`
	Value       string   `xml:",chardata"`
	IsPermaLink string   `xml:"isPermaLink,attr"`
}

type rssItem struct {
	Title       string  `xml:"title"`
	Link        string  `xml:"link"`
	Description string  `xml:"description"`
	PubDate     string  `xml:"pubDate"`
	GUID        rssGUID `xml:"guid"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Language    string    `xml:"language"`
	Items       []rssItem `xml:"item"`
}

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr,omitempty"`
	Type string `xml:"type,attr,omitempty"`
}

type atomAuthor struct {
	XMLName xml.Name `xml:"author"`
	Name    string   `xml:"name"`
}

type atomEntry struct {
	Title   string   `xml:"title"`
	ID      string   `xml:"id"`
	Updated string   `xml:"updated"`
	Summary string   `xml:"summary"`
	Link    atomLink `xml:"link"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"feed"`
	Xmlns   string      `xml:"xmlns,attr"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Link    atomLink    `xml:"link"`
	Author  atomAuthor  `xml:"author"`
	Entries []atomEntry `xml:"entry"`
}

func NewBlogHandler(blog domain.BlogRepository, cfg *config.Config, storage domain.Storage) *BlogHandler {
	var provider llm.Provider
	if cfg != nil && cfg.OpenAIKey != "" {
		provider = llm.NewOpenAIProvider(llm.OpenAIProviderConfig{
			Name:   "openai",
			APIKey: cfg.OpenAIKey,
			Model:  defaultBlogModel,
			ClientOptions: httpx.Options{
				Timeout: 45 * time.Second,
				Retry:   httpx.RetryPolicy{BaseDelay: time.Second},
				Breaker: httpx.BreakerConfig{
					FailureThreshold: 5,
					OpenTimeout:      time.Minute,
				},
				// ponytail: no Calendar is set for OpenAI; add one when a
				// maintenance schedule is published.
			},
		})
	}

	return &BlogHandler{
		blog:    blog,
		cfg:     cfg,
		storage: storage,
		ai:      provider,
	}
}

func slugify(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, " ", "-")
	s = nonAlphanumHyphen.ReplaceAllString(s, "")
	s = multipleHyphens.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	return s
}

// ---- Public routes ----

// ListPublished godoc
// @Summary     List published blog posts
// @Tags        Blog
// @Produce     json
// @Success     200 {object} map[string]interface{}
// @Router      /blog [get]
func (h *BlogHandler) ListPublished(c *fiber.Ctx) error {
	page, limit, offset := paginate(c)
	posts, total, err := h.blog.List(c.Context(), "published", offset, limit)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"data": posts, "posts": posts, "total": total, "page": page, "limit": limit})
}

// GetBySlug godoc
// @Summary     Get a blog post by slug
// @Tags        Blog
// @Produce     json
// @Param       slug path string true "Post slug"
// @Success     200 {object} domain.BlogPost
// @Failure     404 {object} map[string]interface{}
// @Router      /blog/{slug} [get]
func (h *BlogHandler) GetBySlug(c *fiber.Ctx) error {
	slug := c.Params("slug")
	post, err := h.blog.FindBySlug(c.Context(), slug)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "post not found")
	}
	if post.Status != "published" {
		return fiber.NewError(fiber.StatusNotFound, "post not found")
	}
	return c.JSON(post)
}

// RSSFeed godoc
// @Summary     RSS feed of published posts
// @Tags        Blog
// @Produce     xml
// @Success     200 {string} string
// @Router      /blog/rss.xml [get]
func (h *BlogHandler) RSSFeed(c *fiber.Ctx) error {
	posts, _, err := h.blog.List(c.Context(), "published", 0, 20)
	if err != nil {
		return err
	}

	items := make([]rssItem, len(posts))
	for i, p := range posts {
		desc := ""
		if p.Excerpt != nil {
			desc = *p.Excerpt
		}
		pubDate := ""
		if p.PublishedAt != nil {
			pubDate = p.PublishedAt.Format(time.RFC1123Z)
		}
		items[i] = rssItem{
			Title:       p.Title,
			Link:        h.cfg.FrontendURL + "/blog/" + p.Slug,
			Description: desc,
			PubDate:     pubDate,
			GUID:        rssGUID{Value: p.ID, IsPermaLink: "false"},
		}
	}

	feed := rssFeed{
		XMLName: xml.Name{Local: "rss"},
		Version: "2.0",
		Channel: rssChannel{
			Title:       "Blog",
			Link:        h.cfg.FrontendURL + "/blog",
			Description: "Latest blog posts",
			Language:    "en-us",
			Items:       items,
		},
	}

	xmlStr, err := feedToXML(feed)
	if err != nil {
		return err
	}

	c.Set("Content-Type", "application/rss+xml; charset=utf-8")
	return c.SendString(xml.Header + xmlStr)
}

// AtomFeed godoc
// @Summary     Atom feed of published posts
// @Tags        Blog
// @Produce     xml
// @Success     200 {string} string
// @Router      /blog/atom.xml [get]
func (h *BlogHandler) AtomFeed(c *fiber.Ctx) error {
	posts, _, err := h.blog.List(c.Context(), "published", 0, 20)
	if err != nil {
		return err
	}

	entries := make([]atomEntry, len(posts))
	var feedUpdated time.Time
	for i, p := range posts {
		summary := ""
		if p.Excerpt != nil {
			summary = *p.Excerpt
		}
		updated := ""
		if p.PublishedAt != nil {
			updated = p.PublishedAt.Format(time.RFC3339)
			if feedUpdated.IsZero() || p.PublishedAt.After(feedUpdated) {
				feedUpdated = *p.PublishedAt
			}
		}
		entries[i] = atomEntry{
			Title:   p.Title,
			ID:      h.cfg.FrontendURL + "/blog/" + p.Slug,
			Updated: updated,
			Summary: summary,
			Link: atomLink{
				Href: h.cfg.FrontendURL + "/blog/" + p.Slug,
			},
		}
	}

	feedUpdatedStr := time.Now().Format(time.RFC3339)
	if !feedUpdated.IsZero() {
		feedUpdatedStr = feedUpdated.Format(time.RFC3339)
	}

	feed := atomFeed{
		XMLName: xml.Name{Local: "feed"},
		Xmlns:   "http://www.w3.org/2005/Atom",
		Title:   "Blog",
		ID:      h.cfg.FrontendURL + "/blog",
		Updated: feedUpdatedStr,
		Link: atomLink{
			Href: h.cfg.FrontendURL + "/blog/atom.xml",
			Rel:  "self",
			Type: "application/atom+xml",
		},
		Author: atomAuthor{
			Name: "Blog Author",
		},
		Entries: entries,
	}

	xmlStr, err := feedToXML(feed)
	if err != nil {
		return err
	}

	c.Set("Content-Type", "application/atom+xml; charset=utf-8")
	return c.SendString(xml.Header + xmlStr)
}

// ---- Admin routes ----

// AdminListPosts godoc
// @Summary     List all blog posts (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/blog [get]
func (h *BlogHandler) AdminListPosts(c *fiber.Ctx) error {
	page, limit, offset := paginate(c)
	posts, total, err := h.blog.List(c.Context(), "", offset, limit)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"data": posts, "total": total, "page": page, "limit": limit})
}

// AdminCreatePost godoc
// @Summary     Create a blog post (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/blog [post]
func (h *BlogHandler) AdminCreatePost(c *fiber.Ctx) error {
	var body struct {
		Title      string  `json:"title"`
		Slug       string  `json:"slug"`
		Content    *string `json:"content"`
		Excerpt    *string `json:"excerpt"`
		CoverImage *string `json:"cover_image"`
		Status     string  `json:"status"`
	}
	if err := c.BodyParser(&body); err != nil {
		return domain.ErrInvalidInput
	}
	if body.Title == "" {
		return fiber.NewError(fiber.StatusBadRequest, "title is required")
	}
	if body.Slug == "" {
		body.Slug = slugify(body.Title)
	}
	if body.Status == "" {
		body.Status = "draft"
	}

	userID, _ := c.Locals("user_id").(string)
	var authorID *string
	if userID != "" {
		authorID = &userID
	}

	post := &domain.BlogPost{
		Title:      body.Title,
		Slug:       body.Slug,
		Content:    body.Content,
		Excerpt:    body.Excerpt,
		CoverImage: body.CoverImage,
		Status:     body.Status,
		AuthorID:   authorID,
	}
	applyPublishedState(post)

	if err := h.blog.Create(c.Context(), post); err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(post)
}

// AdminUpdatePost godoc
// @Summary     Update a blog post (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/blog/{id} [put]
func (h *BlogHandler) AdminUpdatePost(c *fiber.Ctx) error {
	id := c.Params("id")
	post, err := h.blog.FindByID(c.Context(), id)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "post not found")
	}

	var body struct {
		Title      *string `json:"title"`
		Slug       *string `json:"slug"`
		Content    *string `json:"content"`
		Excerpt    *string `json:"excerpt"`
		CoverImage *string `json:"cover_image"`
		Status     *string `json:"status"`
	}
	if err := c.BodyParser(&body); err != nil {
		return domain.ErrInvalidInput
	}

	if body.Title != nil {
		post.Title = *body.Title
	}
	if body.Slug != nil {
		post.Slug = *body.Slug
	}
	if body.Content != nil {
		post.Content = body.Content
	}
	if body.Excerpt != nil {
		post.Excerpt = body.Excerpt
	}
	if body.CoverImage != nil {
		post.CoverImage = body.CoverImage
	}
	if body.Status != nil {
		post.Status = *body.Status
	}
	applyPublishedState(post)

	if err := h.blog.Update(c.Context(), post); err != nil {
		return err
	}
	return c.JSON(post)
}

// AdminDeletePost godoc
// @Summary     Delete a blog post (admin)
// @Tags        Admin
// @Security    BearerAuth
// @Router      /admin/blog/{id} [delete]
func (h *BlogHandler) AdminDeletePost(c *fiber.Ctx) error {
	id := c.Params("id")
	if err := h.blog.Delete(c.Context(), id); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// AdminUploadCover godoc
// @Summary     Upload cover image for a blog post (admin)
// @Tags        Admin
// @Accept      multipart/form-data
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/blog/{id}/cover [post]
func (h *BlogHandler) AdminUploadCover(c *fiber.Ctx) error {
	id := c.Params("id")
	post, err := h.blog.FindByID(c.Context(), id)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "post not found")
	}

	file, err := c.FormFile("cover")
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "cover file is required")
	}

	url, err := UploadFormFile(c.Context(), h.storage, file, "covers")
	if err != nil {
		if errors.Is(err, domain.ErrInvalidInput) {
			return fiber.NewError(fiber.StatusBadRequest, "invalid upload")
		}
		log.Printf("blog.AdminUploadCover: upload failed (post=%s, file=%s): %v", id, file.Filename, err)
		return fiber.NewError(fiber.StatusInternalServerError, "upload failed")
	}

	post.CoverImage = &url
	if err := h.blog.Update(c.Context(), post); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"cover_image": url})
}

// AdminAIGenerate godoc
// @Summary     Generate blog post with AI (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/blog/ai-generate [post]
func (h *BlogHandler) AdminAIGenerate(c *fiber.Ctx) error {
	if h.ai == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "OPENAI_KEY is not configured")
	}

	var body struct {
		Prompt string `json:"prompt"`
	}
	if err := c.BodyParser(&body); err != nil {
		return domain.ErrInvalidInput
	}
	if body.Prompt == "" {
		return fiber.NewError(fiber.StatusBadRequest, "prompt is required")
	}

	notAdditional := false
	req := llm.Request{
		UserID:      localUserID(c),
		Feature:     "blog_draft",
		Temperature: 0.7,
		Messages: []llm.Message{
			{
				Role:    llm.RoleSystem,
				Content: "You write polished blog drafts for a SaaS product. Return valid JSON only.",
			},
			{
				Role:    llm.RoleUser,
				Content: "Write a blog draft based on this prompt:\n\n" + body.Prompt + "\n\nReturn JSON with title, slug, excerpt, and content. The content should be HTML with headings and paragraphs.",
			},
		},
		StructuredOutput: &llm.JSONSchema{
			Type: "object",
			Properties: map[string]llm.JSONSchema{
				"title":   {Type: "string"},
				"slug":    {Type: "string"},
				"excerpt": {Type: "string"},
				"content": {Type: "string"},
			},
			Required:             []string{"title", "slug", "excerpt", "content"},
			AdditionalProperties: &notAdditional,
		},
	}

	resp, err := h.ai.Complete(c.Context(), req)
	if err != nil {
		var rate *httpx.RateLimitError
		switch {
		case errors.Is(err, httpx.ErrCircuitOpen):
			return fiber.NewError(fiber.StatusServiceUnavailable, "OpenAI temporarily unavailable")
		case errors.As(err, &rate):
			return fiber.NewError(fiber.StatusTooManyRequests, "OpenAI rate limited; retry in "+rate.RetryAfter.String())
		case errors.Is(err, llm.ErrNoProvider):
			return fiber.NewError(fiber.StatusServiceUnavailable, "no LLM provider available")
		default:
			return fiber.NewError(fiber.StatusBadGateway, "failed to reach OpenAI")
		}
	}

	text := strings.TrimSpace(resp.Output)
	if text == "" {
		return fiber.NewError(fiber.StatusBadGateway, "empty OpenAI response")
	}

	var generated blogAIResponse
	if err := json.Unmarshal([]byte(text), &generated); err != nil {
		return fiber.NewError(fiber.StatusBadGateway, "OpenAI returned invalid JSON")
	}

	if generated.Title == "" {
		generated.Title = "Generated Draft"
	}
	if generated.Slug == "" {
		generated.Slug = slugify(generated.Title)
	}
	generated.Slug = slugify(generated.Slug)

	return c.JSON(generated)
}

// localUserID reads the authenticated user id set by the auth middleware.
func localUserID(c *fiber.Ctx) string {
	id, _ := c.Locals("user_id").(string)
	return id
}

func feedToXML(feed interface{}) (string, error) {
	b, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func applyPublishedState(post *domain.BlogPost) {
	if post.Status == "published" {
		if post.PublishedAt == nil {
			now := time.Now()
			post.PublishedAt = &now
		}
		return
	}

	post.PublishedAt = nil
}
