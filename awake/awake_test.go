package awake

import (
	"bufio"
	"context"
	"errors"
	"math"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// tries is how many times a test reads the process table for a helper that starts after Hold
// returns, a count of reads and not a time.
const tries = 1000

// running starts the test binary as a helper that runs until end is called, and gives its pid.
// end closes the helper's connection, so it exits 0, and waits for its run.
func running(t *testing.T) (pid int, end func()) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan error, 1)
	go func() {
		_, err := proc.Run(context.Background(), proc.Cmd{
			Path: exe, Args: []string{helperHold, ln.Addr().String()}, Timeout: 10 * time.Minute, MaxOutput: 4096,
		})
		ran <- err
		_ = ln.Close()
	}()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatalf("the helper did not dial: %v, its run: %v", err, <-ran)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err = strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	end = func() {
		once.Do(func() {
			_ = conn.Close()
			if err := <-ran; err != nil {
				t.Errorf("the helper's run: %v", err)
			}
		})
	}
	t.Cleanup(end)
	return pid, end
}

// helperName is the name the process table gives this system's helper, and "" where no helper runs.
func helperName() string {
	switch runtime.GOOS { //nolint:forbidigo // arch.ports.1: the helper's name in the process table is the system's own
	case "darwin":
		return "caffeinate"
	case "linux":
		return "systemd-inhibit"
	default:
		return ""
	}
}

// children is the pid of each process whose parent is ppid and whose name is name, by the table.
func children(t *testing.T, ppid int, name string) []int {
	t.Helper()
	table, err := proc.Table()
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, p := range table {
		if p.PPID == ppid && (name == "" || p.Name == name) {
			pids = append(pids, p.PID)
		}
	}
	return pids
}

// others is the pid of each fake helper this process runs, by its name in the table, but held, the
// test binary a test holds: none where no helper runs.
func others(t *testing.T, held int) []int {
	t.Helper()
	name := fakeName()
	if name == "" {
		return nil
	}
	var pids []int
	for _, p := range children(t, os.Getpid(), name) {
		if p != held {
			pids = append(pids, p)
		}
	}
	return pids
}

// helperOf is the pid of the fake helper this process runs for a hold of held, read until it is
// there, and 0 where no helper runs.
func helperOf(t *testing.T, held int) int {
	t.Helper()
	if fakeName() == "" {
		return 0
	}
	for range tries {
		if pids := others(t, held); len(pids) == 1 {
			return pids[0]
		} else if len(pids) > 1 {
			t.Fatalf("%d helpers named %s run: %v", len(pids), fakeName(), pids)
		}
		time.Sleep(10 * time.Millisecond) //nolint:forbidigo // tests.isolation.6: a helper's start signals nothing this process can wait on, so the table is read again, a count of reads
	}
	t.Fatalf("no helper named %s started", fakeName())
	return 0
}

// gone fails t when a process pid is still in the table.
func gone(t *testing.T, what string, pid int) {
	t.Helper()
	table, err := proc.Table()
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := table[pid]; ok {
		t.Errorf("%s %d (%s) still runs", what, pid, p.Name)
	}
}

// isEnded is whether h's hold has ended, without waiting.
func isEnded(h *holding) bool {
	select {
	case <-h.done:
		return true
	default:
		return false
	}
}

// wide is the pids above math.MaxInt32 an int of 64 bits holds that a test refuses: the first, and
// 1<<32 + 4, which a uint32 holds as 4. They are made at run time, as an int of 32 bits holds neither.
func wide() []int {
	first := int64(math.MaxInt32) + 1
	return []int{int(first), int(first<<1 + 4)}
}

func TestAPidOutsideOneAndMaxInt32IsRefusedBeforeAnySystemIsAsked(t *testing.T) {
	t.Parallel()
	pids := []int{0, -1, math.MinInt32}
	if strconv.IntSize == 64 {
		pids = append(pids, wide()...)
	}
	for _, pid := range pids {
		if err := checkPid(pid); !errors.Is(err, proc.ErrNoProcess) {
			t.Errorf("checkPid(%d) = %v, want an error matching proc.ErrNoProcess", pid, err)
		}
	}
	for _, pid := range []int{1, 4, math.MaxInt32} {
		if err := checkPid(pid); err != nil {
			t.Errorf("checkPid(%d) = %v, want nil", pid, err)
		}
	}
}

