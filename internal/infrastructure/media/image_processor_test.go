package media

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pngDataURL(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for x := range 8 {
		for y := range 8 {
			img.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Two tenants under one backend: a traversal path given to tenant a's processor never
// removes tenant b's files; a legacy /images/og/ value still deletes a's own image.
func TestDeleteOGImageAndThumbnailsStaysInMedia(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	mediaA := filepath.Join(config, "a", "media")
	mediaB := filepath.Join(config, "b", "media")
	victimOG := filepath.Join(mediaB, "images", "og", "x-1.png")
	victimEnv := filepath.Join(config, "b", "env.json")
	writeFile(t, victimOG)
	writeFile(t, victimEnv)
	writeFile(t, filepath.Join(mediaA, "images", "og", "keep.png"))

	processor := NewImageProcessor(mediaA)
	for _, path := range []string{
		"/media/../../b/media/images/og/x-1.png",
		"/media/images/og/../../../../b/env.json",
		"../../b/env.json",
		"/images/og/../../../../b/env.json",
		victimEnv,
		"/media/images/brand/../../../b/env.json",
	} {
		if err := processor.DeleteOGImageAndThumbnails(path); err == nil {
			t.Errorf("DeleteOGImageAndThumbnails(%q) accepted", path)
		}
	}
	if !exists(victimOG) || !exists(victimEnv) {
		t.Fatal("a file of tenant b was removed")
	}

	own := filepath.Join(mediaA, "images", "og", "node1-1700000000000.png")
	thumbs := filepath.Join(mediaA, "images", "thumbs")
	writeFile(t, own)
	for _, size := range []string{"1200px", "600px", "300px"} {
		writeFile(t, filepath.Join(thumbs, "node1-1700000000000_"+size+".webp"))
	}
	if err := processor.DeleteOGImageAndThumbnails("/images/og/node1-1700000000000.png"); err != nil {
		t.Fatal(err)
	}
	if exists(own) {
		t.Error("legacy /images/og/ value did not delete the image")
	}
	for _, size := range []string{"1200px", "600px", "300px"} {
		if exists(filepath.Join(thumbs, "node1-1700000000000_"+size+".webp")) {
			t.Errorf("thumbnail %s not deleted", size)
		}
	}
	if !exists(filepath.Join(mediaA, "images", "og", "keep.png")) {
		t.Error("an unrelated OG image was removed")
	}

	// A media root that does not exist means there is nothing to delete.
	if err := NewImageProcessor(filepath.Join(config, "missing", "media")).DeleteOGImageAndThumbnails("/media/images/og/a.png"); err != nil {
		t.Errorf("missing root: %v", err)
	}
}

// An unsafe node id writes nothing anywhere; a ULID writes the original under
// images/og and three thumbnails under images/thumbs, and nowhere else.
func TestProcessOGImageWritesOnlyUnderOG(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	mediaA := filepath.Join(config, "a", "media")
	processor := NewImageProcessor(mediaA)
	data := pngDataURL(t)

	for _, nodeID := range []string{"../../b/custom/x", "..", "a/b", "", "x.y", strings.Repeat("a", 65)} {
		if _, _, err := processor.ProcessOGImageWithThumbnails(data, nodeID); err == nil {
			t.Errorf("node id %q accepted", nodeID)
		}
	}
	if exists(filepath.Join(config, "b")) || exists(mediaA) {
		t.Fatal("a refused upload wrote something")
	}

	original, thumbnails, err := processor.ProcessOGImageWithThumbnails(data, "01JABCDEFGHJKMNPQRSTVWXYZ0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(original, "/media/images/og/01JABCDEFGHJKMNPQRSTVWXYZ0-") || len(thumbnails) != 3 {
		t.Fatalf("original %q, thumbnails %v", original, thumbnails)
	}
	var written []string
	if err := filepath.Walk(config, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(mediaA, path)
			written = append(written, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(written) != 4 {
		t.Fatalf("written = %v, want the original and three thumbnails", written)
	}
	for _, rel := range written {
		if !strings.HasPrefix(rel, "images/og/") && !strings.HasPrefix(rel, "images/thumbs/") {
			t.Errorf("wrote %s outside images/og and images/thumbs", rel)
		}
	}
}
