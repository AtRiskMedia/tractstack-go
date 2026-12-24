package services

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// historyTestSite is the history fixture with the asset, source and custom.css services
// wired to one history service, as the container wires them.
type historyTestSite struct {
	backend  string
	srcRoot  string
	history  *ExtendHistoryService
	assets   *ExtendAssetService
	source   *ExtendSourceService
	css      *ExtendCustomCSSService
	registry *ExtendRegistryService
	ctx      *tenant.Context
}

func newHistoryTestSite(t *testing.T) *historyTestSite {
	t.Helper()
	backend, srcRoot, tenantID, cleanup := withHistoryFixture(t)
	t.Cleanup(cleanup)
	logger := testsupport.QuietLogger(t)
	site := &historyTestSite{
		backend:  backend,
		srcRoot:  srcRoot,
		history:  NewExtendHistoryService(logger),
		assets:   NewExtendAssetService(logger),
		source:   NewExtendSourceService(logger),
		css:      NewExtendCustomCSSService(NewConfigService(logger), logger),
		registry: NewExtendRegistryService(logger),
		ctx: &tenant.Context{
			TenantID: tenantID,
			Config:   &tenant.Config{TenantID: tenantID, BrandConfig: &types.BrandConfig{}},
		},
	}
	site.assets.SetHistory(site.history)
	site.source.SetHistory(site.history)
	site.css.SetHistory(site.history)
	site.registry.SetHistory(site.history)
	site.history.SetCustomCSSService(site.css)
	return site
}

func (s *historyTestSite) assetPath(rel string) string {
	return filepath.Join(s.backend, "config", "default", "custom", filepath.FromSlash(rel))
}

func (s *historyTestSite) metaPath() string {
	return filepath.Join(s.backend, "config", "default", "extend-history", historyMetaFile)
}

// breakMeta makes meta.json unparseable, so every history capture fails.
func (s *historyTestSite) breakMeta(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.metaPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.metaPath(), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// countMetaWrites counts meta.json writes until the test ends.
func countMetaWrites(t *testing.T) *int {
	t.Helper()
	count := 0
	historyMetaSaved = func(string) { count++ }
	t.Cleanup(func() { historyMetaSaved = nil })
	return &count
}

func slotJobIDs(t *testing.T, svc *ExtendHistoryService, ns string) []string {
	t.Helper()
	slots, err := svc.ListFileSlots("default", ns)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(slots))
	for i, slot := range slots {
		ids[i] = slot.JobID
	}
	return ids
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// noTempFiles fails when a temp file is left anywhere under dir.
func noTempFiles(t *testing.T, dir string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".good") || strings.HasPrefix(name, ".upload-") {
			t.Errorf("leftover %s", path)
		}
		return nil
	})
}

