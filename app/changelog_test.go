package app_test

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

func TestEachChangelogSectionListsAChangeOnce(t *testing.T) {
	f, err := os.Open("../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var release, section string
	seen := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "## "):
			release = line
		case strings.HasPrefix(line, "### "):
			section = line
		case strings.HasPrefix(line, "- "):
			words := strings.Fields(line)[1:]
			key := release + "|" + section + "|" + strings.Join(words[:min(6, len(words))], " ")
			if first, dup := seen[key]; dup {
				t.Errorf("CHANGELOG.md:%d repeats the change of line %d in %s %s", n, first, release, section)
			}
			seen[key] = n
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
}
