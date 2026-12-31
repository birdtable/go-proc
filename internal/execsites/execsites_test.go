package execsites

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// root is the module's root, two folders up from this package's.
const root = "../.."

// execPackages is each package whose Exec replaces the process's image, by its import path, with
// the name a file gives it when it gives none.
func execPackages() map[string]string {
	return map[string]string{"syscall": "syscall", "golang.org/x/sys/unix": "unix"}
}

// execFuncs is each exec of the module's own, by the folder of the package that declares it, each a
// posix_spawn with POSIX_SPAWN_SETEXEC on macOS, which execs whatever program it is given: the
// sandbox's spawnExec, the block's exec, and proc's disclaimExec, the Disclaim shim's. Being
// unexported, each is named only in its own package.
func execFuncs() map[string]string {
	return map[string]string{"proc": "disclaimExec", "sandbox": "spawnExec"}
}

// heldNames is each name of the module's own that reaches an exec without the exec of execFuncs,
// by the folder of the package that declares it, to the one file that may name it: each package's
// spawnAddr, the address of its trampoline to libSystem's posix_spawn, which rawSyscall6 calls from
// any file of the package as spawnExec and disclaimExec do. A reference in any other file is a site,
// and want holds none.
func heldNames() map[string]map[string]string {
	return map[string]map[string]string{
		// The Disclaim shim's posix_spawn (ruling issuecomment-7276118442).
		"proc":    {"spawnAddr": "proc/libc_darwin.go"},
		"sandbox": {"spawnAddr": "sandbox/spawn_darwin.go"},
	}
}

// want is each exec the module has: the Linux shim's of its second stage and of the program; the
// macOS Disclaim shim's of the program, where disclaimShim calls disclaimExec, which execs it as its
// own responsible process, and init hands in syscall.Exec, for no path, to put the open-file limit
// back; the LeaveUnitBy shim's of the program, on Linux; and the sandbox block's of the program on Linux and on macOS, where spawnExec execs it and
// syscall.Exec is handed in for the same reason. RunSignals' block execs on Linux through the same
// function, and on macOS through one of its own, which names both again. The last is proc's Replace,
// whose caller asks for this process to be the program: no other code of the module calls it.
func want() []string {
	return []string{
		// The Disclaim shim (ruling issuecomment-7276118442): posix_spawn with POSIX_SPAWN_SETEXEC and the
		// disclaim execs the program as its own responsible process, so Sampling counts its XPC helpers.
		"proc/libc_darwin.go disclaimShim disclaimExec",
		// The same ruling: the exec of no path, which puts back the open-file limit before the spawn.
		"proc/libc_darwin.go init syscall.Exec",
		// The shim of a Start with LeaveUnitBy: the exec of the program that Start was given, in the scope
		// systemd-run has put the process in, with the environment and output Start handed it.
		"proc/leaveshim_linux.go leaveSteps syscall.Exec",
		// Replace (ruling issuecomment-8151071797): the exec a caller asks for by name, of its own process,
		// under syscall.ForkLock and with the environment it gives.
		"proc/replace_unix.go replace syscall.Exec",
		"proc/shim_linux.go shimSteps syscall.Exec",
		"proc/shim_linux.go shimStart syscall.Exec",
		"sandbox/kernel_darwin.go (darwinKernel).exec spawnExec",
		"sandbox/kernel_darwin.go (darwinKernel).exec syscall.Exec",
		// RunSignals' macOS start (ruling issuecomment-7950538475): POSIX_SPAWN_SETEXEC alone, so each
		// descriptor and stream goes on as its own mark says, where exec's start closes all but the streams.
		"sandbox/kernel_darwin.go (darwinKernel).execInheriting spawnExec",
		"sandbox/kernel_darwin.go (darwinKernel).execInheriting syscall.Exec",
		"sandbox/kernel_linux.go (linuxKernel).exec syscall.Exec",
	}
}

// sites is each reference to an Exec of execPackages, to an exec of execFuncs outside its own
// declaration, or to a name of heldNames outside its one file, in the module's non-test Go files
// beneath top, as goFiles lists them, as "<file> <enclosing function> <name>", sorted: a call, or
// the function handed on as a value, once for each time it is named. A reference outside every
// function is "(top level)", and a file that imports one of the packages by "." is listed by that
// import, as its Exec cannot be told from another name. A raw execve, Syscall(SYS_EXECVE, ...), is
// not listed: the raw-syscall lint row keeps it to a file built for one system, and review holds the
// rest.
func sites(top string) ([]string, error) {
	files, err := goFiles(top, false)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rel := range files {
		found, err := fileSites(filepath.Join(top, filepath.FromSlash(rel)), rel)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	slices.Sort(out)
	return out, nil
}

// goFiles is each of the module's Go files beneath top, by its path from top with forward slashes,
// its test files only when tests is true. Every file is listed, whatever system or tag it builds for.
func goFiles(top string, tests bool) ([]string, error) {
	return moduleFiles(top, func(_, name string) (bool, error) {
		return strings.HasSuffix(name, ".go") && (tests || !strings.HasSuffix(name, "_test.go")), nil
	})
}

// moduleFiles is each of the module's files beneath top that keep takes, by its path from top with
// forward slashes, in the order the folders are walked. keep is given the file's folder and name.
// testdata, dot folders and a folder that is a module of its own are not the module's.
func moduleFiles(top string, keep func(dir, name string) (bool, error)) ([]string, error) {
	var out []string
	err := filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == top {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if ok, err := keep(filepath.Dir(p), d.Name()); !ok || err != nil {
			return err
		}
		rel, err := filepath.Rel(top, p)
		out = append(out, filepath.ToSlash(rel))
		return err
	})
	return out, err
}

