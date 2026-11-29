package gitrun

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// Verb is what one run of git does: its argv after gitrun's prefix, as fixed words and typed slots,
// the cap on what it prints, and how it runs. gitrun's own verbs are Verbs too, held to the same
// rules.
//
// Run refuses a Verb, with ErrUnknownVerb and before anything starts, unless:
//   - Name is 1 to 64 bytes of a to z, 0 to 9 and -;
//   - Max is 1 to 4 MiB and 96 bytes, the room of a batch read's header;
//   - the Args before git's subcommand are only pairs of Word("-c") and a key=value, a Word or a
//     Joined("key=", kind), and no key is one gitrun sets: core.hooksPath, core.fsmonitor or
//     core.commitGraph, in any case;
//   - the subcommand is a Word, one of init, fetch, config, version, rev-parse, rev-list,
//     merge-base, ls-tree, ls-files, cat-file, for-each-ref, hash-object, read-tree, update-index,
//     write-tree, commit-tree, update-ref and tag: git's own commands, which no alias and no
//     git-<name> program on a search path can stand in for;
//   - without Writes, the subcommand is one that writes nothing and runs no hook: version,
//     rev-parse, rev-list (without --output), merge-base, ls-tree, ls-files, cat-file (without
//     --textconv or --filters) and for-each-ref. Every other subcommand needs Writes, config among
//     them: git takes config's action anywhere, so config -z a.b c --get sets a.b;
//   - no Word is empty or holds a NUL, and none after the subcommand is -C, --git-dir, --work-tree,
//     --exec-path, --namespace or --config-env, alone or with =;
//   - every Slot and Joined names a Kind.
//
// At a slot, the written value (the Kind's render of it) is refused with ErrValue when it is empty,
// holds a NUL, or, at a Slot, starts with -, so no value is read as an option.
type Verb struct {
	Name string
	Args []Arg
	Max  int
	// Objects is a verb that reads objects: it runs only once Ready says so, and takes
	// --no-lazy-fetch on a git that has it, so a partial clone fetches no missing object.
	Objects bool
	// Stdin is a verb handed Input.Stdin; Index one that runs on Input.Index as its index
	// (GIT_INDEX_FILE).
	Stdin, Index bool
	// Writes is a verb that may write the repository or run a hook, which every subcommand off the
	// read list does: it runs with core.hooksPath at Input.Hooks, an empty folder of the caller's,
	// so no hook in the repository's .git/hooks, in a folder its own core.hooksPath names, or of
	// the account's runs.
	Writes bool
	// NoAccount is a verb that reads no configuration of the account's: GIT_CONFIG_GLOBAL is the
	// null device. NoHome is one run with Input.Home, an empty folder, as its home (gitenv.NoHome),
	// so curl reads no .netrc either.
	NoAccount, NoHome bool
	// Long is a verb whose deadline is twelve times the Git's, as a fetch's is.
	Long bool
}

// Arg is one argument of a Verb: a fixed word, or a slot a Value fills.
type Arg struct {
	word string
	slot bool
	kind Kind
	pre  string
}

// Word is the fixed argument s.
func Word(s string) Arg { return Arg{word: s} }

// Slot is an argument that is a value of k, written alone.
func Slot(k Kind) Arg { return Arg{slot: true, kind: k} }

// Joined is an argument that is prefix and a value of k written after it, as -c's
// "core.sshCommand=" and the line, or "^" and an object name.
func Joined(prefix string, k Kind) Arg { return Arg{slot: true, kind: k, pre: prefix} }

// words is a fixed argument for each of ss.
func words(ss ...string) []Arg {
	out := make([]Arg, len(ss))
	for i, s := range ss {
		out[i] = Word(s)
	}
	return out
}

