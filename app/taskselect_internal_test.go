package app

import (
	"errors"
	"strings"
	"testing"
)

func TestPackageCommandsRefuseTaskSelectors(t *testing.T) {
	for _, raw := range []string{"tag:check", "!tag:x...", "web#build"} {
		_, err := packageSelectors([]string{"web", raw})
		var u usageError
		if !errors.As(err, &u) || !strings.Contains(err.Error(), "selects tasks") {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if sels, err := packageSelectors([]string{"web", "...ui"}); err != nil || len(sels) != 2 {
		t.Errorf("package selectors: %v %v", sels, err)
	}
}
