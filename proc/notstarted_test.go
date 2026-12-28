//go:build unix || windows

package proc

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the rows give a start's errnos, most of which package os does not name
	"testing"
)

// TestOnlyAProgramsErrnoMatchesErrNotStarted: the error of a start's fork and exec, of each errno that
// is the program's here, written out by system, matches ErrNotStarted, ErrRefused and the errno. One
// of a start that found no process, memory or descriptor to give (EAGAIN, ENOMEM, EMFILE, ENFILE, and
// Windows' own by number), of arguments too long, of EPERM, of Windows' ACCESS_DENIED, of an errno no
// list names, or of no errno, is given as it is, as is the error of another step than the fork and
// exec, and nil.
//
// What it costs when this fails: a caller told that its program is missing gives it up for good where
// the host was out of processes for a moment, or tells its user to install what is there.
func TestOnlyAProgramsErrnoMatchesErrNotStarted(t *testing.T) {
	t.Parallel()
	program := []syscall.Errno{syscall.ENOENT, syscall.EACCES, syscall.ENOTDIR, syscall.ENOEXEC, syscall.ELOOP, syscall.ENAMETOOLONG, syscall.ETXTBSY}
	other := []syscall.Errno{syscall.EAGAIN, syscall.ENOMEM, syscall.EMFILE, syscall.ENFILE, syscall.E2BIG, syscall.EPERM, syscall.EIO}
	switch hostGOOS() {
	case "darwin":
		program = append(program, 85, 86, 88) // EBADEXEC, EBADARCH, EBADMACHO
	case "windows":
		// ERROR_FILE_NOT_FOUND, PATH_NOT_FOUND, SHARING_VIOLATION, BAD_NETPATH, INVALID_NAME,
		// BAD_EXE_FORMAT, EXE_MACHINE_TYPE_MISMATCH and DIRECTORY.
		program = []syscall.Errno{2, 3, 32, 53, 123, 193, 216, 267}
		// ERROR_TOO_MANY_OPEN_FILES, ACCESS_DENIED, NOT_ENOUGH_MEMORY, OUTOFMEMORY,
		// PRIVILEGE_NOT_HELD, NO_SYSTEM_RESOURCES, COMMITMENT_LIMIT and NOT_ENOUGH_QUOTA.
		other = append(other, 4, 5, 8, 14, 1314, 1450, 1455, 1816)
	}
	at := func(op string, err error) error { return &fs.PathError{Op: op, Path: "/x", Err: err} }
	cmd := &process{Path: "/x", Args: []string{"/x"}}
	for _, errno := range program {
		if err := startFault(cmd, at("fork/exec", errno)); !errors.Is(err, ErrNotStarted) || !errors.Is(err, ErrRefused) || !errors.Is(err, errno) || errors.Is(err, ErrNotHeld) {
			t.Errorf("a start that failed with errno %d: %v, want ErrNotStarted, ErrRefused and it, and not ErrNotHeld", uint(errno), err)
		}
		for _, given := range []error{at("open", errno), errno} {
			if err := startFault(cmd, given); err != given { //nolint:errorlint // it is given as it is, and not wrapped
				t.Errorf("%v, no error of the fork and exec: %v, want it as it is", given, err)
			}
		}
	}
	given := []error{nil, at("fork/exec", errors.New("no errno"))}
	for _, errno := range other {
		given = append(given, at("fork/exec", errno))
	}
	for _, g := range given {
		if err := startFault(cmd, g); err != g { //nolint:errorlint // it is given as it is, and not wrapped
			t.Errorf("a start that gave %v: %v, want it as it is", g, err)
		}
		if err := notStarted(g); errors.Is(err, ErrNotStarted) || g != nil && !errors.Is(err, ErrRefused) {
			t.Errorf("the refusal of a start that gave %v: %v, want ErrRefused, and not ErrNotStarted", g, err)
		}
	}
}

