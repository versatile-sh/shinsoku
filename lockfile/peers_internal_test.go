package lockfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPruneDropsThePeerReferenceToADroppedWorkspacePackage(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "prune", "npm"))); err != nil {
		t.Fatal(err)
	}
	b := filepath.Join(dir, "packages", "b", "package.json")
	manifest := `{"name":"b","version":"1.0.0","main":"index.js","dependencies":{"d":"*","ms":"2.1.3"},"peerDependencies":{"other":"*"}}`
	if err := os.WriteFile(b, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	w := loadWorkspace(t, dir)
	for _, keep := range [][]string{{"b", "d"}, {"b", "d", "other"}} {
		pruned, err := Prune(os.DirFS(dir), w.Manager, w, keep)
		if err != nil {
			t.Fatal(err)
		}
		got, edited := pruned.Manifests["packages/b"]
		if len(keep) == 3 {
			if edited {
				t.Errorf("keeping other still rewrote packages/b:\n%s", got)
			}
			continue
		}
		if !edited || strings.Contains(string(got), "peerDependencies") || !strings.Contains(string(got), `"ms"`) {
			t.Errorf("packages/b after dropping other:\n%s", got)
		}
	}
}
