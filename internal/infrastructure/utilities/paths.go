package utilities

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// MediaURLPrefix is the URL prefix every stored media path starts with.
const MediaURLPrefix = "/media/"

var pathParamPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// IsValidPathParam reports whether a request or manifest value is safe to use as one
// path element: lowercase letters, digits and hyphens only.
func IsValidPathParam(value string) bool {
	return pathParamPattern.MatchString(value)
}

// ResolveUnderRoot cleans relPath, rejects absolute paths and "..", EvalSymlinks the
// root, and requires the result to stay under that root. The root must exist; when it
// does not, the error wraps fs.ErrNotExist.
func ResolveUnderRoot(root, relPath string) (string, error) {
	if relPath == "" {
		return "", fmt.Errorf("path is empty")
	}
	if filepath.IsAbs(relPath) {
		return "", fmt.Errorf("path must be relative")
	}
	cleaned := filepath.Clean(relPath)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path must not contain ..")
	}
	if strings.Contains(relPath, "..") {
		// Catch .. before Clean collapses (e.g. foo/../bar still has .. in input intent);
		// after Clean, only paths that still escape are rejected above.
		parts := strings.Split(filepath.ToSlash(relPath), "/")
		for _, p := range parts {
			if p == ".." {
				return "", fmt.Errorf("path must not contain ..")
			}
		}
	}

	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	abs := filepath.Join(resolvedRoot, cleaned)
	// If the target exists, resolve symlinks on the full path; otherwise resolve
	// existing parents so a symlink escape in an intermediate segment is caught.
	resolved, err := evalExistingPrefix(abs)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil {
		return "", fmt.Errorf("path escapes root")
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes root")
	}
	return resolved, nil
}

// ResolveMediaURL turns a stored media URL path (/media/<subdir>/...) into a file path
// under mediaRoot. The path must start with /media/, and what follows must lie inside
// one of subdirs (for example "images/og"). A missing mediaRoot returns an error that
// wraps fs.ErrNotExist, so delete callers can treat it as nothing to delete.
func ResolveMediaURL(mediaRoot, urlPath string, subdirs ...string) (string, error) {
	if !strings.HasPrefix(urlPath, MediaURLPrefix) {
		return "", fmt.Errorf("media path must start with %s", MediaURLPrefix)
	}
	rel := strings.TrimPrefix(urlPath, MediaURLPrefix)
	if strings.Contains(rel, "\\") || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("media path contains an invalid character")
	}
	for _, segment := range strings.Split(rel, "/") {
		if segment == ".." {
			return "", fmt.Errorf("media path must not contain ..")
		}
	}
	cleaned := path.Clean(rel)
	inside := false
	for _, subdir := range subdirs {
		if strings.HasPrefix(cleaned, strings.Trim(subdir, "/")+"/") {
			inside = true
			break
		}
	}
	if !inside {
		return "", fmt.Errorf("media path is outside %s", strings.Join(subdirs, ", "))
	}
	if _, err := os.Stat(mediaRoot); err != nil {
		return "", fmt.Errorf("media root: %w", err)
	}
	return ResolveUnderRoot(mediaRoot, filepath.FromSlash(cleaned))
}

func evalExistingPrefix(path string) (string, error) {
	cur := path
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if len(missing) == 0 {
				return resolved, nil
			}
			return filepath.Join(append([]string{resolved}, reverse(missing)...)...), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("resolve path: %w", err)
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
	}
}

func reverse(s []string) []string {
	out := make([]string, len(s))
	for i := range s {
		out[i] = s[len(s)-1-i]
	}
	return out
}
