package services

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var packageFeatureBlades = []string{
	"service-list", "shopify-product-grid",
	"youtube-latest", "youtube-live", "youtube-playlist", "youtube-single", "youtube-video-grid",
}

func bladeRel(id string) string { return "src/pages/codehooks/" + id + ".astro" }

// featureBladeSite is a site with the package's feature blades and one hook of its own.
func featureBladeSite(t *testing.T) *historyTestSite {
	t.Helper()
	site := newHistoryTestSite(t)
	for _, id := range append([]string{"cal"}, packageFeatureBlades...) {
		mustWrite(t, site.page("codehooks/"+id+".astro"), "package "+id)
	}
	return site
}

func hookIDs(reg *ExtendRegistry) string {
	ids := []string{}
	for _, h := range reg.Hooks {
		ids = append(ids, h.ID)
	}
	return sorted(ids)
}

// Extend neither lists, opens, saves, creates nor removes a feature blade of the package.
func TestFeatureBladesAreNotTheSites(t *testing.T) {
	site := featureBladeSite(t)
	nodes, err := site.source.Tree("default")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if IsCoreCodehookBladePath(n.Path) {
			t.Errorf("the tree lists %s", n.Path)
		}
	}
	reg, err := site.registry.GetRegistry("default")
	if err != nil {
		t.Fatal(err)
	}
	if got := hookIDs(reg); got != "cal" {
		t.Errorf("hooks %s; want cal", got)
	}
	for _, id := range packageFeatureBlades {
		if _, err := site.source.GetFile("default", bladeRel(id)); !errors.Is(err, ErrSourceInvalidPath) {
			t.Errorf("open %s: %v", id, err)
		}
		if err := site.source.PutFile("default", bladeRel(id), "edit"); !errors.Is(err, ErrSourceForbidden) {
			t.Errorf("save %s: %v", id, err)
		}
		if err := site.source.CreateFile("default", bladeRel(id)); !errors.Is(err, ErrSourceForbidden) {
			t.Errorf("new file %s: %v", id, err)
		}
		if _, err := site.registry.CreateHook("default", id, "astro"); !errors.Is(err, ErrExtendCoreID) {
			t.Errorf("create hook %s: %v", id, err)
		}
		if _, err := site.registry.DeleteHook("default", id); !errors.Is(err, ErrExtendCoreID) {
			t.Errorf("remove hook %s: %v", id, err)
		}
		if _, err := site.registry.CreateRoute("default", id); !errors.Is(err, ErrExtendCoreID) {
			t.Errorf("create route %s: %v", id, err)
		}
		if got := mustRead(t, site.page("codehooks/"+id+".astro")); got != "package "+id {
			t.Errorf("%s = %q", id, got)
		}
	}
}

// History made before a blade was core never reaches the package's file: a single-file
// restore is refused, a site restore skips the blade and restores the rest.
func TestRestoresLeaveCoreBladesAlone(t *testing.T) {
	site := featureBladeSite(t)
	const id = "youtube-latest"
	delete(CoreBladeIDs, id) // the old build
	t.Cleanup(func() { CoreBladeIDs[id] = struct{}{} })
	mustWrite(t, site.page("codehooks/"+id+".astro"), "old package")
	site.seal(t, "old-point")
	if err := site.source.PutFile("default", bladeRel(id), "edit"); err != nil {
		t.Fatal(err)
	}
	CoreBladeIDs[id] = struct{}{}
	mustWrite(t, site.page("codehooks/"+id+".astro"), "new package")
	mustWrite(t, site.page("codehooks/cal.astro"), "changed")

	if err := site.history.RestoreFileSlot(site.ctx, bladeRel(id), "stamp-S"); !errors.Is(err, ErrHistoryInvalidPath) {
		t.Errorf("file restore: %v", err)
	}
	for i, want := range []string{bladeRel("cal"), ""} {
		res, err := site.history.RestoreSitePoint(site.ctx, "old-point")
		if err != nil {
			t.Fatal(err)
		}
		if got := sorted(res.Written); got != want || len(res.Deleted) != 0 {
			t.Errorf("site restore %d wrote %q, deleted %v; want %q", i+1, got, res.Deleted, want)
		}
	}
	if got := mustRead(t, site.page("codehooks/"+id+".astro")); got != "new package" {
		t.Errorf("package blade = %q", got)
	}
	if got := mustRead(t, site.page("codehooks/cal.astro")); got != "package cal" {
		t.Errorf("own blade = %q", got)
	}
}

