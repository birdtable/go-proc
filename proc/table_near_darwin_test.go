package proc

import (
	"errors"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSelfAndChildrenHoldsAChildThatRunsAsAnotherUser: a child that runs /usr/bin/top, which is
// set-user-id root, is in SelfAndChildren with the pid, parent, group, start and name Table gives it.
// To a caller not root, whom macOS refuses launchd's struct too, its figures are not read: each 0, its
// Read false.
//
// What it costs when this fails: a caller that started a program such as top or sudo does not find it
// among its children, and takes it for one that ended.
func TestSelfAndChildrenHoldsAChildThatRunsAsAnotherUser(t *testing.T) {
	t.Parallel()
	child := &process{Path: "/usr/bin/top", Args: []string{"/usr/bin/top", "-l", "0", "-s", "100"}}
	if err := startTestProcess(child); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(child) })
	pid := child.Process.Pid
	_, state := bsdInfoOf(pid)
	if _, launchd := bsdInfoOf(1); state != launchd || state == figureGone {
		t.Fatalf("the struct of top, %d: state %d, and launchd's: %d; want both refused, or both read as to root, or this row shows nothing", pid, state, launchd)
	}
	all, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	near, err := SelfAndChildren()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := near[pid]
	if want := all[pid]; !ok || !sameProcess(p, want) || p.PPID != os.Getpid() || p.Name != "top" {
		t.Errorf("top, %d, in SelfAndChildren: %+v, %v; want it as Table gives it, %+v, with this process its parent", pid, p, ok, want)
	}
	if state == figureUnread && (p.ResidentRead || p.Resident != 0 || p.CPURead || p.CPU != 0) {
		t.Errorf("top, %d, in SelfAndChildren, to a caller not root: %+v; want Resident and CPU 0, neither read", pid, p)
	}
}

// TestSelfAndChildrenIsAnErrorWhereASandboxDeniesTheListOfPids: a helper run by sandbox-exec under a
// profile that denies process-info-listpids gets an error that wraps os.ErrPermission from
// SelfAndChildren, and no map; under a profile that denies nothing it gets itself alone, and no error.
//
// What it costs when this fails: macOS gives 0 both for no child and for a list it refuses, so a caller
// in a sandbox reads that it has no children while they run.
func TestSelfAndChildrenIsAnErrorWhereASandboxDeniesTheListOfPids(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ profile, want string }{
		"denied":  {"(version 1)(allow default)(deny process-info-listpids)", "held 0 denied true\n"},
		"allowed": {"(version 1)(allow default)", "held 1 denied false\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := helperCmd(t, "near-children")
			cmd.Args = slices.Concat([]string{"-p", c.profile, cmd.Path}, cmd.Args)
			cmd.Path = "/usr/bin/sandbox-exec"
			res, err := Run(t.Context(), cmd)
			if err != nil || res.Code != 0 || string(res.Stdout) != c.want {
				t.Errorf("SelfAndChildren under %s: %q, Code %d, %v, stderr %q; want %q", c.profile, res.Stdout, res.Code, err, res.Stderr, c.want)
			}
		})
	}
}

