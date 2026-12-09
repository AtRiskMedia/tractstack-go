package services

import (
	"archive/zip"
	"bytes"
	"errors"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func assetRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join(strings.TrimSuffix(config.BackendPath, "/"), "config", "default", "custom")
}

func uploadAsset(t *testing.T, svc *ExtendAssetService, name string, data []byte) error {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return svc.UploadFromMultipart("default", multipart.NewReader(&body, w.Boundary()))
}

// A new file of a type off the allowlist, or with no extension, is refused on upload,
// write and rename; an allowed type is accepted.
func TestExtendAssetAllowlistRefusesNewFile(t *testing.T) {
	cleanup, _ := withTempBackend(t)
	defer cleanup()
	svc := NewExtendAssetService(nil)

	for _, name := range []string{"page.html", "page.htm", "x.php", "a.astro", "run.sh", "mod.mjs", "LICENSE", "video.mp4"} {
		if err := uploadAsset(t, svc, name, []byte("x")); !errors.Is(err, ErrAssetInvalidPath) {
			t.Errorf("upload %s: err = %v, want ErrAssetInvalidPath", name, err)
		}
	}
	for _, name := range []string{"logo.svg", "site.js", "fonts/a.woff2", "build/game.wasm", "pack.zip", "Photo.JPG"} {
		if err := uploadAsset(t, svc, name, []byte("x")); err != nil {
			t.Errorf("upload %s: %v", name, err)
		}
	}
	if err := svc.PutFile("default", "page.html", "<script>alert(1)</script>"); !errors.Is(err, ErrAssetInvalidPath) {
		t.Errorf("PutFile page.html: err = %v", err)
	}
	if err := svc.PutFile("default", "notes.txt", "hello"); err != nil {
		t.Errorf("PutFile notes.txt: %v", err)
	}
	if err := svc.Rename("default", "notes.txt", "notes.html"); !errors.Is(err, ErrAssetInvalidPath) {
		t.Errorf("rename to .html: err = %v", err)
	}
	if err := svc.Rename("default", "notes.txt", "notes"); !errors.Is(err, ErrAssetInvalidPath) {
		t.Errorf("rename to no extension: err = %v", err)
	}
	if err := svc.Rename("default", "notes.txt", "notes.md"); err != nil {
		t.Errorf("rename to .md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(assetRoot(t), "page.html")); !os.IsNotExist(err) {
		t.Errorf("page.html exists (err %v)", err)
	}
}

// Directories are not file types: a folder named like a version (v1.2) can be made and
// renamed.
func TestExtendAssetMkdirDottedNameAllowed(t *testing.T) {
	cleanup, _ := withTempBackend(t)
	defer cleanup()
	svc := NewExtendAssetService(nil)
	if err := svc.Mkdir("default", "lib/v1.2"); err != nil {
		t.Fatalf("mkdir v1.2: %v", err)
	}
	if err := svc.Mkdir("default", "plain"); err != nil {
		t.Fatalf("mkdir plain: %v", err)
	}
	if err := svc.Rename("default", "lib/v1.2", "lib/v1.3"); err != nil {
		t.Errorf("rename folder: %v", err)
	}
}

// A file that predates the allowlist is still listed and can be deleted.
func TestExtendAssetDeleteRefusedExtensionStillWorks(t *testing.T) {
	cleanup, _ := withTempBackend(t)
	defer cleanup()
	svc := NewExtendAssetService(nil)
	root := assetRoot(t)
	if _, err := svc.Tree("default"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"old.html", "README"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	nodes, err := svc.Tree("default")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, node := range nodes {
		listed[node.Path] = true
	}
	if !listed["old.html"] || !listed["README"] {
		t.Errorf("tree = %v, want both old files listed", nodes)
	}
	for _, name := range []string{"old.html", "README"} {
		if err := svc.Delete("default", name, false); err != nil {
			t.Errorf("delete %s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Errorf("%s still there", name)
		}
	}
}

// A zip with one refused entry (a WebGL build's index.html) is refused whole and
// unpacks nothing; a zip of allowed files unpacks.
func TestExtendAssetUnzipRefusedEntryUnpacksNothing(t *testing.T) {
	cleanup, _ := withTempBackend(t)
	defer cleanup()
	svc := NewExtendAssetService(nil)

	makeZip := func(names ...string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, name := range names {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write([]byte("x"))
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	if err := uploadAsset(t, svc, "game.zip", makeZip("Build/game.wasm", "Build/game.data", "index.html")); err != nil {
		t.Fatal(err)
	}
	err := svc.Unzip("default", "game.zip", "game", true)
	if !errors.Is(err, ErrAssetUnzipRejected) || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("err = %v, want ErrAssetUnzipRejected naming index.html", err)
	}
	if _, err := os.Stat(filepath.Join(assetRoot(t), "game", "Build")); !os.IsNotExist(err) {
		t.Errorf("a refused zip unpacked files (err %v)", err)
	}

	if err := uploadAsset(t, svc, "ok.zip", makeZip("Build/game.wasm", "Build/game.data", "Build/loader.js")); err != nil {
		t.Fatal(err)
	}
	if err := svc.Unzip("default", "ok.zip", "ok", false); err != nil {
		t.Fatalf("allowed zip: %v", err)
	}
	if _, err := os.Stat(filepath.Join(assetRoot(t), "ok", "Build", "loader.js")); err != nil {
		t.Errorf("allowed zip not unpacked: %v", err)
	}
}