// trampolineFiles is each file of the module that may call a libc function itself: the macOS
// block's, sandbox/spawn_darwin.go, whose spawnExec is the block's exec; proc/libc_darwin.go,
// whose disclaimExec is the Disclaim shim's exec, and which reads a process's footprint and asks
// for its responsible process; memory/libc_darwin.go, which reads the Mach host's VM statistics
// and makes no exec, its directives held to that by heldDirectives; and screen/libc_darwin.go, which
// reads the I/O Registry through IOKit, held by heldDirectives, and its whole package by screenNames.
func trampolineFiles() []string {
	return []string{
		// mach_host_self and host_statistics64, InUse's Mach call, and nothing else (heldDirectives).
		"memory/libc_darwin.go",
		// dlsym, proc_pid_rusage, proc_pidpath (Table's names, #509) and the Disclaim shim's posix_spawn (ruling issuecomment-7276118442).
		"proc/libc_darwin.go",
		"sandbox/spawn_darwin.go",
		// dlopen and dlsym, for IOKit and CoreFoundation, in this one package by the platform hub's
		// ruling of 24 Dec 2026; what the package looks up by them is held by screenNames.
		"screen/libc_darwin.go",
	}
}

// heldDirectives is each file of trampolineFiles that makes no exec, to every //go:linkname and
// //go:cgo_import_dynamic directive it may carry, each as its whole line: memory's links
// syscall6 alone, not rawSyscall6, and imports mach_host_self and host_statistics64 alone, so it can
// reach no posix_spawn or execve. screen's imports dlopen and dlsym, which reach any function by its
// name, so the names its package holds are listed too, by screenNames. The two files that exec are held by
// the exec rows instead.
func heldDirectives() map[string][]string {
	return map[string][]string{
		"memory/libc_darwin.go": {
			"//go:linkname syscall6 syscall.syscall6",
			`//go:cgo_import_dynamic libc_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"`,
			`//go:cgo_import_dynamic libc_host_statistics64 host_statistics64 "/usr/lib/libSystem.B.dylib"`,
		},
		"screen/libc_darwin.go": {
			"//go:linkname syscall6 syscall.syscall6",
			`//go:cgo_import_dynamic libc_dlopen dlopen "/usr/lib/libSystem.B.dylib"`,
			`//go:cgo_import_dynamic libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"`,
		},
	}
}

// fileDirectives is each //go:linkname and //go:cgo_import_dynamic directive of the Go file at
// path, the whole line, a cgo_import_dynamic's library included, in the order of the file.
func fileDirectives(path string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("directives of %s: %w", path, err)
	}
	var out []string
	for _, g := range f.Comments {
		for _, c := range g.List {
			if fields := strings.Fields(c.Text); len(fields) > 0 && slices.Contains(trampolineDirectives(), fields[0]) {
				out = append(out, c.Text)
			}
		}
	}
	return out, nil
}

// TestATrampolineFileThatMakesNoExecCarriesOnlyItsOwnDirectives: memory/libc_darwin.go and
// screen/libc_darwin.go each carry exactly the directives heldDirectives gives them, in that order; a
// copy with posix_spawn imported besides, rawSyscall6 linked, or its last function imported from
// another library, is red.
//
// What it costs when this fails: such a trampoline file, held only as a file that may call libc,
// imports posix_spawn or links rawSyscall6 and makes an exec the exec rows do not list, or takes
// host_statistics64 or dlsym from a library of someone else's making.
func TestATrampolineFileThatMakesNoExecCarriesOnlyItsOwnDirectives(t *testing.T) {
	t.Parallel()
	for file, want := range heldDirectives() {
		got, err := fileDirectives(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s carries %q; want %q alone", file, got, want)
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		top := t.TempDir()
		last := want[len(want)-1]
		otherLib := strings.Replace(last, `"/usr/lib/`, `"/tmp/`, 1)
		if otherLib == last {
			t.Fatalf("%s: %s names no library of /usr/lib to plant another in", file, last)
		}
		for name, text := range map[string]string{
			"posix_spawn imported":           string(b) + "\n//go:cgo_import_dynamic libc_posix_spawn posix_spawn \"/usr/lib/libSystem.B.dylib\"\nfunc planted()\n",
			"rawSyscall6 linked":             string(b) + "\n//go:linkname rawSyscall6 syscall.rawSyscall6\nfunc planted()\n",
			"its last import from elsewhere": strings.Replace(string(b), last, otherLib, 1),
		} {
			plant(t, top, file, text)
			got, err := fileDirectives(filepath.Join(top, filepath.FromSlash(file)))
			if err != nil {
				t.Fatal(err)
			}
			if slices.Equal(got, want) {
				t.Errorf("%s with %s carries %q, which passes as its own", file, name, got)
			}
		}
	}
}

// blockFile is the macOS block's file of trampolineFiles, which the planted rows copy.
const blockFile = "sandbox/spawn_darwin.go"

// trampolineFuncs is each function the files of trampolineFiles link from syscall to call a libc
// function at an address: syscall6, and rawSyscall6, which makes each one's posix_spawn.
func trampolineFuncs() []string {
	return []string{"rawSyscall6", "syscall6"}
}

// trampolineDirectives is each directive that gives a file a function it could not otherwise call:
// //go:linkname, which links a name to another package's unexported function, and
// //go:cgo_import_dynamic, which imports a libc symbol for an assembly trampoline to jump to. Every
// //go:linkname is held, whatever it names, as the functions that reach libc or the kernel by a link
// are no closed list. The compiler refuses the other //go:cgo_ directives outside cgo's own files.
func trampolineDirectives() []string {
	return []string{"//go:linkname", "//go:cgo_import_dynamic"}
}

// trampolines is each reference to a function of trampolineFuncs, and each directive of
// trampolineDirectives, in the module's Go files beneath top outside trampolineFiles, test files
// included, as "<file>:<line> <name or directive>", sorted by file and line: a call, or the function
// handed on as a value. A field or method of that name is not one, nor is a directive's text inside a
// string or after other text in a comment. A fixture that needs a directive lives in testdata.
func trampolines(top string) ([]string, error) {
	files, err := goFiles(top, true)
	if err != nil {
		return nil, err
	}
	type found struct {
		file string
		line int
		what string
	}
	var all []found
	for _, rel := range files {
		if slices.Contains(trampolineFiles(), rel) {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(top, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return nil, err
		}
		for _, g := range f.Comments {
			for _, c := range g.List {
				if fields := strings.Fields(c.Text); len(fields) > 0 && slices.Contains(trampolineDirectives(), fields[0]) {
					all = append(all, found{rel, fset.Position(c.Slash).Line, fields[0]})
				}
			}
		}
		var visit func(ast.Node) bool
		visit = func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr: // a field or method of the name is not the function
				ast.Inspect(n.X, visit)
				return false
			case *ast.StructType: // nor is a struct's field of that name; its type is read
				for _, fl := range n.Fields.List {
					ast.Inspect(fl.Type, visit)
				}
				return false
			case *ast.Ident:
				if slices.Contains(trampolineFuncs(), n.Name) {
					all = append(all, found{rel, fset.Position(n.Pos()).Line, n.Name})
				}
			}
			return true
		}
		ast.Inspect(f, visit)
	}
	slices.SortStableFunc(all, func(a, b found) int {
		return cmp.Or(strings.Compare(a.file, b.file), cmp.Compare(a.line, b.line))
	})
	out := make([]string, 0, len(all))
	for _, s := range all {
		out = append(out, s.file+":"+strconv.Itoa(s.line)+" "+s.what)
	}
	return out, nil
}

