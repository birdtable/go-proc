package awake

import (
	"bufio"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// TestOutlivesCallerIsWhetherAHoldOutlivesACallerThatExitsBeforeItsPid: a caller, the test binary
// started detached, holds the machine awake for a process the test runs, writes its helper's pid
// and exits without a release. On macOS and Linux its helper runs on once the caller is gone, until
// the pid ends, and OutlivesCaller is true. Where no helper runs, on Windows, whose power request
// is the caller's own and ends with it, and where Hold is refused, it is false.
//
// What it costs when this fails: a caller that exits before its pid reports the machine held where
// nothing holds it, or unheld where a helper holds it on.
func TestOutlivesCallerIsWhetherAHoldOutlivesACallerThatExitsBeforeItsPid(t *testing.T) { //nolint:paralleltest // serial: it runs the test binary as the held process and as the caller, which a count of this process's helpers would take for helpers
	pid, end := running(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := proc.Start(proc.Detached{Path: exe, Args: []string{helperCaller, ln.Addr().String(), strconv.Itoa(pid)}})
	if err != nil {
		t.Fatal(err)
	}
	type waited struct {
		state *os.ProcessState
		err   error
	}
	exited := make(chan waited, 1)
	// A caller that exits 0 has dialed and written its line, and its connection may still wait in the
	// listener's backlog, which a close drops: only a caller that ended otherwise, and may never have
	// dialed, has the listener closed under Accept.
	go func() {
		state, err := tree.Leader.Wait()
		exited <- waited{state, err}
		if err != nil || state.ExitCode() != 0 {
			_ = ln.Close()
		}
	}()
	conn, err := ln.Accept()
	if err != nil {
		w := <-exited
		t.Fatalf("the caller did not dial: %v, its end: %v, %v", err, w.state, w.err)
	}
	defer conn.Close()
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	line = strings.TrimSpace(line)
	if w := <-exited; w.err != nil || w.state.ExitCode() != 0 {
		t.Fatalf("the caller ended %v, %v, want an exit of 0", w.state, w.err)
	}
	if line == "unsupported" {
		if OutlivesCaller {
			t.Errorf("Hold is refused with errors.ErrUnsupported here and OutlivesCaller is true, want false")
		}
		return
	}
	helper, err := strconv.Atoi(line)
	if err != nil {
		t.Fatalf("the caller's hold: %s", line)
	}
	alive := helper != 0 && inTable(t, helper)
	if alive != OutlivesCaller {
		t.Errorf("the caller's helper %d runs on after the caller's exit: %t, and OutlivesCaller is %t", helper, alive, OutlivesCaller)
	}
	if helper == 0 {
		return
	}
	end()
	for range tries {
		if !inTable(t, helper) {
			return
		}
		time.Sleep(10 * time.Millisecond) //nolint:forbidigo // tests.isolation.6: the helper's end signals nothing this process can wait on, as it is no child of it, so the table is read again, a count of reads
	}
	t.Errorf("the caller's helper %d still runs after the pid's end", helper)
}

// inTable is whether a process pid is in the table.
func inTable(t *testing.T, pid int) bool {
	t.Helper()
	table, err := proc.Table()
	if err != nil {
		t.Fatal(err)
	}
	_, ok := table[pid]
	return ok
}
