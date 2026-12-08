//go:build unix

package local

const treeName = "group"

func sameName(a, b string) bool { return a == b }

func tempEnv(env []string, dir string) []string {
	return setEnv(env, "TMPDIR", dir)
}