// fileSites is sites for the one file at path, named rel.
func fileSites(path, rel string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution|parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	names := map[string]string{} // the name the file gives a package of execPackages, to that name as sites says it
	var out []string
	for _, spec := range f.Imports {
		imp, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		name, ok := execPackages()[imp]
		if !ok {
			continue
		}
		local := name
		if spec.Name != nil {
			local = spec.Name.Name
		}
		switch local {
		case "_":
		case ".":
			out = append(out, rel+" (import) . "+imp)
		default:
			names[local] = name
		}
	}
	own := execFuncs()[pathpkg.Dir(rel)] // the exec of the module's own this file's package declares, if any
	var held []string                    // the names of heldNames this file's package declares and this file may not name
	for name, file := range heldNames()[pathpkg.Dir(rel)] {
		if file != rel {
			held = append(held, name)
		}
	}
	if len(names) == 0 && own == "" && len(held) == 0 {
		return out, nil
	}
	f, err = parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	for _, d := range f.Decls {
		where, decl := "(top level)", (*ast.Ident)(nil)
		if fn, ok := d.(*ast.FuncDecl); ok {
			where, decl = funcName(fn), fn.Name
		}
		var visit func(ast.Node) bool
		visit = func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok && n.Sel.Name == "Exec" && names[x.Name] != "" {
					out = append(out, rel+" "+where+" "+names[x.Name]+".Exec")
					return false
				}
				ast.Inspect(n.X, visit) // a field or method of the name of an exec is not that exec
				return false
			case *ast.StructType: // nor is a struct's field of that name; its type is read
				for _, fl := range n.Fields.List {
					ast.Inspect(fl.Type, visit)
				}
				return false
			case *ast.Ident:
				if own != "" && n.Name == own && n != decl {
					out = append(out, rel+" "+where+" "+own)
				}
				if slices.Contains(held, n.Name) {
					out = append(out, rel+" "+where+" "+n.Name)
				}
			}
			return true
		}
		ast.Inspect(d, visit)
	}
	return out, nil
}

// funcName is fn's name, with its receiver's type for a method: (T).m or (*T).m, a generic type's
// parameters left out.
func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	recv, star := fn.Recv.List[0].Type, ""
	if p, ok := recv.(*ast.StarExpr); ok {
		star, recv = "*", p.X
	}
	switch r := recv.(type) {
	case *ast.IndexExpr: // T[P]
		recv = r.X
	case *ast.IndexListExpr: // T[P, Q]
		recv = r.X
	}
	if id, ok := recv.(*ast.Ident); ok {
		return "(" + star + id.Name + ")." + fn.Name.Name
	}
	return fn.Name.Name
}

// extra is each site of got that want does not hold, and missing each of want that got does not,
// each counted: a function that names Exec twice where want holds it once has one extra.
func extra(got, want []string) (more, missing []string) {
	left := slices.Clone(want)
	for _, g := range got {
		if i := slices.Index(left, g); i >= 0 {
			left = slices.Delete(left, i, i+1)
			continue
		}
		more = append(more, g)
	}
	return more, left
}