// New file never touches an existing file, and is recorded in history.
func TestCreateFileRefusesExisting(t *testing.T) {
	site := newHistoryTestSite(t)
	mustWrite(t, site.custom("customHelpers.ts"), "mine")
	for _, rel := range []string{"src/custom/customHelpers.ts", "src/custom"} {
		if err := site.source.CreateFile("default", rel); !errors.Is(err, ErrSourceExists) {
			t.Errorf("%s: %v; want ErrSourceExists", rel, err)
		}
	}
	if got := mustRead(t, site.custom("customHelpers.ts")); got != "mine" {
		t.Errorf("existing file = %q", got)
	}
	if err := site.source.CreateFile("default", "src/custom/parts/New.astro"); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, site.custom("parts/New.astro")); got != "" {
		t.Errorf("new file = %q", got)
	}
	slots, err := site.history.ListFileSlots("default", "src/custom/parts/New.astro")
	if err != nil || len(slots) != 1 || slots[0].Existed {
		t.Errorf("slots %+v, %v; want one that says the file did not exist", slots, err)
	}
	if err := site.source.CreateFile("default", "src/lib/x.ts"); !errors.Is(err, ErrSourceInvalidPath) {
		t.Errorf("outside the allowlist: %v", err)
	}
	site.breakMeta(t)
	if err := site.source.CreateFile("default", "src/custom/Other.astro"); err == nil {
		t.Error("created although its history copy could not be written")
	}
	if _, err := os.Stat(site.custom("Other.astro")); !os.IsNotExist(err) {
		t.Error("the refused file was written")
	}
}

// Of several requests for one new file, one makes it and the others are told it exists;
// none runs inside a site restore.
func TestCreateFileOnceAndNotDuringRestore(t *testing.T) {
	site := newHistoryTestSite(t)
	for i := 0; i < 20; i++ {
		rel := fmt.Sprintf("src/custom/New%d.ts", i)
		start := make(chan struct{})
		results := make(chan error, 16)
		for j := 0; j < cap(results); j++ {
			go func() {
				<-start
				results <- site.source.CreateFile("default", rel)
			}()
		}
		close(start)
		made := 0
		for j := 0; j < cap(results); j++ {
			if err := <-results; err == nil {
				made++
			} else if !errors.Is(err, ErrSourceExists) {
				t.Errorf("%s: %v", rel, err)
			}
		}
		if made != 1 {
			t.Errorf("%s was made %d times", rel, made)
		}
	}
	sourceTreeMu.Lock()
	blockedUntil(t, "new file", func() error { return site.source.CreateFile("default", "src/custom/Late.ts") }, sourceTreeMu.Unlock)
}

// CoreBladeIDs are the blades the package overwrites. It needs astro-tractstack
// beside this repo; go test may reuse a cached pass when only that repo changed, so run
// it with -count=1.
func TestCoreBladesMatchPackage(t *testing.T) {
	pkg := filepath.Join("..", "..", "..", "..", "astro-tractstack")
	inject, err := os.ReadFile(filepath.Join(pkg, "utils", "inject-files.ts"))
	if err != nil {
		t.Skip("astro-tractstack is not beside this repo")
	}
	var shipped, core []string
	entry := regexp.MustCompile(`dest: 'src/pages/codehooks/([^']+)\.astro',(\s*protected: true)?`)
	for _, m := range entry.FindAllStringSubmatch(string(inject), -1) {
		if m[2] == "" {
			shipped = append(shipped, m[1])
		}
	}
	for id := range CoreBladeIDs {
		core = append(core, id)
	}
	sort.Strings(shipped)
	sort.Strings(core)
	if !reflect.DeepEqual(core, shipped) {
		t.Errorf("CoreBladeIDs\n%s\nthe package overwrites\n%s", strings.Join(core, " "), strings.Join(shipped, " "))
	}
}

