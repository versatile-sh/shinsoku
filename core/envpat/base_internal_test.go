package envpat

import (
	"slices"
	"testing"
)

func TestAWindowsStrictStepKeepsTheBaseInAnyCase(t *testing.T) {
	for _, name := range []string{"Path", "SystemRoot", "ComSpec", "PATHEXT", "windir", "SystemDrive", "AppData", "LocalAppData", "UserProfile", "Temp", "programfiles(x86)", "Github_Sha"} {
		if !baseName(StrictBase, name, true) {
			t.Errorf("%s is not kept in a strict step on Windows", name)
		}
	}
	if baseName(StrictBase, "API_TOKEN", true) || baseName(StrictBase, "GITHUB", true) {
		t.Error("a name outside the base is kept in a strict step on Windows")
	}
}

func TestAUnixStrictStepMatchesTheBaseByExactName(t *testing.T) {
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "CI", "GITHUB_SHA", "RUNNER_OS", "XDG_DATA_DIRS", "ProgramFiles"} {
		if !baseName(StrictBase, name, false) {
			t.Errorf("%s is not kept in a strict step on Unix", name)
		}
	}
	for _, name := range []string{"Path", "home", "Github_Sha", "PROGRAMFILES", "API_TOKEN"} {
		if baseName(StrictBase, name, false) {
			t.Errorf("%s is kept in a strict step on Unix", name)
		}
	}
}

func TestAWindowsStrictStepMatchesDeclaredAndPassedNamesInAnyCase(t *testing.T) {
	environ := []string{"PATH_EXTRA=1", "Api_Token=2", "HOME=3", "Api_Secret=4"}
	got := strict(environ, StrictBase, []string{"Path_Extra"}, []string{"api_*", "!API_SECRET"}, true)
	if want := []string{"PATH_EXTRA=1", "Api_Token=2", "HOME=3"}; !slices.Equal(got, want) {
		t.Fatalf("strict env %v, want %v", got, want)
	}
	if got := strict(environ, nil, []string{"Path_Extra"}, []string{"api_*"}, false); len(got) != 0 {
		t.Fatalf("a Unix strict step matched names by case: %v", got)
	}
}

func TestTheHashedVariablesAreOnlyTheDeclaredOnesNeverTheBase(t *testing.T) {
	environ := []string{"PATH=/bin", "SHELL=/bin/sh", "SYSTEMROOT=C:\\Windows", "HOME=/h", "TEMP=/t", "Api_Token=2", "OTHER=3"}
	if got, want := strict(environ, nil, []string{"API_*"}, nil, true), []string{"Api_Token=2"}; !slices.Equal(got, want) {
		t.Fatalf("hashed %v, want %v", got, want)
	}
	if got := Declared(environ, nil); len(got) != 0 {
		t.Fatalf("no declaration hashed %v", got)
	}
}
