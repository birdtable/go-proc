package gitenv_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/gitenv"
)

// A hook the folder's configuration names, hook.<name>.command for the event hook.<name>.event
// names, does not run under ReadArgs on git 2.55 and later: not for post-index-change, which diff and
// describe --dirty fire when they write back a stat-dirty index and write-tree when it writes back
// the index's tree of a staged file, and not for reference-transaction, which update-ref fires. The
// control is the same run with ReadArgs' hook pins taken out, where the program runs. On git 2.54.0
// and 2.54.1, which read hook.<event>.enabled only as one hook's own switch, the program runs under
// ReadArgs too, as the docs say. On every git, NoHook refuses what HookKeysArgs printed there before
// the read. A git before 2.54 runs no such hook and so proves nothing here: the test fails on it, as
// a skip would fail the run anyway (tests.admission.5), and says which git it found.
//
// What it costs when this fails: a read of a folder that is not the caller's runs a program that
// folder's configuration names, with the caller's own rights, on a git the docs say it does not, or
// the check the docs send a caller on git 2.54.x to passes that folder.
func TestAHookTheConfigurationNamesIsOffUnderReadArgsFromGit255AndNoHookRefusesIt(t *testing.T) {
	t.Parallel()
	major, minor := gitVersion(t)
	if major < 2 || major == 2 && minor < 54 {
		t.Fatalf("git %d.%d runs no hook its configuration names, so this test proves nothing on it: run it with git 2.54 or later first on PATH", major, minor)
	}
	pinsHold := major > 2 || minor >= 55
	ran, refused := 0, 0
	for _, tc := range []struct {
		name, event string
		args        []string
	}{
		{"diff", "post-index-change", []string{"diff"}},
		{"describe --dirty", "post-index-change", []string{"describe", "--dirty"}},
		{"write-tree", "post-index-change", []string{"write-tree"}},
		{"update-ref", "reference-transaction", []string{"update-ref", "refs/heads/probe", "HEAD"}},
	} {
		for _, control := range []bool{true, false} {
			ran++
			dir, marker := configuredHook(t, tc.event)
			env := gitenv.Env(os.Environ(), who()...)
			if !control {
				keys, err := gitIn(t, env, gitenv.HookKeysArgs(dir)...)
				if err != nil {
					t.Fatalf("%s: git %q: %v\n%s", tc.name, gitenv.HookKeysArgs(dir), err, keys)
				}
				if gitenv.NoHook([]byte(keys)) == nil {
					t.Errorf("%s on %s: NoHook passed a folder whose configuration names a hook\n%q", tc.name, tc.event, keys)
				} else {
					refused++
				}
			}
			args := gitenv.ReadArgs(dir, tc.args...)
			if control {
				args = withoutHookPins(args)
			}
			out, err := gitIn(t, env, args...)
			if err != nil {
				t.Errorf("%s (control %v): git failed: %v\n%s", tc.name, control, err, out)
			}
			want := control || !pinsHold
			if _, statErr := os.Stat(marker); (statErr == nil) != want {
				t.Errorf("%s on %s on git %d.%d (control %v): the program ran %v, want %v\n%q\n%s", tc.name, tc.event, major, minor, control, statErr == nil, want, args, out)
			}
		}
	}
	if ran != 8 || refused != 4 {
		t.Fatalf("ran %d of 8 runs, and NoHook refused %d of 4 folders", ran, refused)
	}
}

// configuredHook is a repository of its own with one commit, an annotated tag, a staged new file
// and a tracked file whose times no longer match the index, whose configuration names a hook for
// event: a program that leaves the marker whose path it gives when git runs it.
func configuredHook(t *testing.T, event string) (dir, marker string) {
	t.Helper()
	prog, marker := program(t)
	dir = repo(t, "a.txt")
	setup(t, "-C", dir, "tag", "-a", "-m", "v1", "v1")
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b.txt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setup(t, "-C", dir, "add", "b.txt")
	setup(t, "-C", dir, "config", "hook.probe.command", "'"+filepath.ToSlash(prog)+"'")
	setup(t, "-C", dir, "config", "hook.probe.event", event)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), past, past); err != nil {
		t.Fatal(err)
	}
	return dir, marker
}

