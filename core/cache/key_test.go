package cache_test

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
)

func base() cache.Ingredients {
	return cache.Ingredients{
		Definition: "def1", Command: []string{"go test ./..."}, Dir: "sub", Env: map[string]string{"A": "1"},
		Inherited: []string{"HOME=/h", "PATH=/bin"}, Isolate: "", Inputs: []cache.File{{Path: "a.go", Digest: "d1"}, {Path: "b.go", Digest: "d2"}},
		Always: []cache.File{{Path: "mise.toml", Digest: "m1"}}, Modules: []string{"x@v1"}, Tools: []cache.Tool{{Command: "go version", Digest: "g1"}},
		Needs: []cache.Need{{ID: "build", Key: "k1"}}, Units: []string{"m/a"},
	}
}

func TestKeyIsStableAndIgnoresTheOrderOfLists(t *testing.T) {
	a, b := base(), base()
	slices.Reverse(b.Inputs)
	slices.Reverse(b.Inherited)
	b.Units = []string{"m/a"}
	if cache.Key(a) != cache.Key(b) || len(cache.Key(a)) != 64 {
		t.Fatalf("keys %s %s", cache.Key(a), cache.Key(b))
	}
}

func TestEveryIngredientChangesTheKey(t *testing.T) {
	want := cache.Key(base())
	for name, change := range map[string]func(*cache.Ingredients){
		"definition": func(i *cache.Ingredients) { i.Definition = "def2" },
		"command":    func(i *cache.Ingredients) { i.Command = []string{"go test -race ./..."} },
		"dir":        func(i *cache.Ingredients) { i.Dir = "other" },
		"env":        func(i *cache.Ingredients) { i.Env = map[string]string{"A": "2"} },
		"inherited":  func(i *cache.Ingredients) { i.Inherited = []string{"HOME=/h", "PATH=/usr/bin"} },
		"isolate":    func(i *cache.Ingredients) { i.Isolate = "worktree" },
		"input": func(i *cache.Ingredients) {
			i.Inputs = []cache.File{{Path: "a.go", Digest: "d9"}, {Path: "b.go", Digest: "d2"}}
		},
		"new input": func(i *cache.Ingredients) { i.Inputs = append(i.Inputs, cache.File{Path: "c.go", Digest: "d3"}) },
		"always":    func(i *cache.Ingredients) { i.Always = []cache.File{{Path: "mise.toml", Digest: "m2"}} },
		"module":    func(i *cache.Ingredients) { i.Modules = []string{"x@v2"} },
		"tool":      func(i *cache.Ingredients) { i.Tools = []cache.Tool{{Command: "go version", Digest: "g2"}} },
		"need":      func(i *cache.Ingredients) { i.Needs = []cache.Need{{ID: "build", Key: "k2"}} },
		"units":     func(i *cache.Ingredients) { i.Units = []string{"m/b"} },
		"external":  func(i *cache.Ingredients) { i.External = "abc" },
	} {
		in := base()
		change(&in)
		if cache.Key(in) == want {
			t.Errorf("%s: the key did not change", name)
		}
	}
}

func TestDescribeNamesVariablesButNeverTheirValues(t *testing.T) {
	in := base()
	in.Env = map[string]string{"TOKEN": "s3cr3t"}
	in.Inherited = []string{"API_KEY=hunter2"}
	text := strings.Join(cache.Describe(in), "\n")
	if strings.Contains(text, "s3cr3t") || strings.Contains(text, "hunter2") || !strings.Contains(text, "TOKEN") || !strings.Contains(text, "inherited env: 1 variables") {
		t.Fatalf("describe:\n%s", text)
	}
}

func TestKeyOfSortedInputsMakesNoSortedCopyOfThem(t *testing.T) {
	files := make([]cache.File, 300)
	for i := range files {
		files[i] = cache.File{Path: fmt.Sprintf("src/f%04d.go", i), Digest: "d"}
	}
	in := cache.Ingredients{Command: []string{"go build"}, Inputs: files, Always: files[:5]}
	want := cache.Key(in)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 50 {
		_ = cache.Key(in)
	}
	runtime.ReadMemStats(&after)
	if got := (after.TotalAlloc - before.TotalAlloc) / 50; got > 20_000 {
		t.Fatalf("Key allocated %d bytes", got)
	}
	shuffled := slices.Clone(files)
	slices.Reverse(shuffled)
	in.Inputs = shuffled
	if cache.Key(in) != want {
		t.Fatal("the key depends on the order of the inputs")
	}
}

func TestKeyIsTheDigestOfTheCanonicalJSON(t *testing.T) {
	in := base()
	in.Always = []cache.File{}
	in.Modules = []string{}
	in.Inherited = []string{"B=1", "A=2"}
	want := in
	want.Always = nil
	want.Modules = nil
	slices.Sort(want.Inherited)
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if got := cache.Key(in); got != cache.Digest(data) {
		t.Fatalf("key %s, digest of the canonical form %s", got, cache.Digest(data))
	}
}
