package lockfile

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const yarnPinned = `# yarn lockfile v1


ms@2.1.2, ms@2.1.3, ms@^2.1.3:
  version "2.1.2"
  resolved "https://registry.yarnpkg.com/ms/-/ms-2.1.2.tgz"

once@1.4.0:
  version "1.4.0"
`

func TestYarnKeepsTheResolutionDescriptorOfAKeptEntry(t *testing.T) {
	for _, tc := range []struct {
		pinned map[string]bool
		want   string
	}{
		{nil, "ms@2.1.3:"},
		{map[string]bool{"ms@2.1.2": true}, "ms@2.1.2, ms@2.1.3:"},
		{map[string]bool{"once@2.0.0": true}, "ms@2.1.3:"},
	} {
		out, err := pruneYarn([]byte(yarnPinned), selection{descs: map[string]bool{"ms@2.1.3": true}, pinned: tc.pinned}, false)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(out), "\n")
		if !slices.Contains(lines, tc.want) || strings.Contains(string(out), "once@") {
			t.Errorf("pinned %v:\n%s", tc.pinned, out)
		}
	}
}

func TestYarnResolutionsNameTheDescriptorTheyPin(t *testing.T) {
	fsys := fstest.MapFS{"package.json": {Data: []byte(`{"resolutions": {"**/ms": "2.1.2", "@scope/pkg": "1.0.0", "a/@s/b": "2.0.0", "c": "3.0.0"}}`)}}
	got, err := yarnResolutions(fsys)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"@s/b@2.0.0", "@scope/pkg@1.0.0", "c@3.0.0", "ms@2.1.2"}
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		t.Fatalf("descriptors %v, want %v", keys, want)
	}
}
