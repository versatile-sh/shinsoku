package timing

import "fmt"

// Merge unions timing files: each unit's samples are ordered by run time and the last N are kept.
// The same inputs encode to the same bytes in any order. N is the largest keep, or DefaultKeep.
func Merge(paths ...string) (File, error) {
	files := make([]File, 0, len(paths))
	keep := 0
	for _, path := range paths {
		f, err := Read(path)
		if err != nil {
			return File{}, err
		}
		files = append(files, f)
		if f.Keep > keep {
			keep = f.Keep
		}
	}
	if keep <= 0 {
		keep = DefaultKeep
	}
	out := File{Schema: Schema, Keep: keep, Units: map[string]Unit{}}
	for i := range files {
		if err := sameID("step", &out.Step, files[i].Step); err != nil {
			return File{}, err
		}
		if err := sameID("splitter", &out.Splitter, files[i].Splitter); err != nil {
			return File{}, err
		}
		for name, unit := range files[i].Units {
			acc := out.Units[name]
			acc.Samples = append(acc.Samples, unit.Samples...)
			out.Units[name] = acc
		}
		for pkg, cost := range files[i].Build {
			if out.Build == nil {
				out.Build = map[string]Cost{}
			}
			if prev, ok := out.Build[pkg]; ok {
				out.Build[pkg] = betterCost(prev, cost)
			} else {
				out.Build[pkg] = cost
			}
		}
	}
	for name, unit := range out.Units {
		unit.Samples = trimSamples(unit.Samples, keep)
		if len(unit.Samples) == 0 {
			delete(out.Units, name)
			continue
		}
		out.Units[name] = unit
	}
	if len(out.Build) == 0 {
		out.Build = nil
	}
	return out, nil
}

func sameID(label string, dst *string, src string) error {
	if src == "" || src == *dst {
		return nil
	}
	if *dst == "" {
		*dst = src
		return nil
	}
	lo, hi := *dst, src
	if hi < lo {
		lo, hi = hi, lo
	}
	return fmt.Errorf("%w: %s %q and %q", ErrConflict, label, lo, hi)
}
