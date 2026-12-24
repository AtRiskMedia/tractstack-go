package services

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func (s *historyTestSite) custom(rel string) string {
	return filepath.Join(s.srcRoot, "src", "custom", filepath.FromSlash(rel))
}

func (s *historyTestSite) page(rel string) string {
	return filepath.Join(s.srcRoot, "src", "pages", filepath.FromSlash(rel))
}

// newCtx is a tenant context of its own. These test contexts have no manager, so their
// config update is not synchronised: concurrent callers each take one.
func (s *historyTestSite) newCtx() *tenant.Context {
	return &tenant.Context{
		TenantID: "default",
		Config:   &tenant.Config{TenantID: "default", BrandConfig: &types.BrandConfig{}},
	}
}

func (s *historyTestSite) cssPath() string {
	return CustomCSSPath(config.BackendPath, "default")
}

func (s *historyTestSite) pendingPath() string {
	return filepath.Join(s.backend, "config", "default", "extend-history", historyPendingFile)
}

// seal makes a committed site point of the tree as it is now.
func (s *historyTestSite) seal(t *testing.T, jobID string) {
	t.Helper()
	if err := s.history.BeginSitePoint("default", jobID); err != nil {
		t.Fatal(err)
	}
	if err := s.history.CommitSitePoint("default", jobID, "2026-12-01T10:00:03Z"); err != nil {
		t.Fatal(err)
	}
}

// designTree returns every tracked design file with its content.
func (s *historyTestSite) designTree(t *testing.T) map[string]string {
	t.Helper()
	files, err := s.history.EnumerateDesignTree("default")
	if err != nil {
		t.Fatal(err)
	}
	tree := map[string]string{}
	for _, f := range files {
		tree[f.NS] = mustRead(t, f.Abs)
	}
	return tree
}

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func sorted(list []string) string {
	out := append([]string{}, list...)
	sort.Strings(out)
	return strings.Join(out, ",")
}

// sealedSite seals point A over a tree with source, a blade, a route, assets and
// custom.css, then changes the tree: one file of each kind changed, one added, one
// removed.
func sealedSite(t *testing.T) (*historyTestSite, map[string]string) {
	t.Helper()
	site := newHistoryTestSite(t)
	mustWrite(t, site.custom("Keep.astro"), "keep")
	mustWrite(t, site.custom("Change.astro"), "sealed")
	mustWrite(t, site.custom("lib/Gone.ts"), "sealed-gone")
	mustWrite(t, site.page("codehooks/sealed-hook.astro"), "blade")
	mustWrite(t, site.assetPath("img/logo.svg"), "sealed-logo")
	mustWrite(t, site.assetPath("old/only.css"), "sealed-only")
	mustWrite(t, site.cssPath(), "sealed-css")
	site.seal(t, "A")
	sealed := site.designTree(t)

	mustWrite(t, site.custom("Change.astro"), "changed")
	if err := os.RemoveAll(site.custom("lib")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, site.custom("deep/dir/Extra.astro"), "extra")
	mustWrite(t, site.page("codehooks/later-hook.astro"), "later blade")
	mustWrite(t, site.page("later-route/[param1].astro"), "later shell")
	mustWrite(t, site.assetPath("img/logo.svg"), "changed-logo")
	mustWrite(t, site.assetPath("new/dir/extra.css"), "extra")
	if err := os.RemoveAll(site.assetPath("old")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, site.cssPath(), "changed-css")
	return site, sealed
}

// --- A31-5: what a restore touches ---