// withoutHookPins is args with every -c pair that sets core.hooksPath or a hook.* key taken out.
func withoutHookPins(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" && i+1 < len(args) {
			if key := strings.ToLower(args[i+1]); strings.HasPrefix(key, "core.hookspath=") || strings.HasPrefix(key, "hook.") {
				i++
				continue
			}
		}
		out = append(out, args[i])
	}
	return out
}

// gitVersion is the major and minor version of the git of the machine.
func gitVersion(t *testing.T) (major, minor int) {
	t.Helper()
	out, err := gitIn(t, gitenv.Env(os.Environ()), "--version")
	fields := strings.Fields(out)
	if err != nil || len(fields) < 3 || fields[0] != "git" {
		t.Fatalf("git --version: %v\n%s", err, out)
	}
	parts := strings.SplitN(fields[2], ".", 3)
	if len(parts) < 2 {
		t.Fatalf("git --version gave %q", out)
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		t.Fatalf("git --version gave %q", out)
	}
	return major, minor
}

// NoHook refuses a read that names hook.<name>.command or hook.<name>.event, a name or none, of
// any case, and a read that holds none of ReadArgs' pins, an empty one among them; it passes a read
// with ReadArgs' pins and other hook keys alone. Planted failure: a NoHook that reads only
// hook.<name>.command, or passes an empty read.
//
// What it costs when this fails: a caller takes a folder whose configuration names a hook as one
// that names none, and a read under ReadArgs runs the program, or takes a failed read as no hook.
func TestNoHookRefusesAKeyThatNamesAHookAndAReadThatIsNone(t *testing.T) {
	t.Parallel()
	var pins string
	for _, e := range gitenv.HookEvents() {
		pins += "hook." + e + ".enabled\nfalse\x00"
	}
	checked := 0
	for _, tc := range []struct {
		name, out string
		refused   bool
	}{
		{"the pins alone", pins, false},
		{"the pins and other hook keys", pins + "hook.probe.enabled\nfalse\x00hook.probe.parallel\ntrue\x00hook.jobs\n2\x00hook.a.command.b.enabled\nfalse\x00", false},
		{"a named hook", pins + "hook.probe.command\n/bin/probe\x00hook.probe.event\npost-index-change\x00", true},
		{"a command alone", pins + "hook.post-index-change.command\nx\x00", true},
		{"an event alone", "hook.probe.event\npre-commit\x00" + pins, true},
		{"no name", pins + "hook.command\nx\x00", true},
		{"a dotted name, upper case", pins + "hook.a.b.COMMAND\nx\x00", true},
		{"an empty read", "", true},
		{"a read with no pins", "hook.jobs\n2\x00", true},
	} {
		checked++
		if err := gitenv.NoHook([]byte(tc.out)); (err != nil) != tc.refused {
			t.Errorf("%s: NoHook = %v, want refused %v", tc.name, err, tc.refused)
		}
	}
	if checked != 9 {
		t.Fatalf("checked %d of 9 reads", checked)
	}
}

// The section that takes an event's pin away: beside a hook the configuration names for
// post-index-change, a [hook "post-index-change"] section with a command makes the event's name a
// hook's own, git reads ReadArgs' hook.post-index-change.enabled=false as that hook's switch, and
// the named hook runs under ReadArgs' diff on git 2.55 and later; a run of HookKeysArgs there is
// refused by NoHook. In a folder with no hook key, NoHook passes the read. The read is git
// config's, on every system and every git.
//
// What it costs when this fails: the read a caller makes before a read of a folder it does not own
// misses the hook keys git reads, and the folder's hook runs under ReadArgs.
func TestNoHookRefusesTheSectionThatTakesAnEventsPinAway(t *testing.T) {
	t.Parallel()
	named, marker := configuredHook(t, "post-index-change")
	setup(t, "-C", named, "config", "hook.post-index-change.command", "true")
	plain := repo(t, "a.txt")
	for _, tc := range []struct {
		name, dir string
		refused   bool
	}{
		{"a named hook and the event's own section", named, true},
		{"no hook key", plain, false},
	} {
		out, err := gitIn(t, gitenv.Env(os.Environ(), who()...), gitenv.HookKeysArgs(tc.dir)...)
		if err != nil {
			t.Fatalf("%s: git %q: %v\n%s", tc.name, gitenv.HookKeysArgs(tc.dir), err, out)
		}
		if err := gitenv.NoHook([]byte(out)); (err != nil) != tc.refused {
			t.Errorf("%s: NoHook = %v, want refused %v", tc.name, err, tc.refused)
		}
	}
	if major, minor := gitVersion(t); major < 2 || major == 2 && minor < 55 {
		return
	}
	out, err := gitIn(t, gitenv.Env(os.Environ(), who()...), gitenv.ReadArgs(named, "diff")...)
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Errorf("the named hook did not run under ReadArgs beside the event's own section (%v), so the section takes no pin away and the docs say more than holds\n%s", err, out)
	}
}

