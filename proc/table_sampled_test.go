//go:build darwin || linux || windows

package proc

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestTableNamesAChildButNoneOfItsArguments: a helper started with the argument "secret-" and 16
// random hex digits is in Table, by its pid, with this process its parent and a Born Equal to
// StartOf's; and that argument is in none of the fields of any process of the Table.
//
// What it costs when this fails: a caller that logs its machine's processes by Table writes a
// token another program was handed on its command line into the log.
func TestTableNamesAChildButNoneOfItsArguments(t *testing.T) {
	t.Parallel()
	var digits [8]byte
	_, _ = rand.Read(digits[:]) // crypto/rand's Read never fails, as its doc says
	secret := "secret-" + hex.EncodeToString(digits[:])
	child, err := helping("hold", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = endTestProcess(child)
		_ = child.Wait()
	}()
	procs, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	born, err := StartOf(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := procs[child.Process.Pid]
	if !ok || p.PPID != os.Getpid() || !p.Born.Equal(born) {
		t.Errorf("the helper %d in Table: %+v, %v; want it, with PPID %d and a Born Equal to %+v", child.Process.Pid, p, ok, os.Getpid(), born)
	}
	for pid, q := range procs {
		if strings.Contains(fmt.Sprintf("%#v", q), secret) {
			t.Errorf("process %d in Table holds the helper's argument: %#v", pid, q)
		}
	}
}
