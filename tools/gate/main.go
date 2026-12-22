// Command gate is the Go that Taskfile.yml calls in place of shell: the
// members whose commands had pipes, awk, grep, shell loops or a temporary file joined in shell. It
// runs from the repository's top, as
//
//	go -C tools/gate run . -top <the repository's top> <step> [arguments]
//
// and its steps are lint, namespace, licenses, notice-check and no-c, each the member of that
// name, licenses for linux, darwin and windows by GOOS; lint-gate and build, the gate-lint member and
// the build member's build of the gate itself; and budget, each tier's budget step (budget.go says
// how). A step's exit is 0 when it holds, 1 when it does not or could not finish, or when a line it
// wrote was not written, and 2 for arguments it does not take. It is a module of its own, as the
// tools are, so that go-proc's go.mod, its layer rows and task size leave it out; task ci's
// gate-vet, build and gate-lint members read it for each system as vet, build and lint read the
// module, by the top's .golangci.yml. Its own test is task taskfile's: Taskfile.yml calls Go, by
// go-testkit's taskfile check.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// step is one member: its arguments, and where its lines go.
type step func(ctx context.Context, args []string, stdout, stderr io.Writer) error

// steps are the steps by name.
func steps() map[string]step {
	return map[string]step{
		"lint":         lintStep,
		"lint-gate":    lintGateStep,
		"namespace":    namespaceStep,
		"licenses":     licensesStep,
		"notice-check": noticeStep,
		"no-c":         noCStep,
		"build":        buildStep,
		"budget":       budgetStep,
	}
}

// errRed is a step that did not hold, whose reason it has already said.
var errRed = errors.New("gate: red")

// errUsage is a step given arguments it does not take, which it has already said.
var errUsage = errors.New("gate: usage")

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runSteps(ctx, steps(), args, stdout, stderr)
}

// runSteps is run, with the steps it takes by name. Every line the gate writes goes through a kept
// writer, and a step that held but whose lines were not all written exits 1, as a red: a line the
// gate could not write is never let pass as written. So the gate checks no single write of its own.
func runSteps(ctx context.Context, all map[string]step, args []string, stdout, stderr io.Writer) int {
	out, errs := &kept{w: stdout}, &kept{w: stderr}
	code := runStep(ctx, all, args, out, errs)
	if code != 0 {
		return code
	}
	if err := out.failed(); err != nil {
		fmt.Fprintf(errs, "gate: a line to stdout was not written, so the step is red: %v\n", err)
		return 1
	}
	if errs.failed() != nil {
		return 1
	}
	return 0
}

// kept is one of the gate's streams. It keeps the first write that failed, for runSteps to read.
type kept struct {
	w   io.Writer
	mu  sync.Mutex
	err error
}

func (k *kept) Write(p []byte) (int, error) {
	n, err := k.w.Write(p)
	if err != nil {
		k.mu.Lock()
		if k.err == nil {
			k.err = err
		}
		k.mu.Unlock()
	}
	return n, err
}

// failed is the first write that failed, or nil.
func (k *kept) failed() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.err
}

// child is w as a child's stdout or stderr: the file itself where w is a kept file, so the child
// writes it with no pipe of the gate's between, as with no gate at all, and a write of its own that
// fails is the child's to say and exit on; w where not.
func child(w io.Writer) io.Writer {
	if k, ok := w.(*kept); ok {
		if f, ok := k.w.(*os.File); ok {
			return f
		}
	}
	return w
}

func runStep(ctx context.Context, all map[string]step, args []string, stdout, stderr io.Writer) int {
	if len(args) >= 2 && args[0] == "-top" {
		if err := os.Chdir(args[1]); err != nil {
			fmt.Fprintf(stderr, "gate: %v\n", err)
			return 1
		}
		args = args[2:]
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "gate: a step is the first argument: lint, namespace, licenses, notice-check, no-c, lint-gate, build or budget")
		return 2
	}
	s, ok := all[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "gate: no step %q\n", args[0])
		return 2
	}
	switch err := s(ctx, args[1:], stdout, stderr); {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 2
	case errors.Is(err, errRed):
		return 1
	default:
		fmt.Fprintf(stderr, "gate: %s: %v\n", args[0], err)
		return 1
	}
}

// command is name with args, run at the top with env set over the task's own environment. A child
// still running when the gate is told to stop is killed, and its pipes are let go a second after.
func command(ctx context.Context, env []string, name string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, name, args...)
	c.Env = append(os.Environ(), env...)
	c.WaitDelay = time.Second
	return c
}

