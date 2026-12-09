package app_test

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestWatchFilterWatchesOnlyTheSelectedTasks(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		first []string
		units int
		edit  string
		rerun []string
	}{
		{"a package", []string{"--filter=util"}, []string{"util:lint"}, 1, "packages/util/src/index.ts", []string{"util:lint"}},
		{"a package task", []string{"--filter=web#build"}, []string{"ui:build", "web:build"}, 1, "apps/web/src/index.ts", []string{"ui:build", "web:build"}},
		{"a task tag in a folder", []string{"--filter=tag:check{./packages/*}"}, []string{"ui:build", "ui:lint", "util:lint"}, 2, "packages/ui/src/index.ts", []string{"ui:build", "ui:lint"}},
		{"a named task and a package", []string{"build", "--filter=@acme/ui"}, []string{"ui:build"}, 1, "packages/ui/src/index.ts", []string{"ui:build"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, extra := watchWorkspace(t, "", `,"tags":["check"]`)
			w := startWatch(t, dir, extra, tc.args...)
			waitFor(t, "the first runs", func() bool { return w.finished() >= tc.units && len(w.log()) >= len(tc.first) })
			sameSet(t, "the first run", w.log(), tc.first)
			got := w.edit(tc.edit, "2\n", 1)
			sameSet(t, "an edit of "+tc.edit, got, tc.rerun)
		})
	}
}

func TestWatchFilterThatSelectsNoTaskExitsTwoWithTheFix(t *testing.T) {
	dir, extra := watchWorkspace(t, "", `,"tags":["check"]`)
	for _, args := range [][]string{{"--filter=tag:nothing"}, {"lint", "--filter=web#build"}} {
		res := cli(t, newEnv(t, dir, extra...), append([]string{"watch"}, args...)...)
		if res.code != app.ExitUsage || !strings.Contains(res.stderr, "selects no task to watch") {
			t.Errorf("%v: exit %d\n%s", args, res.code, res.stderr)
		}
	}
}
