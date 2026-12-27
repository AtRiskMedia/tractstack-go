package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/AtRiskMedia/tractstack-go/internal/application/press"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// PressHandlers serve first drafts.
type PressHandlers struct {
	press  *press.Service
	logger *logging.ChanneledLogger
}

// NewPressHandlers creates the handlers with their service.
func NewPressHandlers(service *press.Service, logger *logging.ChanneledLogger) *PressHandlers {
	return &PressHandlers{press: service, logger: logger}
}

var sandboxVisitorID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// PressAuthMiddleware lets in an admin or editor, or the sandbox's relay with the visitor
// it speaks for. The two headers that name the visitor count only beside the relay's
// secret, so nobody else can set them.
func (h *AuthHandlers) PressAuthMiddleware() gin.HandlerFunc {
	staff := h.AuthMiddleware()
	return func(c *gin.Context) {
		if sandboxSecretAllowed(c.GetHeader("Authorization"), config.SandboxSecret, config.EnableMultiTenant) {
			visitor := c.GetHeader("X-Sandbox-Visitor")
			if !sandboxVisitorID.MatchString(visitor) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
				return
			}
			hidden := func(value string) string {
				sum := sha256.Sum256([]byte(config.SandboxSecret + "\x00" + value))
				return hex.EncodeToString(sum[:16])
			}
			owner := press.Owner{ID: "sandbox:" + hidden(visitor), Sandbox: true}
			if address := c.GetHeader("X-Sandbox-Address"); address != "" {
				owner.Address = hidden(address)
			}
			c.Set("pressOwner", owner)
			c.Next()
			return
		}
		staff(c)
	}
}

func (h *PressHandlers) asked(c *gin.Context) (*tenant.Context, press.Owner, bool) {
	tenantCtx, ok := middleware.GetTenantContext(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return nil, press.Owner{}, false
	}
	if owner, ok := c.Get("pressOwner"); ok {
		return tenantCtx, owner.(press.Owner), true
	}
	if p := getPrincipal(c); p != nil && p.Sub != "" {
		return tenantCtx, press.Owner{ID: p.Sub}, true
	}
	c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
	return nil, press.Owner{}, false
}

// fail answers an error. The codes are the browser's to put into words.
func (h *PressHandlers) fail(c *gin.Context, tenantCtx *tenant.Context, err error) {
	var limit *press.LimitError
	switch {
	case errors.As(err, &limit):
		answer := gin.H{"error": "limit:" + limit.Which}
		if !limit.Resets.IsZero() {
			answer["resets"] = limit.Resets
		}
		if limit.Which == "points" {
			answer["left"] = limit.Left
		}
		c.JSON(http.StatusTooManyRequests, answer)
	case respondLLMError(c, err):
	case errors.Is(err, press.ErrNoBuild), errors.Is(err, press.ErrPicture):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, press.ErrBuilding):
		c.JSON(http.StatusConflict, gin.H{"error": "building"})
	case errors.Is(err, press.ErrUnfinished):
		c.JSON(http.StatusConflict, gin.H{"error": "unfinished"})
	case errors.Is(err, press.ErrUnchecked):
		c.JSON(http.StatusConflict, gin.H{"error": "unchecked"})
	case errors.Is(err, press.ErrSource), errors.Is(err, press.ErrPane), errors.Is(err, press.ErrTooMuch), errors.Is(err, press.ErrVisitors), errors.Is(err, press.ErrCards),
		errors.Is(err, press.ErrSuitcase), errors.Is(err, press.ErrSuitcaseNewer), errors.Is(err, press.ErrStep):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		h.logger.System().Error("A request about a draft failed", "tenantId", tenantCtx.TenantID, "path", c.FullPath(), "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong. Try again."})
	}
}

func (h *PressHandlers) answer(c *gin.Context, tenantCtx *tenant.Context, err error, body any) {
	if err != nil {
		h.fail(c, tenantCtx, err)
		return
	}
	c.JSON(http.StatusOK, body)
}

func bound(c *gin.Context, into any) bool {
	if err := c.ShouldBindJSON(into); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": press.ErrTooMuch.Error()})
			return false
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return false
	}
	return true
}

// Begin handles POST /api/v1/builds.
func (h *PressHandlers) Begin(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var req struct {
		Source press.Source `json:"source"`
		// Blocks are the ready-made blocks the site offers.
		Blocks []string `json:"blocks"`
	}
	if !ok || !bound(c, &req) {
		return
	}
	id, err := h.press.Begin(tenantCtx, owner, req.Source, req.Blocks)
	h.answer(c, tenantCtx, err, gin.H{"id": id})
}

// Current handles GET /api/v1/builds/current: the build to go on with, and what this site
// can start from.
func (h *PressHandlers) Current(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	if !ok {
		return
	}
	id, err := h.press.Current(tenantCtx, owner)
	_, writes := tenant.TextVendor(tenantCtx.CurrentConfig())
	done := ""
	if err == nil && id == "" {
		done, err = h.press.LastSaved(tenantCtx, owner)
	}
	body := gin.H{"id": id, "saved": done, "channels": h.press.ChannelsHere(tenantCtx), "writes": writes}
	// A sandbox visitor is not told how the site stands.
	if !owner.Sandbox {
		if points := h.press.Points(tenantCtx); points != nil {
			body["points"] = points
		}
	}
	h.answer(c, tenantCtx, err, body)
}

// View handles GET /api/v1/builds/:id.
func (h *PressHandlers) View(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	if !ok {
		return
	}
	since, _ := strconv.ParseInt(c.Query("since"), 10, 64)
	view, err := h.press.View(tenantCtx, owner, c.Param("id"), since)
	h.answer(c, tenantCtx, err, view)
}