// TestTheModuleExecsOnlyAtTheExecsWantNames: the module's non-test source names syscall.Exec,
// x/sys/unix's Exec, the sandbox's spawnExec or proc's disclaimExec only at its eight execs, each
// once: the Linux shim's of its second stage (shimSteps) and of the program (shimStart); the
// LeaveUnitBy shim's of the program (leaveSteps); the macOS Disclaim shim's of the program, where it names both disclaimExec and syscall.Exec; Replace's, of
// the program its caller asks for; and the sandbox blocks' of the program on Linux, and on macOS,
// Run's (exec) and RunSignals' (execInheriting), where each names both spawnExec and syscall.Exec.
// It names each package's
// spawnAddr, posix_spawn's trampoline, only in its one file, sandbox/spawn_darwin.go and
// proc/libc_darwin.go, where spawnExec and disclaimExec call it. A raw execve is not this row's:
// the raw-syscall lint row keeps it to a file built for one system.
//
// What it costs when this fails: a new exec in the library replaces a process's image outside the
// eight whose environment, descriptors and privileges the shims, the blocks and Replace hold, and lint passes
// it once its line carries a //nolint, or, through spawnExec, disclaimExec or rawSyscall6 with
// spawnAddr, with none.
func TestTheModuleExecsOnlyAtTheExecsWantNames(t *testing.T) {
	t.Parallel()
	got, err := sites(root)
	if err != nil {
		t.Fatal(err)
	}
	more, missing := extra(got, want())
	for _, s := range more {
		t.Errorf("an exec that is none of the seven: %s; route it through a shim or the block, or name it in want with why", s)
	}
	for _, s := range missing {
		t.Errorf("an exec want names is not in the source: %s; take it out of want with the code", s)
	}
}

// TestAPlantedExecIsListedByItsFileAndFunction: in a scratch copy of the files that exec, an
// exec planted in a non-test file is listed by its file and function, and is the only site want
// does not hold, however it is reached: a call that carries //nolint:forbidigo, x/sys/unix's Exec by
// another name, the function handed on as a value in a method, a reference at the top level, a
// second reference in a function want already names, a "." import, spawnExec called in another
// file of the sandbox, disclaimExec called in another file of proc, and posix_spawn called through
// rawSyscall6 with spawnAddr in another darwin file of the sandbox or of proc. One planted in a test
// file, in testdata, in a dot folder or in a module of its own is not listed, nor is a blank import,
// spawnExec's or disclaimExec's own declaration, the references to spawnAddr in
// sandbox/spawn_darwin.go and proc/libc_darwin.go, a field of either's name, a name spawnExec in a
// package other than the sandbox's, or a name spawnAddr in a package that holds none.
//
// What it costs when this fails: the row over the real tree passes a new exec that is spelled
// another way, and the library replaces a process's image where nothing holds what it is given.
func TestAPlantedExecIsListedByItsFileAndFunction(t *testing.T) {
	t.Parallel()
	top := t.TempDir()
	for _, s := range slices.Concat(want(), trampolineFiles()) {
		file := strings.Fields(s)[0]
		b, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		plant(t, top, file, string(b))
	}
	plant(t, top, "proc/start_linux.go", "package proc\n\nimport \"syscall\"\n\nfunc startAgain() error {\n\treturn syscall.Exec(\"/bin/sh\", nil, nil) //nolint:forbidigo // planted\n}\n")
	plant(t, top, "sandbox/again.go", "package sandbox\n\nimport sys \"golang.org/x/sys/unix\"\n\ntype k struct{}\n\nfunc (*k) run(f func(string, []string, []string) error) error { return f(\"\", nil, nil) }\n\nfunc (p *k) again() error { return p.run(sys.Exec) }\n")
	plant(t, top, "service/top.go", "package service\n\nimport \"syscall\"\n\nvar execAgain = syscall.Exec\n")
	plant(t, top, "proc/dot_unix.go", "package proc\n\nimport . \"syscall\"\n\nvar _ = Getpid\n")
	plant(t, top, "proc/blank.go", "package proc\n\nimport _ \"syscall\"\n")
	plant(t, top, "proc/start_test.go", "package proc\n\nimport \"syscall\"\n\nvar testExec = syscall.Exec\n")
	plant(t, top, "proc/testdata/x.go", "package x\n\nimport \"syscall\"\n\nvar e = syscall.Exec\n")
	plant(t, top, "proc/.hidden/x.go", "package x\n\nimport \"syscall\"\n\nvar e = syscall.Exec\n")
	plant(t, top, "tools/gate/go.mod", "module gate\n")
	plant(t, top, "tools/gate/x.go", "package gate\n\nimport \"syscall\"\n\nvar e = syscall.Exec\n")
	plant(t, top, "sandbox/again_darwin.go", "package sandbox\n\nimport \"syscall\"\n\nfunc execAgain(prog string, argv, env []string) error {\n\treturn spawnExec(func(string, []string, []string) error { return syscall.ENOENT }, prog, argv, env)\n}\n")
	plant(t, top, "sandbox/field.go", "package sandbox\n\ntype held struct{ spawnExec bool }\n\nfunc (h held) spawning() bool { return h.spawnExec }\n")
	plant(t, top, "proc/spawn.go", "package proc\n\nfunc spawnExec() {}\n\nfunc spawnAgain() { spawnExec() }\n")
	plant(t, top, "sandbox/addr_darwin.go", "//go:build darwin\n\npackage sandbox\n\nfunc spawnAgain(path, argv, env uintptr) uintptr {\n\tbeforeExec()\n\tr, _, _ := rawSyscall6(spawnAddr, 0, path, 0, 0, argv, env)\n\tafterExec()\n\treturn r\n}\n")
	plant(t, top, "sandbox/addrfield.go", "package sandbox\n\ntype addrs struct{ spawnAddr uintptr }\n\nfunc (a addrs) spawn() uintptr { return a.spawnAddr }\n")
	plant(t, top, "service/addr.go", "package service\n\nvar spawnAddr uintptr\n\nfunc addrAgain() uintptr { return spawnAddr }\n")
	plant(t, top, "proc/again_darwin.go", "//go:build darwin\n\npackage proc\n\nimport \"syscall\"\n\nfunc disclaimAgain(argv, env []string) error {\n\treturn disclaimExec(func(string, []string, []string) error { return syscall.ENOENT }, 3, argv, env)\n}\n\nfunc spawnAgain(path, argv, env uintptr) uintptr {\n\tr, _, _ := rawSyscall6(spawnAddr, 0, path, 0, 0, argv, env)\n\treturn r\n}\n")
	// a second reference to syscall.Exec in shimStart, which want names once
	shim := filepath.Join(top, "proc", "shim_linux.go")
	b, err := os.ReadFile(shim)
	if err != nil {
		t.Fatal(err)
	}
	twice := strings.Replace(string(b), "func shimStart(fd int, path string, argv []string) error {\n", "func shimStart(fd int, path string, argv []string) error {\n\t_ = syscall.Exec\n", 1)
	if twice == string(b) {
		t.Fatal("proc/shim_linux.go has no shimStart of the signature the row plants into; plant into the one it has")
	}
	plant(t, top, "proc/shim_linux.go", twice)
	got, err := sites(top)
	if err != nil {
		t.Fatal(err)
	}
	more, missing := extra(got, want())
	planted := []string{
		"proc/again_darwin.go disclaimAgain disclaimExec",
		"proc/again_darwin.go spawnAgain spawnAddr",
		"proc/dot_unix.go (import) . syscall",
		"proc/shim_linux.go shimStart syscall.Exec",
		"proc/start_linux.go startAgain syscall.Exec",
		"sandbox/addr_darwin.go spawnAgain spawnAddr",
		"sandbox/again.go (*k).again unix.Exec",
		"sandbox/again_darwin.go execAgain spawnExec",
		"service/top.go (top level) syscall.Exec",
	}
	if !slices.Equal(more, planted) || len(missing) > 0 {
		t.Errorf("the sites want does not hold: %q, and those it holds that are missing: %q; want %q and none missing", more, missing, planted)
	}
}

