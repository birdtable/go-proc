package pageexamples

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
	"github.com/birdtable/go-testkit"
)

func TestHelper(t *testing.T) {
	switch part := os.Getenv("HELPER"); part {
	case "":
		t.Skip("runs only as another test's helper")
	case "wait":
		fmt.Println("ready")
		time.Sleep(time.Minute)
	case "deaf":
		_, stop := proc.StopContext(context.Background())
		defer stop()
		fmt.Println("ready")
		time.Sleep(time.Minute)
	case "parent":
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		// "wait", never "parent": that one would start another, and so on without end.
		tree, err := proc.Start(proc.Detached{Path: exe, Args: []string{"-test.run=^TestHelper$"},
			Env: append(proc.Bare(), "HELPER=wait")})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println(tree.ID)
		if _, err := tree.Leader.Wait(); err != nil {
			t.Fatal(err)
		}
	case "watch": // not the page's: the code under test, which exits 143 once it is asked to stop
		ctx, stop := proc.StopContext(context.Background())
		defer stop()
		fmt.Println("ready")
		select {
		case <-ctx.Done():
			os.Exit(143)
		case <-time.After(time.Minute):
			t.Fatal("not asked to stop within a minute")
		}
	default:
		t.Fatalf("no part %q", part)
	}
}

// startHelper starts TestHelper in that part and gives the first line it wrote.
func startHelper(t *testing.T, part string) (h *testkit.Running, line string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h = testkit.Program(exe).Env("HELPER="+part).StartFor(t, time.Minute, "-test.run=^TestHelper$")
	line, err = bufio.NewReader(h.Stdout()).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return h, strings.TrimSpace(line)
}

func TestAKilledHelper(t *testing.T) {
	h, _ := startHelper(t, "wait")
	if err := h.Kill(); err != nil { // the whole tree, at once
		t.Fatal(err)
	}
	h.Wait()
}

func leadsItsOwnGroup(id proc.TreeID) (bool, error) {
	pids, err := proc.Pids(id)
	if err != nil {
		return false, err
	}
	procs, err := proc.Table()
	if err != nil {
		return false, err
	}
	ours := procs[os.Getpid()].Group
	return slices.ContainsFunc(pids, func(pid int) bool {
		return procs[pid].Group == pid && pid != ours
	}), nil
}

func endsWithin(t *testing.T, pid int, d time.Duration) bool {
	t.Helper()
	w, err := proc.WatchExits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(pid); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-w.Exits():
		if !ok {
			t.Fatal(w.Err())
		}
		return true
	case <-time.After(d):
		return false
	}
}

func passedOn(t *testing.T) {
	h, _ := startHelper(t, "watch")
	err := h.Terminate()
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("this system has no terminate to send")
	}
	if err != nil {
		t.Fatal(err)
	}
	if res := h.Wait(); res.Code != 143 { // the code yours exits with
		t.Errorf("exit %d: %s", res.Code, res.Out())
	}
}

// What follows is not the page's: it shows of each example what the page says of it.

const long = 30 * time.Second

// limit ends the test process, and each helper with it, after a minute of one test.
func limit(t *testing.T) {
	t.Helper()
	timer := time.AfterFunc(time.Minute, func() { panic(t.Name() + " ran for a minute") })
	t.Cleanup(func() { timer.Stop() })
}

// below is each process under this one that runs this test binary, with how far under it is.
func below(t *testing.T) map[int]int {
	t.Helper()
	procs, err := proc.Table()
	if err != nil {
		t.Fatal(err)
	}
	me := os.Getpid()
	found := map[int]int{}
	for pid, p := range procs {
		if pid == me || p.Name != procs[me].Name {
			continue
		}
		for up, depth := p.PPID, 1; depth < 20; depth++ {
			if up == me {
				found[pid] = depth
				break
			}
			next, ok := procs[up]
			if !ok || next.PPID == up {
				break
			}
			up = next.PPID
		}
	}
	return found
}

// deepest is the one process furthest under this one, and a failure where two are.
func deepest(t *testing.T, found map[int]int) int {
	t.Helper()
	best, at, twice := 0, 0, false
	for pid, depth := range found {
		switch {
		case depth > at:
			best, at, twice = pid, depth, false
		case depth == at:
			twice = true
		}
	}
	if at < 2 || twice {
		t.Fatalf("no one grandchild in %v", found)
	}
	return best
}

func startWait(t *testing.T) proc.Tree {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := proc.Start(proc.Detached{Path: exe, Args: []string{"-test.run=^TestHelper$"},
		Env: append(proc.Bare(), "HELPER=wait")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = proc.EndTreeID(tree.ID, 0)
		_, _ = tree.Leader.Wait()
	})
	return tree
}