// tool is the path of a pinned tool, built from tools/<name>.mod by go tool, by its own name.
func tool(ctx context.Context, name string) (string, error) {
	out, err := command(ctx, []string{"CGO_ENABLED=0"}, "go", "tool", "-modfile=tools/"+name+".mod", "-n", name).Output()
	if err != nil {
		return "", fmt.Errorf("go tool -n %s: %w", name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// noArgs refuses any argument, for a step that takes none.
func noArgs(name string, args []string, stderr io.Writer) error {
	if len(args) != 0 {
		fmt.Fprintf(stderr, "gate: %s takes no arguments, and was given %q\n", name, args)
		return errUsage
	}
	return nil
}

// result is one child's end: what it printed and whether it failed.
type result struct {
	out []byte
	err error
}

// together runs one golangci-lint per system at once in dir, the top when "", each with its own args
// and GOOS, and gives each its output and its error, in the order of systems.
func together(ctx context.Context, bin, dir string, systems []string, args ...string) []result {
	res := make([]result, len(systems))
	var wg sync.WaitGroup
	for i, goos := range systems {
		wg.Go(func() {
			c := command(ctx, []string{"CGO_ENABLED=0", "GOOS=" + goos}, bin, args...)
			c.Dir = dir
			out, err := c.CombinedOutput()
			res[i] = result{out, err}
		})
	}
	wg.Wait()
	return res
}

// report prints each system's output, led by its name, and is errRed if any of them failed.
func report(stdout io.Writer, name string, systems []string, res []result) error {
	red := false
	for i, r := range res {
		if len(r.out) != 0 || r.err != nil {
			fmt.Fprintf(stdout, "%s: %s\n%s", name, systems[i], r.out)
		}
		if r.err != nil {
			fmt.Fprintf(stdout, "%s: %s: %v\n", name, systems[i], r.err)
			red = true
		}
	}
	if red {
		return errRed
	}
	return nil
}

// gateDir is tools/gate, this module's own folder from the top: a module of its own, which no run of
// go over the module's ./... reads.
const gateDir = "tools/gate"

// lintFrom is the commit whose findings lint and lint-gate leave unreported: main's when go-proc took
// gragas's golangci-lint preset, whose first run counted them. Code changed since
// is held to every rule. It is main's commit, as a squash merge keeps no commit of the branch. It is
// named on the command line, not in .golangci.yml, as layers lints its planted packages by that file,
// and a plant unchanged since this commit must still give its finding.
const lintFrom = "965ff36b5a5e4d88508b2211d3e67c72a6fd65b7"

// lintStep is golangci-lint for each of the three systems, run together, as the lint member was. Its
// lint's timeout is the member's.
func lintStep(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if err := noArgs("lint", args, stderr); err != nil {
		return err
	}
	bin, err := tool(ctx, "golangci-lint")
	if err != nil {
		return err
	}
	systems := []string{"linux", "darwin", "windows"}
	return report(stdout, "lint", systems, together(ctx, bin, "", systems, "run", "--allow-parallel-runners", "--new-from-rev", lintFrom, "./..."))
}

// lintGateStep is golangci-lint of tools/gate for each of the three systems, run together, by the
// top's .golangci.yml, named, so no config of its own could take that one's place. It is the push
// tier's, not the commit tier's, as lint of the module is both.
func lintGateStep(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if err := noArgs("lint-gate", args, stderr); err != nil {
		return err
	}
	bin, err := tool(ctx, "golangci-lint")
	if err != nil {
		return err
	}
	cfg, err := filepath.Abs(".golangci.yml")
	if err != nil {
		return err
	}
	systems := []string{"linux", "darwin", "windows"}
	return report(stdout, "lint "+gateDir, systems,
		together(ctx, bin, filepath.FromSlash(gateDir), systems, "run", "--allow-parallel-runners", "--config", cfg, "--new-from-rev", lintFrom, "./..."))
}

// buildStep is go build of tools/gate for each system and architecture the build member builds the
// module for. go build of a lone main package writes its binary, so each goes into a folder of the
// system's temporary folder, removed with it, never into the tree.
func buildStep(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if err := noArgs("build", args, stderr); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "go-proc-gate-build-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(stderr, "gate: the build's folder is left behind: %v\n", err)
		}
	}()
	var targets []string
	var res []result
	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			c := command(ctx, []string{"CGO_ENABLED=0", "GOOS=" + goos, "GOARCH=" + goarch},
				"go", "-C", filepath.FromSlash(gateDir), "build", "-o", filepath.Join(dir, goos+"-"+goarch), ".")
			out, err := c.CombinedOutput()
			targets = append(targets, goos+"/"+goarch)
			res = append(res, result{out, err})
		}
	}
	if err := report(stdout, "build "+gateDir, targets, res); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "build %s: built for %s\n", gateDir, strings.Join(targets, ", "))
	return nil
}