// Input is what a run is handed besides its slots: the bytes on its stdin, for a Stdin verb; its own
// index, for an Index verb; the empty folder it takes as its hooks, for a Writes verb; the empty
// folder it takes as its home, for a NoHome verb, which a Writes verb may also be handed; and
// variables of the caller's, each NAME=value, set after gitrun's own. Index, Hooks and Home are
// values of Path. Run refuses with ErrSlots an Input the verb does not take, a verb not handed one
// it needs, and an Env entry that is not NAME=value, holds a NUL, gives a name twice, or names a
// variable gitrun sets or drops: any name that starts GIT_, HOME, USERPROFILE, HOMEDRIVE, HOMEPATH,
// XDG_CONFIG_HOME, NETRC or LC_ALL, in any case.
type Input struct {
	Stdin              []byte
	Index, Hooks, Home Value
	Env                []string
}

// subcommands is the git commands a Verb may run.
func subcommands() []string {
	return []string{
		"init", "fetch", "config", "version", "rev-parse", "rev-list", "merge-base", "ls-tree", "ls-files",
		"cat-file", "for-each-ref", "hash-object", "read-tree", "update-index", "write-tree", "commit-tree",
		"update-ref", "tag",
	}
}

// reads is the subcommands a caller's Verb runs without Writes: each writes nothing of the
// repository and runs no hook, whatever its arguments, but the options writers names, which held
// refuses.
//   - version prints git's version and build options, and reads no repository.
//   - rev-parse prints names, object ids and paths it works out; no option of it writes.
//   - rev-list prints commits and objects; its one option that writes a file, --output, is refused.
//   - merge-base prints the common ancestors of commits; --fork-point reads the reflog, never
//     writes it.
//   - ls-tree prints a tree's entries; no option of it writes.
//   - ls-files prints the index's entries, and under --no-optional-locks, in every run's prefix, it
//     does not write a refreshed index back.
//   - cat-file prints objects; --textconv and --filters, which run a program the repository's
//     configuration names, are refused.
//   - for-each-ref prints refs as its --format says; no option of it writes.
//
// config is not one. git takes its action anywhere among its arguments, so config -z a.b c --get
// sets a.b, and no check of where its options stand can tell a read from a write; a config without
// Writes runs only as one of gitrun's own closed verbs, word for word.
func reads() []string {
	return []string{"version", "rev-parse", "rev-list", "merge-base", "ls-tree", "ls-files", "cat-file", "for-each-ref"}
}

// writers is the options of sub, a subcommand on reads, that write a file or run a program, which
// no Verb without Writes carries.
func writers(sub string) []string {
	switch sub {
	case "rev-list":
		return []string{"--output"}
	case "cat-file":
		return []string{"--textconv", "--filters"}
	}
	return nil
}

// ownConfig is the Args of gitrun's own config verbs, which run without Writes.
func ownConfig() [][]Arg { return [][]Arg{verbPromisor().Args} }

// readOnly is why v, whose subcommand is at i, can write the repository or run a hook, or "" when it
// can do neither. Every subcommand off reads is taken to write, so one gitrun's list gains is held to
// Writes until it is shown to read.
func readOnly(v Verb, i int) string {
	sub := v.Args[i].word
	if sub == "config" {
		for _, own := range ownConfig() {
			if slices.EqualFunc(v.Args, own, func(a, b Arg) bool { return !a.slot && !b.slot && a.word == b.word }) {
				return ""
			}
		}
		return "config takes its action anywhere among its arguments, so it runs only with Writes"
	}
	if !slices.Contains(reads(), sub) {
		return fmt.Sprintf("%q can write the repository or run a hook, so it runs only with Writes", sub)
	}
	for _, a := range v.Args[i+1:] {
		for _, opt := range writers(sub) {
			if mayBe(a, opt) {
				return fmt.Sprintf("%s %s writes a file or runs a program, so it runs only with Writes", sub, opt)
			}
		}
	}
	return ""
}