// The site's hooks are its own blades on disk, whatever extend.json says: the file name
// is the id, capitals included, and a blade added or removed is seen at once.
func TestHooksAreTheBladesOnDisk(t *testing.T) {
	site := featureBladeSite(t)
	mustWrite(t, site.page("codehooks/Live.astro"), "---\nimport Live from '@/custom/Live';\n---\n<Live client:visible />")
	mustWrite(t, site.custom("Live.tsx"), "x")
	mustWrite(t, site.page("codehooks/[...hookId].astro"), "package")
	mustWrite(t, site.page("codehooks/.hidden.astro"), "x")
	mustWrite(t, site.page("codehooks/notes.txt"), "x")
	mustWrite(t, site.page("codehooks/folder.astro/inner.txt"), "x")
	if err := os.Symlink(site.custom("Live.tsx"), site.page("codehooks/link.astro")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, RegistryJSONPath("default"), `{"version":1,"manifest":{"file":"src/custom/codehooks.ts","mode":"managed"},"hooks":[{"id":"gone"},{"id":"youtube-live"}],"routes":[{"name":"animals"}]}`)

	registry := func() *ExtendRegistry {
		t.Helper()
		reg, err := site.registry.GetRegistry("default")
		if err != nil {
			t.Fatal(err)
		}
		return reg
	}
	reg := registry()
	if got := hookIDs(reg); got != "Live,cal" || len(reg.Routes) != 1 {
		t.Fatalf("hooks %s, %d routes; want Live,cal and the route", got, len(reg.Routes))
	}
	for _, h := range reg.Hooks {
		if h.ID == "Live" && (h.Kind != "astro+jsx" || *h.Blade != bladeRel("Live") || !reflect.DeepEqual(h.Files, []string{"src/custom/Live.tsx"})) {
			t.Errorf("Live = %+v", h)
		}
	}
	if err := site.source.CreateFile("default", bladeRel("Give")); err != nil {
		t.Fatal(err)
	}
	if _, err := site.registry.CreateHook("default", "my-hook", "astro"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.registry.CreateHook("default", "cal", "astro"); !errors.Is(err, ErrExtendTrunkExists) {
		t.Errorf("a second cal: %v", err)
	}
	if got := hookIDs(registry()); got != "Give,Live,cal,my-hook" {
		t.Errorf("after adding two: %s", got)
	}
	if err := os.Remove(site.page("codehooks/cal.astro")); err != nil {
		t.Fatal(err)
	}
	if got := hookIDs(registry()); got != "Give,Live,my-hook" {
		t.Errorf("after removing one: %s", got)
	}
	if _, err := os.Stat(site.custom("codehooks.ts")); !os.IsNotExist(err) {
		t.Error("a codehooks.ts was written")
	}
}

// Deleting one of the site's own files keeps its content in history, where a new file of
// the same name finds it. What the package needs, hook and route blades and everything
// outside src/custom are refused.
func TestDeleteFile(t *testing.T) {
	site := featureBladeSite(t)
	for rel, want := range map[string]error{
		"src/custom/HeaderWidget.astro":           ErrSourceRequired,
		"src/custom/customHelpers.ts":             ErrSourceRequired,
		"src/custom/./customHelpers.ts":           ErrSourceRequired,
		bladeRel("cal"):                           ErrSourceInvalidPath,
		"src/custom/../pages/codehooks/cal.astro": ErrSourceInvalidPath,
		"src/custom":                              ErrSourceInvalidPath,
		"src/custom/extend.json":                  ErrSourceInvalidPath,
		"src/custom/.env":                         ErrSourceInvalidPath,
		"src/lib/x.ts":                            ErrSourceInvalidPath,
		"":                                        ErrSourceInvalidPath,
		"src/custom/parts":                        ErrSourceNotFound,
		"src/custom/none.ts":                      ErrSourceNotFound,
	} {
		if strings.HasSuffix(rel, ".ts") || strings.HasSuffix(rel, "Widget.astro") || strings.HasSuffix(rel, ".json") || strings.HasSuffix(rel, ".env") {
			if !strings.HasSuffix(rel, "none.ts") {
				mustWrite(t, filepath.Join(site.srcRoot, rel), "keep")
			}
		}
		mustWrite(t, site.custom("parts/Mine.astro"), "mine")
		if err := site.source.DeleteFile("default", rel); !errors.Is(err, want) {
			t.Errorf("%q: %v; want %v", rel, err, want)
		}
	}
	for _, kept := range []string{"src/custom/HeaderWidget.astro", "src/custom/customHelpers.ts", bladeRel("cal"), "src/custom/extend.json", "src/lib/x.ts"} {
		mustRead(t, filepath.Join(site.srcRoot, kept))
	}

	const rel = "src/custom/parts/Mine.astro"
	if err := site.source.DeleteFile("default", rel); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(site.custom("parts")); !os.IsNotExist(err) {
		t.Error("the emptied folder is left")
	}
	if err := site.source.CreateFile("default", rel); err != nil {
		t.Fatal(err)
	}
	if err := site.history.RestoreFileSlot(site.ctx, rel, "stamp-S"); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, site.custom("parts/Mine.astro")); got != "mine" {
		t.Errorf("restored = %q", got)
	}

	mustWrite(t, site.custom("Other.astro"), "other")
	sourceTreeMu.Lock()
	blockedUntil(t, "delete", func() error { return site.source.DeleteFile("default", "src/custom/Other.astro") }, sourceTreeMu.Unlock)
	mustWrite(t, site.custom("Last.astro"), "last")
	site.breakMeta(t)
	if err := site.source.DeleteFile("default", "src/custom/Last.astro"); err == nil {
		t.Error("deleted although its history copy could not be written")
	}
	mustRead(t, site.custom("Last.astro"))
}
