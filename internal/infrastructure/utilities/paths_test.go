package utilities

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveUnderRootRejectsDotDot(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"..", "../outside", "a/../../outside", "a/../b"} {
		if _, err := ResolveUnderRoot(root, rel); err == nil {
			t.Errorf("ResolveUnderRoot(%q) accepted", rel)
		}
	}
}

func TestResolveUnderRootRejectsAbsolute(t *testing.T) {
	root := t.TempDir()
	if _, err := ResolveUnderRoot(root, filepath.Join(root, "file.txt")); err == nil {
		t.Error("absolute path inside the root accepted")
	}
	if _, err := ResolveUnderRoot(root, "/etc/passwd"); err == nil {
		t.Error("/etc/passwd accepted")
	}
}

// A sibling folder whose name starts with the root's name (media vs media2) is
// outside the root.
func TestResolveUnderRootRejectsSiblingPrefix(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "media")
	sibling := filepath.Join(base, "media2")
	for _, dir := range []string{root, sibling} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A symlink inside the root pointing at the sibling is the only way to name it.
	if err := os.Symlink(sibling, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveUnderRoot(root, "link/file.txt"); err == nil {
		t.Error("path into the sibling media2 accepted")
	}
	got, err := ResolveUnderRoot(root, "images/file.txt")
	if err != nil {
		t.Fatal(err)
	}
	resolvedRoot, _ := filepath.EvalSymlinks(root)
	if got != filepath.Join(resolvedRoot, "images", "file.txt") {
		t.Errorf("got %s", got)
	}
}

func TestResolveUnderRootRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{root, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"escape/secret.txt", "escape/new/file.txt"} {
		if _, err := ResolveUnderRoot(root, rel); err == nil {
			t.Errorf("ResolveUnderRoot(%q) followed the symlink out", rel)
		}
	}
}

func TestResolveMediaURLRequiresPrefixAndSubdir(t *testing.T) {
	base := t.TempDir()
	media := filepath.Join(base, "media")
	if err := os.MkdirAll(filepath.Join(media, "images", "og"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolvedMedia, _ := filepath.EvalSymlinks(media)

	got, err := ResolveMediaURL(media, "/media/images/og/a-1.png", "images/og")
	if err != nil || got != filepath.Join(resolvedMedia, "images", "og", "a-1.png") {
		t.Errorf("valid path: %q, %v", got, err)
	}
	if _, err := ResolveMediaURL(media, "/media/images/brand/logo.svg", "images/og", "images/brand"); err != nil {
		t.Errorf("second subdir refused: %v", err)
	}

	for _, urlPath := range []string{
		"images/og/a.png",                      // no /media/ prefix
		"/images/og/a.png",                     // no /media/ prefix
		"/media/images/brand/logo.svg",         // wrong subdir
		"/media/images/og",                     // the subdir itself
		"/media/images/ogx/a.png",              // sibling-prefix subdir
		"/media/images/og/../../env.json",      // dot-dot
		"/media/images/og/../brand/logo.svg",   // dot-dot within the root
		"/media/../config.json",                // dot-dot out of media
		"/media//etc/passwd",                   // absolute after the prefix
		"/media/images/og/..\\..\\env.json",    // backslash
		"/media/images/og/a.png\x00/../../etc", // NUL
	} {
		if _, err := ResolveMediaURL(media, urlPath, "images/og"); err == nil {
			t.Errorf("ResolveMediaURL(%q) accepted", urlPath)
		}
	}

	_, err = ResolveMediaURL(filepath.Join(base, "missing"), "/media/images/og/a.png", "images/og")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing root: err = %v, want fs.ErrNotExist", err)
	}
}

func TestIsValidPathParam(t *testing.T) {
	for _, ok := range []string{"system", "booking-confirmed", "a1"} {
		if !IsValidPathParam(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", "A", "env.json", "a b", "a\\b"} {
		if IsValidPathParam(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
