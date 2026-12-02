package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The budget step of each tier, which was gate/budget.sh. Taskfile.yml calls it with the tier and
// the step in literal words:
//
//	budget pre-commit start $$
//	budget pre-commit end $$
//
// pre-commit and release start and end with it. start reads the 1-minute load with hatch, then
// writes the tier's start in seconds and that load to .task/budget/<tier>.<run>. The run is go-task's
// own pid, $$ in its interpreter: every command of one run has it, no run beside it does, and no
// caller's environment sets it, so two runs of one tier in one tree each time themselves. end reads
// that file, removes it, and has `hatch budget` (tools/hatch.mod) hold the elapsed seconds to the
// tier's budget in budgets.yaml. hatch holds no policy, so this file holds go-proc's: which row
// applies on this kind of host, and that a pre-commit whose load at its start was above 15 passes
// past its budget, saying so. A release past its budget fails at any load.
//
// pre-push has no budget: it is hatch leak, which runs no test, and the CPU rows it was held to went
// with its tests, which CI runs on the pull request. No tier skips, and none is tried again.
//
// Nothing here is taken from a Task var or the caller's environment: a start or load kept in a var
// would be whatever the caller's environment said, as `LOAD=16 git push`. The tier, the step and the
// run are the Taskfile's words and go-task's pid. GITHUB_ACTIONS is read, as the one name from the
// environment that decides anything: it marks a hosted runner, whose job's timeout holds it, so no
// row applies there, for any tier, on any kind of host: not the named host's, though a hosted macOS
// runner is darwin-arm64 too, and not a release session's.

// budgetTiers are the tiers the step times.
func budgetTiers() []string { return []string{"pre-commit", "release"} }

// sessionHosts are the kinds of host a release session runs on, where a release off a hosted runner
// is held to release-budget-session.
func sessionHosts() []string { return []string{"linux-amd64", "windows-amd64"} }

// The row hatch reads in budgets.yaml: a key, a colon, a space and whole seconds, whose id is its key.
const (
	wallRow = `^(?P<id>[a-z-]+): (?P<limit>[0-9]+)$`
	advice  = "a tier over its budget is a speed bug to find; budgets.yaml has the budgets"
)

// budgeter is one budget step's world: where it reads and writes, and the kind of host it runs on.
// budgetStep fills it from the machine; a test, from its own.
type budgeter struct {
	top     string // the repository's top: hatch runs there
	budgets string // budgets.yaml, under top or absolute
	starts  string // the folder of the start files, under top or absolute
	host    string // the kind of host, <os>-<arch> as Go names them
	hosted  bool   // GITHUB_ACTIONS is set: a hosted runner
	now     func() time.Time
	stdout  io.Writer
	stderr  io.Writer
}

// budgetStep is the budget step: budget <tier> start|end <run>.
func budgetStep(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	b := &budgeter{
		top:     ".",
		budgets: "budgets.yaml",
		starts:  filepath.Join(".task", "budget"),
		host:    runtime.GOOS + "-" + runtime.GOARCH,
		hosted:  os.Getenv("GITHUB_ACTIONS") != "",
		now:     time.Now,
		stdout:  stdout,
		stderr:  stderr,
	}
	return b.run(ctx, args)
}

func (b *budgeter) run(ctx context.Context, args []string) error {
	// The start file's name is made of the step's own words, the tier as budgetTiers spells it and the
	// run as a number, never of an argument's text, so no argument names a path.
	tier := ""
	if len(args) >= 2 {
		for _, t := range budgetTiers() {
			if t == args[0] {
				tier = t
			}
		}
	}
	if tier == "" {
		fmt.Fprintf(b.stderr, "gate: budget takes a tier, pre-commit or release, then start or end with the run, and was given %q\n", args)
		return errUsage
	}
	which := args[1]
	switch which {
	case "start", "end":
		// The run is go-task's pid, one argument of whole digits that fits 64 bits. Joined, two
		// arguments hold a space, which wholeNumber refuses as it refuses a leading 0, so 0 is no run.
		var run uint64
		if rest := strings.Join(args[2:], " "); wholeNumber(rest) {
			if n, err := strconv.ParseUint(rest, 10, 64); err == nil {
				run = n
			}
		}
		if run == 0 {
			fmt.Fprintf(b.stderr, "gate: budget %s %s takes the run, go-task's pid ($$), and was given %q\n", tier, which, args[2:])
			return errUsage
		}
		f := filepath.Join(b.starts, tier+"."+strconv.FormatUint(run, 10))
		if which == "start" {
			return b.start(ctx, f)
		}
		return b.end(ctx, tier, f)
	}
	fmt.Fprintf(b.stderr, "gate: budget's step is %q, and wants start or end\n", which)
	return errUsage
}

// wholeNumber is whether s is whole digits with no leading 0, which a shell's $(( )) and hatch's
// --since would read as octal.
func wholeNumber(s string) bool {
	if s == "" || s[0] == '0' {
		return false
	}
	return strings.Trim(s, "0123456789") == ""
}

// loadShape is a load as hatch prints one, digits with one dot inside, or nothing, so no spelling a
// number parser reads (1e9, 0x20) passes for a load.
var loadShape = regexp.MustCompile(`^([0-9]+(\.[0-9]+)?)?$`)

// path is p under the top, or p when it is absolute, cleaned.
func (b *budgeter) path(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(b.top, p))
}

// hatch runs hatch budget with args at the top, its lines going to the step's.
func (b *budgeter) hatch(ctx context.Context, stdout io.Writer, args ...string) error {
	c := command(ctx, nil, "go", append([]string{"tool", "-modfile=tools/hatch.mod", "hatch", "budget"}, args...)...)
	c.Dir = b.top
	c.Stdout, c.Stderr = child(stdout), child(b.stderr)
	return exited(c.Run())
}

