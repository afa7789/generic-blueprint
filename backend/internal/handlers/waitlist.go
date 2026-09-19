package handlers

import (
	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/gofiber/fiber/v2"
)

type WaitlistHandler struct {
	waitlist domain.WaitlistRepository
}

func NewWaitlistHandler(waitlist domain.WaitlistRepository) *WaitlistHandler {
	return &WaitlistHandler{waitlist: waitlist}
}

type WaitlistRequest struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

// AddToWaitlist godoc
// @Summary     Join the waitlist
// @Tags        Waitlist
// @Accept      json
// @Produce     json
// @Param       body body WaitlistRequest true "Email and optional name"
// @Success     201 {object} map[string]interface{}
// @Failure     409 {object} map[string]interface{}
// @Router      /waitlist [post]
func (h *WaitlistHandler) AddToWaitlist(c *fiber.Ctx) error {
	var req WaitlistRequest
	if err := c.BodyParser(&req); err != nil || req.Email == "" {
		return fiber.NewError(fiber.StatusBadRequest, "email is required")
	}

	exists, err := h.waitlist.ExistsByEmail(c.Context(), req.Email)
	if err != nil {
		return err
	}
	if exists {
		return fiber.NewError(fiber.StatusConflict, "email already on waitlist")
	}

	entry := &domain.WaitlistEntry{Email: req.Email, Name: &req.Name}
	if err := h.waitlist.Add(c.Context(), entry); err != nil {
		return err
	}

	return c.Status(201).JSON(fiber.Map{"message": "added to waitlist", "email": req.Email})
}

// GetWaitlist godoc
// @Summary     List waitlist entries (admin)
// @Tags        Admin
// @Produce     json
// @Success     200 {array} domain.WaitlistEntry
// @Security    BearerAuth
// @Router      /waitlist [get]
func (h *WaitlistHandler) GetWaitlist(c *fiber.Ctx) error {
	entries, err := h.waitlist.List(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(entries)
}