func TestRestoreSitePoint_KeepsSkippedFiles(t *testing.T) {
	site, sealed := sealedSite(t)
	// Things the seal never covers.
	mustWrite(t, site.custom(".env.local"), "SECRET=1")
	mustWrite(t, site.custom("extend.json"), "{}")
	mustWrite(t, site.custom(".hidden/notes.txt"), "notes")
	mustWrite(t, site.custom("node_modules/pkg/index.js"), "module")
	if err := os.MkdirAll(site.custom("empty-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("Keep.astro", site.custom("link.astro")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, site.page("codehooks/epinet.astro"), "core blade")
	mustWrite(t, site.assetPath("t8k-probe-default"), "")

	if _, err := site.history.RestoreSitePoint(site.ctx, "A"); err != nil {
		t.Fatal(err)
	}
	if got := site.designTree(t); !sameTree(got, sealed) {
		t.Fatalf("tracked tree after restore = %v\nwant %v", got, sealed)
	}
	for path, want := range map[string]string{
		site.custom(".env.local"):                "SECRET=1",
		site.custom("extend.json"):               "{}",
		site.custom(".hidden/notes.txt"):         "notes",
		site.custom("node_modules/pkg/index.js"): "module",
		site.page("codehooks/epinet.astro"):      "core blade",
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want it untouched", path, got, err)
		}
	}
	if info, err := os.Stat(site.custom("empty-dir")); err != nil || !info.IsDir() {
		t.Errorf("the empty folder was removed: %v", err)
	}
	if target, err := os.Readlink(site.custom("link.astro")); err != nil || target != "Keep.astro" {
		t.Errorf("the symlink was removed: %v", err)
	}
	if !exists(site.assetPath("t8k-probe-default")) {
		t.Error("the asset marker was removed")
	}
	if exists(site.pendingPath()) {
		t.Error("the pending marker was left after a finished restore")
	}
	noTempFiles(t, site.srcRoot)
	noTempFiles(t, filepath.Join(site.backend, "config", "default", "custom"))
	for _, leftover := range []string{site.custom("") + ".restore-new", site.custom("") + ".restore-old"} {
		if exists(strings.TrimSuffix(leftover, "/")) {
			t.Errorf("swap folder %s exists", leftover)
		}
	}
}

func TestRestoreSitePoint_DeletesOnlyEnumeratedExtras(t *testing.T) {
	site, sealed := sealedSite(t)
	res, err := site.history.RestoreSitePoint(site.ctx, "A")
	if err != nil {
		t.Fatal(err)
	}
	if got := site.designTree(t); !sameTree(got, sealed) {
		t.Fatalf("tree after restore = %v\nwant %v", got, sealed)
	}
	wantWritten := "custom/img/logo.svg,custom/old/only.css,media/css/custom.css,src/custom/Change.astro,src/custom/lib/Gone.ts"
	if got := sorted(res.Written); got != wantWritten {
		t.Errorf("written = %s\nwant      %s", got, wantWritten)
	}
	wantDeleted := "custom/new/dir/extra.css,src/custom/deep/dir/Extra.astro,src/pages/codehooks/later-hook.astro,src/pages/later-route/[param1].astro"
	if got := sorted(res.Deleted); got != wantDeleted {
		t.Errorf("deleted = %s\nwant      %s", got, wantDeleted)
	}
	// Folders the deletes emptied are gone; the folders that are always there stay.
	for _, gone := range []string{site.custom("deep"), site.page("later-route"), site.assetPath("new")} {
		if exists(gone) {
			t.Errorf("emptied folder %s was left", gone)
		}
	}
	for _, kept := range []string{site.custom(""), site.page("codehooks"), site.assetPath("")} {
		if !exists(kept) {
			t.Errorf("%s was removed", kept)
		}
	}
	// The versions the restore replaced are in history.
	if got := mustRead(t, filepath.Join(historyRoot("default"), "files", "stamp-S", "src", "custom", "Change.astro")); got != "changed" {
		t.Errorf("history copy of the overwritten file = %q", got)
	}
	if got := mustRead(t, filepath.Join(historyRoot("default"), "files", "stamp-S", "src", "custom", "deep", "dir", "Extra.astro")); got != "extra" {
		t.Errorf("history copy of the deleted file = %q", got)
	}
	if site.ctx.Config.BrandConfig.StylesVer == 0 {
		t.Error("STYLES_VER was not bumped although custom.css was restored")
	}
}

// Deleting the only file of an always-present folder leaves the folder: src/custom, the
// code-hook folder and the asset root are never removed.
func TestRestoreSitePoint_KeepsBaseFolders(t *testing.T) {
	site := newHistoryTestSite(t)
	site.seal(t, "EMPTY")
	mustWrite(t, site.custom("Only.astro"), "x")
	mustWrite(t, site.page("codehooks/only-hook.astro"), "x")
	mustWrite(t, site.assetPath("only.css"), "x")
	res, err := site.history.RestoreSitePoint(site.ctx, "EMPTY")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 3 || len(site.designTree(t)) != 0 {
		t.Fatalf("deleted = %v, tree = %v", res.Deleted, site.designTree(t))
	}
	for _, kept := range []string{site.custom(""), site.page("codehooks"), site.page(""), site.assetPath("")} {
		if info, err := os.Stat(kept); err != nil || !info.IsDir() {
			t.Errorf("%s was removed: %v", kept, err)
		}
	}
}

// A second run of the same restore changes nothing and writes nothing: no file is
// rewritten, no history is recorded.
func TestRestoreSitePoint_Idempotent(t *testing.T) {
	site, _ := sealedSite(t)
	if _, err := site.history.RestoreSitePoint(site.ctx, "A"); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(site.custom("Change.astro"))
	if err != nil {
		t.Fatal(err)
	}
	site.ctx.Config.BrandConfig.StylesVer = 7
	writes := countMetaWrites(t)
	res, err := site.history.RestoreSitePoint(site.ctx, "A")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Written) != 0 || len(res.Deleted) != 0 {
		t.Fatalf("second restore wrote %v and deleted %v", res.Written, res.Deleted)
	}
	after, _ := os.Stat(site.custom("Change.astro"))
	if !os.SameFile(before, after) {
		t.Fatal("an unchanged file was rewritten")
	}
	if *writes != 0 {
		t.Fatalf("history written %d times by a restore that changed nothing", *writes)
	}
	if site.ctx.Config.BrandConfig.StylesVer != 7 {
		t.Fatal("STYLES_VER was bumped although custom.css did not change")
	}
}