// exited is errRed for a child that ran and exited other than 0, whose lines have said why, and err
// itself for one that could not start, which the gate prints.
func exited(err error) error {
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return errRed
	}
	return err
}

// load is the 1-minute load as hatch reads it, or "" where there is none (Windows) or it fails. Its
// lines of failure are dropped, as the shell's were.
func (b *budgeter) load(ctx context.Context) string {
	var out bytes.Buffer
	c := command(ctx, nil, "go", "tool", "-modfile=tools/hatch.mod", "hatch", "budget", "--load", "--window", "1")
	c.Dir = b.top
	c.Stdout = &out
	if c.Run() != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}

// start writes the tier's start in seconds and the load at it to f. The load is read before the
// start, so hatch's first build is not timed.
func (b *budgeter) start(ctx context.Context, f string) error {
	load := b.load(ctx)
	if err := os.MkdirAll(b.path(filepath.Dir(f)), 0o750); err != nil {
		return err
	}
	return os.WriteFile(b.path(f), fmt.Appendf(nil, "%d %s\n", b.now().Unix(), load), 0o600)
}

// readStart reads a start file: the start in whole seconds, then the load or nothing, and nothing
// more. Each field is checked before it is used.
func readStart(f string, data []byte) (int64, string, error) {
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0, "", fmt.Errorf("%s gives no start, and wants whole seconds", f)
	}
	if !wholeNumber(fields[0]) {
		return 0, "", fmt.Errorf("%s gives the start as '%s', and wants whole seconds", f, fields[0])
	}
	start, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, "", fmt.Errorf("%s gives the start as '%s', and wants whole seconds", f, fields[0])
	}
	load := ""
	if len(fields) > 1 {
		load = fields[1]
	}
	if !loadShape.MatchString(load) {
		return 0, "", fmt.Errorf("%s gives the load as '%s', and wants a load such as 3.21, or none", f, load)
	}
	if len(fields) > 2 {
		return 0, "", fmt.Errorf("%s has '%s' after the start and the load, and wants nothing more", f, strings.Join(fields[2:], " "))
	}
	return start, load, nil
}

// fileHost is the kind of host budgets.yaml names on its one host line.
func fileHost(budgets string, data []byte) (string, error) {
	var hosts []string
	for line := range strings.Lines(strings.ReplaceAll(string(data), "\r\n", "\n")) {
		if k, v, ok := strings.Cut(strings.TrimSuffix(line, "\n"), ":"); ok && k == "host" {
			hosts = append(hosts, strings.TrimSpace(v))
		}
	}
	if len(hosts) != 1 || hosts[0] == "" {
		return "", fmt.Errorf("%s names the kind of host on %d lines, and wants one host line", budgets, len(hosts))
	}
	return hosts[0], nil
}

// endRow is the row a tier's end is held to: none on a hosted runner, ""; the tier's own on the kind
// of host budgets.yaml names; a release session's on Linux or Windows amd64; and none elsewhere, "".
func endRow(tier, host, named string, hosted bool) string {
	switch {
	case hosted:
		return ""
	case host == named:
		return tier + "-budget"
	case tier == "release" && slices.Contains(sessionHosts(), host):
		return "release-budget-session"
	}
	return ""
}

// endArgs are hatch budget's arguments for a tier's end held to row.
func endArgs(budgets, tier, row string, start int64, load string) []string {
	args := []string{"--budgets", budgets, "--row", wallRow, "--tier", row, "--since", strconv.FormatInt(start, 10), "--window", "1", "--noun", tier}
	if load != "" {
		args = append(args, "--load-before", load)
	}
	if tier == "pre-commit" {
		args = append(args, "--limit", "15", "--loaded-when", "before", "--excused", "passed at the load it started at")
	}
	return append(args, "--advice", advice)
}

// end reads the start file f, removes it, and holds the tier's elapsed seconds to its row.
func (b *budgeter) end(ctx context.Context, tier, f string) error {
	data, err := os.ReadFile(b.path(f))
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(b.stderr, "budget: %s is missing, so %s has no start to time from\n", f, tier)
		return errRed
	}
	if err != nil {
		return err
	}
	if err := os.Remove(b.path(f)); err != nil {
		return err
	}
	start, load, err := readStart(f, data)
	if err != nil {
		fmt.Fprintf(b.stderr, "budget: %v\n", err)
		return errRed
	}
	elapsed := b.now().Unix() - start
	if elapsed < 0 {
		fmt.Fprintf(b.stderr, "budget: %s started at %d, after now, so its time would be %ds\n", tier, start, elapsed)
		return errRed
	}
	named, err := b.named()
	if err != nil {
		return err
	}
	row := endRow(tier, b.host, named, b.hosted)
	if row == "" {
		at := ""
		if load != "" {
			at = " at load " + load
		}
		fmt.Fprintf(b.stdout, "%s took %ds%s; %s, so none applies\n", tier, elapsed, at, b.noBudget())
		return nil
	}
	return b.hatch(ctx, b.stdout, endArgs(b.budgets, tier, row, start, load)...)
}

// noBudget is why a tier's members ran with no row: a hosted runner, or a kind of host with none.
func (b *budgeter) noBudget() string {
	if b.hosted {
		return "no budget on a hosted runner (GITHUB_ACTIONS is set), whose job's timeout holds it"
	}
	return "no budget for this kind of host (" + b.host + ")"
}

// named is the kind of host budgets.yaml names.
func (b *budgeter) named() (string, error) {
	data, err := os.ReadFile(b.path(b.budgets))
	if err != nil {
		return "", err
	}
	return fileHost(b.budgets, data)
}
