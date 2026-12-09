package jsonfile

import (
	"maps"
	"slices"
)

// GlobalEnv reads the globalEnv (or env) and globalPassThroughEnv keys of a root shinsoku.json, turbo.json or turbo.jsonc:
// the variable names every task declares, the names of the values every task gets, and the names passed through.
func GlobalEnv(data []byte) (env, passThrough []string, err error) {
	data, err = stripJSONC(data)
	if err != nil {
		return nil, nil, err
	}
	top, _, err := object(data, "the file", nil, "")
	if err != nil {
		return nil, nil, err
	}
	values, declared, err := gateEnv(top)
	if err != nil {
		return nil, nil, err
	}
	if err := decode(top["globalPassThroughEnv"], &passThrough, "globalPassThroughEnv", "a list of variable names"); err != nil {
		return nil, nil, err
	}
	return slices.Concat(declared, slices.Sorted(maps.Keys(values))), passThrough, nil
}