// Remove handles DELETE /api/v1/builds/:id.
func (h *PressHandlers) Remove(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	if ok {
		h.answer(c, tenantCtx, h.press.Remove(tenantCtx, owner, c.Param("id")), gin.H{"success": true})
	}
}

// Paths handles POST /api/v1/builds/:id/paths: what the author does with the paths found.
func (h *PressHandlers) Paths(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var asked press.CheckRequest
	if ok && bound(c, &asked) {
		found, err := h.press.Paths(tenantCtx, owner, c.Param("id"), asked)
		h.answer(c, tenantCtx, err, gin.H{"found": found})
	}
}

// Understanding handles PUT /api/v1/builds/:id/understanding.
func (h *PressHandlers) Understanding(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var card press.Card
	if ok && bound(c, &card) {
		h.answer(c, tenantCtx, h.press.Understanding(tenantCtx, owner, c.Param("id"), card), gin.H{"success": true})
	}
}

// Cards handles PUT /api/v1/builds/:id/cards: what the author changed of the cards, and
// whether to build them.
func (h *PressHandlers) Cards(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var choice press.Choice
	if ok && bound(c, &choice) {
		h.answer(c, tenantCtx, h.press.Choose(tenantCtx, owner, c.Param("id"), choice), gin.H{"success": true})
	}
}

// Retry handles POST /api/v1/builds/:id/retry.
func (h *PressHandlers) Retry(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var req struct {
		Again string `json:"again"`
	}
	if ok && bound(c, &req) {
		h.answer(c, tenantCtx, h.press.Retry(tenantCtx, owner, c.Param("id"), req.Again), gin.H{"success": true})
	}
}

// Saved handles POST /api/v1/builds/:id/saved.
func (h *PressHandlers) Saved(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var req struct {
		// Belief is the slug of the question the saved pages ask.
		Belief string `json:"belief"`
	}
	if ok && bound(c, &req) {
		h.answer(c, tenantCtx, h.press.Saved(tenantCtx, owner, c.Param("id"), req.Belief), gin.H{"success": true})
	}
}

// Draft handles POST /api/v1/builds/:id/panes/:pane/draft.
func (h *PressHandlers) Draft(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var req press.DraftRequest
	if ok && bound(c, &req) {
		h.answer(c, tenantCtx, h.press.Draft(tenantCtx, owner, c.Param("id"), c.Param("pane"), req), gin.H{"success": true})
	}
}

// KeepPane handles PUT /api/v1/builds/:id/panes/:pane.
func (h *PressHandlers) KeepPane(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var made press.Made
	if ok && bound(c, &made) {
		h.answer(c, tenantCtx, h.press.KeepPane(tenantCtx, owner, c.Param("id"), c.Param("pane"), made), gin.H{"success": true})
	}
}

// KeepPage handles PUT /api/v1/builds/:id/pages/:page.
func (h *PressHandlers) KeepPage(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var page press.EditedPage
	if ok && bound(c, &page) {
		h.answer(c, tenantCtx, h.press.KeepPage(tenantCtx, owner, c.Param("id"), c.Param("page"), page), gin.H{"success": true})
	}
}

// Change handles POST /api/v1/builds/:id/change, in the shape of POST /llm/generate.
func (h *PressHandlers) Change(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var req press.DraftRequest
	if !ok || !bound(c, &req) {
		return
	}
	result, err := h.press.Change(tenantCtx, owner, c.Param("id"), req)
	if err != nil {
		h.fail(c, tenantCtx, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": writtenBody(result)})
}

// Picture handles GET /api/v1/builds/:id/pictures/:picture.
func (h *PressHandlers) Picture(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	if !ok {
		return
	}
	picture, err := h.press.Picture(tenantCtx, owner, c.Param("id"), c.Param("picture"), c.Query("size") == "full")
	h.answer(c, tenantCtx, err, picture)
}

// FullPictures handles POST /api/v1/builds/:id/pictures/full.
func (h *PressHandlers) FullPictures(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	if !ok {
		return
	}
	small, err := h.press.FullPictures(tenantCtx, owner, c.Param("id"))
	h.answer(c, tenantCtx, err, gin.H{"small": small})
}

var releasePattern = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)

// Pack handles GET /api/v1/builds/:id/suitcase.
func (h *PressHandlers) Pack(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	if !ok {
		return
	}
	release := c.Query("release")
	if !releasePattern.MatchString(release) {
		release = ""
	}
	raw, err := h.press.Pack(tenantCtx, owner, c.Param("id"), release)
	h.answer(c, tenantCtx, err, raw)
}

// Bring handles POST /api/v1/suitcases: a draft made elsewhere.
func (h *PressHandlers) Bring(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	if !ok {
		return
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "That file is too large to be a draft."})
		return
	}
	id, err := h.press.Bring(tenantCtx, owner, raw)
	h.answer(c, tenantCtx, err, gin.H{"id": id})
}

// Said handles POST /api/v1/sandbox/said.
func (h *PressHandlers) Said(c *gin.Context) {
	tenantCtx, owner, ok := h.asked(c)
	var req struct {
		Step string `json:"step"`
	}
	if !ok || !bound(c, &req) {
		return
	}
	// An admin trying the sandbox's screens is not one of its visitors.
	if !owner.Sandbox {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	h.answer(c, tenantCtx, h.press.Said(tenantCtx, req.Step), gin.H{"success": true})
}

// Days handles GET /api/v1/sandbox/days.
func (h *PressHandlers) Days(c *gin.Context) {
	tenantCtx, _, ok := h.asked(c)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(c.DefaultQuery("days", "28"))
	list, on, err := h.press.Days(tenantCtx, min(max(days, 1), 366))
	h.answer(c, tenantCtx, err, gin.H{"on": on, "days": list})
}