func zipOf(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("zip:" + name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func uploadMany(svc *ExtendAssetService, files map[string]string, order []string) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, name := range order {
		part, err := w.CreateFormFile("file", name)
		if err != nil {
			return err
		}
		if _, err := part.Write([]byte(files[name])); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	return svc.UploadFromMultipart("default", multipart.NewReader(&body, w.Boundary()))
}

// --- A31-1: each history route reaches only its own namespace ---

func TestHistoryNsAsset_RejectsEscape(t *testing.T) {
	for _, rel := range []string{"../src/custom/x.ts", "a/../../src/custom/x.ts", "..", "/etc/passwd", "", ".", "../media/css/custom.css"} {
		if ns, err := HistoryNsAsset(rel); !errors.Is(err, ErrHistoryInvalidPath) {
			t.Errorf("HistoryNsAsset(%q) = %q, %v; want ErrHistoryInvalidPath", rel, ns, err)
		}
	}
	if ns, err := HistoryNsAsset("img/logo.svg"); err != nil || ns != "custom/img/logo.svg" {
		t.Errorf("HistoryNsAsset(img/logo.svg) = %q, %v", ns, err)
	}
}

// The source route names only source files: never an asset or custom.css.
func TestHistoryNsSource_OnlySourcePaths(t *testing.T) {
	for _, rel := range []string{"custom/a.css", "media/css/custom.css", "src/../custom/a.css", "/src/custom/x.ts", "", "src"} {
		if ns, err := HistoryNsSource(rel); !errors.Is(err, ErrHistoryInvalidPath) {
			t.Errorf("HistoryNsSource(%q) = %q, %v; want ErrHistoryInvalidPath", rel, ns, err)
		}
	}
	if ns, err := HistoryNsSource("src/custom/x.ts"); err != nil || ns != "src/custom/x.ts" {
		t.Errorf("HistoryNsSource(src/custom/x.ts) = %q, %v", ns, err)
	}
}

func TestListFileSlots_DotDotRejected(t *testing.T) {
	site := newHistoryTestSite(t)
	live := filepath.Join(site.srcRoot, "src", "custom", "x.ts")
	mustWrite(t, live, "v1")
	if err := site.history.SnapshotBeforeWrite("default", "src/custom/x.ts", live); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"custom/../src/custom/x.ts", "/src/custom/x.ts", "src/custom/../custom/x.ts"} {
		if slots, err := site.history.ListFileSlots("default", ns); !errors.Is(err, ErrHistoryInvalidPath) {
			t.Errorf("ListFileSlots(%q) = %v, %v; want ErrHistoryInvalidPath", ns, slots, err)
		}
	}
}

func TestRestoreFileSlot_AssetNamespaceDotDotRejected(t *testing.T) {
	site := newHistoryTestSite(t)
	live := filepath.Join(site.srcRoot, "src", "custom", "x.ts")
	mustWrite(t, live, "v1")
	if err := site.history.SnapshotBeforeWrite("default", "src/custom/x.ts", live); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, live, "v2")
	err := site.history.RestoreFileSlot(site.ctx, "custom/../src/custom/x.ts", "stamp-S")
	if !errors.Is(err, ErrHistoryInvalidPath) {
		t.Fatalf("err = %v, want ErrHistoryInvalidPath", err)
	}
	if got := mustRead(t, live); got != "v2" {
		t.Fatalf("source file was restored through the asset namespace: %q", got)
	}
}

// --- A31-2, decision 5: restoring the oldest slot ---

// threeEpochs gives path three slots (e1..e3 holding v1..v3), leaves v4 live and moves
// the stamp to e4, where the file has no slot yet.
func threeEpochs(t *testing.T, site *historyTestSite, ns, path string) {
	t.Helper()
	for i := 1; i <= 3; i++ {
		writeStamp(t, site.srcRoot, fmt.Sprintf("e%d", i), "2026-11-07T10:00:00Z")
		mustWrite(t, path, fmt.Sprintf("v%d", i))
		if err := site.history.SnapshotBeforeWrite("default", ns, path); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, path, "v4")
	writeStamp(t, site.srcRoot, "e4", "2026-11-07T10:00:00Z")
}

func TestRestoreFileSlot_OldestOfThreeSucceeds(t *testing.T) {
	site := newHistoryTestSite(t)
	path := site.assetPath("a.css")
	threeEpochs(t, site, "custom/a.css", path)

	if err := site.history.RestoreFileSlot(site.ctx, "custom/a.css", "e1"); err != nil {
		t.Fatalf("restore oldest: %v", err)
	}
	if got := mustRead(t, path); got != "v1" {
		t.Fatalf("live = %q, want v1", got)
	}
	// The current version was captured as e4; the restored slot, whose bytes are now
	// live, is the one pruned.
	if got := slotJobIDs(t, site.history, "custom/a.css"); strings.Join(got, ",") != "e4,e3,e2" {
		t.Fatalf("slots = %v, want [e4 e3 e2]", got)
	}
	if got := mustRead(t, filepath.Join(historyRoot("default"), "files", "e4", "custom", "a.css")); got != "v4" {
		t.Fatalf("slot e4 = %q, want the pre-restore v4", got)
	}
	noTempFiles(t, filepath.Dir(path))
}

