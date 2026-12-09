package sched

import (
	"path/filepath"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
)

type goKind int

const (
	notGo goKind = iota
	goCompile
	goCheck
)

// goKindOf reports whether the first command of a step is go build or go install (it fills the build cache) or go vet or go test (it reads it).
func goKindOf(run []string) goKind {
	if len(run) == 0 {
		return notGo
	}
	f := strings.Fields(run[0])
	for len(f) > 0 && strings.Contains(f[0], "=") && !strings.HasPrefix(f[0], "-") {
		f = f[1:]
	}
	if len(f) < 2 || f[0] != "go" {
		return notGo
	}
	switch f[1] {
	case "build", "install":
		return goCompile
	case "vet", "test":
		return goCheck
	}
	return notGo
}

func sameDir(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// warming reports whether step is a go vet or go test that must wait for a go build or go install of its directory that is running, or ready and not yet started, so the packages compile once in the shared build cache.
func (st *state) warming(step port.Step) bool {
	if goKindOf(step.Run) != goCheck {
		return false
	}
	for i, other := range st.order {
		if other.ID == step.ID || goKindOf(other.Run) != goCompile || other.Persistent || !sameDir(other.Dir, step.Dir) {
			continue
		}
		if st.records[i] != nil || !st.started[i] && !st.ready(other) {
			continue
		}
		return true
	}
	return false
}