// mayBe is whether a can reach git as opt, whole or cut short, as git's options may be, alone or
// with =: a Word whose name, its text before any =, is more than -- and starts opt, or a slot whose
// fixed text a value could complete to one. A Slot with no fixed text cannot: its value never starts
// with -.
func mayBe(a Arg, opt string) bool {
	t := a.word
	if a.slot {
		t = a.pre
	}
	name, _, eq := strings.Cut(t, "=")
	if a.slot && !eq {
		return t != "" && strings.HasPrefix(opt, t)
	}
	return len(name) > 2 && strings.HasPrefix(opt, name)
}

// pinnedKeys is the configuration gitrun sets on every run, lower case, which no -c of a Verb sets.
func pinnedKeys() []string { return []string{"core.hookspath", "core.fsmonitor", "core.commitgraph"} }

// movers is the options that name another repository, git folder, work tree, program folder,
// namespace or configuration, which no Verb carries.
func movers() []string {
	return []string{"-C", "--git-dir", "--work-tree", "--exec-path", "--namespace", "--config-env"}
}

// pinnedEnv is the variables gitrun sets or drops, upper case, besides every GIT_ name.
func pinnedEnv() []string {
	return []string{"HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "XDG_CONFIG_HOME", "NETRC", "LC_ALL"}
}

// held is nil for a Verb Run may run.
func held(v Verb) error {
	refuse := func(why string) error { return fmt.Errorf("%w: %q: %s", errUnknownVerb, clip(v.Name), why) }
	if !verbName(v.Name) {
		return refuse("the name is not 1 to 64 bytes of a-z, 0-9 and -")
	}
	if v.Max < 1 || v.Max > maxListing+blobHeader {
		return refuse(fmt.Sprintf("the cap %d is outside 1 to %d", v.Max, maxListing+blobHeader))
	}
	i, why := configPairs(v.Args)
	if why != "" {
		return refuse(why)
	}
	if i == len(v.Args) {
		return refuse("there is no subcommand")
	}
	if sub := v.Args[i]; sub.slot || !slices.Contains(subcommands(), sub.word) {
		return refuse(fmt.Sprintf("%q is not a subcommand gitrun runs, or not the first argument after -c", clip(sub.word)))
	}
	if why = readOnly(v, i); !v.Writes && why != "" {
		return refuse(why)
	}
	for _, a := range v.Args[i+1:] {
		switch {
		case a.slot && a.kind == (Kind{}):
			return refuse("a slot names no kind")
		case a.slot && strings.IndexByte(a.pre, 0) >= 0:
			return refuse("a slot's fixed text holds a NUL")
		case a.slot:
		case a.word == "" || strings.IndexByte(a.word, 0) >= 0:
			return refuse("a word is empty or holds a NUL")
		case moves(a.word):
			return refuse(fmt.Sprintf("%q names another repository, folder or configuration", clip(a.word)))
		}
	}
	return nil
}

// configPairs is where git's subcommand is in args, after the pairs of -c and key=value before it,
// or why those pairs break Verb's rules.
func configPairs(args []Arg) (int, string) {
	i := 0
	for i < len(args) && !args[i].slot && args[i].word == "-c" {
		if i+1 == len(args) {
			return i, "-c is the last argument"
		}
		key, ok := configKey(args[i+1])
		if !ok {
			return i, "a -c is not followed by key=value"
		}
		if slices.Contains(pinnedKeys(), strings.ToLower(key)) {
			return i, fmt.Sprintf("-c sets %q, which gitrun sets", key)
		}
		i += 2
	}
	return i, ""
}

// verbName is whether s is a name a Verb may have.
func verbName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' })
}