// One history write for the whole restore, and nothing is changed when it fails.
func TestRestoreSitePoint_SnapshotOnceAndFailsClosed(t *testing.T) {
	site, _ := sealedSite(t)
	writes := countMetaWrites(t)
	if _, err := site.history.RestoreSitePoint(site.ctx, "A"); err != nil {
		t.Fatal(err)
	}
	if *writes != 1 {
		t.Fatalf("history written %d times, want 1", *writes)
	}

	site, _ = sealedSite(t)
	changed := site.designTree(t)
	// The history files folder of the current epoch cannot be created.
	blocked := filepath.Join(historyRoot("default"), "files", "stamp-S")
	mustWrite(t, blocked, "a file where the epoch folder belongs")
	if _, err := site.history.RestoreSitePoint(site.ctx, "A"); err == nil {
		t.Fatal("the restore ran although the current versions could not be captured")
	}
	if got := site.designTree(t); !sameTree(got, changed) {
		t.Fatalf("the tree changed although the restore failed: %v", got)
	}
	if exists(site.pendingPath()) {
		t.Fatal("a restore that wrote nothing left a pending marker")
	}
}

// --- crash safety: an interrupted restore is completed at the next start ---

func TestRecoverPendingRestore_RollsForward(t *testing.T) {
	// The restore's own changes, in the order it applies them, come from a full run on
	// a twin site; the crash is then simulated after each number of applied changes.
	twin, _ := sealedSite(t)
	full, err := twin.history.RestoreSitePoint(twin.ctx, "A")
	if err != nil {
		t.Fatal(err)
	}
	steps := len(full.Written) + len(full.Deleted)

	for applied := 0; applied <= steps; applied++ {
		t.Run(fmt.Sprintf("crash after %d of %d changes", applied, steps), func(t *testing.T) {
			site, sealed := sealedSite(t)
			treeRoot := filepath.Join(historyRoot("default"), "site", "A", "tree")
			// What a crashed run leaves: the history capture and the marker are done,
			// and only the first changes are applied.
			done := 0
			apply := func(ns string, remove bool) {
				if done >= applied {
					return
				}
				done++
				abs, err := site.history.resolveLiveAbs("default", ns)
				if err != nil {
					t.Fatal(err)
				}
				if remove {
					if err := os.Remove(abs); err != nil {
						t.Fatal(err)
					}
					return
				}
				mustWrite(t, abs, mustRead(t, filepath.Join(treeRoot, filepath.FromSlash(ns))))
			}
			for _, ns := range full.Written {
				apply(ns, false)
			}
			for _, ns := range full.Deleted {
				apply(ns, true)
			}
			marker, _ := json.Marshal(pendingRestore{JobID: "A", StartedAt: "2026-12-01T10:00:00Z"})
			mustWrite(t, site.pendingPath(), string(marker))

			pending, err := site.history.RecoverPendingRestore("default")
			if err != nil || !pending {
				t.Fatalf("recover: pending=%v err=%v", pending, err)
			}
			if got := site.designTree(t); !sameTree(got, sealed) {
				t.Fatalf("tree after recovery = %v\nwant %v", got, sealed)
			}
			if !exists(site.pendingPath()) {
				t.Fatal("the marker was cleared before the restore was finished")
			}
			if err := site.history.FinishPendingRestore(site.ctx); err != nil {
				t.Fatal(err)
			}
			if exists(site.pendingPath()) {
				t.Fatal("the marker was left after the restore was finished")
			}
			if site.ctx.Config.BrandConfig.StylesVer == 0 {
				t.Fatal("STYLES_VER was not bumped by the recovered restore")
			}
		})
	}
}

