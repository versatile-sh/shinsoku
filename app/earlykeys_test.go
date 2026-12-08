package app_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

type editDuringHead struct {
	port.Repo
	once sync.Once
	edit func()
}

func (r *editDuringHead) Head(ctx context.Context, dir string) (schema.Git, bool) {
	r.once.Do(func() {
		time.Sleep(300 * time.Millisecond)
		r.edit()
	})
	return r.Repo.Head(ctx, dir)
}

func TestAnInputEditedWhileTheRepositoryIsReadNeverStoresUnderTheKeyOfTheUneditedFile(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"shinsoku.yml": "version: 1\ngates:\n  check:\n    cache: {agreements: 1}\n    steps:\n      - id: s\n        run: grep -q edited src/a.txt\n        inputs: [\"src/**\"]\n",
		".gitignore":   ".shinsoku/\n",
		"src/a.txt":    "orig\n",
	})
	git(t, dir, "init", "-q", "-b", "main")
	commitChange(t, dir, "init")
	env := newEnv(t, dir)
	env.Registry.Repo = &editDuringHead{Repo: env.Registry.Repo, edit: func() { writeFiles(t, dir, map[string]string{"src/a.txt": "edited\n"}) }}
	first := runReport(t, cli(t, env, "run", "--json"))
	if first.Status != schema.StatusPassed {
		t.Fatalf("the first run sees the edit before its step runs and passes: %s", first.Status)
	}
	writeFiles(t, dir, map[string]string{"src/a.txt": "orig\n"})
	second := runReport(t, cli(t, newEnv(t, dir), "run", "--json"))
	one, two := first.Steps[0].Cache, second.Steps[0].Cache
	if one.Stored && one.Key == two.Key {
		t.Fatalf("the pass of the edited file was stored under the key of the unedited file %s", one.Key)
	}
	if d := cacheDecisions(second)["s"]; d != schema.CacheAbsent+"/"+string(schema.StatusFailed) {
		t.Fatalf("the unedited file must find no entry and fail, got %s", d)
	}
}
