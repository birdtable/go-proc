package proc

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/printer"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// signalsUnguarded is why no test of the package may start: each signal the package's files in dir,
// its tests among them, send outside the guard, as strayingSignals finds them, or why the files could
// not be read. None is nil. TestMain calls it before it starts any test, whatever -run names.
func signalsUnguarded(dir string) []string {
	files, err := packageFiles(dir)
	if err != nil {
		return []string{fmt.Sprintf("the package's files, which say where a signal is sent, could not be read: %v", err)}
	}
	return strayingSignals(files)
}

// packageFiles is the text of each Go file in dir, by its name. No file is an error.
func packageFiles(dir string) (map[string]string, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, fmt.Errorf("listing the Go files in %q: %w", dir, err)
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no Go file in %q", dir)
	}
	files := map[string]string{}
	for _, name := range names {
		text, err := os.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("reading a Go file of the package: %w", err)
		}
		files[filepath.Base(name)] = string(text)
	}
	return files, nil
}

// strayingSignals is each place in files, the package's by name and text, that breaks the rule every
// signal on a Unix is sent by, and each file it cannot judge: in a file that builds on a Unix, a
// signal is sent only inside signalPid in proc_unix.go, which refuses a pid below 2 by its size, or
// inside signalFD in pidfd_linux.go, the one other sender, which takes a pidfd and no pid. No other
// function calls a Kill, Killpg, Tkill, Tgkill or PidfdSendSignal, a Signal of one argument, as
// os.Process's is, or a function named signal, the name the package gives a killer. signalFD's
// parameters are an *os.File and a syscall.Signal, so no int, and no pid, can reach it, and the
// Leader's send (sendTo) and its start probe (clonePidfd), both in pidfd_linux.go, are the only
// functions that name it, called or as a value passed on. A file that builds on Windows alone is
// left out: Windows ends a tree by its job's handle, not by a pid. A file that builds on a Unix only
// with a tag, as live, cgo or race, is read whether this binary was built with the tag or not.
func strayingSignals(files map[string]string) []string {
	var bad []string
	fdCallers := map[string]bool{}
	fdParams := ""
	checked := 0
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, files[name], parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s does not parse, so its signals are not known: %v", name, err))
			continue
		}
		onUnix, err := buildsOnUnix(name, f)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: its go:build line does not parse, so its systems are not known: %v", name, err))
			continue
		}
		if !onUnix {
			continue
		}
		checked++
		for _, decl := range f.Decls {
			fn, isFn := decl.(*ast.FuncDecl)
			if isFn && name == "proc_unix.go" && fn.Recv == nil && fn.Name.Name == "signalPid" {
				continue
			}
			if isFn && name == "pidfd_linux.go" && fn.Recv == nil && fn.Name.Name == "signalFD" {
				fdParams = paramTypes(fset, fn)
				continue
			}
			sent, namesFD := sendsIn(fset, decl)
			bad = append(bad, sent...)
			if !namesFD {
				continue
			}
			caller := "a declaration that is no function"
			if isFn {
				caller = fn.Name.Name
			}
			fdCallers[name+": "+caller] = true
		}
	}
	if checked == 0 {
		bad = append(bad, "no file of the package builds on a Unix")
	}
	if fdParams != "*os.File, syscall.Signal" {
		bad = append(bad, fmt.Sprintf("signalFD in pidfd_linux.go takes (%s), want (*os.File, syscall.Signal): a pidfd and a signal, no int and no pid", fdParams))
	}
	for _, caller := range slices.Sorted(maps.Keys(fdCallers)) {
		if caller != "pidfd_linux.go: sendTo" && caller != "pidfd_linux.go: clonePidfd" {
			bad = append(bad, caller+" names signalFD; only the Leader's send, sendTo, and its start probe, clonePidfd, both in pidfd_linux.go, may")
		}
	}
	return bad
}

// sendsIn is each call in decl that sends a signal by its name, and whether decl names signalFD.
func sendsIn(fset *token.FileSet, decl ast.Decl) (sent []string, namesFD bool) {
	sends := map[string]bool{"Kill": true, "Killpg": true, "Tkill": true, "Tgkill": true, "PidfdSendSignal": true, "signal": true}
	ast.Inspect(decl, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == "signalFD" {
			namesFD = true
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var fun string
		switch f := call.Fun.(type) {
		case *ast.Ident:
			fun = f.Name
		case *ast.SelectorExpr:
			fun = f.Sel.Name
		}
		if sends[fun] || fun == "Signal" && len(call.Args) == 1 {
			sent = append(sent, fmt.Sprintf("%s: a signal sent by %s outside signalPid and signalFD", fset.Position(call.Pos()), fun))
		}
		return true
	})
	return sent, namesFD
}

