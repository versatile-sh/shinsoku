package fingerprint_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/fingerprint"
)

const (
	portableKey     = "da1c38faef9737690851193a5cef388b6c05020c443a69561a04bff91b3ba3b1"
	portableLinkKey = "4108cbe1b5c1e6c5018235f632d93c148564339b08fe4a6b24dd41828cc6b0f5"
)

var portableFiles = map[string]string{
	"README.md":       "# fixture\n",
	"src/a.txt":       "alpha\nbeta\n",
	"src/deep/b.go":   "package deep\n",
	"src/deep/c.json": "{\"k\": 1}\n",
}

func portableKeyOf(t *testing.T, root string) (string, []cache.File) {
	t.Helper()
	files, err := fingerprint.Tree{Root: root}.Files([]string{"**"})
	if err != nil {
		t.Fatal(err)
	}
	return cache.Key(cache.Ingredients{Definition: "build", Command: []string{"make"}, Dir: "src/deep", Inputs: files}), files
}

func TestTheSameFilesGiveTheSameKeyOnEveryOperatingSystem(t *testing.T) {
	root := t.TempDir()
	write(t, root, portableFiles)
	key, files := portableKeyOf(t, root)
	for _, f := range files {
		if strings.Contains(f.Path, `\`) {
			t.Errorf("the key names %q with a backslash", f.Path)
		}
	}
	if key != portableKey {
		t.Fatalf("key %s, want %s on every operating system: %v", key, portableKey, files)
	}
}

func TestASymlinkGivesTheSameKeyOnEveryOperatingSystem(t *testing.T) {
	root := t.TempDir()
	write(t, root, portableFiles)
	if err := os.Symlink("deep/b.go", filepath.Join(root, "src", "link")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("this Windows account cannot make a symlink: %v", err)
		}
		t.Fatal(err)
	}
	if key, files := portableKeyOf(t, root); key != portableLinkKey {
		t.Fatalf("key %s, want %s on every operating system: %v", key, portableLinkKey, files)
	}
}

func TestACRLFCheckoutNeverSharesTheKeyOfAnLFOne(t *testing.T) {
	root := t.TempDir()
	crlf := map[string]string{}
	for name, content := range portableFiles {
		crlf[name] = strings.ReplaceAll(content, "\n", "\r\n")
	}
	write(t, root, crlf)
	if key, _ := portableKeyOf(t, root); key == portableKey {
		t.Fatal("a CRLF checkout has the key of the LF one, so a task that reads the line endings could be served a stale pass")
	}
}