// TestOnlyTheTrampolineFilesCallLibcThemselves: no Go file of the module but sandbox/spawn_darwin.go,
// proc/libc_darwin.go, memory/libc_darwin.go and screen/libc_darwin.go, test files included, names syscall6 or
// rawSyscall6 or carries a //go:linkname or //go:cgo_import_dynamic directive. Those are how the four files call libSystem
// with no cgo, posix_spawn among it, and how any other file could make an exec of its own that names
// no Exec, spawnExec or disclaimExec.
//
// What it costs when this fails: a file imports posix_spawn or execve and calls it through a
// trampoline of its own, an exec the other rows do not list and lint does not ban, and only a
// reading of the source would find it.
func TestOnlyTheTrampolineFilesCallLibcThemselves(t *testing.T) {
	t.Parallel()
	got, err := trampolines(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got {
		t.Errorf("a libc call or link outside %v: %s; make the call there, or hold the new file here with why", trampolineFiles(), s)
	}
}

// TestAPlantedTrampolineIsListedByItsFileAndLine: in a scratch tree that holds sandbox/spawn_darwin.go,
// a second darwin file of the sandbox that imports posix_spawn by //go:cgo_import_dynamic and calls
// syscall6 is listed at both lines; so are a test file that links syscall.rawSyscall6 and hands
// rawSyscall6 on as a value, and a //go:linkname to the runtime in another package. Not listed:
// spawn_darwin.go's own, a plant in testdata, in a dot folder or in a module of its own, a directive's
// text in a string or after other text in a comment, and a field of syscall6's name.
//
// What it costs when this fails: the row over the real tree passes a trampoline spelled another way,
// and a new file reaches posix_spawn with nothing but review to hold it.
func TestAPlantedTrampolineIsListedByItsFileAndLine(t *testing.T) {
	t.Parallel()
	top := t.TempDir()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(blockFile)))
	if err != nil {
		t.Fatal(err)
	}
	plant(t, top, blockFile, string(b))
	again := "//go:build darwin\n\npackage sandbox\n\n" +
		"//go:cgo_import_dynamic libc_posix_spawn_again posix_spawn \"/usr/lib/libSystem.B.dylib\"\n\n" +
		"var spawnAgainAddr uintptr\n\n" +
		"func spawnAgain() uintptr {\n\tr, _, _ := syscall6(spawnAgainAddr, 0, 0, 0, 0, 0, 0)\n\treturn r\n}\n"
	plant(t, top, "sandbox/again_darwin.go", again)
	plant(t, top, "sandbox/link_test.go", "package sandbox\n\nimport _ \"unsafe\"\n\n"+
		"//go:linkname zzRaw syscall.rawSyscall6\nfunc zzRaw(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2, err uintptr)\n\n"+
		"var zzSpawn = rawSyscall6\n")
	plant(t, top, "proc/clock.go", "package proc\n\nimport _ \"unsafe\"\n\n//go:linkname nanotime runtime.nanotime\nfunc nanotime() int64\n")
	plant(t, top, "sandbox/testdata/x.go", again)
	plant(t, top, "sandbox/.hidden/x.go", again)
	plant(t, top, "tools/gate/go.mod", "module gate\n")
	plant(t, top, "tools/gate/x.go", again)
	plant(t, top, "proc/text.go", "package proc\n\n// The block links syscall6 by a //go:linkname directive.\n"+
		"var fixture = \"//go:linkname zz syscall.syscall6\"\n\n"+
		"/*\n//go:cgo_import_dynamic in a block comment is no directive\n*/\n\n"+
		"type held struct{ syscall6 bool }\n\nfunc (h held) on() bool { return h.syscall6 }\n")
	got, err := trampolines(top)
	if err != nil {
		t.Fatal(err)
	}
	planted := []string{
		"proc/clock.go:5 //go:linkname",
		"sandbox/again_darwin.go:5 //go:cgo_import_dynamic",
		"sandbox/again_darwin.go:10 syscall6",
		"sandbox/link_test.go:5 //go:linkname",
		"sandbox/link_test.go:8 rawSyscall6",
	}
	if !slices.Equal(got, planted) {
		t.Errorf("the trampolines listed: %q; want %q", got, planted)
	}
}