func TestRestoreFileSlot_CustomCSSOldestSucceeds(t *testing.T) {
	site := newHistoryTestSite(t)
	path := CustomCSSPath(config.BackendPath, "default")
	threeEpochs(t, site, nsCustomCSS, path)

	if err := site.history.RestoreFileSlot(site.ctx, nsCustomCSS, "e1"); err != nil {
		t.Fatalf("restore oldest custom.css: %v", err)
	}
	if got := mustRead(t, path); got != "v1" {
		t.Fatalf("live = %q, want v1", got)
	}
	if got := slotJobIDs(t, site.history, nsCustomCSS); strings.Join(got, ",") != "e4,e3,e2" {
		t.Fatalf("slots = %v, want [e4 e3 e2]", got)
	}
	if site.ctx.Config.BrandConfig.StylesVer == 0 {
		t.Fatal("STYLES_VER was not bumped")
	}
	noTempFiles(t, filepath.Dir(path))
}

// The oldest slot records that the file did not exist: restoring it deletes the file,
// after capturing the current version.
func TestRestoreFileSlot_TombstoneOldest(t *testing.T) {
	site := newHistoryTestSite(t)
	path := site.assetPath("new.css")
	writeStamp(t, site.srcRoot, "e1", "")
	if err := site.history.SnapshotBeforeWrite("default", "custom/new.css", path); err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= 3; i++ {
		mustWrite(t, path, fmt.Sprintf("v%d", i))
		writeStamp(t, site.srcRoot, fmt.Sprintf("e%d", i), "")
		if err := site.history.SnapshotBeforeWrite("default", "custom/new.css", path); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, path, "v4")
	writeStamp(t, site.srcRoot, "e4", "")

	if err := site.history.RestoreFileSlot(site.ctx, "custom/new.css", "e1"); err != nil {
		t.Fatalf("restore tombstone: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file should be deleted, stat err = %v", err)
	}
	if got := mustRead(t, filepath.Join(historyRoot("default"), "files", "e4", "custom", "new.css")); got != "v4" {
		t.Fatalf("slot e4 = %q, want the deleted v4", got)
	}
}

// --- A31-11: nothing is overwritten when its history copy cannot be written ---

func TestRestoreFileSlot_FailsWhenSnapshotFails(t *testing.T) {
	site := newHistoryTestSite(t)
	path := site.assetPath("a.css")
	threeEpochs(t, site, "custom/a.css", path)
	// The restore must find its slot, then fail to capture the current version: the
	// history files folder of the new epoch cannot be created.
	blocked := filepath.Join(historyRoot("default"), "files", "e4")
	mustWrite(t, blocked, "a file where the epoch folder belongs")

	err := site.history.RestoreFileSlot(site.ctx, "custom/a.css", "e2")
	if err == nil {
		t.Fatal("restore succeeded although the current version could not be captured")
	}
	if got := mustRead(t, path); got != "v4" {
		t.Fatalf("live = %q, want the untouched v4", got)
	}
	noTempFiles(t, filepath.Dir(path))
}