// Every hook event git v2.56.0 defines is in ReadArgs' pins: its hook_name_list, which
// tools/generate-hooklist.sh builds from the headings of Documentation/githooks.adoc (blob
// ed045940d18ba56a3a68004311d71800f987cf09), the table hook.c's is_known_hook reads. On git 2.55 and
// later each pinned name is also one the running git knows as an event: it refuses a hook given that
// name with an event, as is_known_hook makes it, and a name that is no event (the plant) it lists.
//
// What it costs when this fails: an event git defines has no pin, and a hook the configuration
// names for it runs under ReadArgs.
func TestReadArgsPinsEveryHookEventGitDefines(t *testing.T) {
	t.Parallel()
	table := []string{
		"applypatch-msg", "commit-msg", "fsmonitor-watchman", "p4-changelist", "p4-post-changelist",
		"p4-pre-submit", "p4-prepare-changelist", "post-applypatch", "post-checkout", "post-commit",
		"post-index-change", "post-merge", "post-receive", "post-rewrite", "post-update",
		"pre-applypatch", "pre-auto-gc", "pre-commit", "pre-merge-commit", "pre-push", "pre-rebase",
		"pre-receive", "prepare-commit-msg", "proc-receive", "push-to-checkout",
		"reference-transaction", "sendemail-validate", "update",
	}
	args := gitenv.ReadArgs("/work")
	for _, e := range table {
		if !slices.Contains(args, "hook."+e+".enabled=false") {
			t.Errorf("git v2.56.0 defines the hook event %s, and ReadArgs does not pin it off", e)
		}
	}
	if got := gitenv.HookEvents(); len(got) != len(table) {
		t.Errorf("ReadArgs pins %d events, and git v2.56.0's table holds %d", len(got), len(table))
	}
	if major, minor := gitVersion(t); major < 2 || major == 2 && minor < 55 {
		return
	}
	dir := repo(t, "a.txt")
	for _, name := range append(gitenv.HookEvents(), "probe") {
		out, err := gitIn(t, gitenv.Env(os.Environ(), who()...), "-C", dir, "-c", "hook."+name+".command=true", "-c", "hook."+name+".event=pre-commit", "hook", "list", "pre-commit")
		if known := strings.Contains(out, "collides with a known event name"); known != (name != "probe") {
			t.Errorf("hook.%s.event: git knows %s as an event %v, want %v (%v)\n%s", name, name, known, name != "probe", err, out)
		}
	}
}

// NoHook's error carries the key it refuses quoted, as the file's other errors carry outside text:
// the name between hook. and .command is the folder's bytes, and git allows any byte there but a
// newline and a NUL, so a name with an ESC, a carriage return and a BEL is refused with none of them
// raw in the error. Planted failure: the key printed with %s.
//
// What it costs when this fails: the error a caller prints or logs carries the folder's control
// bytes raw, and a terminal that shows it runs the escape the folder wrote.
func TestNoHookQuotesTheKeyItRefuses(t *testing.T) {
	t.Parallel()
	var pins string
	for _, e := range gitenv.HookEvents() {
		pins += "hook." + e + ".enabled\nfalse\x00"
	}
	key := "hook.\x1b[2Kx\r\x07.command"
	err := gitenv.NoHook([]byte(pins + key + "\nx\x00"))
	if err == nil {
		t.Fatalf("NoHook passed %q", key)
	}
	if strings.IndexFunc(err.Error(), func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		t.Errorf("NoHook's error holds a control byte raw: %q", err.Error())
	}
	if want := strconv.Quote(strings.ToLower(key)); !strings.Contains(err.Error(), want) {
		t.Errorf("NoHook's error is %q, want it to name the key as %s", err.Error(), want)
	}
}
