// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"errors"
	"net/http"
	"strings"
)

// Vendors named in a VendorError.
const (
	VendorBunny      = "Bunny"
	VendorAssemblyAI = "AssemblyAI"
)

// VendorError is a non-2xx answer from a vendor API. Status lets background work decide
// whether trying again can help.
type VendorError struct {
	Vendor string
	Status int
	// Message is the full error text.
	Message string
	// Detail is the vendor's own explanation, when it sent one.
	Detail string
}

func (e *VendorError) Error() string {
	return e.Message
}

// IsVendorNotFound reports whether the vendor answered 404.
func IsVendorNotFound(err error) bool {
	var vendorErr *VendorError
	return errors.As(err, &vendorErr) && vendorErr.Status == http.StatusNotFound
}

// IsVendorKeyRejected reports whether the vendor refused the API key.
func IsVendorKeyRejected(err error) bool {
	var vendorErr *VendorError
	return errors.As(err, &vendorErr) &&
		(vendorErr.Status == http.StatusUnauthorized || vendorErr.Status == http.StatusForbidden)
}

// IsPermanentVendorError reports whether the vendor rejected the request in a way a
// retry cannot fix: any 4xx except 408 (timeout) and 429 (rate limit). Network errors,
// timeouts and 5xx answers are temporary.
func IsPermanentVendorError(err error) bool {
	var vendorErr *VendorError
	if !errors.As(err, &vendorErr) {
		return false
	}
	if vendorErr.Status == http.StatusRequestTimeout || vendorErr.Status == http.StatusTooManyRequests {
		return false
	}
	return vendorErr.Status >= 400 && vendorErr.Status <= 499
}

// VendorErrorDetail returns the vendor's own explanation, or "" when there is none.
func VendorErrorDetail(err error) string {
	var vendorErr *VendorError
	if errors.As(err, &vendorErr) {
		return vendorErr.Detail
	}
	return ""
}

func truncateVendorDetail(detail string) string {
	detail = strings.TrimSpace(detail)
	if len(detail) > 300 {
		detail = detail[:300]
	}
	return detail
}