// paramTypes is fn's parameter types as the source writes them, one for each parameter, joined by
// ", ".
func paramTypes(fset *token.FileSet, fn *ast.FuncDecl) string {
	var types []string
	for _, field := range fn.Type.Params.List {
		var b strings.Builder
		if err := printer.Fprint(&b, fset, field.Type); err != nil {
			return err.Error()
		}
		for range max(len(field.Names), 1) {
			types = append(types, b.String())
		}
	}
	return strings.Join(types, ", ")
}

// buildsOnUnix is whether the file name, parsed as f, builds on Linux, macOS or FreeBSD, by its name's
// system and its go:build line, with some setting of the line's tags that name no system.
func buildsOnUnix(name string, f *ast.File) (bool, error) {
	if strings.HasSuffix(strings.TrimSuffix(name, "_test.go"), "_windows") || strings.HasSuffix(name, "_windows.go") {
		return false, nil
	}
	for _, group := range f.Comments {
		if group.Pos() > f.Package {
			break
		}
		for _, c := range group.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				return false, fmt.Errorf("parsing %q: %w", c.Text, err)
			}
			for _, goos := range []string{"linux", "darwin", "freebsd"} {
				if holds, _ := couldHold(expr, goos); holds {
					return true, nil
				}
			}
			return false, nil
		}
	}
	return true, nil
}

// couldHold is whether the go:build expression expr can be true on the Unix goos, and whether it can be
// false. A tag that names a system is set as goos sets it, and every other tag, as live, cgo, race or
// an architecture, may be either. Each mention of such a tag is taken by itself, so "live && !live"
// counts as one that can be true: a file is then read that never builds, and none that builds is not.
func couldHold(expr constraint.Expr, goos string) (holds, fails bool) {
	systems := []string{
		"aix", "android", "darwin", "dragonfly", "freebsd", "illumos", "ios", "js", "linux", "netbsd",
		"openbsd", "plan9", "solaris", "wasip1", "windows",
	}
	switch e := expr.(type) {
	case *constraint.AndExpr:
		xHolds, xFails := couldHold(e.X, goos)
		yHolds, yFails := couldHold(e.Y, goos)
		return xHolds && yHolds, xFails || yFails
	case *constraint.OrExpr:
		xHolds, xFails := couldHold(e.X, goos)
		yHolds, yFails := couldHold(e.Y, goos)
		return xHolds || yHolds, xFails && yFails
	case *constraint.NotExpr:
		holds, fails = couldHold(e.X, goos)
		return fails, holds
	case *constraint.TagExpr:
		if e.Tag == goos || e.Tag == "unix" {
			return true, false
		}
		return !slices.Contains(systems, e.Tag), true
	default:
		return true, true
	}
}

// TestEverySignalOnUnixGoesBySignalPid: the package's own files, its tests among them, break
// strayingSignals' rule nowhere: every signal sent on a Unix goes by signalPid, or by signalFD, which
// takes no pid. TestMain has asked the same before this row starts.
//
// What it costs when this fails: a pid of 0, 1 or -1 reaches the kill by a path the guard does not
// see, and a kill(-1) ends every process the caller may signal.
func TestEverySignalOnUnixGoesBySignalPid(t *testing.T) {
	t.Parallel()
	for _, bad := range signalsUnguarded(".") {
		t.Error(bad)
	}
}

// TestTheSignalCheckFindsAKillOfAReleasedLeadersPid: strayingSignals, given the package's files with
// killsAReleasedLeader as one more, finds the three signals that text sends by a bare syscall.Kill,
// and nothing else. The text is only ever parsed.
//
// What it costs when this fails: a test that sends a signal by a pid nothing checked is started, and
// where that pid is -1 its kill reaches every process the caller may signal.
func TestTheSignalCheckFindsAKillOfAReleasedLeadersPid(t *testing.T) {
	t.Parallel()
	files, err := packageFiles(".")
	if err != nil {
		t.Fatal(err)
	}
	const name = "kills_released_test.go"
	files[name] = killsAReleasedLeader
	bad := strayingSignals(files)
	if len(bad) != 3 {
		t.Errorf("the check found %d signals, want the text's 3: %q", len(bad), bad)
	}
	for _, b := range bad {
		if !strings.HasPrefix(b, name+":") || !strings.Contains(b, "a signal sent by Kill outside signalPid") {
			t.Errorf("the check found %q, want only a Kill in %s", b, name)
		}
	}
}

