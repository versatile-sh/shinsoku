package envpat

import (
	"slices"
	"testing"
)

func TestAWindowsStrictStepKeepsWhatAProgramNeedsToStartInAnyCase(t *testing.T) {
	base := strictBase("windows")
	for _, name := range []string{"Path", "SystemRoot", "ComSpec", "PATHEXT", "windir", "SystemDrive"} {
		if !baseName(base, name, true) {
			t.Errorf("%s is not kept in a strict step on Windows", name)
		}
	}
	if baseName(base, "HOME", true) {
		t.Error("HOME is kept in a strict step on Windows")
	}
}

func TestAUnixStrictStepMatchesTheBaseByExactName(t *testing.T) {
	base := strictBase("linux")
	if !baseName(base, "PATH", false) || baseName(base, "Path", false) || baseName(base, "COMSPEC", false) {
		t.Fatalf("the Unix base %v matched by case or kept a Windows name", base)
	}
}

func TestAWindowsStrictStepMatchesDeclaredAndPassedNamesInAnyCase(t *testing.T) {
	environ := []string{"PATH_EXTRA=1", "Api_Token=2", "HOME=3", "Api_Secret=4"}
	got := strict(environ, StrictBase, []string{"Path_Extra"}, []string{"api_*", "!API_SECRET"}, true)
	if want := []string{"PATH_EXTRA=1", "Api_Token=2"}; !slices.Equal(got, want) {
		t.Fatalf("strict env %v, want %v", got, want)
	}
	if got := strict(environ, nil, []string{"Path_Extra"}, []string{"api_*"}, false); len(got) != 0 {
		t.Fatalf("a Unix strict step matched names by case: %v", got)
	}
}

func TestTheHashedVariablesAreOnlyTheDeclaredOnesNeverTheBase(t *testing.T) {
	environ := []string{"PATH=/bin", "SHELL=/bin/sh", "SYSTEMROOT=C:\\Windows", "Api_Token=2", "OTHER=3"}
	if got, want := strict(environ, nil, []string{"API_*"}, nil, true), []string{"Api_Token=2"}; !slices.Equal(got, want) {
		t.Fatalf("hashed %v, want %v", got, want)
	}
	if got := Declared(environ, nil); len(got) != 0 {
		t.Fatalf("no declaration hashed %v", got)
	}
}
