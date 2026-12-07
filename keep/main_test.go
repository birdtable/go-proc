package keep

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"testing"

	"github.com/birdtable/go-testkit"
)

// helperHold is the argument that makes the test binary a helper in place of the tests, a child
// that keep keeps: with an address and a key after it, it dials the address, writes the key and
// its pid on one line, and holds until the test closes the connection, then exits 0. It writes to
// no stream of its own, so its run's output is none.
const helperHold = "keep-helper:hold"

// TestMain is a helper when the binary was started as one, and otherwise starts the tests from the
// environment testkit.Main makes, as every package's here does.
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == helperHold {
		os.Exit(hold(os.Args[2], os.Args[3]))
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

// hold is the helper's exit code: 0 once the test has closed the connection, 2 when it cannot
// dial addr, 3 when it cannot write its line.
func hold(addr, key string) int {
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return 2
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "%s %d\n", key, os.Getpid()); err != nil {
		return 3
	}
	_, _ = io.Copy(io.Discard, conn)
	return 0
}
