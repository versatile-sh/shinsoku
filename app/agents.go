package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	agentsFile       = "AGENTS.md"
	agentsBlockStart = "<!-- shinsoku agent guidance: start -->"
	agentsBlockEnd   = "<!-- shinsoku agent guidance: end -->"
	maxLinkHops      = 8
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
	name, err := linkTarget(root, agentsFile)
	if err != nil {
		return err
	}
	old, err := root.ReadFile(name)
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
	if st, err := root.Stat(name); err == nil {
		mode = st.Mode().Perm()
	}
	tmp := name + ".shinsoku-tmp"
	err = root.WriteFile(tmp, next, mode)
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}

func linkTarget(root *os.Root, name string) (string, error) {
	for range maxLinkHops + 1 {
		st, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
		if st.Mode()&fs.ModeSymlink == 0 {
			return name, nil
		}
		to, err := root.Readlink(name)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(to) {
			return "", fmt.Errorf("%s links to %s (fix: make the link relative to a file in the project, or turn agentGuidance off)", name, to)
		}
		name = filepath.Join(filepath.Dir(name), to)
	}
	return "", fmt.Errorf("%s: more than %d links in a row (fix: link it to the file directly)", agentsFile, maxLinkHops)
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