// trampolineAsm is each file not Go that the module builds: the assembly trampolines that jump to
// the libc functions sandbox/spawn_darwin.go, proc/libc_darwin.go, memory/libc_darwin.go and
// screen/libc_darwin.go import, one of each for each architecture macOS runs on.
func trampolineAsm() []string {
	return []string{
		"sandbox/spawn_darwin_amd64.s", "sandbox/spawn_darwin_arm64.s",
		// proc/libc_darwin.go's trampolines (ruling issuecomment-7276118442).
		"proc/libc_darwin_amd64.s", "proc/libc_darwin_arm64.s",
		// memory/libc_darwin.go's: mach_host_self and host_statistics64, InUse's Mach call.
		"memory/libc_darwin_amd64.s", "memory/libc_darwin_arm64.s",
		// screen/libc_darwin.go's: dlopen and dlsym, for IOKit.
		"screen/libc_darwin_amd64.s", "screen/libc_darwin_arm64.s",
	}
}

// trampolineGo is the Go file whose //go:cgo_import_dynamic directives the trampoline file asm
// jumps to: its sibling of the same name less the architecture, libc_darwin.go for
// libc_darwin_arm64.s.
func trampolineGo(asm string) string {
	for _, arch := range []string{"_amd64.s", "_arm64.s"} {
		if base, ok := strings.CutSuffix(asm, arch); ok {
			return base + ".go"
		}
	}
	return asm
}

// dynamicImports is the local name of each //go:cgo_import_dynamic directive of the Go file at path,
// the symbol a trampoline jumps to, sorted.
func dynamicImports(path string) ([]string, error) {
	directives, err := fileDirectives(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range directives {
		if fields := strings.Fields(d); fields[0] == "//go:cgo_import_dynamic" && len(fields) > 1 {
			out = append(out, fields[1])
		}
	}
	slices.Sort(out)
	return out, nil
}

// trampolineShapes is every line a trampoline file may hold, after trimming, besides a blank and a
// line that begins "//": textflag.h's include, and a trampoline's four lines, its TEXT, its JMP to
// the libSystem symbol its Go file imports, and its address word's GLOBL and DATA. The JMP's is the
// one name a shape takes out; any other line, a CALL, a #define, another #include, an SVC or a
// SYSCALL, a jump spelt with a blank or through a register, is no shape.
func trampolineShapes() []*regexp.Regexp {
	const name = `[A-Za-z_][A-Za-z0-9_]*`
	return []*regexp.Regexp{
		regexp.MustCompile(`^#include "textflag\.h"$`),
		regexp.MustCompile(`^TEXT[ \t]+` + name + `_trampoline<>\(SB\),NOSPLIT,\$0-0$`),
		regexp.MustCompile(`^JMP[ \t]+(` + name + `)\(SB\)$`),
		regexp.MustCompile(`^GLOBL[ \t]+·` + name + `\(SB\), RODATA, \$8$`),
		regexp.MustCompile(`^DATA[ \t]+·` + name + `\(SB\)/8, \$` + name + `_trampoline<>\(SB\)$`),
	}
}

// asmLines reads the assembly text by trampolineShapes: jumps is each symbol a JMP line reaches,
// sorted, each once, and odd is each line of no shape, trimmed, in the order of the text.
func asmLines(text string) (jumps, odd []string) {
	shapes := trampolineShapes()
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		i := slices.IndexFunc(shapes, func(re *regexp.Regexp) bool { return re.MatchString(line) })
		switch {
		case i < 0:
			odd = append(odd, line)
		case shapes[i].NumSubexp() == 1:
			jumps = append(jumps, shapes[i].FindStringSubmatch(line)[1])
		}
	}
	slices.Sort(jumps)
	return slices.Compact(jumps), odd
}

// trampolineMismatch is, for the trampoline file asm under top, what it jumps to that its Go file
// does not import, what its Go file imports that it has no trampoline for, and each line of it that
// is of no shape trampolineShapes gives.
func trampolineMismatch(top, asm string) (stray, missing, odd []string, err error) {
	b, err := os.ReadFile(filepath.Join(top, filepath.FromSlash(asm)))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("trampolines of %s: %w", asm, err)
	}
	imports, err := dynamicImports(filepath.Join(top, filepath.FromSlash(trampolineGo(asm))))
	if err != nil {
		return nil, nil, nil, err
	}
	jumps, odd := asmLines(string(b))
	for _, s := range jumps {
		if !slices.Contains(imports, s) {
			stray = append(stray, s)
		}
	}
	for _, s := range imports {
		if !slices.Contains(jumps, s) {
			missing = append(missing, s)
		}
	}
	return stray, missing, odd, nil
}

