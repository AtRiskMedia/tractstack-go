//go:build fts5

package services

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/redirect"
	_ "github.com/mattn/go-sqlite3"
)

func setupRedirectRepo(t *testing.T) *redirect.SQLRedirectRepository {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	return redirect.NewRedirectRepository(db, nil)
}

// livePagesOf stands in for the page table: the slugs that are live pages.
func livePagesOf(slugs ...string) pageExists {
	return func(slug string) (bool, error) {
		for _, s := range slugs {
			if s == slug {
				return true, nil
			}
		}
		return false, nil
	}
}

func redirectMap(t *testing.T, repo *redirect.SQLRedirectRepository) map[string]string {
	t.Helper()
	all, err := repo.FindAll("t")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, rd := range all {
		got[rd.FromSlug] = rd.ToSlug
	}
	return got
}

// A saved redirect is normalised and found again; each guard refuses its case.
func TestAddRedirectGuards(t *testing.T) {
	repo := setupRedirectRepo(t)
	live := livePagesOf("new-page", "about")

	rd, err := addRedirect(repo, "t", live, " /old-page/ ", "new-page")
	if err != nil || rd == nil || rd.FromSlug != "old-page" || rd.ToSlug != "new-page" {
		t.Fatalf("add = %+v, %v", rd, err)
	}

	cases := []struct {
		name, from, to string
		want           error
	}{
		{"bad slug", "Old Page", "new-page", ErrRedirectSlug},
		{"empty", "/", "new-page", ErrRedirectSlug},
		{"nested path", "a/b", "new-page", ErrRedirectSlug},
		{"self", "new-page", "/new-page", ErrRedirectSelf},
		{"shadows a live page", "about", "new-page", ErrRedirectShadow},
		{"target not a page", "gone", "old-page", ErrRedirectNoTarget},
	}
	for _, tc := range cases {
		if _, err := addRedirect(repo, "t", live, tc.from, tc.to); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	if got := redirectMap(t, repo); len(got) != 1 {
		t.Errorf("refused redirects were saved: %v", got)
	}
}

// A redirect aimed at a slug whose page is gone is pointed on when that slug gets
// its own redirect, so no chain forms.
func TestAddRedirectCollapsesChain(t *testing.T) {
	repo := setupRedirectRepo(t)
	if err := repo.Save("t", "a", "b"); err != nil {
		t.Fatal(err)
	}
	if _, err := addRedirect(repo, "t", livePagesOf("c"), "b", "c"); err != nil {
		t.Fatal(err)
	}
	got := redirectMap(t, repo)
	if got["a"] != "c" || got["b"] != "c" {
		t.Errorf("redirects = %v, want a and b to c", got)
	}
}

// Renaming a page adds one redirect, keeps every redirect one hop, and moving a page
// back to an old slug drops that slug's redirect instead of making a loop.
func TestPageMovedNoChainNoLoop(t *testing.T) {
	repo := setupRedirectRepo(t)
	steps := [][2]string{{"a", "b"}, {"b", "c"}, {"c", "a"}}
	for _, s := range steps {
		if err := pageMoved(repo, "t", s[0], s[1]); err != nil {
			t.Fatal(err)
		}
	}
	got := redirectMap(t, repo)
	want := map[string]string{"b": "a", "c": "a"}
	if len(got) != len(want) || got["b"] != "a" || got["c"] != "a" {
		t.Errorf("redirects = %v, want %v", got, want)
	}
	for from, to := range got {
		if _, again := got[to]; again {
			t.Errorf("chain: %s -> %s is itself redirected", from, to)
		}
	}
	if err := pageMoved(repo, "t", "a", "a"); err != nil {
		t.Fatal(err)
	}
	if n := len(redirectMap(t, repo)); n != 2 {
		t.Errorf("an unchanged slug added a redirect: %d rows", n)
	}
}

// Delete reports whether there was a redirect to remove.
func TestRedirectDelete(t *testing.T) {
	repo := setupRedirectRepo(t)
	if err := repo.Save("t", "old", "new"); err != nil {
		t.Fatal(err)
	}
	if found, err := repo.Delete("t", "old"); err != nil || !found {
		t.Fatalf("delete = %v, %v", found, err)
	}
	if found, err := repo.Delete("t", "old"); err != nil || found {
		t.Errorf("second delete = %v, %v, want not found", found, err)
	}
	if rd, err := repo.FindByFrom("t", "old"); err != nil || rd != nil {
		t.Errorf("find after delete = %+v, %v", rd, err)
	}
}

// A redirect can only point at a page slug on the same site: the rename hook and the
// admin API refuse anything else, and a bad row already stored is never served.
func TestRedirectStaysOnSite(t *testing.T) {
	offsite := []string{"/evil.com", "//evil.com", "https://evil.com", `\\evil.com`, `/\evil.com`, "evil.com", "a/b"}
	for _, to := range offsite {
		repo := setupRedirectRepo(t)
		if err := pageMoved(repo, "t", "old", to); !errors.Is(err, ErrRedirectSlug) {
			t.Errorf("rename to %q: err = %v, want %v", to, err, ErrRedirectSlug)
		}
		if _, err := addRedirect(repo, "t", livePagesOf(to), "old", to); !errors.Is(err, ErrRedirectSlug) {
			t.Errorf("add to %q: err = %v, want %v", to, err, ErrRedirectSlug)
		}
		if got := redirectMap(t, repo); len(got) != 0 {
			t.Errorf("%q: redirects saved: %v", to, got)
		}
		if err := repo.Save("t", "old", to); err != nil {
			t.Fatal(err)
		}
		if got, err := resolveRedirect(repo, "t", "old"); err != nil || got != "" {
			t.Errorf("stored %q resolves to %q, %v; want nothing", to, got, err)
		}
	}

	repo := setupRedirectRepo(t)
	if err := pageMoved(repo, "t", "old", "new-page"); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveRedirect(repo, "t", "/old/"); err != nil || got != "new-page" {
		t.Errorf("resolve = %q, %v; want new-page", got, err)
	}
	if err := pageMoved(repo, "t", "Legacy_Slug", "new-page"); !errors.Is(err, ErrRedirectSlug) {
		t.Errorf("legacy old slug: err = %v, want %v", err, ErrRedirectSlug)
	}
}

// Adding a redirect to a page whose slug still has a stale redirect drops that
// redirect instead of turning it into a loop.
func TestAddRedirectNoSelfLoop(t *testing.T) {
	repo := setupRedirectRepo(t)
	if err := pageMoved(repo, "t", "old", "new"); err != nil {
		t.Fatal(err)
	}
	// A new page takes the slug "old", then the page "new" is deleted.
	if _, err := addRedirect(repo, "t", livePagesOf("old"), "new", "old"); err != nil {
		t.Fatal(err)
	}
	got := redirectMap(t, repo)
	if len(got) != 1 || got["new"] != "old" {
		t.Errorf("redirects = %v, want only new -> old", got)
	}
	for from, to := range got {
		if from == to {
			t.Errorf("loop: %s -> %s", from, to)
		}
	}
}
