package proc

import (
	"slices"
	"strings"
)

// setBySystem is what a program holds when given env: env, with each name of systemSet that env
// gives taken out and systemSet's own entries in, sorted, where the system sets any; env as it is
// where it sets none.
func setBySystem(env []string) []string {
	if len(systemSet) == 0 {
		return env
	}
	named := func(kv string) string {
		name, _, _ := strings.Cut(kv, "=")
		return strings.ToUpper(name)
	}
	held := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		return slices.ContainsFunc(systemSet, func(s string) bool { return named(s) == named(kv) })
	})
	held = append(held, systemSet...)
	slices.Sort(held)
	return held
}