// goraceTests is GORACE for the tests: atexit_sleep_ms=0 after whatever the caller's GORACE holds,
// since the tests start their race-built binary as their helpers, and each helper's exit would
// otherwise be held a second.
func goraceTests() string {
	if g := os.Getenv("GORACE"); g != "" {
		return g + " atexit_sleep_ms=0"
	}
	return "atexit_sleep_ms=0"
}

// event is the part of one line of go test's JSON a step reads.
type event struct {
	Action  string
	Package string
	Test    string
	Output  string
}

// key is a test by package and name.
type key struct{ pkg, test string }

func (k key) String() string { return k.pkg + " " + k.test }

// events reads go test's JSON, one event a line. A line that is not an event stops it: gotestsum
// wrote the file, so a line it could not have written means the file is not what the step reads.
func events(r io.Reader) ([]event, error) {
	var evs []event
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e event
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("line %d of go test's JSON: %w", n, err)
		}
		evs = append(evs, e)
	}
	return evs, sc.Err()
}

// skipped is each test that skipped, by package and name, sorted.
func skipped(evs []event) []key {
	var out []key
	for _, e := range evs {
		if e.Test != "" && e.Action == "skip" {
			out = append(out, key{e.Package, e.Test})
		}
	}
	slices.SortFunc(out, func(a, b key) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// gotestsum runs gotestsum, pinned in tools/gotestsum.mod, with its JSON in a folder of the system's
// temporary folder, never the module, as a file the run writes in the module's tree changes what the
// tests read and go test then runs their packages again. prefix comes before go tool, and args are
// go test's. It gives the JSON's events once the run has passed.
func gotestsum(ctx context.Context, stdout, stderr io.Writer, prefix []string, args ...string) ([]event, error) {
	dir, err := os.MkdirTemp("", "go-proc-gate-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(stderr, "gate: the tests' folder is left behind: %v\n", err)
		}
	}()
	f := filepath.Join(dir, "tests.json")
	argv := append(slices.Clone(prefix), "go", "tool", "-modfile=tools/gotestsum.mod", "gotestsum", "--format", "testname", "--jsonfile", f, "--")
	argv = append(argv, args...)
	c := command(ctx, []string{"CGO_ENABLED=1", "GORACE=" + goraceTests()}, argv[0], argv[1:]...)
	c.Stdout, c.Stderr = child(stdout), child(stderr)
	if err := c.Run(); err != nil {
		return nil, errRed
	}
	j, err := os.ReadFile(filepath.Clean(f))
	if err != nil {
		return nil, err
	}
	return events(bytes.NewReader(j))
}

// namespaceStep runs packages' tests in a user and pid namespace of their own, under tini, an init
// that reaps, with -count=1 and -shuffle=on, never from the test cache. On any system but Linux it
// says it has nothing to run and holds. Any skip fails.
func namespaceStep(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	set := flag.NewFlagSet("namespace", flag.ContinueOnError)
	set.SetOutput(stderr)
	if err := set.Parse(args); err != nil {
		return errUsage
	}
	pkgs := set.Args()
	if len(pkgs) == 0 {
		fmt.Fprintln(stderr, "gate: namespace takes the packages to run, and was given none")
		return errUsage
	}
	if runtime.GOOS != "linux" {
		fmt.Fprintf(stdout, "namespace: nothing to run on %s, which has no pid namespace\n", runtime.GOOS)
		return nil
	}
	var prefix []string
	for _, t := range []struct{ name, pkg string }{{"unshare", "util-linux"}, {"tini", "tini"}} {
		p, err := exec.LookPath(t.name)
		if err != nil {
			fmt.Fprintf(stderr, "namespace: %s is not installed: install the package named %s\n", t.name, t.pkg)
			return errRed
		}
		if t.name == "unshare" {
			prefix = append(prefix, p, "--user", "--map-current-user", "--pid", "--fork", "--mount-proc", "--kill-child")
		} else {
			prefix = append(prefix, p, "-s", "--")
		}
	}
	test := append([]string{"-count=1", "-shuffle=on", "-race"}, pkgs...)
	evs, err := gotestsum(ctx, stdout, stderr, prefix, test...)
	if err != nil {
		return err
	}
	if bad := skipped(evs); len(bad) != 0 {
		fmt.Fprintln(stdout, "a test skipped; a skip is a failure here:")
		for _, k := range bad {
			fmt.Fprintln(stdout, k)
		}
		return errRed
	}
	return nil
}

// allowedLicenses are the licences a dependency of the build may carry.
const allowedLicenses = "BSD-2-Clause,BSD-3-Clause,MIT,Apache-2.0,ISC"

// licenseSystems are the systems licenses reads, each by its own GOOS.
func licenseSystems() []string { return []string{"linux", "darwin", "windows"} }

// licensesStep is the licenses member, for linux, darwin and windows, each by its GOOS:
// go-licenses, pinned in tools/go-licenses.mod, fails on a licence outside allowedLicenses. It reads
// the packages of the build for the GOOS of its environment, so one run reads one system's, and the host decides nothing. go tool -n builds
// go-licenses once for the machine it runs on; GOOS goes to go-licenses alone, as go tool with GOOS
// set would build it for that system and could not start it here.
func licensesStep(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if err := noArgs("licenses", args, stderr); err != nil {
		return err
	}
	systems := licenseSystems()
	bin, err := tool(ctx, "go-licenses")
	if err != nil {
		return err
	}
	var res []result
	for _, goos := range systems {
		c := command(ctx, []string{"CGO_ENABLED=0", "GOOS=" + goos}, bin,
			"check", "./...", "--allowed_licenses="+allowedLicenses)
		out, err := c.CombinedOutput()
		res = append(res, result{out, err})
	}
	if err := report(stdout, "licenses", systems, res); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "licenses: held for %s\n", strings.Join(systems, ", "))
	return nil
}

