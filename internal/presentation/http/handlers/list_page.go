package handlers

import (
	"strconv"

	"github.com/gin-gonic/gin"
)

const (
	defaultListLimit = 50
	// maxListLimit caps one page of an admin list; SQLite reads LIMIT -1 as no limit.
	maxListLimit = 200
)

// listPage reads the limit and offset query values of an admin list: the limit defaults
// to 50 and is kept within 0 to 200, the offset is at least 0.
func listPage(c *gin.Context) (limit, offset int) {
	limit, err := strconv.Atoi(c.DefaultQuery("limit", strconv.Itoa(defaultListLimit)))
	if err != nil {
		limit = defaultListLimit
	}
	limit = min(max(limit, 0), maxListLimit)

	offset, err = strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil {
		offset = 0
	}
	return limit, max(offset, 0)
}