// TestOnlyARefusedChildIsReadBySysctl: nearOf asks the sysctl's read for a child whose struct macOS
// refused, and for no other: not for this process, refused or read, nor for a child read or gone. A
// refused child gone by then is left out, as one gone is, and any other failure of that read fails the
// whole. A struct's Proc has its parent, group and start, and the first 16 bytes of its name.
//
// What it costs when this fails: a child in a slow exec holds the call, which is what SelfAndChildren
// is for; or a child is lost, or the call fails, because another child ended as it was read.
func TestOnlyARefusedChildIsReadBySysctl(t *testing.T) {
	t.Parallel()
	// Pids above macOS's highest, 99998, which no process has.
	const gone, refusedThenGone = 100_001, 100_002
	self, parent := os.Getpid(), os.Getppid()
	states := map[int]figureState{self: figureRead, parent: figureRead, 1: figureUnread, gone: figureGone, refusedThenGone: figureUnread}
	info := func(pid int) (bsdInfo, figureState) {
		return bsdInfo{ppid: 7, pgid: 8, startSec: 2, startUsec: 3}, states[pid]
	}
	var asked []int
	refused := func(pid int) (Proc, error) {
		asked = append(asked, pid)
		if pid == refusedThenGone {
			return Proc{}, errNoProcess
		}
		return Proc{PID: pid, PPID: self}, nil
	}
	kids := []int{parent, 1, gone, refusedThenGone}
	got, err := nearOf(self, kids, info, refused)
	if pids := slices.Sorted(maps.Keys(got)); err != nil || !slices.Equal(pids, slices.Sorted(slices.Values([]int{1, parent, self}))) {
		t.Errorf("nearOf %d and %v = %v, %v; want 1, %d and %d", self, kids, pids, err, parent, self)
	}
	if !slices.Equal(asked, []int{1, refusedThenGone}) {
		t.Errorf("the sysctl's read was asked for %v; want the refused children alone, 1 and %d", asked, refusedThenGone)
	}
	asked, states[self] = nil, figureUnread
	if got, err := nearOf(self, nil, info, refused); err != nil || len(got) != 0 || len(asked) != 0 {
		t.Errorf("nearOf a self refused = %v, %v, the sysctl's read asked for %v; want neither", got, err, asked)
	}
	odd := errors.New("an odd failure")
	if got, err := nearOf(self, []int{1}, info, func(int) (Proc, error) { return Proc{}, odd }); !errors.Is(err, odd) || got != nil {
		t.Errorf("nearOf with the refused child's read failing = %v, %v; want that failure and no map", got, err)
	}
	b := bsdInfo{ppid: 7, pgid: 8, startSec: 2, startUsec: 3}
	copy(b.name[:], "a_name_of_twenty_six_bytes")
	want := Proc{PID: 9, PPID: 7, Group: 8, Born: Born{count: 2_000_003, unit: time.Microsecond}, Name: "a_name_of_twenty"}
	if p := b.proc(9); p != want {
		t.Errorf("the struct's Proc = %+v, want %+v", p, want)
	}
}

// TestSelfAndChildrenReachesNoListOfTheWholeSystem: of the package's files that build on macOS, no
// function tableNear reaches, by the names each one's body uses, holds the text kern.proc.all or calls
// sysctlInto, which takes a sysctl by number, and refusedChild alone holds kern.proc's text at all. The
// same walk from table does find kern.proc.all.
//
// It reads names, not types. A function of another package is not walked into. x.name is read as every
// method of that name, but where x is a package the file imports. A name alone is read as the package's
// function, variable or constant of that name, but where the function declares that name itself.
//
// What it costs when this fails: a caller that asks for its own children waits, over a second on a
// loaded Mac, for whichever process of the system is in an exec.
func TestSelfAndChildrenReachesNoListOfTheWholeSystem(t *testing.T) {
	t.Parallel()
	decls := darwinDecls(t)
	near := reachedFrom(decls, "tableNear")
	for _, must := range []string{"childPids", "nearOf", "bsdInfoOf", "refusedChild", "figured"} {
		if _, ok := near[must]; !ok {
			t.Errorf("the walk from tableNear does not reach %s, so it shows nothing of it", must)
		}
	}
	if _, ok := near["sysctlInto"]; ok {
		t.Error("tableNear reaches sysctlInto, a sysctl by number, which this row cannot read the name of")
	}
	for _, name := range slices.Sorted(maps.Keys(near)) {
		for _, text := range near[name] {
			if strings.Contains(text, "kern.proc") && (name != "refusedChild" || text != "kern.proc.pid") {
				t.Errorf("tableNear reaches %s, which holds %q; want refusedChild's kern.proc.pid alone", name, text)
			}
		}
	}
	if !slices.Contains(near["refusedChild"], "kern.proc.pid") {
		t.Errorf("refusedChild holds the texts %q; want kern.proc.pid among them", near["refusedChild"])
	}
	if whole := reachedFrom(decls, "table"); !slices.Contains(whole["table"], "kern.proc.all") {
		t.Errorf("the walk from table finds the texts %q in it; want kern.proc.all, or the walk finds none", whole["table"])
	}
}

// code is a part of a declaration that reachedFrom reads: its nodes, the names its file imports packages
// by, and the names it declares itself.
type code struct {
	nodes    []ast.Node
	imported map[string]bool
	local    map[string]bool
}

