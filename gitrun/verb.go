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
//     Joined("key=", kind), and each key, in any case, is one of user.name, user.email,
//     commit.gpgSign, tag.gpgSign, tag.forceSignAnnotated, transfer.fsckObjects and
//     fetch.fsckObjects, or, for a Verb with Transports, core.sshCommand, ssh.variant,
//     credential.helper, http.sslVerify, http.sslCAInfo, http.proxy, http.followRedirects,
//     http.extraHeader, http.cookieFile, http.lowSpeedLimit and http.lowSpeedTime. No other key:
//     not one gitrun pins (gc.auto and maintenance.auto among them), and no include.path or
//     includeIf.<condition>.path, which would set any key from a file;
//   - the subcommand is a Word, one of init, fetch, config, version, rev-parse, rev-list,
//     merge-base, ls-tree, ls-files, cat-file, for-each-ref, hash-object, read-tree, update-index,
//     write-tree, commit-tree, update-ref and tag: git's own commands, which no alias and no
//     git-<name> program on a search path can stand in for;
//   - without Writes, the subcommand is one that writes nothing and runs no program: version,
//     rev-parse, rev-list (without --output or --show-signature), merge-base, ls-tree, ls-files
//     (without -m or --modified, which runs the clean filter the repository's attributes name to
//     compare a file with the index), cat-file (without --filters) and for-each-ref;
//     and no Word, slot's fixed text or written value holds %G, %(signature or %(*signature, which
//     verify a signature. Every other subcommand needs Writes, config among them: git takes
//     config's action anywhere, so config -z a.b c --get sets a.b;
//   - no Word is empty or holds a NUL, and none after the subcommand is -C, --git-dir, --work-tree,
//     --exec-path, --namespace or --config-env, alone or with =;
//   - nothing after the subcommand can reach git as --help, -h, help, --man, --web or --info: git
//     turns `<subcommand> --help` into `help <subcommand>`, which starts the viewer the
//     repository's man.* or help.* configuration names;
//   - with Writes or without, nothing after cat-file can reach git as --textconv, nor after tag as
//     --trailer: each runs a program the repository's configuration names under a name of its own
//     (diff.<driver>.textconv, trailer.<key>.cmd), which no pin can stand over;
//   - every Slot and Joined names a Kind;
//   - Transports is empty but for a Writes fetch, and each name in it is a transport's: a letter,
//     then letters, digits, +, - and ., at most 32, lower case, and not ext, which runs the
//     command its address names.
//
// At a slot, the written value (the Kind's render of it) is refused with ErrValue when it is empty,
// holds a NUL, or, at a Slot, starts with -, so no value is read as an option.
//
// Every run, gitrun's own and a Writes verb's among them, takes no transport but Transports names:
// no lazy fetch from a promisor remote, and no remote-object-info line on a cat-file
// --batch-command's stdin, reaches a remote, whatever the repository's configuration says.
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
	// and hook.<event>.enabled=false for every event, so no hook in the repository's .git/hooks, in
	// a folder its own core.hooksPath names, or of the account's runs. On git 2.54 and later, whose
	// configuration may name a hook of its own (hook.<name>.command and hook.<name>.event), which
	// no pin turns off, a Writes verb whose configuration names either key is a *NotReady,
	// HookConfig, and starts nothing.
	Writes bool
	// noHook is gitrun's own Writes verb that fires no hook event, run without the hook read.
	noHook bool
	// NoAccount is a verb that reads no configuration of the account's: GIT_CONFIG_GLOBAL is the
	// null device. NoHome is one run with Input.Home, an empty folder, as its home (gitenv.NoHome),
	// so curl reads no .netrc either.
	NoAccount, NoHome bool
	// Long is a verb whose deadline is twelve times the Git's, as a fetch's is.
	Long bool
	// Bare is the caller saying the folder is a bare repository: the run's GIT_DIR is its folder,
	// so git never takes one from a tree's text. Without Bare, a folder holding a bare
	// repository's files is no repository to git (safe.bareRepository=explicit), and no
	// configuration of it is read.
	Bare bool
	// Transports is the transports a Writes verb may reach a remote by, as git names them (file,
	// https, ssh), set as GIT_ALLOW_PROTOCOL, which git puts over every protocol.* key of any
	// configuration; every other run's names none. A fetch alone takes it. gitrun pins what the
	// repository could name for the transport: --upload-pack=git-upload-pack after fetch, over any
	// remote.<name or url>.uploadpack; credential.helper= (a reset), core.sshCommand=ssh and
	// core.askPass the null device before the verb's -c pairs, so a caller's own helper or ssh
	// command comes after; GIT_ASKPASS and SSH_ASKPASS the null device, under GIT_TERMINAL_PROMPT=0;
	// GIT_PROXY_COMMAND empty, over core.gitProxy. It cannot pin url.<base>.insteadOf, pushInsteadOf
	// or credential.<url>.*: a Transports verb is for a repository whose config the caller wrote,
	// such as gragas' own cache, never a tree from a pull request.
	Transports []string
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
// folder it takes as its home, for a NoHome verb, which a Writes verb may also be handed and then
// runs with in place of WithHome's; and
// variables of the caller's, each NAME=value, set after gitrun's own. Index, Hooks and Home are
// values of Path. Run refuses with ErrSlots an Input the verb does not take, a verb not handed one
// it needs, and an Env entry that is not NAME=value, holds a NUL, gives a name twice, or names a
// variable gitrun sets or drops: any name that starts GIT_, HOME, USERPROFILE, HOMEDRIVE, HOMEPATH,
// XDG_CONFIG_HOME, NETRC, LC_ALL or SSH_ASKPASS, in any case.
//
// Stdin is bytes no Kind checks. To cat-file --batch-command they are commands, each line one: a
// caller that writes a line from a text it does not own hands that text's newlines to git as
// commands of their own. The one such command that reaches a remote, remote-object-info, takes no
// transport (Verb).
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
// repository and runs no hook or program, whatever its arguments, but the options writers names,
// which held refuses, and a signature's check, whose program the prefix pins to none.
//   - version prints git's version and build options, and reads no repository.
//   - rev-parse prints names, object ids and paths it works out; no option of it writes.
//   - rev-list prints commits and objects; --output, which writes a file, and --show-signature,
//     which checks one, are refused.
//   - merge-base prints the common ancestors of commits; --fork-point reads the reflog, never
//     writes it.
//   - ls-tree prints a tree's entries; no option of it writes.
//   - ls-files prints the index's entries, and under --no-optional-locks, in every run's prefix, it
//     does not write a refreshed index back; -m and --modified, which run the clean filter the
//     repository's attributes name on a file whose time changed, are refused.
//   - cat-file prints objects; --filters, which runs the filters the repository's attributes name,
//     is refused, and --textconv is refused for every verb (repoPrograms).
//   - for-each-ref prints refs as its --format says; no option of it writes.
//
// config is not one. git takes its action anywhere among its arguments, so config -z a.b c --get
// sets a.b, and no check of where its options stand can tell a read from a write; a config without
// Writes runs only as one of gitrun's own closed verbs, word for word.
func reads() []string {
	return []string{"version", "rev-parse", "rev-list", "merge-base", "ls-tree", "ls-files", "cat-file", "for-each-ref"}
}

