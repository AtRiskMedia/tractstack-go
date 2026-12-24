package services

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const testBrandColours = "222222,333333,444444,555555,666666,777777,888888,999999"

// An Extend save from a buffer loaded before a brand-colour save is refused, and the
// brand colours stay; after a reload the save goes through.
func TestCustomCSSStaleSaveIsRefused(t *testing.T) {
	site := newHistoryTestSite(t)
	css := CustomCSSPath(config.BackendPath, "default")
	mustWrite(t, css, ":root { --brand-1: #000000; }")

	_, _, staleHash, err := site.css.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(site.backend, "config", "default", "media")
	if err := NewConfigService(testsupport.QuietLogger(t)).updateBrandColorsInCustomCSS(mediaPath, testBrandColours); err != nil {
		t.Fatal(err)
	}

	_, _, err = site.css.PutIfMatch(site.ctx, ":root { --brand-1: #000000; } a{}", staleHash)
	if !errors.Is(err, ErrCustomCSSConflict) {
		t.Fatalf("stale save: err = %v, want ErrCustomCSSConflict", err)
	}
	if got := mustRead(t, css); got != ":root { --brand-1: #222222; }" {
		t.Fatalf("after refused save custom.css = %q", got)
	}

	content, _, freshHash, err := site.css.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	_, written, err := site.css.PutIfMatch(site.ctx, content+" a{}", freshHash)
	if err != nil {
		t.Fatalf("fresh save: %v", err)
	}
	_, _, onDisk, err := site.css.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	if written != onDisk {
		t.Fatalf("returned hash %q, file hash %q", written, onDisk)
	}
	if _, _, err := site.css.PutIfMatch(site.ctx, "b{}", written); err != nil {
		t.Fatalf("save with the hash a save returned: %v", err)
	}
}

// Without a base hash (a history restore, an older client) Put writes unconditionally.
func TestCustomCSSPutWithoutBaseHash(t *testing.T) {
	site := newHistoryTestSite(t)
	css := CustomCSSPath(config.BackendPath, "default")
	mustWrite(t, css, "a{}")
	if _, _, err := site.css.PutIfMatch(site.ctx, "b{}", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := site.css.Put(site.ctx, "c{}"); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, css); got != "c{}" {
		t.Fatalf("custom.css = %q", got)
	}
}

// The brand-colour save and the Extend save share custom.css's write mutex, so one
// cannot land between the other's read and write.
func TestCustomCSSWritersShareWriteMutex(t *testing.T) {
	site := newHistoryTestSite(t)
	css := CustomCSSPath(config.BackendPath, "default")
	mustWrite(t, css, ":root { --brand-1: #000000; }")
	mediaPath := filepath.Join(site.backend, "config", "default", "media")

	writers := map[string]func() error{
		"brand save": func() error {
			return NewConfigService(testsupport.QuietLogger(t)).updateBrandColorsInCustomCSS(mediaPath, testBrandColours)
		},
		"extend save": func() error {
			_, err := site.css.Put(site.ctx, ":root { --brand-1: #000000; }")
			return err
		},
	}
	for name, write := range writers {
		mu := customCSSWriteMu("default")
		mu.Lock()
		done := make(chan error, 1)
		go func() { done <- write() }()
		select {
		case err := <-done:
			mu.Unlock()
			t.Fatalf("%s ran while the write mutex was held (err %v)", name, err)
		case <-time.After(100 * time.Millisecond):
		}
		mu.Unlock()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not finish after the write mutex was released", name)
		}
	}
}
