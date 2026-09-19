package handlers

import (
	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/gofiber/fiber/v2"
)

type LegalHandler struct {
	pages domain.LegalPageRepository
}

func NewLegalHandler(pages domain.LegalPageRepository) *LegalHandler {
	return &LegalHandler{pages: pages}
}

// GetBySlug godoc
// @Summary     Get a legal page by slug
// @Tags        Legal
// @Produce     json
// @Param       slug path string true "Page slug"
// @Success     200 {object} domain.LegalPage
// @Router      /legal/{slug} [get]
func (h *LegalHandler) GetBySlug(c *fiber.Ctx) error {
	slug := c.Params("slug")
	page, err := h.pages.FindBySlug(c.Context(), slug)
	if err != nil {
		return domain.ErrNotFound
	}
	if !page.IsActive {
		return domain.ErrNotFound
	}
	return c.JSON(page)
}

// ListActive godoc
// @Summary     List active legal pages
// @Tags        Legal
// @Produce     json
// @Success     200 {array} object{slug=string,title=string}
// @Router      /legal [get]
func (h *LegalHandler) ListActive(c *fiber.Ctx) error {
	pages, err := h.pages.List(c.Context(), true)
	if err != nil {
		return err
	}
	// Return only slug and title for footer links
	type pageLink struct {
		Slug  string `json:"slug"`
		Title string `json:"title"`
	}
	links := make([]pageLink, len(pages))
	for i, p := range pages {
		links[i] = pageLink{Slug: p.Slug, Title: p.Title}
	}
	return c.JSON(links)
}

// AdminList godoc
// @Summary     List all legal pages (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/legal [get]
func (h *LegalHandler) AdminList(c *fiber.Ctx) error {
	pages, err := h.pages.List(c.Context(), false)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"data": pages})
}

// AdminCreate godoc
// @Summary     Create a legal page (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/legal [post]
func (h *LegalHandler) AdminCreate(c *fiber.Ctx) error {
	var page domain.LegalPage
	if err := c.BodyParser(&page); err != nil {
		return domain.ErrInvalidInput
	}
	if page.Slug == "" || page.Title == "" {
		return fiber.NewError(fiber.StatusBadRequest, "slug and title are required")
	}
	if err := h.pages.Create(c.Context(), &page); err != nil {
		return err
	}
	return c.Status(201).JSON(page)
}

// AdminUpdate godoc
// @Summary     Update a legal page (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Param       id path string true "Legal page ID"
// @Success     200 {object} domain.LegalPage
// @Security    BearerAuth
// @Router      /admin/legal/{id} [put]
func (h *LegalHandler) AdminUpdate(c *fiber.Ctx) error {
	id := c.Params("id")
	var page domain.LegalPage
	if err := c.BodyParser(&page); err != nil {
		return domain.ErrInvalidInput
	}
	page.ID = id
	if err := h.pages.Update(c.Context(), &page); err != nil {
		return err
	}
	return c.JSON(page)
}

// AdminDelete godoc
// @Summary     Delete a legal page (admin)
// @Tags        Admin
// @Produce     json
// @Param       id path string true "Legal page ID"
// @Success     200 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/legal/{id} [delete]
func (h *LegalHandler) AdminDelete(c *fiber.Ctx) error {
	id := c.Params("id")
	if err := h.pages.Delete(c.Context(), id); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"deleted": true})
}