func TestWritersRefuseWhenSnapshotFails(t *testing.T) {
	site := newHistoryTestSite(t)
	asset := site.assetPath("a.css")
	mustWrite(t, asset, "asset-v1")
	mustWrite(t, site.assetPath("pack.zip"), string(zipOf(t, "z/one.css")))
	source := filepath.Join(site.srcRoot, "src", "custom", "x.ts")
	mustWrite(t, source, "source-v1")
	css := CustomCSSPath(config.BackendPath, "default")
	mustWrite(t, css, "css-v1")
	site.breakMeta(t)

	writers := map[string]func() error{
		"asset save":   func() error { return site.assets.PutFile("default", "a.css", "asset-v2") },
		"asset rename": func() error { return site.assets.Rename("default", "a.css", "b.css") },
		"asset delete": func() error { return site.assets.Delete("default", "a.css", true) },
		"asset upload": func() error { return uploadAsset(t, site.assets, "a.css", []byte("asset-v2")) },
		"asset unzip":  func() error { return site.assets.Unzip("default", "pack.zip", "", true) },
		"source save":  func() error { return site.source.PutFile("default", "src/custom/x.ts", "source-v2") },
		"hook create": func() error {
			_, err := site.registry.CreateHook("default", "my-hook", "astro")
			return err
		},
		"custom.css save": func() error {
			_, err := site.css.Put(site.ctx, "css-v2")
			return err
		},
	}
	for name, write := range writers {
		if err := write(); err == nil {
			t.Errorf("%s succeeded although its history copy could not be written", name)
		}
	}
	if got := mustRead(t, asset); got != "asset-v1" {
		t.Errorf("asset = %q", got)
	}
	if got := mustRead(t, source); got != "source-v1" {
		t.Errorf("source = %q", got)
	}
	if got := mustRead(t, css); got != "css-v1" {
		t.Errorf("custom.css = %q", got)
	}
	for _, gone := range []string{site.assetPath("b.css"), site.assetPath("z/one.css"), filepath.Join(site.srcRoot, "src", "pages", "codehooks", "my-hook.astro")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s was written", gone)
		}
	}
}

// --- A31-12: copies to one destination never share a temp file ---

func TestCopyFileAtomic_ConcurrentSameDest(t *testing.T) {
	dir := t.TempDir()
	const writers = 20
	want := map[string]bool{}
	for i := 0; i < writers; i++ {
		content := strings.Repeat(fmt.Sprintf("%02d", i), 64*1024)
		want[content] = true
		mustWrite(t, filepath.Join(dir, fmt.Sprintf("src-%d", i)), content)
	}
	dst := filepath.Join(dir, "out", "dst.bin")
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, _, err := copyFileAtomic(filepath.Join(dir, fmt.Sprintf("src-%d", i)), dst); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("copy: %v", err)
	}
	if !want[mustRead(t, dst)] {
		t.Fatal("destination holds bytes from more than one source")
	}
	noTempFiles(t, dir)
}

// --- A31-8: one meta.json write per request ---

func TestSnapshotBatch_SingleMetaWrite(t *testing.T) {
	site := newHistoryTestSite(t)
	var items []SnapshotItem
	for i := 0; i < 50; i++ {
		rel := fmt.Sprintf("f%02d.css", i)
		mustWrite(t, site.assetPath(rel), rel)
		items = append(items, SnapshotItem{NS: "custom/" + rel, Abs: site.assetPath(rel)})
	}
	writes := countMetaWrites(t)
	if err := site.history.SnapshotBatch("default", items); err != nil {
		t.Fatal(err)
	}
	if *writes != 1 {
		t.Fatalf("meta.json written %d times, want 1", *writes)
	}
	for _, item := range items {
		if got := slotJobIDs(t, site.history, item.NS); len(got) != 1 {
			t.Fatalf("%s slots = %v", item.NS, got)
		}
	}
	// A second batch in the same epoch changes nothing and writes nothing.
	if err := site.history.SnapshotBatch("default", items); err != nil {
		t.Fatal(err)
	}
	if *writes != 1 {
		t.Fatalf("meta.json written %d times after a no-op batch, want 1", *writes)
	}
}

