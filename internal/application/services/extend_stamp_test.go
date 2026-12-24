package services

import (
	"os"
	"path/filepath"
	"testing"
)

func writeStamp(t *testing.T, root, jobID, builtAt string) {
	t.Helper()
	dir := filepath.Join(root, "src", "generated")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "export const buildStamp = { jobId: '" + jobID + "', builtAt: '" + builtAt + "' };\n"
	if err := os.WriteFile(filepath.Join(dir, "buildStamp.ts"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadBuildStamp(t *testing.T) {
	type stamp struct{ jobID, builtAt string }
	for _, tc := range []struct {
		name          string
		stamp         *stamp // nil: no stamp file is written
		trailingSlash bool   // on the backend path given to ReadBuildStamp
		wantJobID     string
		wantBuiltAt   string
	}{
		{"ok", &stamp{"01ABCDEF", "2026-11-07T12:00:00Z"}, true, "01ABCDEF", "2026-11-07T12:00:00Z"},
		{"missing", nil, false, "dev", ""},
		{"empty job id", &stamp{"", "x"}, false, "dev", ""},
		{"dev inject", &stamp{"dev", ""}, false, "dev", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			backend := filepath.Join(tmp, "t8k-go-server")
			src := filepath.Join(tmp, "src", "my-tractstack")
			for _, dir := range []string{backend, src} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tc.stamp != nil {
				writeStamp(t, src, tc.stamp.jobID, tc.stamp.builtAt)
			}
			if tc.trailingSlash {
				backend += "/"
			}

			got := ReadBuildStamp(backend)
			if got.JobID != tc.wantJobID || got.BuiltAt != tc.wantBuiltAt {
				t.Fatalf("got %+v, want %s/%q", got, tc.wantJobID, tc.wantBuiltAt)
			}
		})
	}
}