// TestEachTrampolineJumpsOnlyToItsOwnFilesImports: each file of trampolineAsm, sandbox's, proc's,
// memory's and screen's alike, is made only of the lines trampolineShapes gives, and its JMPs reach exactly the
// symbols its sibling Go file imports by //go:cgo_import_dynamic: no symbol another package imports,
// and no import without its trampoline. Copies of memory's arm64 file are red: one that jumps to
// libc_posix_spawn; one whose Go file imports a function no trampoline jumps to; and one each with a
// jump to libc_posix_spawn spelt with a blank before (SB), spelt ( SB ), or through a #define'd
// register, with an #include of another file, and with a raw SVC.
//
// What it costs when this fails: a cgo_import_dynamic symbol is the binary's, not the package's, so
// memory's trampoline jumps to proc's posix_spawn wherever proc is linked in, and syscall6 at that
// address is an exec no row lists, while heldDirectives still passes on the Go file. The assembler
// takes each spelling above as that same jump, and an SVC is a syscall no row of Go reads.
func TestEachTrampolineJumpsOnlyToItsOwnFilesImports(t *testing.T) {
	t.Parallel()
	for _, asm := range trampolineAsm() {
		stray, missing, odd, err := trampolineMismatch(root, asm)
		if err != nil {
			t.Fatal(err)
		}
		if len(stray) != 0 || len(missing) != 0 || len(odd) != 0 {
			t.Errorf("%s jumps to %q, which %s does not import, has no trampoline for %q, and has %q, lines of no trampoline's shape",
				asm, stray, trampolineGo(asm), missing, odd)
		}
	}
	const asm = "memory/libc_darwin_arm64.s"
	goFile := trampolineGo(asm)
	asmText, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(asm)))
	if err != nil {
		t.Fatal(err)
	}
	goText, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(goFile)))
	if err != nil {
		t.Fatal(err)
	}
	const spawn = "\nTEXT libc_posix_spawn_trampoline<>(SB),NOSPLIT,$0-0\n"
	for _, tc := range []struct {
		name, asm, goFile               string
		wantStray, wantMissing, wantOdd []string
	}{
		{
			name:      "a jump to proc's posix_spawn",
			asm:       string(asmText) + spawn + "\tJMP\tlibc_posix_spawn(SB)\n",
			goFile:    string(goText),
			wantStray: []string{"libc_posix_spawn"},
		},
		{
			name:        "an import with no trampoline",
			asm:         string(asmText),
			goFile:      string(goText) + "\n//go:cgo_import_dynamic libc_host_info host_info \"/usr/lib/libSystem.B.dylib\"\n",
			wantMissing: []string{"libc_host_info"},
		},
		{
			name:    "a jump with a blank before (SB)",
			asm:     string(asmText) + spawn + "\tJMP\tlibc_posix_spawn (SB)\n",
			goFile:  string(goText),
			wantOdd: []string{"JMP\tlibc_posix_spawn (SB)"},
		},
		{
			name:    "a jump spelt ( SB )",
			asm:     string(asmText) + spawn + "\tJMP\tlibc_posix_spawn( SB )\n",
			goFile:  string(goText),
			wantOdd: []string{"JMP\tlibc_posix_spawn( SB )"},
		},
		{
			name:    "a jump through a #define'd register",
			asm:     "#define BASE SB\n" + string(asmText) + spawn + "\tJMP\tlibc_posix_spawn(BASE)\n",
			goFile:  string(goText),
			wantOdd: []string{"#define BASE SB", "JMP\tlibc_posix_spawn(BASE)"},
		},
		{
			name:    "an include of another file",
			asm:     string(asmText) + "#include \"jump.inc\"\n",
			goFile:  string(goText),
			wantOdd: []string{`#include "jump.inc"`},
		},
		{
			name:    "a raw SVC",
			asm:     string(asmText) + spawn + "\tSVC\t$0x80\n",
			goFile:  string(goText),
			wantOdd: []string{"SVC\t$0x80"},
		},
	} {
		top := t.TempDir()
		plant(t, top, asm, tc.asm)
		plant(t, top, goFile, tc.goFile)
		stray, missing, odd, err := trampolineMismatch(top, asm)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(stray, tc.wantStray) || !slices.Equal(missing, tc.wantMissing) || !slices.Equal(odd, tc.wantOdd) {
			t.Errorf("%s: stray %q, missing %q, odd %q; want %q, %q and %q", tc.name, stray, missing, odd, tc.wantStray, tc.wantMissing, tc.wantOdd)
		}
	}
}

// builtFiles is each file of the module beneath top that the go command builds into a package but is
// not Go: C, C++, Objective-C, Fortran, assembly, a header, SWIG or a .syso object. Which ones is
// go/build's call, by its own list, through MatchFile, with every system's and tag's files taken.
// Each can make a syscall, or bring in cgo, with no Go line for the other rows to read. A file whose
// name begins with "_" or "." is none, as the go command builds neither.
func builtFiles(top string) ([]string, error) {
	ctxt := build.Default
	ctxt.UseAllFiles = true
	return moduleFiles(top, func(dir, name string) (bool, error) {
		if strings.HasSuffix(name, ".go") {
			return false, nil
		}
		return ctxt.MatchFile(dir, name)
	})
}

// TestTheModuleBuildsNoFileButGoAndTheTrampolines: the only files of the module the go command
// builds that are not Go are the assembly trampolines of the macOS block, of proc's libSystem calls,
// of memory's Mach call and of screen's two, two each. One missing is red, as the row then holds a file that is not there.
//
// What it costs when this fails: an assembly file makes a syscall, a .syso links in code nothing
// reads, or a .swig or a C file brings cgo in with no import "C", an exec no other row lists.
func TestTheModuleBuildsNoFileButGoAndTheTrampolines(t *testing.T) {
	t.Parallel()
	got, err := builtFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	more, missing := extra(got, trampolineAsm())
	for _, s := range more {
		t.Errorf("a file the go command builds that is not Go: %s; the module builds only Go and the trampolines, so take it out, or ask for a ruling that allows it", s)
	}
	for _, s := range missing {
		t.Errorf("a trampoline trampolineAsm names is not in the source: %s; take it out of trampolineAsm with the code", s)
	}
}