func TestUnzip_4000Entries_OneMetaWrite(t *testing.T) {
	site := newHistoryTestSite(t)
	names := make([]string, 4000)
	for i := range names {
		names[i] = fmt.Sprintf("dir%02d/f%04d.css", i%40, i)
	}
	mustWrite(t, site.assetPath("pack.zip"), string(zipOf(t, names...)))
	writes := countMetaWrites(t)
	if err := site.assets.Unzip("default", "pack.zip", "out", true); err != nil {
		t.Fatal(err)
	}
	if *writes != 1 {
		t.Fatalf("meta.json written %d times, want 1", *writes)
	}
	if got := mustRead(t, site.assetPath("out/dir39/f3999.css")); got != "zip:dir39/f3999.css" {
		t.Fatalf("last entry = %q", got)
	}
	if got := slotJobIDs(t, site.history, "custom/out/dir00/f0000.css"); len(got) != 1 {
		t.Fatalf("slots = %v", got)
	}
}

func TestUpload_ManyFiles_OneMetaWrite(t *testing.T) {
	site := newHistoryTestSite(t)
	files := map[string]string{}
	var order []string
	for i := 0; i < 300; i++ {
		name := fmt.Sprintf("up/f%03d.css", i)
		files[name] = name
		order = append(order, name)
	}
	writes := countMetaWrites(t)
	if err := uploadMany(site.assets, files, order); err != nil {
		t.Fatal(err)
	}
	if *writes != 1 {
		t.Fatalf("meta.json written %d times, want 1", *writes)
	}
	if got := mustRead(t, site.assetPath("up/f299.css")); got != "up/f299.css" {
		t.Fatalf("last file = %q", got)
	}
	noTempFiles(t, filepath.Join(site.backend, "config", "default"))
}

// An upload in which one file is refused writes nothing, not even the files before it.
func TestUpload_RefusedFileWritesNothing(t *testing.T) {
	site := newHistoryTestSite(t)
	mustWrite(t, site.assetPath("keep.css"), "old")
	files := map[string]string{"new/a.css": "a", "keep.css": "new", "page.html": "<p>"}
	err := uploadMany(site.assets, files, []string{"new/a.css", "keep.css", "page.html"})
	if !errors.Is(err, ErrAssetInvalidPath) {
		t.Fatalf("err = %v, want ErrAssetInvalidPath", err)
	}
	if got := mustRead(t, site.assetPath("keep.css")); got != "old" {
		t.Fatalf("keep.css = %q, want old", got)
	}
	if _, err := os.Stat(site.assetPath("new")); !os.IsNotExist(err) {
		t.Fatalf("new/ was created, stat err = %v", err)
	}
	if got := slotJobIDs(t, site.history, "custom/keep.css"); len(got) != 0 {
		t.Fatalf("history recorded for a refused upload: %v", got)
	}
	noTempFiles(t, filepath.Join(site.backend, "config", "default"))
}

// A deleted file keeps its slots, so the delete can be undone.
func TestDeletedPathKeepsSlots(t *testing.T) {
	site := newHistoryTestSite(t)
	path := site.assetPath("gone.css")
	mustWrite(t, path, "v1")
	if err := site.assets.Delete("default", "gone.css", true); err != nil {
		t.Fatal(err)
	}
	// Later history writes for other files must not drop the deleted path.
	if err := site.assets.PutFile("default", "other.css", "x"); err != nil {
		t.Fatal(err)
	}
	if got := slotJobIDs(t, site.history, "custom/gone.css"); strings.Join(got, ",") != "stamp-S" {
		t.Fatalf("slots = %v, want [stamp-S]", got)
	}
	if err := site.history.RestoreFileSlot(site.ctx, "custom/gone.css", "stamp-S"); err != nil {
		t.Fatalf("undo the delete: %v", err)
	}
	if got := mustRead(t, path); got != "v1" {
		t.Fatalf("restored = %q", got)
	}
}

// --- A31-10: unzip and the in-place writes ---