func TestAPidNoProcessHasIsRefusedAndNothingIsHeld(t *testing.T) { //nolint:paralleltest // serial: it counts the helpers this process runs, which a parallel hold adds to
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	res, err := proc.Run(t.Context(), proc.Cmd{Path: exe, Args: []string{helperPid}, Timeout: time.Minute, MaxOutput: 64})
	if err != nil || res.Code != 0 {
		t.Fatalf("the helper: code %d, %v", res.Code, err)
	}
	reaped, err := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if err != nil {
		t.Fatal(err)
	}
	pids := []int{0, -1, math.MinInt32, reaped}
	if strconv.IntSize == 64 {
		pids = append(pids, wide()...)
	}
	for _, pid := range pids {
		release, err := Hold(t.Context(), pid)
		if !errors.Is(err, proc.ErrNoProcess) || release != nil {
			t.Errorf("Hold(%d) = release %v, %v; want nil and an error matching proc.ErrNoProcess", pid, release != nil, err)
		}
		if release != nil {
			_ = release()
		}
	}
	if name := helperName(); name != "" {
		if pids := children(t, os.Getpid(), name); len(pids) != 0 {
			t.Errorf("a refused Hold left helpers %v running", pids)
		}
	}
}

func TestACtxAlreadyEndedIsRefusedWithItsCause(t *testing.T) { //nolint:paralleltest // serial: it counts the helpers this process runs, which a parallel hold adds to
	pid, _ := running(t)
	cause := errors.New("the caller is done")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	release, err := Hold(ctx, pid)
	if !errors.Is(err, cause) || release != nil {
		t.Fatalf("Hold = release %v, %v; want nil and %v", release != nil, err, cause)
	}
	if name := helperName(); name != "" {
		if pids := children(t, os.Getpid(), name); len(pids) != 0 {
			t.Errorf("a refused Hold left helpers %v running", pids)
		}
	}
}

func TestReleaseEndsTheHoldAndItsHelperWhileThePidRuns(t *testing.T) { //nolint:paralleltest // serial: it counts the helpers this process runs, which a parallel hold adds to
	pid, _ := running(t)
	h, err := hold(t.Context(), pid, fakeStart(fakeHold))
	if err != nil {
		t.Fatal(err)
	}
	helper := helperOf(t, pid)
	var below []int
	if helper != 0 {
		below = children(t, helper, "")
	}
	if isEnded(h) {
		t.Fatalf("the hold ended before its release: %v", h.err)
	}
	if err := h.release(); err != nil {
		t.Errorf("release = %v, want nil", err)
	}
	if !isEnded(h) {
		t.Error("release returned with the hold not ended")
	}
	if helper != 0 {
		gone(t, "the helper", helper)
	}
	for _, p := range below {
		gone(t, "the helper's child", p)
	}
	if _, err := proc.StartOf(pid); err != nil {
		t.Errorf("the held process: %v, want it running after the release", err)
	}
	if err := h.release(); err != nil {
		t.Errorf("a second release = %v, want nil", err)
	}
}

func TestThePidsEndEndsTheHold(t *testing.T) { //nolint:paralleltest // serial: it counts the helpers this process runs, which a parallel hold adds to
	pid, end := running(t)
	h, err := hold(t.Context(), pid, fakeStart(fakeHold))
	if err != nil {
		t.Fatal(err)
	}
	helper := helperOf(t, pid)
	if isEnded(h) {
		t.Fatalf("the hold ended before its pid: %v", h.err)
	}
	end()
	<-h.done
	if h.err != nil {
		t.Errorf("the hold ended with %v, want nil", h.err)
	}
	if helper != 0 {
		gone(t, "the helper", helper)
	}
	if err := h.release(); err != nil {
		t.Errorf("release after the pid's end = %v, want nil", err)
	}
}

func TestCtxsEndEndsTheHold(t *testing.T) { //nolint:paralleltest // serial: it counts the helpers this process runs, which a parallel hold adds to
	pid, _ := running(t)
	ctx, cancel := context.WithCancel(t.Context())
	h, err := hold(ctx, pid, fakeStart(fakeHold))
	if err != nil {
		t.Fatal(err)
	}
	helper := helperOf(t, pid)
	if isEnded(h) {
		t.Fatalf("the hold ended before ctx: %v", h.err)
	}
	cancel()
	<-h.done
	if h.err != nil {
		t.Errorf("the hold ended with %v, want nil", h.err)
	}
	if helper != 0 {
		gone(t, "the helper", helper)
	}
	if err := h.release(); err != nil {
		t.Errorf("release after ctx's end = %v, want nil", err)
	}
}