// TestAPlantedBuiltFileIsListedByItsPath: in a scratch tree that holds one of the trampolines, the
// others are missing, and an assembly file elsewhere, a .syso and a .swig are each listed, as are
// a C file and a header, a file built for another system and one whose build line excludes it. Not
// listed: a C file in testdata, a file in a dot folder or in a module of its own, a name beginning
// with "_", a Go file and a file the go command does not build.
//
// What it costs when this fails: the row over the real tree passes a file the go command builds,
// and code the other rows cannot read reaches the kernel or libc.
func TestAPlantedBuiltFileIsListedByItsPath(t *testing.T) {
	t.Parallel()
	top := t.TempDir()
	amd64 := trampolineAsm()[0]
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(amd64)))
	if err != nil {
		t.Fatal(err)
	}
	plant(t, top, amd64, string(b))
	asm := "#include \"textflag.h\"\n\nTEXT ·raw(SB),NOSPLIT,$0-0\n\tRET\n"
	plant(t, top, "proc/raw_linux_amd64.s", asm)
	plant(t, top, "proc/raw_windows_arm64.s", asm)
	plant(t, top, "proc/ignored.s", "//go:build ignore\n\n"+asm)
	plant(t, top, "sandbox/blob_darwin_arm64.syso", "\x7fELF")
	plant(t, top, "sandbox/wrap.swig", "%module wrap\n")
	plant(t, top, "service/exec.c", "#include <unistd.h>\n")
	plant(t, top, "service/exec.h", "int again(void);\n")
	plant(t, top, "proc/testdata/x.c", "#include <unistd.h>\n")
	plant(t, top, "proc/.hidden/x.s", asm)
	plant(t, top, "tools/gate/go.mod", "module gate\n")
	plant(t, top, "tools/gate/x.s", asm)
	plant(t, top, "proc/_skipped.s", asm)
	plant(t, top, "proc/notes.txt", "not built\n")
	plant(t, top, "proc/raw.go", "package proc\n")
	got, err := builtFiles(top)
	if err != nil {
		t.Fatal(err)
	}
	more, missing := extra(got, trampolineAsm())
	slices.Sort(more)
	planted := []string{
		"proc/ignored.s",
		"proc/raw_linux_amd64.s",
		"proc/raw_windows_arm64.s",
		"sandbox/blob_darwin_arm64.syso",
		"sandbox/wrap.swig",
		"service/exec.c",
		"service/exec.h",
	}
	if !slices.Equal(more, planted) || !slices.Equal(missing, trampolineAsm()[1:]) {
		t.Errorf("the built files listed past the trampolines: %q, and the trampolines missing: %q; want %q and %q", more, missing, planted, trampolineAsm()[1:])
	}
}

// cgoImports is each import of "C" in the module's Go files beneath top, test files included, as
// "<file>:<line> import \"C\"", in the order goFiles walks the files. Through cgo a file calls C
// code that no row of Go reads, libc's execve, posix_spawn and system among it, so the module has
// none: a later need is a ruling, not an entry here. A cgo fixture lives in testdata, which goFiles
// does not list.
func cgoImports(top string) ([]string, error) {
	files, err := goFiles(top, true)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rel := range files {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(top, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution|parser.ImportsOnly)
		if err != nil {
			return nil, err
		}
		for _, spec := range f.Imports {
			if imp, err := strconv.Unquote(spec.Path.Value); err == nil && imp == "C" {
				out = append(out, rel+":"+strconv.Itoa(fset.Position(spec.Path.Pos()).Line)+` import "C"`)
			}
		}
	}
	return out, nil
}

// TestNoFileOfTheModuleUsesCgo: no Go file of the module, test files included, imports "C". The
// sandbox's unsafe row refuses it in kernel_linux.go alone, and CI's go test builds with cgo
// wherever the runner has it.
//
// What it costs when this fails: a file calls libc's execve, posix_spawn or system through cgo, an
// exec the other rows do not list and lint does not ban, and only a reading of the source would
// find it.
func TestNoFileOfTheModuleUsesCgo(t *testing.T) {
	t.Parallel()
	got, err := cgoImports(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got {
		t.Errorf("a cgo file: %s; the module has no cgo, so take it out, or ask for a ruling that allows it", s)
	}
}

// TestAPlantedCgoImportIsListedByItsFileAndLine: in a scratch tree, an import of "C" is listed by
// its file and line, in a file of the library and in a test file, alone or in an import group, under
// a name or none. Not listed: one in testdata, in a dot folder or in a module of its own, the text
// "C" in a string or a comment, and a package whose path ends in C.
//
// What it costs when this fails: the row over the real tree passes a cgo file spelled another way,
// and the library calls libc's exec family where nothing holds what it is given.
func TestAPlantedCgoImportIsListedByItsFileAndLine(t *testing.T) {
	t.Parallel()
	top := t.TempDir()
	cgo := "package proc\n\n// #include <unistd.h>\nimport \"C\"\n\nfunc again() { C.execv(nil, nil) }\n"
	plant(t, top, "proc/again_cgo.go", cgo)
	plant(t, top, "sandbox/again_test.go", "package sandbox\n\nimport (\n\t\"testing\"\n\n\tc \"C\"\n)\n\nfunc TestAgain(t *testing.T) { c.system(nil) }\n")
	plant(t, top, "proc/testdata/x.go", cgo)
	plant(t, top, "proc/.hidden/x.go", cgo)
	plant(t, top, "tools/gate/go.mod", "module gate\n")
	plant(t, top, "tools/gate/x.go", cgo)
	plant(t, top, "proc/text.go", "package proc\n\nimport \"example.com/C\"\n\n// import \"C\"\nvar fixture = `import \"C\"`\n\nvar _ = C.X\n")
	got, err := cgoImports(top)
	if err != nil {
		t.Fatal(err)
	}
	planted := []string{`proc/again_cgo.go:4 import "C"`, `sandbox/again_test.go:6 import "C"`}
	if !slices.Equal(got, planted) {
		t.Errorf("the cgo imports listed: %q; want %q", got, planted)
	}
}

// plant writes text to the file rel beneath top, making its folders.
func plant(t *testing.T, top, rel, text string) {
	t.Helper()
	p := filepath.Join(top, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