// noCArches are the architectures noCStep reads the Linux build for.
func noCArches() []string { return []string{"amd64", "arm64"} }

// linuxCalls is the package sandbox makes its Linux calls by: a list without it is not the Linux
// build's, and proves nothing.
const linuxCalls = "golang.org/x/sys/unix"

// noCStep is the no-c member: with cgo on, no package that sandbox or netblock is built from on Linux,
// the standard library's among them, has a cgo file, so a program that imports sandbox needs no C
// compiler for it. It reads the imports of those two alone: a program that imports net besides has
// the standard library's C with cgo on.
func noCStep(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if err := noArgs("no-c", args, stderr); err != nil {
		return err
	}
	for _, arch := range noCArches() {
		c := command(ctx, []string{"GOOS=linux", "GOARCH=" + arch, "CGO_ENABLED=1"}, "go", "list", "-deps",
			"-f", "{{.ImportPath}}{{range .CgoFiles}} {{.}}{{end}}", "./sandbox", "./sandbox/cmd/netblock")
		c.Stderr = child(stderr)
		list, err := c.Output()
		if err != nil {
			return fmt.Errorf("go list for linux/%s: %w", arch, err)
		}
		if bad := withC(string(list)); len(bad) != 0 {
			fmt.Fprintf(stderr, "no-c: linux/%s: with cgo on, sandbox is built from:\n%s\n", arch, strings.Join(bad, "\n"))
			return errRed
		}
	}
	fmt.Fprintf(stdout, "no-c: held for linux on %s\n", strings.Join(noCArches(), ", "))
	return nil
}

// withC is what is wrong with list, a line "<import path> [cgo file]..." for each package: each line
// that names a cgo file, and a list without linuxCalls.
func withC(list string) []string {
	var bad []string
	linux := false
	for line := range strings.Lines(list) {
		f := strings.Fields(line)
		if len(f) > 1 {
			bad = append(bad, strings.TrimSpace(line))
		}
		linux = linux || len(f) > 0 && f[0] == linuxCalls
	}
	if !linux {
		bad = append(bad, "no "+linuxCalls+", so the list is not the Linux build's")
	}
	return bad
}

// noticeStep hands measure notice-check the modules of the non-test build on linux, darwin and
// windows, as go list prints them, on its standard input. A go list that fails fails the step, and
// one that prints nothing makes measure refuse.
func noticeStep(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if err := noArgs("notice-check", args, stderr); err != nil {
		return err
	}
	var mods bytes.Buffer
	for _, goos := range []string{"linux", "darwin", "windows"} {
		c := command(ctx, []string{"GOOS=" + goos}, "go", "list", "-deps", "-f", "{{with .Module}}{{.Path}} {{.Version}}{{end}}", "./...")
		c.Stderr = child(stderr)
		out, err := c.Output()
		if err != nil {
			return fmt.Errorf("go list for %s: %w", goos, err)
		}
		mods.Write(bytes.TrimRight(out, "\n"))
		mods.WriteByte('\n')
	}
	c := command(ctx, []string{"CGO_ENABLED=0"}, "go", "run", "./internal/cmd/measure", "notice-check")
	c.Stdin, c.Stdout, c.Stderr = &mods, child(stdout), child(stderr)
	if err := c.Run(); err != nil {
		return errRed
	}
	return nil
}
