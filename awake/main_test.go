package awake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-testkit"

	"github.com/birdtable/go-proc/proc"
)

// The arguments that make the test binary a helper in place of the tests. helperHold, with an
// address after it, dials the address, writes its pid on one line, and holds until the test closes
// the connection, then exits 0: the process a test holds the machine awake for. helperPid writes
// its pid to stdout and exits 0: a pid that no process has once its run has returned. helperInhibit
// is the fake helper of the unit rows on macOS and Linux. helperCaller, with an address and a pid
// after it, is a caller of Hold that exits before the pid: it holds for the pid as the unit rows do,
// dials the address, writes one line, and exits 0 without a release.
const (
	helperHold    = "awake-helper:hold"
	helperPid     = "awake-helper:pid"
	helperCaller  = "awake-helper:caller"
	helperInhibit = "awake-helper:inhibit"
)

// TestMain is a helper when the binary was started as one, and otherwise starts the tests from the
// environment testkit.Main makes, as every package's here does.
func TestMain(m *testing.M) {
	switch {
	case len(os.Args) == 3 && os.Args[1] == helperHold:
		os.Exit(holdOn(os.Args[2]))
	case len(os.Args) == 4 && os.Args[1] == helperInhibit:
		os.Exit(fakeHelper(os.Args[2], os.Args[3]))
	case len(os.Args) == 4 && os.Args[1] == helperCaller:
		os.Exit(callerExits(os.Args[2], os.Args[3]))
	case len(os.Args) == 2 && os.Args[1] == helperPid:
		fmt.Println(os.Getpid()) //nolint:forbidigo // the helper's one line, read by the test that ran it
		os.Exit(0)
	}
	// go-proc's policy: a go a test starts reads no workspace. testkit pins none, so it is set here and kept.
	if err := os.Setenv("GOWORK", "off"); err != nil {
		panic(err)
	}
	code, err := testkit.Main(m, testkit.Keep("GOWORK"))
	if err != nil {
		panic(err)
	}
	os.Exit(code)
}

// holdOn is the helper's exit code: 0 once the test has closed the connection, 2 when it cannot
// dial addr, 3 when it cannot write its line.
func holdOn(addr string) int {
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return 2
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "%d\n", os.Getpid()); err != nil {
		return 3
	}
	_, _ = io.Copy(io.Discard, conn)
	return 0
}

// The fake helper's modes, after helperInhibit: it stands in for systemd-inhibit or caffeinate in
// the unit rows, which then need no logind and no session. fakeRefuse writes polkit's refusal to
// stderr and exits 1, as systemd-inhibit does when it is refused; fakeQuiet exits 0 having written
// nothing; fakeHold writes its line, as systemd-inhibit's shell does once the lock is held, and
// fakeSilent writes none, and each then exits 0 at the end of the pid after the mode.
const (
	fakeRefuse = "refuse"
	fakeQuiet  = "quiet"
	fakeHold   = "hold"
	fakeSilent = "silent"
)

// polkitRefusal is what systemd-inhibit wrote on ubuntu-latest when polkit refused its lock.
const polkitRefusal = "Failed to inhibit: Access denied as the requested operation requires interactive authentication. However, interactive authentication has not been enabled by the calling program."

// fakeHelper is the fake helper's exit code for mode and the pid text after it.
func fakeHelper(mode, pidText string) int {
	switch mode {
	case fakeRefuse:
		fmt.Fprintln(os.Stderr, polkitRefusal) //nolint:forbidigo // the fake's refusal, read by the run that started it
		return 1
	case fakeQuiet:
		return 0
	case fakeHold:
		fmt.Println("held") //nolint:forbidigo // the fake's one line, read by the run that started it
	case fakeSilent:
	default:
		return 2
	}
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		return 2
	}
	for {
		if _, err := proc.StartOf(pid); err != nil {
			return 0
		}
		time.Sleep(10 * time.Millisecond) //nolint:forbidigo // tests.isolation.6: the fake follows the pid by its number, as tail and caffeinate do, a read of the table at a time
	}
}

// callerExits is the caller's exit code: 0 once it has written its line, 2 when its pid is no number
// or it cannot dial addr, 3 when it cannot write its line. The line is its fake helper's pid, 0
// where no helper runs, "unsupported" when the hold is refused with errors.ErrUnsupported, and
// "error: " and the hold's error for any other refusal. ctx never ends, and nothing is released: the
// hold is left to the caller's exit.
func callerExits(addr, pidText string) int {
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		return 2
	}
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return 2
	}
	defer conn.Close()
	line := "0"
	switch _, err := hold(context.Background(), pid, fakeStart(fakeHold)); {
	case errors.Is(err, errors.ErrUnsupported):
		line = "unsupported"
	case err != nil:
		line = "error: " + strings.ReplaceAll(err.Error(), "\n", " ")
	case fakeName() != "":
		line = callersHelper(fakeName())
	}
	if _, err := fmt.Fprintln(conn, line); err != nil {
		return 3
	}
	return 0
}

// callersHelper is the pid of this process's one child named name, by the table, as text, or
// "error: " and why there is not one.
func callersHelper(name string) string {
	table, err := proc.Table()
	if err != nil {
		return "error: " + err.Error()
	}
	var pids []int
	for _, p := range table {
		if p.PPID == os.Getpid() && p.Name == name {
			pids = append(pids, p.PID)
		}
	}
	if len(pids) != 1 {
		return fmt.Sprintf("error: %d helpers named %s: %v", len(pids), name, pids)
	}
	return strconv.Itoa(pids[0])
}
