package handlers

import (
	"errors"
	"path/filepath"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/media"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// errInvalidSocialImagePath is the 400 answer for a socialImagePath the server did not
// generate.
var errInvalidSocialImagePath = errors.New("invalid socialImagePath")

// checkSocialImagePath accepts a page's socialImagePath only when it is unset or
// empty, equal to the stored value, or an OG image path under the tenant's
// media/images/og directory, as the OG upload returns it.
func checkSocialImagePath(tenantID string, value, stored *string) error {
	if value == nil || *value == "" {
		return nil
	}
	if stored != nil && *value == *stored {
		return nil
	}
	if _, err := utilities.ResolveMediaURL(tenant.MediaPath(tenantID), *value, "images/og"); err != nil {
		return errInvalidSocialImagePath
	}
	return nil
}

// cleanupReplacedSocialImage removes the old OG image and its thumbnails once a save
// has replaced or cleared it. It does nothing when the update sent no socialImagePath,
// when there was none, or when the file name is unchanged.
func cleanupReplacedSocialImage(tenantID string, oldPath, newPath *string) (bool, error) {
	if oldPath == nil || *oldPath == "" || newPath == nil {
		return false, nil
	}
	if filepath.Base(*oldPath) == filepath.Base(*newPath) {
		return false, nil
	}
	processor := media.NewImageProcessor(tenant.MediaPath(tenantID))
	return true, processor.DeleteOGImageAndThumbnails(*oldPath)
}