// darwinDecls is each function, package variable and constant of the package's files that build on
// macOS, its tests aside, by its name, and each method by its name after a dot.
func darwinDecls(t *testing.T) map[string][]code {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("the package's files: %v, %v", files, err)
	}
	decls := map[string][]code{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		if builds, err := build.Default.MatchFile(".", name); err != nil {
			t.Fatal(err)
		} else if !builds {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		imported := importedBy(f)
		for _, decl := range f.Decls {
			for key, nodes := range partsOf(decl) {
				decls[key] = append(decls[key], code{nodes: nodes, imported: imported, local: localTo(nodes)})
			}
		}
	}
	return decls
}

// importedBy is the names f uses its imports by: the one it gives, or the last element of the path.
func importedBy(f *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, spec := range f.Imports {
		if spec.Name != nil {
			names[spec.Name.Name] = true
		} else if path, err := strconv.Unquote(spec.Path.Value); err == nil {
			names[path[strings.LastIndex(path, "/")+1:]] = true
		}
	}
	return names
}

// partsOf is the nodes of each name decl declares, a method's name after a dot: a function's signature
// and body, and a variable's or constant's type and values.
func partsOf(decl ast.Decl) map[string][]ast.Node {
	parts := map[string][]ast.Node{}
	switch d := decl.(type) {
	case *ast.FuncDecl:
		key, nodes := d.Name.Name, []ast.Node{d.Type}
		if d.Recv != nil {
			key, nodes = "."+key, append(nodes, d.Recv)
		}
		if d.Body != nil {
			nodes = append(nodes, d.Body)
		}
		parts[key] = nodes
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			v, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			var nodes []ast.Node
			if v.Type != nil {
				nodes = append(nodes, v.Type)
			}
			for _, value := range v.Values {
				nodes = append(nodes, value)
			}
			for _, name := range v.Names {
				parts[name.Name] = append(parts[name.Name], nodes...)
			}
		}
	}
	return parts
}

// localTo is the names nodes declare: parameters, results and receivers, and the variables and constants
// of a body.
func localTo(nodes []ast.Node) map[string]bool {
	local := map[string]bool{}
	add := func(exprs ...ast.Expr) {
		for _, e := range exprs {
			if id, ok := e.(*ast.Ident); ok {
				local[id.Name] = true
			}
		}
	}
	for _, node := range nodes {
		ast.Inspect(node, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Field:
				for _, name := range n.Names {
					add(name)
				}
			case *ast.ValueSpec:
				for _, name := range n.Names {
					add(name)
				}
			case *ast.AssignStmt:
				if n.Tok == token.DEFINE {
					add(n.Lhs...)
				}
			case *ast.RangeStmt:
				if n.Tok == token.DEFINE {
					add(n.Key, n.Value)
				}
			}
			return true
		})
	}
	return local
}

// reachedFrom is each of decls that from reaches by the names in it, itself among them, and the texts
// of the string literals each holds.
func reachedFrom(decls map[string][]code, from string) map[string][]string {
	texts := map[string][]string{}
	next := []string{from}
	for len(next) > 0 {
		name := next[0]
		next = next[1:]
		if _, seen := texts[name]; seen || len(decls[name]) == 0 {
			continue
		}
		texts[name] = []string{}
		for _, c := range decls[name] {
			used, held := c.read()
			next = append(next, used...)
			texts[name] = append(texts[name], held...)
		}
	}
	return texts
}

// read is the names c uses that may be the package's, as darwinDecls has them, and the texts of its
// string literals.
func (c code) read() (used, texts []string) {
	selected := map[*ast.Ident]bool{}
	for _, node := range c.nodes {
		ast.Inspect(node, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				selected[n.Sel] = true
				if x, ok := n.X.(*ast.Ident); !ok || !c.imported[x.Name] || c.local[x.Name] {
					used = append(used, "."+n.Sel.Name)
				}
			case *ast.Ident:
				if !selected[n] && !c.local[n.Name] {
					used = append(used, n.Name)
				}
			case *ast.BasicLit:
				if text, err := strconv.Unquote(n.Value); err == nil && n.Kind == token.STRING {
					texts = append(texts, text)
				}
			}
			return true
		})
	}
	return used, texts
}
