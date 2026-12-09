package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

const (
	agentsFile       = "AGENTS.md"
	agentsBlockStart = "<!-- shinsoku agent guidance: start -->"
	agentsBlockEnd   = "<!-- shinsoku agent guidance: end -->"
)

const agentsBlock = agentsBlockStart + `
## shinsoku

This repository runs its tasks with shinsoku, a task runner that reads ` + "`turbo.json`" + `.

- ` + "`shinsoku help`" + ` lists the commands, and ` + "`shinsoku help <command>`" + ` documents one.
- ` + "`shinsoku ls`" + ` lists the tasks, ` + "`shinsoku run <task>`" + ` runs one with the tasks it needs, and ` + "`shinsoku query --schema`" + ` prints the GraphQL schema of the workspace.
- Documentation: ` + docsURL + `

shinsoku keeps this block while ` + "`agentGuidance`" + ` is true in the configuration; edit outside it.
` + agentsBlockEnd + "\n"

func writeAgentGuidance(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	old, err := root.ReadFile(agentsFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	next, err := withAgentBlock(old)
	if err != nil {
		return err
	}
	if bytes.Equal(old, next) {
		return nil
	}
	mode := fs.FileMode(0o644)
	if st, err := root.Stat(agentsFile); err == nil {
		mode = st.Mode().Perm()
	}
	tmp := agentsFile + ".shinsoku-tmp"
	if err := root.WriteFile(tmp, next, mode); err != nil {
		return err
	}
	if err := root.Rename(tmp, agentsFile); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}

func withAgentBlock(old []byte) ([]byte, error) {
	start := bytes.Index(old, []byte(agentsBlockStart))
	end := bytes.Index(old, []byte(agentsBlockEnd))
	switch {
	case start < 0 && end < 0:
		out := bytes.TrimRight(old, "\n")
		if len(out) > 0 {
			out = append(out, "\n\n"...)
		}
		return append(out, agentsBlock...), nil
	case start < 0 || end < start || bytes.Count(old, []byte(agentsBlockStart)) > 1 || bytes.Count(old, []byte(agentsBlockEnd)) > 1:
		return nil, fmt.Errorf("%s holds a broken shinsoku block (fix: keep exactly one %q line and one %q line after it, or remove both)", agentsFile, agentsBlockStart, agentsBlockEnd)
	}
	tail := old[end+len(agentsBlockEnd):]
	tail = bytes.TrimPrefix(tail, []byte("\n"))
	out := append(bytes.Clone(old[:start]), agentsBlock...)
	return append(out, tail...), nil
}
