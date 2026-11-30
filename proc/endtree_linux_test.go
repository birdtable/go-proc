package proc

import (
	"bufio"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestEndsWholeOnlyARunCgroupTheCallerIsNotIn: the ending ends a cgroup whole only when it is a run's
// own, by the name proc gives one, and the caller is neither in it nor below it.
func TestEndsWholeOnlyARunCgroupTheCallerIsNotIn(t *testing.T) {
	t.Parallel()
	run := "/user.slice/app.slice/" + runName()
	for _, c := range []struct {
		own, p string
		want   bool
	}{
		{"/user.slice/app.slice/tests.scope", run, true},
		{run, run, false},            // the caller's own
		{run + "/inner", run, false}, // the caller is below it
		{"/user.slice/app.slice/tests.scope", "/user.slice/app.slice", false}, // not a run's
		{"/", "/user.slice/app.slice/proc-0123", false},                       // a name proc does not give
	} {
		if got := endsWhole(c.own, c.p); got != c.want {
			t.Errorf("endsWhole(%q, %q) = %v, want %v", c.own, c.p, got, c.want)
		}
	}
}

// TestEndTreeEndsAProcessWhoseLeaderExitedItsThreadAlone: a process of this test's group whose main
// thread exited alone, by the thread-only exit, while another thread runs on, reads Z in its stat; it
// is not dead, and EndTree of it sends it the end and it has ended once EndTree returns.
func TestEndTreeEndsAProcessWhoseLeaderExitedItsThreadAlone(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	c := &process{Path: exe, Args: []string{exe, helperMode + "leader-thread-exit", strconv.Itoa(os.Getpid())}, Stdout: w}
	err = startTestProcess(c)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "ready\n" || err != nil {
		t.Fatalf("the helper's first line %q, %v", line, err)
	}
	pid := c.Process.Pid
	end, err := EndTree(pid, time.Second)
	if _, ok := signalledHas(end, pid); !ok || err != nil || stillRuns(t, pid, end.Signalled[0].Born) {
		t.Errorf("EndTree(%d) = %+v, %v; want the process whose leader exited its thread alone signalled and ended", pid, end, err)
	}
}
