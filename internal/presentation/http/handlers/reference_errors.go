package handlers

import (
	"errors"
	"net/http"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/gin-gonic/gin"
)

// respondReferenceError answers a delete refused because the item is in use with 409
// and the list of its users, and a write that names missing items with 400. It reports
// whether it answered; every other error is left to the caller.
func respondReferenceError(c *gin.Context, err error) bool {
	var inUse *repositories.InUseError
	if errors.As(err, &inUse) {
		c.JSON(http.StatusConflict, gin.H{"error": inUse.Error(), "usedBy": inUse.UsedBy})
		return true
	}
	var missing *repositories.MissingReferenceError
	if errors.As(err, &missing) {
		c.JSON(http.StatusBadRequest, gin.H{"error": missing.Error()})
		return true
	}
	return false
}