// writers is the long options of sub, a subcommand on reads, that write a file or run a program,
// which no Verb without Writes carries.
func writers(sub string) []string {
	switch sub {
	case "rev-list":
		return []string{"--output", "--show-signature"}
	case "ls-files":
		return []string{"--modified"}
	case "cat-file":
		return []string{"--filters"}
	}
	return nil
}

// repoPrograms is the long options of sub that run a program the repository's configuration names
// under a name of its own, a textconv driver's or a trailer key's, which no Verb carries, with
// Writes or without: no pin stands over a key whose name the repository picks.
func repoPrograms(sub string) []string {
	switch sub {
	case "cat-file":
		return []string{"--textconv"}
	case "tag":
		return []string{"--trailer"}
	}
	return nil
}

// shortWriters is the short options of sub, a subcommand on reads, that run a program, which no
// Verb without Writes carries alone or in a cluster: ls-files -m and -dm alike.
func shortWriters(sub string) string {
	if sub == "ls-files" {
		return "m"
	}
	return ""
}

// verifiers is the format text that has git check a signature (rev-list's %G, for-each-ref's
// %(signature) and %(*signature)); the guard is the gpg programs' pins, this the forms it names.
func verifiers() []string { return []string{"%G", "%(signature", "%(*signature"} }

// helpers is the long option that starts git's help after a subcommand, and git help's own, which
// no Verb carries; helps adds -h and help.
func helpers() []string { return []string{"--help", "--man", "--web", "--info"} }

