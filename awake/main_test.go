package awake

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"testing"

	"github.com/birdtable/go-testkit"
)

// The arguments that make the test binary a helper in place of the tests. helperHold, with an
// address after it, dials the address, writes its pid on one line, and holds until the test closes
// the connection, then exits 0: the process a test holds the machine awake for. helperPid writes
// its pid to stdout and exits 0: a pid that no process has once its run has returned.
const (
	helperHold = "awake-helper:hold"
	helperPid  = "awake-helper:pid"
)

// TestMain is a helper when the binary was started as one, and otherwise starts the tests from the
// environment testkit.Main makes, as every package's here does.
func TestMain(m *testing.M) {
	switch {
	case len(os.Args) == 3 && os.Args[1] == helperHold:
		os.Exit(holdOn(os.Args[2]))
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