func TestRecoverPendingRestore_NothingPending(t *testing.T) {
	site, _ := sealedSite(t)
	changed := site.designTree(t)
	pending, err := site.history.RecoverPendingRestore("default")
	if err != nil || pending {
		t.Fatalf("pending=%v err=%v", pending, err)
	}
	if got := site.designTree(t); !sameTree(got, changed) {
		t.Fatal("a start with no pending restore changed the tree")
	}
}

// A running restore records itself before its first write.
func TestRestoreSitePoint_MarksPendingBeforeWriting(t *testing.T) {
	site, _ := sealedSite(t)
	if _, _, err := site.history.restoreSiteFiles("default", "A", true); err != nil {
		t.Fatal(err)
	}
	var pending pendingRestore
	if err := json.Unmarshal([]byte(mustRead(t, site.pendingPath())), &pending); err != nil {
		t.Fatal(err)
	}
	if pending.JobID != "A" || pending.StartedAt == "" {
		t.Fatalf("marker = %+v", pending)
	}
}

// --- locks ---

// blocked reports whether fn is still running after a short wait, then lets release
// run and waits for fn to finish.
func blockedUntil(t *testing.T, name string, fn func() error, release func()) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		release()
		t.Errorf("%s did not wait (err=%v)", name, err)
		return
	case <-time.After(150 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("%s after the wait: %v", name, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s never finished", name)
	}
}

// While a site restore holds the trees, every writer waits.
func TestRestoreSitePoint_WriterWaits(t *testing.T) {
	site, _ := sealedSite(t)
	mediaPath := filepath.Join(site.backend, "config", "default", "media")
	configService := NewConfigService(testsupport.QuietLogger(t))
	mustWrite(t, site.assetPath("pack.zip"), string(zipOf(t, "z/one.css")))
	if err := site.history.SnapshotBeforeWrite("default", "custom/img/logo.svg", site.assetPath("img/logo.svg")); err != nil {
		t.Fatal(err)
	}

	sourceWriters := map[string]func() error{
		"source save": func() error { return site.source.PutFile("default", "src/custom/New.astro", "x") },
		"hook create": func() error {
			_, err := site.registry.CreateHook("default", "wait-hook", "astro")
			return err
		},
		"source file restore": func() error {
			return site.history.RestoreFileSlot(site.ctx, "src/custom/Change.astro", "stamp-S")
		},
	}
	assetWriters := map[string]func() error{
		"asset save":   func() error { return site.assets.PutFile("default", "a.css", "x") },
		"asset mkdir":  func() error { return site.assets.Mkdir("default", "made") },
		"asset rename": func() error { return site.assets.Rename("default", "img/logo.svg", "img/logo2.svg") },
		"asset delete": func() error { return site.assets.Delete("default", "new/dir/extra.css", true) },
		"asset upload": func() error { return uploadAsset(t, site.assets, "up.css", []byte("x")) },
		"asset unzip":  func() error { return site.assets.Unzip("default", "pack.zip", "", true) },
		"asset file restore": func() error {
			return site.history.RestoreFileSlot(site.ctx, "custom/img/logo.svg", "stamp-S")
		},
	}
	cssWriters := map[string]func() error{
		"custom.css save": func() error {
			_, err := site.css.Put(site.ctx, "body{}")
			return err
		},
		"brand colours": func() error {
			return configService.updateBrandColorsInCustomCSS(mediaPath, "222222,333333,444444,555555,666666,777777,888888,999999")
		},
	}
	// "source file restore" needs a slot of its own first.
	if err := site.history.SnapshotBeforeWrite("default", "src/custom/Change.astro", site.custom("Change.astro")); err != nil {
		t.Fatal(err)
	}

	for name, write := range sourceWriters {
		sourceTreeMu.Lock()
		blockedUntil(t, name, write, sourceTreeMu.Unlock)
	}
	assets := assetTreeLock("default")
	for name, write := range assetWriters {
		assets.Lock()
		blockedUntil(t, name, write, assets.Unlock)
	}
	css := customCSSLock("default")
	for name, write := range cssWriters {
		css.Lock()
		blockedUntil(t, name, write, css.Unlock)
	}
}