// ownConfig is the Args of gitrun's own config verbs, which run without Writes.
func ownConfig() [][]Arg { return [][]Arg{verbPromisor().Args, verbWho().Args} }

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
		if why := argWrites(sub, a); why != "" {
			return why
		}
	}
	return ""
}

// argWrites is why a, an argument after sub, one of reads, writes a file or runs a program, or ""
// when it does neither.
func argWrites(sub string, a Arg) string {
	for _, opt := range writers(sub) {
		if mayBe(a, opt) {
			return fmt.Sprintf("%s %s writes a file or runs a program, so it runs only with Writes", sub, opt)
		}
	}
	for _, c := range shortWriters(sub) {
		if mayBeShort(a, c) {
			return fmt.Sprintf("%s -%c runs a program, so it runs only with Writes", sub, c)
		}
	}
	if t := a.word + a.pre; verifies(t) {
		return fmt.Sprintf("%q checks a signature, so it runs only with Writes", clip(t))
	}
	return ""
}

// verifies is whether t holds a format atom that checks a signature.
func verifies(t string) bool {
	return slices.ContainsFunc(verifiers(), func(atom string) bool { return strings.Contains(t, atom) })
}

// mayBeShort is whether a can reach git as a cluster of short options that holds c: a Word of one
// -, then letters among which c is, or a Joined whose fixed text is one - and letters, which a
// value could go on to c. A Slot with no fixed text cannot: its value never starts with -.
func mayBeShort(a Arg, c rune) bool {
	t := a.word
	if a.slot {
		t = a.pre
	}
	if len(t) < 1 || t[0] != '-' || strings.HasPrefix(t, "--") || strings.Contains(t, "=") {
		return false
	}
	return a.slot || strings.ContainsRune(t[1:], c)
}

// helps is whether a can reach git as one of helpers, whole or cut short, or is the Word -h or
// help. A Joined whose fixed text is - could be -h too, and mayBe finds it, since it could also be
// --help.
func helps(a Arg) bool {
	if !a.slot && (a.word == "-h" || a.word == "help") {
		return true
	}
	return slices.ContainsFunc(helpers(), func(opt string) bool { return mayBe(a, opt) })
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

// callerKeys is the configuration a Verb's -c may set, lower case: who commits, whether a commit or
// a tag is signed (its program is pinned to none), and the checks a write or a fetch does; not
// gc.auto or maintenance.auto, which gitrun pins off, since auto maintenance runs the programs the
// repository's gc.recentObjectsHook names. None names a program, a file to read, or another key. Every other key is refused,
// gitrun's pins and include.path and includeIf.<condition>.path among them.
func callerKeys() []string {
	return []string{
		"user.name", "user.email", "commit.gpgsign", "tag.gpgsign", "tag.forcesignannotated",
		"transfer.fsckobjects", "fetch.fsckobjects",
	}
}

// transportKeys is what a Verb with Transports may set besides callerKeys, lower case: the program
// and the settings of the transport it takes, each a value of the caller's own in place of the
// repository's.
func transportKeys() []string {
	return []string{
		"core.sshcommand", "ssh.variant", "credential.helper", "http.sslverify", "http.sslcainfo", "http.proxy",
		"http.followredirects", "http.extraheader", "http.cookiefile", "http.lowspeedlimit", "http.lowspeedtime",
	}
}

// transportName is whether s is a name Transports may hold: a letter, then letters, digits, +, -
// and ., as a URL's scheme is, at most 32, lower case, and not ext, which runs the command its
// address names.
func transportName(s string) bool {
	if s == "" || len(s) > 32 || s[0] < 'a' || s[0] > 'z' || s == "ext" {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '+' && r != '-' && r != '.'
	})
}

