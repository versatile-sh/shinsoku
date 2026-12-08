package envpat

import "testing"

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
