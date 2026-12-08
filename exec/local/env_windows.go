package local

import "strings"

const treeName = "tree"

func sameName(a, b string) bool { return strings.EqualFold(a, b) }

func tempEnv(env []string, dir string) []string {
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		env = setEnv(env, name, dir)
	}
	return keepTempNative(env)
}

func keepTempNative(env []string) []string {
	const names = "TMPDIR;TEMP;TMP"
	current := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && sameName(k, "MSYS2_ENV_CONV_EXCL") {
			current = v
		}
	}
	if current == "" {
		return setEnv(env, "MSYS2_ENV_CONV_EXCL", names)
	}
	return setEnv(env, "MSYS2_ENV_CONV_EXCL", current+";"+names)
}