// movers is the options that name another repository, git folder, work tree, program folder,
// namespace or configuration, which no Verb carries.
func movers() []string {
	return []string{"-C", "--git-dir", "--work-tree", "--exec-path", "--namespace", "--config-env"}
}

// pinnedEnv is the variables gitrun sets or drops, upper case, besides every GIT_ name.
func pinnedEnv() []string {
	return []string{"HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "XDG_CONFIG_HOME", "NETRC", "LC_ALL", "SSH_ASKPASS"}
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
	if why := transportsHeld(v); why != "" {
		return refuse(why)
	}
	i, why := configPairs(v.Args, len(v.Transports) > 0)
	if why != "" {
		return refuse(why)
	}
	if i == len(v.Args) {
		return refuse("there is no subcommand")
	}
	if sub := v.Args[i]; sub.slot || !slices.Contains(subcommands(), sub.word) {
		return refuse(fmt.Sprintf("%q is not a subcommand gitrun runs, or not the first argument after -c", clip(sub.word)))
	}
	if len(v.Transports) > 0 && v.Args[i].word != "fetch" {
		return refuse("Transports is for fetch alone")
	}
	if why = readOnly(v, i); !v.Writes && why != "" {
		return refuse(why)
	}
	for _, a := range v.Args[i+1:] {
		if why := argHeld(v.Args[i].word, a); why != "" {
			return refuse(why)
		}
	}
	return nil
}

// transportsHeld is why v's Transports break Verb's rules, or "" when they do not.
func transportsHeld(v Verb) string {
	if len(v.Transports) > 0 && !v.Writes {
		return "Transports is for a Writes verb alone"
	}
	for _, name := range v.Transports {
		if !transportName(name) {
			return fmt.Sprintf("%q is not a transport gitrun lets a verb take", clip(name))
		}
	}
	return ""
}

// argHeld is why a, an argument after sub, breaks Verb's rules, or "" when it does not.
func argHeld(sub string, a Arg) string {
	switch {
	case a.slot && a.kind == (Kind{}):
		return "a slot names no kind"
	case a.slot && strings.IndexByte(a.pre, 0) >= 0:
		return "a slot's fixed text holds a NUL"
	case a.slot:
	case a.word == "" || strings.IndexByte(a.word, 0) >= 0:
		return "a word is empty or holds a NUL"
	case moves(a.word):
		return fmt.Sprintf("%q names another repository, folder or configuration", clip(a.word))
	}
	if helps(a) {
		return fmt.Sprintf("%q could start git's help, which runs the viewer the repository's configuration names", clip(a.word+a.pre))
	}
	for _, opt := range repoPrograms(sub) {
		if mayBe(a, opt) {
			return fmt.Sprintf("%s %s runs a program the repository's configuration names, with Writes or without", sub, opt)
		}
	}
	return ""
}

// configPairs is where git's subcommand is in args, after the pairs of -c and key=value before it,
// or why those pairs break Verb's rules. transports is whether the verb has Transports, whose keys
// it may also set.
func configPairs(args []Arg, transports bool) (int, string) {
	i := 0
	for i < len(args) && !args[i].slot && args[i].word == "-c" {
		if i+1 == len(args) {
			return i, "-c is the last argument"
		}
		key, ok := configKey(args[i+1])
		if !ok {
			return i, "a -c is not followed by key=value"
		}
		low := strings.ToLower(key)
		if !slices.Contains(callerKeys(), low) && (!transports || !slices.Contains(transportKeys(), low)) {
			return i, fmt.Sprintf("-c sets %q, which is not a key a Verb sets", key)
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
		if w == "" || strings.IndexByte(w, 0) >= 0 || a.pre == "" && strings.HasPrefix(w, "-") || !v.Writes && verifies(a.pre+w) {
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