// configKey is the key a's key=value sets, when a is one: a Word of key=value, or a Joined of
// "key=" alone. A key starts with a letter, holds a dot, and no control character or space.
func configKey(a Arg) (string, bool) {
	var key string
	switch {
	case a.slot && a.kind != (Kind{}) && strings.HasSuffix(a.pre, "="):
		key = strings.TrimSuffix(a.pre, "=")
	case !a.slot:
		k, _, ok := strings.Cut(a.word, "=")
		if !ok || strings.IndexByte(a.word, 0) >= 0 {
			return "", false
		}
		key = k
	default:
		return "", false
	}
	if key == "" || !unicode.IsLetter(rune(key[0])) || !strings.Contains(key, ".") || strings.Contains(key, "=") ||
		strings.ContainsFunc(key, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return "", false
	}
	return key, true
}

// moves is whether w is one of movers, alone or with =.
func moves(w string) bool {
	name, _, _ := strings.Cut(w, "=")
	return slices.Contains(movers(), name)
}

// fits is nil when in fits v: every Input value given is a Path, bytes only for a Stdin verb, an
// index exactly for an Index verb, a hooks folder exactly for a Writes verb, a home for a NoHome
// verb and for no verb that neither has NoHome nor writes, and an Env Input takes.
func fits(v Verb, in Input) error {
	refuse := func(why string) error { return fmt.Errorf("%w: %q: %s", errSlots, v.Name, why) }
	for _, p := range []Value{in.Index, in.Hooks, in.Home} {
		if p != (Value{}) && !p.ok(Path()) {
			return refuse("Index, Hooks and Home are values of Path")
		}
	}
	index, hooks, home := in.Index != (Value{}), in.Hooks != (Value{}), in.Home != (Value{})
	switch {
	case in.Stdin != nil && !v.Stdin:
		return refuse("stdin for a verb that reads none")
	case v.Index != index:
		return refuse("an index exactly for a verb that runs on one")
	case v.Writes != hooks:
		return refuse("a hooks folder exactly for a verb that writes")
	case v.NoHome && !home:
		return refuse("no home for a verb with NoHome")
	case home && !v.NoHome && !v.Writes:
		return refuse("a home for a verb that neither has NoHome nor writes")
	}
	return checkEnv(v.Name, in.Env)
}

// checkEnv is nil for an Input.Env Input takes.
func checkEnv(name string, env []string) error {
	seen := make(map[string]bool, len(env))
	for _, kv := range env {
		n, _, ok := strings.Cut(kv, "=")
		up := strings.ToUpper(n)
		switch {
		case !ok || !envName(n) || strings.IndexByte(kv, 0) >= 0:
			return fmt.Errorf("%w: %q: an Env entry is not NAME=value", errSlots, name)
		case strings.HasPrefix(up, "GIT_") || slices.Contains(pinnedEnv(), up):
			return fmt.Errorf("%w: %q: Env names %s, which gitrun sets or drops", errSlots, name, n)
		case seen[up]:
			return fmt.Errorf("%w: %q: Env names %s twice", errSlots, name, n)
		}
		seen[up] = true
	}
	return nil
}

// envName is whether s is a variable's name: a letter or _, then letters, digits and _.
func envName(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_'
	})
}

// fill is v's args with each slot filled, in order, by vals, each checked again by its slot's kind.
func fill(v Verb, vals []Value) ([]string, error) {
	out := make([]string, 0, len(v.Args))
	next := 0
	for _, a := range v.Args {
		if !a.slot {
			out = append(out, a.word)
			continue
		}
		if next == len(vals) || !vals[next].ok(a.kind) {
			return nil, fmt.Errorf("%w: %q: value %d is missing or not of its slot's kind", errSlots, v.Name, next+1)
		}
		w := vals[next].written()
		if w == "" || strings.IndexByte(w, 0) >= 0 || a.pre == "" && strings.HasPrefix(w, "-") {
			return nil, fmt.Errorf("%w: %q: value %d is written as %q, which its slot does not take", errValue, v.Name, next+1, clip(w))
		}
		out = append(out, a.pre+w)
		next++
	}
	if next != len(vals) {
		return nil, fmt.Errorf("%w: %q: %d values for %d slots", errSlots, v.Name, len(vals), next)
	}
	return out, nil
}