// refusals is every refusal the package declares on all systems, by name.
func refusals() map[string]error {
	return map[string]error{
		"errNoDisclaim": errNoDisclaim, "errDisclaimGone": errDisclaimGone, "errDisclaimSelf": errDisclaimSelf,
		"errForeNegative": errForeNegative, "errForeSignal": errForeSignal,
		"errProcesses": errProcesses, "errContainedAlone": errContainedAlone, "errBreakawayLimits": errBreakawayLimits,
		"errContainedTerminal": errContainedTerminal, "errContainedDir": errContainedDir, "errNoTreeMemory": errNoTreeMemory,
		"errNoProcessLimit": errNoProcessLimit, "errNoContained": errNoContained, "errTreeMemoryWide": errTreeMemoryWide,
		"errProcessesWide": errProcessesWide, "errNoSampling": errNoSampling, "errNoParent": errNoParent,
		"errPriority": errPriority, "errDetachedPriority": errDetachedPriority, "errNoReset": errNoReset,
		"errNoPriority": errNoPriority, "errLowSelf": errLowSelf, "errLowSetID": errLowSetID, "errStdinUntold": errStdinUntold,
		"errEmptyPath": errEmptyPath, "errNUL": errNUL, "errDashPath": errDashPath, "errEqualsPath": errEqualsPath,
		"errRelativePath": errRelativePath, "errNotUnderDir": errNotUnderDir, "errTimeout": errTimeout, "errMaxOutput": errMaxOutput,
		"errGrace": errGrace, "errDrain": errDrain, "errDrainWide": errDrainWide, "errTerminalStdin": errTerminalStdin,
		"errStreamNoWriter": errStreamNoWriter, "ErrBatch": ErrBatch, "ErrNotProgram": ErrNotProgram, "ErrNoGrace": ErrNoGrace,
		"errExtraNoFile": errExtraNoFile, "errFilePath": errFilePath, "errNoFileRun": errNoFileRun, "errFileScript": errFileScript,
		"errFileUnread": errFileUnread, "errFileNoProc": errFileNoProc, "errTreeMemoryNone": errTreeMemoryNone,
		"errNotAbsolute": errNotAbsolute,
	}
}

// oneSystems is whether the file name, parsed as f, is built on some systems alone, by its name or a
// build line.
func oneSystems(name string, f *ast.File) bool {
	for _, s := range []string{"_linux.go", "_darwin.go", "_windows.go"} {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return slices.ContainsFunc(f.Comments, func(g *ast.CommentGroup) bool {
		return g.Pos() < f.Package && strings.HasPrefix(g.List[0].Text, "//go:build")
	})
}

// TestNoRefusalOfACmdMatchesErrNotStarted: no refusal of a Cmd for what it asks matches ErrNotStarted,
// and each matches ErrRefused. The source holds the set: each variable of a file built on every system
// that wraps ErrRefused in its own text is a row here. It holds the class too: on every system
// ErrNotStarted and errNotStarted are named in notstarted.go alone, and an ofProgram is made in
// byErrno, containedDir and startFault alone, so no other refusal matches it.
//
// What it costs when this fails: a caller whose Cmd is wrong is told that its program is not there, and
// looks for a file where a field is to be changed.
func TestNoRefusalOfACmdMatchesErrNotStarted(t *testing.T) {
	t.Parallel()
	rows := refusals()
	for name, err := range rows {
		if errors.Is(err, ErrNotStarted) || !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want ErrRefused and not ErrNotStarted", name, err)
		}
	}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("the package's files: %v, %v", files, err)
	}
	fset := token.NewFileSet()
	found, made := 0, 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if !oneSystems(name, f) {
			for _, v := range declaredRefusals(f) {
				found++
				if _, ok := rows[v]; !ok && v != "ErrNotStarted" {
					t.Errorf("%s: %s wraps ErrRefused and is no row here", name, v)
				}
			}
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			may := ok && slices.Contains([]string{"byErrno", "containedDir", "startFault"}, fn.Name.Name)
			ast.Inspect(d, func(n ast.Node) bool {
				if lit, ok := n.(*ast.CompositeLit); ok && isIdent(lit.Type, "ofProgram") {
					made++
					if !may {
						t.Errorf("%s: an ofProgram made here, want it in byErrno, containedDir and startFault alone", fset.Position(lit.Pos()))
					}
				}
				if id, ok := n.(*ast.Ident); ok && strings.EqualFold(id.Name, "ErrNotStarted") && name != "notstarted.go" {
					t.Errorf("%s: %s is named here, want it in notstarted.go alone", fset.Position(id.Pos()), id.Name)
				}
				return true
			})
		}
	}
	if found != len(rows)+1 || made != 3 {
		t.Errorf("the source has %d refusals and makes an ofProgram in %d places, want %d, ErrNotStarted among them, and 3", found, made, len(rows)+1)
	}
}

// declaredRefusals are the names of f's package variables whose value is a fmt.Errorf that wraps
// ErrRefused, inside a notHeld or not.
func declaredRefusals(f *ast.File) []string {
	var names []string
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.VAR {
			continue
		}
		for _, s := range g.Specs {
			v, ok := s.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, e := range v.Values {
				if lit, ok := e.(*ast.CompositeLit); ok && len(lit.Elts) == 1 {
					e = lit.Elts[0]
				}
				call, ok := e.(*ast.CallExpr)
				if ok && isSelector(call.Fun, "fmt", "Errorf") && slices.ContainsFunc(call.Args, func(a ast.Expr) bool {
					return isIdent(a, "ErrRefused") || isIdent(a, "errRefused")
				}) {
					names = append(names, v.Names[i].Name)
				}
			}
		}
	}
	return names
}