// A site restore waits for a writer that is in the middle of a write, in any of the
// three trees, and for a seal being taken or pruned.
func TestRestoreSitePoint_WaitsForWriters(t *testing.T) {
	for name, hold := range map[string]func() func(){
		"a source write": func() func() { sourceTreeMu.RLock(); return sourceTreeMu.RUnlock },
		"an asset write": func() func() { l := assetTreeLock("default"); l.RLock(); return l.RUnlock },
		"a css write":    func() func() { l := customCSSLock("default"); l.RLock(); return l.RUnlock },
	} {
		site, _ := sealedSite(t)
		release := hold()
		blockedUntil(t, "a restore during "+name, func() error {
			_, err := site.history.RestoreSitePoint(site.ctx, "A")
			return err
		}, release)
	}

	site, _ := sealedSite(t)
	lock := site.history.siteLock("default")
	lock.Lock()
	blockedUntil(t, "a restore during a seal or a prune", func() error {
		_, err := site.history.RestoreSitePoint(site.ctx, "A")
		return err
	}, lock.Unlock)
	// In this order: a point is sealed, then committed, then aborted.
	for _, step := range []struct {
		name string
		op   func() error
	}{
		{"a seal during a restore", func() error { return site.history.BeginSitePoint("default", "B") }},
		{"a commit during a restore", func() error { return site.history.CommitSitePoint("default", "B", "") }},
		{"an abort during a restore", func() error { return site.history.AbortSitePoint("default", "B") }},
	} {
		lock.Lock()
		blockedUntil(t, step.name, step.op, lock.Unlock)
	}
}

// Two restores of different points at once: the tree ends as exactly one of them.
func TestRestoreSitePoint_ConcurrentSerialised(t *testing.T) {
	site, sealedA := sealedSite(t)
	site.seal(t, "B")
	sealedB := site.designTree(t)
	mustWrite(t, site.custom("Change.astro"), "third state")
	mustWrite(t, site.assetPath("img/logo.svg"), "third logo")

	var wg sync.WaitGroup
	for _, point := range []string{"A", "B", "A", "B"} {
		wg.Add(1)
		go func(point string) {
			defer wg.Done()
			if _, err := site.history.RestoreSitePoint(site.newCtx(), point); err != nil {
				t.Errorf("restore %s: %v", point, err)
			}
		}(point)
	}
	wg.Wait()
	got := site.designTree(t)
	if !sameTree(got, sealedA) && !sameTree(got, sealedB) {
		t.Fatalf("the tree is a mix of two restores: %v", got)
	}
	if exists(site.pendingPath()) {
		t.Fatal("a pending marker was left")
	}
}

// A restore that rewrites custom.css while a brand-colour save and custom.css saves
// run: nothing deadlocks.
func TestRestoreSitePoint_NoDeadlockWithCustomCSS(t *testing.T) {
	site, _ := sealedSite(t)
	mediaPath := filepath.Join(site.backend, "config", "default", "media")
	configService := NewConfigService(testsupport.QuietLogger(t))
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(3)
			go func() {
				defer wg.Done()
				if _, err := site.history.RestoreSitePoint(site.newCtx(), "A"); err != nil {
					t.Errorf("restore: %v", err)
				}
			}()
			go func(i int) {
				defer wg.Done()
				if _, err := site.css.Put(site.newCtx(), fmt.Sprintf("body{order:%d}", i)); err != nil {
					t.Errorf("custom.css save: %v", err)
				}
			}(i)
			go func() {
				defer wg.Done()
				// The brand-colour save runs inside the tenant's config update.
				if _, err := configService.UpdateBrand(site.newCtx(), func(cfg *tenant.Config) error {
					return configService.updateBrandColorsInCustomCSS(mediaPath, "222222,333333,444444,555555,666666,777777,888888,999999")
				}); err != nil {
					t.Errorf("brand colours: %v", err)
				}
			}()
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock: restore, custom.css save and brand-colour save did not finish in 2 s")
	}
}

// --- the seal ---

// A folder of the asset tree that cannot be read fails the seal: a partial seal would
// later restore as deletions.
func TestBeginSitePoint_AssetWalkErrorFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	site := newHistoryTestSite(t)
	mustWrite(t, site.custom("Keep.astro"), "keep")
	mustWrite(t, site.assetPath("img/logo.svg"), "logo")
	mustWrite(t, site.assetPath("locked/secret.css"), "x")
	if err := os.Chmod(site.assetPath("locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(site.assetPath("locked"), 0o755) })

	if err := site.history.BeginSitePoint("default", "PARTIAL"); err == nil {
		t.Fatal("a tree that could not be read whole was sealed")
	}
	siteDir := filepath.Join(historyRoot("default"), "site")
	if entries, _ := os.ReadDir(siteDir); len(entries) != 0 {
		t.Fatalf("the failed seal left %d entries", len(entries))
	}
}