// TestTheSignalCheckReadsAFileBehindATag: strayingSignals, given the package's files with
// killsAReleasedLeader as one more, finds that text's three signals under each go:build line that some
// setting of its tags satisfies on a Unix, live, cgo and race among them, and none under a line no
// setting satisfies there. This binary's own tags do not matter.
//
// What it costs when this fails: a run with -tags live starts rows whose signals nothing has checked,
// a kill of -1 among them.
func TestTheSignalCheckReadsAFileBehindATag(t *testing.T) {
	t.Parallel()
	files, err := packageFiles(".")
	if err != nil {
		t.Fatal(err)
	}
	const name = "kills_released_test.go"
	for line, want := range map[string]int{
		"linux && live":            3,
		"linux && !live":           3,
		"darwin && cgo":            3,
		"race":                     3,
		"!race":                    3,
		"freebsd && (live || cgo)": 3,
		"windows && live":          0,
		"!unix && live":            0,
		"!(unix || live)":          0,
	} {
		files[name] = strings.Replace(killsAReleasedLeader, "//go:build unix\n", "//go:build "+line+"\n", 1)
		bad := strayingSignals(files)
		found := slices.DeleteFunc(slices.Clone(bad), func(b string) bool { return !strings.HasPrefix(b, name+":") })
		if len(found) != want || len(bad) != want {
			t.Errorf("go:build %s: the check found %q, want %d signals, all in %s", line, bad, want, name)
		}
	}
}

// TestTheSignalCheckRefusesFilesItCannotRead: signalsUnguarded of a folder with no Go file, and of
// one whose Go file does not parse, gives a reason, so TestMain starts no test.
//
// What it costs when this fails: a test binary run away from its source starts tests that send
// signals nothing has checked.
func TestTheSignalCheckRefusesFilesItCannotRead(t *testing.T) {
	t.Parallel()
	if bad := signalsUnguarded(t.TempDir()); len(bad) != 1 || !strings.Contains(bad[0], "could not be read") {
		t.Errorf("a folder with no Go file: %q, want one reason, that it could not be read", bad)
	}
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "broken.go"), []byte("package proc\n\nfunc {"), 0o600); err != nil {
		t.Fatal(err)
	}
	if bad := signalsUnguarded(broken); !slices.ContainsFunc(bad, func(b string) bool { return strings.HasPrefix(b, "broken.go does not parse") }) {
		t.Errorf("a file that does not parse: %q, want a reason that names it", bad)
	}
}

// killsAReleasedLeader is the text of a helper that reads a Leader's pid after its Release and sends
// SIGKILL to it by a bare syscall.Kill, which would reach every process the caller may signal were that
// pid -1. It is a string, never code: strayingSignals parses it, and nothing builds or runs it.
const killsAReleasedLeader = `//go:build unix

package proc

func releasedModes(mode string, args []string) (int, bool) {
	if mode != "released-ignored" || len(args) != 1 {
		return 0, false
	}
	signal.Ignore(syscall.SIGCHLD)
	tree, reaper, err := heldTree("hold-while", args[0])
	if err != nil {
		return wrote(0, err), true
	}
	released := tree.Leader.Release()
	if err := reapedByTheKernel(tree.Leader.Pid()); err != nil {
		return wrote(0, err), true
	}
	state, err := tree.Leader.Wait()
	// The kernel reaps the reaper as it exits, as it does the leader, so a pid that answers is one that runs.
	runs := syscall.Kill(reaper, 0) == nil
	return wrote(fmt.Fprintf(os.Stdout, "released %t refused %t reaper %t\n", released == nil, state == nil && errors.Is(err, syscall.EINVAL), runs)), true
}

func reapedByTheKernel(pid int) error {
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		return fmt.Errorf("killing the leader %d: %w", pid, err)
	}
	for until := time.Now().Add(goneWithin); time.Now().Before(until); time.Sleep(time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return nil
		}
	}
	return fmt.Errorf("the leader %d was still there %v after its kill, with SIGCHLD ignored", pid, goneWithin)
}
`