// TestAContainedDirIsTheProgramsOnlyWhereItCannotBeUsed: the refusal of a Contained run's Dir matches
// ErrNotStarted where the look at it gave ENOENT, or found no folder, and not where the look failed with
// EIO; each is errContainedDir with the look's error inside. A Dir that holds a NUL is refused with
// errNUL before that look, on every system, and does not match it.
//
// What it costs when this fails: a caller cannot tell its own missing folder from a run this host cannot
// contain; or a disk that fails, or a Dir written wrong, reads as a folder that is not there.
func TestAContainedDirIsTheProgramsOnlyWhereItCannotBeUsed(t *testing.T) {
	t.Parallel()
	for _, r := range []struct {
		look error
		want bool
	}{
		{nil, true},
		{syscall.ENOENT, true},
		{syscall.EIO, false},
	} {
		look := r.look
		if errno, ok := errors.AsType[syscall.Errno](look); ok && errno == syscall.ENOENT && hostGOOS() == "windows" {
			look = syscall.Errno(2) // ERROR_FILE_NOT_FOUND
		}
		err := containedDir("/x", look)
		if !errors.Is(err, errContainedDir) || !errors.Is(err, ErrRefused) || look != nil && !errors.Is(err, look) || errors.Is(err, ErrNotStarted) != r.want {
			t.Errorf("a Contained Dir whose look gave %v: %v, want errContainedDir and it, and ErrNotStarted matched %v", look, err, r.want)
		}
	}
	c := helperCmd(t, "none")
	c.Dir += "\x00"
	c.Limits = Limits{TreeMemory: 64 << 20, Contained: true}
	res, err := Run(t.Context(), c)
	if !errors.Is(err, errNUL) || !errors.Is(err, ErrRefused) || errors.Is(err, ErrNotStarted) || res.Code != -1 {
		t.Errorf("a Contained run whose Dir holds a NUL: %v, Code %d, want errNUL and ErrRefused, not ErrNotStarted, and Code -1", err, res.Code)
	}
}

// TestARunWhosePipeCannotBeMadeIsRefused: a Run whose pipe for Stdout, for Stderr or for Stdin cannot
// be made, by a seam that gives EMFILE there, is refused: its error matches ErrRefused and EMFILE, and
// neither ErrNotStarted nor ErrNotHeld, its Code is -1, its program made no file, and both ends of each
// pipe made before are closed.
//
// What it costs when this fails: a caller out of descriptors reads a run that never started as one that
// may have run, and does not run it again; or is told that its program is missing; or each such run
// keeps descriptors, and the next one has fewer.
func TestARunWhosePipeCannotBeMadeIsRefused(t *testing.T) {
	t.Parallel()
	for at, stream := range []string{"Stdout", "Stderr", "Stdin"} {
		mark := filepath.Join(t.TempDir(), "started")
		c := helperCmd(t, "touch", mark)
		c.Stdin = strings.NewReader("in")
		var ends []*os.File
		c.seam = &seams{pipe: func() (*os.File, *os.File, error) {
			if len(ends) == 2*at {
				return nil, nil, os.NewSyscallError("pipe", syscall.EMFILE)
			}
			r, w, err := pipe()
			ends = append(ends, r, w)
			return r, w, err
		}}
		res, err := Run(t.Context(), c)
		if !errors.Is(err, ErrRefused) || !errors.Is(err, syscall.EMFILE) || errors.Is(err, ErrNotStarted) || errors.Is(err, ErrNotHeld) || res.Code != -1 {
			t.Errorf("a run whose pipe for %s cannot be made: %v, Code %d, want ErrRefused and EMFILE, neither ErrNotStarted nor ErrNotHeld, and Code -1", stream, err, res.Code)
		}
		if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a run whose pipe for %s cannot be made: the program ran (%v), want nothing started", stream, err)
		}
		if len(ends) != 2*at {
			t.Errorf("a run whose pipe for %s cannot be made: %d ends made, want %d", stream, len(ends), 2*at)
		}
		for i, f := range ends {
			if err := f.Close(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("a run whose pipe for %s cannot be made: end %d was open still (%v), want it closed", stream, i, err)
			}
		}
	}
}