func TestPageDeaf(t *testing.T) {
	limit(t)
	h, _ := startHelper(t, "deaf")
	if runtime.GOOS == "windows" {
		if err := h.Terminate(); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("Terminate on Windows: %v", err)
		}
	} else {
		ended := make(chan testkit.Result, 1)
		go func() { ended <- h.Wait() }()
		for n := 1; n <= 2; n++ {
			if err := h.Terminate(); err != nil {
				t.Fatalf("request %d: %v", n, err)
			}
			select {
			case res := <-ended:
				t.Fatalf("request %d ended the helper: code %d", n, res.Code)
			case <-time.After(2 * time.Second):
				t.Logf("request %d: the helper runs on", n)
			}
		}
	}
	if err := h.Kill(); err != nil {
		t.Fatalf("the kill after the requests: %v", err)
	}
	t.Logf("after the kill: code %d", h.Wait().Code)
}

func TestPageGrandchild(t *testing.T) {
	limit(t)
	_, line := startHelper(t, "parent")
	t.Cleanup(func() { _, _ = proc.EndTreeID(proc.TreeID(line), 0) })
	first := below(t)
	time.Sleep(3 * time.Second)
	second := below(t)
	t.Logf("under the test at first %v, 3 s later %v", first, second)
	if !maps.Equal(first, second) {
		t.Fatal("the processes under the test changed: something starts itself again")
	}
	pid := deepest(t, second)
	procs, err := proc.Table()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && procs[pid].Group != pid {
		t.Errorf("the grandchild %d is in group %d, not its own", pid, procs[pid].Group)
	}
	end, err := proc.EndTreeID(proc.TreeID(line), 0)
	t.Logf("EndTreeID: %+v, %v", end, err)
	if err != nil || len(end.Alive) != 0 {
		t.Error("the id did not end the tree")
	}
	for each := range second {
		if !endsWithin(t, each, long) {
			t.Errorf("%d still runs", each)
		}
	}
	end, err = proc.EndTreeID(proc.TreeID(line), 0)
	if !errors.Is(err, proc.ErrStale) || len(end.Signalled) != 0 {
		t.Errorf("EndTreeID of the reaped leader's id: %+v, %v", end, err)
	}
}

func TestPageGrandchildOutlivesTheHelpersKill(t *testing.T) {
	limit(t)
	h, line := startHelper(t, "parent")
	t.Cleanup(func() { _, _ = proc.EndTreeID(proc.TreeID(line), 0) })
	pid := deepest(t, below(t))
	if err := h.Kill(); err != nil {
		t.Fatal(err)
	}
	h.Wait()
	if runtime.GOOS == "windows" {
		if !endsWithin(t, pid, long) {
			t.Error("the grandchild outlived the helper's job")
		}
		return
	}
	if endsWithin(t, pid, 2*time.Second) {
		t.Fatal("the grandchild ended with the helper")
	}
	if end, err := proc.EndTreeID(proc.TreeID(line), 0); err != nil {
		t.Fatalf("EndTreeID: %+v, %v", end, err)
	}
	if !endsWithin(t, pid, long) {
		t.Error("the grandchild still runs after EndTreeID")
	}
}

func TestPageLeadsItsOwnGroup(t *testing.T) {
	limit(t)
	tree := startWait(t)
	leads, err := leadsItsOwnGroup(tree.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := runtime.GOOS != "windows"; leads != want {
		t.Errorf("leads its own group: %t, want %t", leads, want)
	}
	pids, err := proc.Pids(tree.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(pids, tree.Leader.Pid()) || slices.Contains(pids, os.Getpid()) {
		t.Errorf("Pids is %v, the leader %d, the test %d", pids, tree.Leader.Pid(), os.Getpid())
	}
}

func TestPageEndsWithin(t *testing.T) {
	limit(t)
	tree := startWait(t)
	pid := tree.Leader.Pid()
	if endsWithin(t, pid, time.Second) {
		t.Fatal("told as ended while it ran")
	}
	if err := tree.Leader.Kill(); err != nil {
		t.Fatal(err)
	}
	if !endsWithin(t, pid, long) {
		t.Fatal("ended and not reaped, and not told")
	}
	listed := func() bool {
		procs, err := proc.Table()
		if err != nil {
			t.Fatal(err)
		}
		_, ok := procs[pid]
		return ok
	}
	if want := runtime.GOOS != "windows"; listed() != want {
		t.Errorf("ended and not reaped: in Table %t, want %t", !want, want)
	}
	_, err := tree.Leader.Wait()
	t.Logf("the leader's Wait: %v", err)
	if listed() {
		t.Error("reaped, and still in Table")
	}
	for _, none := range []int{pid, 0} {
		if !endsWithin(t, none, long) {
			t.Errorf("%d, which no process has, is not told as ended", none)
		}
		w, err := proc.WatchExits(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add(none); err != nil {
			t.Fatal(err)
		}
		if exit := <-w.Exits(); !errors.Is(exit.Err, proc.ErrNoProcess) {
			t.Errorf("the Exit of %d: %v", none, exit.Err)
		}
	}
}

func TestPagePassedOn(t *testing.T) {
	limit(t)
	if runtime.GOOS == "windows" { // the example skips on this error, and a skip is red here
		h, _ := startHelper(t, "watch")
		if err := h.Terminate(); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("Terminate on Windows: %v", err)
		}
		return
	}
	passedOn(t)
}