// The marker file has no extension, and a file entry with no extension is refused
// before anything is unpacked, so a zip cannot overwrite it.
func TestUnzip_ProbeMarkerEntryRejected(t *testing.T) {
	site := newHistoryTestSite(t)
	if _, err := site.assets.Tree("default"); err != nil { // creates the marker
		t.Fatal(err)
	}
	mustWrite(t, site.assetPath("pack.zip"), string(zipOf(t, "ok.css", "t8k-probe-default")))
	err := site.assets.Unzip("default", "pack.zip", "", true)
	if !errors.Is(err, ErrAssetUnzipRejected) {
		t.Fatalf("err = %v, want ErrAssetUnzipRejected", err)
	}
	if got := mustRead(t, site.assetPath("t8k-probe-default")); got != "" {
		t.Fatalf("marker overwritten: %q", got)
	}
	if _, err := os.Stat(site.assetPath("ok.css")); !os.IsNotExist(err) {
		t.Fatalf("ok.css was written, stat err = %v", err)
	}
}

// A zip with a bad entry after good ones unpacks nothing and records no history.
func TestUnzip_BadEntryWritesNothing(t *testing.T) {
	for name, bad := range map[string]string{
		"dot segment": ".hidden/bad.css",
		"zip slip":    "../escape.css",
		"depth":       strings.Repeat("d/", 13) + "deep.css",
	} {
		t.Run(name, func(t *testing.T) {
			site := newHistoryTestSite(t)
			mustWrite(t, site.assetPath("keep.css"), "old")
			mustWrite(t, site.assetPath("pack.zip"), string(zipOf(t, "first.css", "keep.css", bad)))
			writes := countMetaWrites(t)
			err := site.assets.Unzip("default", "pack.zip", "target", false)
			if !errors.Is(err, ErrAssetUnzipRejected) {
				t.Fatalf("err = %v, want ErrAssetUnzipRejected", err)
			}
			if _, err := os.Stat(site.assetPath("target")); !os.IsNotExist(err) {
				t.Fatalf("target folder was created, stat err = %v", err)
			}
			if _, err := os.Stat(site.assetPath("pack.zip")); err != nil {
				t.Fatalf("the refused zip was removed: %v", err)
			}
			if *writes != 0 {
				t.Fatalf("history written %d times for a refused zip", *writes)
			}
		})
	}
}

// A save replaces the file through a temp file of its own: the directory entry is a
// new file, and no temp file is left.
func TestPutFile_Atomic(t *testing.T) {
	site := newHistoryTestSite(t)
	path := site.assetPath("site.css")
	mustWrite(t, path, "old")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := site.assets.PutFile("default", "site.css", "new"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Fatal("the asset was rewritten in place")
	}
	if got := mustRead(t, path); got != "new" {
		t.Fatalf("content = %q", got)
	}

	source := filepath.Join(site.srcRoot, "src", "custom", "x.ts")
	mustWrite(t, source, "old")
	before, _ = os.Stat(source)
	if err := site.source.PutFile("default", "src/custom/x.ts", "new"); err != nil {
		t.Fatal(err)
	}
	after, _ = os.Stat(source)
	if os.SameFile(before, after) {
		t.Fatal("the source file was rewritten in place")
	}
	noTempFiles(t, filepath.Dir(path))
	noTempFiles(t, filepath.Dir(source))
}

// Both writers of custom.css replace it whole and leave no .tmp or .good beside it.
func TestCustomCSSWritersLeaveNoSideFiles(t *testing.T) {
	site := newHistoryTestSite(t)
	css := CustomCSSPath(config.BackendPath, "default")
	mustWrite(t, css, ":root { --brand-1: #000000; }")
	if _, err := site.css.Put(site.ctx, ":root { --brand-1: #111111; }"); err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(site.backend, "config", "default", "media")
	colours := "222222,333333,444444,555555,666666,777777,888888,999999"
	if err := NewConfigService(testsupport.QuietLogger(t)).updateBrandColorsInCustomCSS(mediaPath, colours); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, css); got != ":root { --brand-1: #222222; }" {
		t.Fatalf("custom.css = %q", got)
	}
	entries, err := os.ReadDir(filepath.Dir(css))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "custom.css" {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("css folder holds %v, want only custom.css", names)
	}
}
