package proc

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the rows name a thread by gettid and hold its folder open by O_PATH, which os does not give
)

// twoThreads is the two-threads helper: it holds two threads, neither its first, and writes
// "waker " and the id of one and "waiter " and the id of the other. At a line on stdin the waker
// sleeps and wakes wakes times, the waiter waiting all the while, and it writes "woke " and wakes.
// It exits 0 at the end of stdin.
func twoThreads() int {
	tids, start, woke := make(chan int), make(chan struct{}), make(chan struct{})
	var never chan struct{} // nil: a receive from it waits for good
	lockedOffFirst(func() {
		tids <- unix.Gettid()
		<-start
		wake()
		close(woke)
		<-never
	})
	waker := <-tids
	lockedOffFirst(func() {
		tids <- unix.Gettid()
		<-never
	})
	if code := wrote(fmt.Fprintf(os.Stdout, "waker %d\nwaiter %d\n", waker, <-tids)); code != 0 {
		return code
	}
	in := bufio.NewReader(os.Stdin)
	if _, err := in.ReadString('\n'); err != nil {
		return 0 // the test ended before it asked for the wakes
	}
	close(start)
	<-woke
	if code := wrote(fmt.Fprintf(os.Stdout, "woke %d\n", wakes)); code != 0 {
		return code
	}
	_, _ = in.ReadString('\n')
	return 0
}

// twoThreaded is a two-threads helper that runs until t ends.
type twoThreaded struct {
	pid, waker, waiter int
	wake               func() // has the waker sleep and wake, and returns once it has
}

// startTwoThreads starts a two-threads helper, and gives it once it has named its threads.
func startTwoThreads(t *testing.T) twoThreaded {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := &process{Path: exe, Args: []string{exe, helperMode + "two-threads"}, Stderr: os.Stderr}
	in, errIn := child.StdinPipe()
	out, errOut := child.StdoutPipe()
	if err := errors.Join(errIn, errOut); err != nil {
		t.Fatal(err)
	}
	if err := startTestProcess(child); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = endTestProcess(child) // the helper may be gone already
		_ = child.Wait()          // a helper killed exits with the signal's error
	})
	r := bufio.NewReader(out)
	named := lines(t, r, 2)
	waker, errR := strconv.Atoi(named["waker"])
	waiter, errT := strconv.Atoi(named["waiter"])
	if err := errors.Join(errR, errT); err != nil {
		t.Fatalf("the helper's threads %q: %v", named, err)
	}
	return twoThreaded{pid: child.Process.Pid, waker: waker, waiter: waiter, wake: func() {
		t.Helper()
		if _, err := in.Write([]byte("wake\n")); err != nil {
			t.Fatal(err)
		}
		if got := lines(t, r, 1); got["woke"] != strconv.Itoa(wakes) {
			t.Fatalf("the helper wrote %q, want woke %d", got, wakes)
		}
	}}
}

// threadsByID is ThreadsOf(pid) by id, and fails t on an error or an id given twice.
func threadsByID(t *testing.T, pid int) map[int]Thread {
	t.Helper()
	threads, err := ThreadsOf(pid)
	if err != nil {
		t.Fatalf("ThreadsOf(%d): %v", pid, err)
	}
	byID := make(map[int]Thread, len(threads))
	for _, thread := range threads {
		byID[thread.ID] = thread
	}
	if len(byID) != len(threads) {
		t.Fatalf("ThreadsOf(%d) = %+v, want each id once", pid, threads)
	}
	return byID
}

// settledThreads reads pid's threads until two reads a few milliseconds apart give thread tid the
// same switches, each with it asleep (sleeping, whose file Linux opens for a thread's id too), at
// most 2000 times, and gives the last: the thread has come to the wait it stays in.
func settledThreads(t *testing.T, pid, tid int) map[int]Thread {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	last := uint64(math.MaxUint64)
	for range 2000 {
		slept := sleeping(t, tid)
		threads := threadsByID(t, pid)
		switch total := threads[tid].Switches.Total; {
		case !slept:
			last = math.MaxUint64
		case total == last:
			return threads
		default:
			last = total
		}
		<-tick.C
	}
	t.Fatalf("thread %d of process %d was never asleep with a settled Total over 2000 reads", tid, pid)
	return nil
}

// TestThreadsOfTellsAThreadThatWakesFromOneThatWaits: a helper holds two threads, neither its
// first. Once the one that waits has settled, ThreadsOf of the helper is read, the other sleeps and
// wakes wakes times, and it is read again. Both threads and the first, whose ID is the pid, are in
// both reads, each with the same Born in both and every figure read, Total the sum of the other two.
// The waker's Voluntary rises by at least half of wakes, and the waiter's Total by at most 2. Half,
// as a thread held up for longer than a wait of a millisecond finds it over and makes no switch.
//
// What it costs when this fails: a caller that asks which thread keeps a process awake is told
// another, or every one of them, or none.
func TestThreadsOfTellsAThreadThatWakesFromOneThatWaits(t *testing.T) {
	t.Parallel()
	h := startTwoThreads(t)
	before := settledThreads(t, h.pid, h.waiter)
	h.wake()
	after := threadsByID(t, h.pid)
	for what, tid := range map[string]int{"first thread": h.pid, "waker": h.waker, "waiter": h.waiter} {
		was, wasOK := before[tid]
		is, isOK := after[tid]
		if !wasOK || !isOK || was.Born == (Born{}) || was.Born != is.Born {
			t.Errorf("the %s, %d: %+v (%v) and then %+v (%v), want it in both reads with one Born", what, tid, was, wasOK, is, isOK)
		}
		if s := is.Switches; s != split(s.Voluntary, s.Involuntary) {
			t.Errorf("the %s's switches: %+v, want each figure read and Total the sum of the other two", what, s)
		}
	}
	if was, is := before[h.waker].Switches, after[h.waker].Switches; is.Voluntary < was.Voluntary+wakes/2 {
		t.Errorf("the waker's switches: %+v after %+v before its %d wakes, want Voluntary up by at least %d", is, was, wakes, wakes/2)
	}
	if was, is := before[h.waiter].Switches, after[h.waiter].Switches; is.Total > was.Total+2 {
		t.Errorf("the waiter's switches: %+v after %+v before the other thread's %d wakes, want Total up by at most 2", is, was, wakes)
	}
}

// TestThreadsOfAThreadsIDIsErrNoProcess: ThreadsOf of the id of a helper's thread that is not its
// first is ErrNoProcess with no rows, though /proc/<id>/task opens and lists the helper's threads.
//
// What it costs when this fails: a caller that hands on a row's ID as a pid, or keeps a pid whose
// number a thread has taken since, reads another process's threads as that one's.
func TestThreadsOfAThreadsIDIsErrNoProcess(t *testing.T) {
	t.Parallel()
	h := startTwoThreads(t)
	if names, err := os.ReadDir(procMount + "/" + strconv.Itoa(h.waiter) + "/task"); err != nil || len(names) < 3 {
		t.Fatalf("the threads /proc lists below the thread's own id: %v, %v, want the helper's, so the row proves nothing", names, err)
	}
	if threads, err := ThreadsOf(h.waiter); !errors.Is(err, ErrNoProcess) || threads != nil {
		t.Errorf("ThreadsOf(%d), a thread of process %d = %+v, %v, want no rows and ErrNoProcess", h.waiter, h.pid, threads, err)
	}
}

// TestThreadsOfAPidNoProcessHasIsErrNoProcess: ThreadsOf of 0, -1, math.MaxInt32+1, and of a helper
// that has exited and been reaped, is ErrNoProcess with no rows.
//
// What it costs when this fails: a caller reads a process that ended as a failure to read it, or as
// one with no threads.
func TestThreadsOfAPidNoProcessHasIsErrNoProcess(t *testing.T) {
	t.Parallel()
	child, err := helping("hold")
	if err != nil {
		t.Fatal(err)
	}
	reaped := child.Process.Pid
	if err := endTestProcess(child); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait() // a helper killed exits with the signal's error
	past := int64(math.MaxInt32) + 1
	for _, pid := range []int{0, -1, int(past), reaped} {
		if threads, err := ThreadsOf(pid); !errors.Is(err, ErrNoProcess) || threads != nil {
			t.Errorf("ThreadsOf(%d) = %+v, %v, want no rows and ErrNoProcess", pid, threads, err)
		}
	}
}

// TestThreadsOfGivesAThreadsNameAsItSetItAndItsRowGoesWithIt: a thread of this process names itself
// with a parenthesis, a space and a newline. Its row of ThreadsOf holds that name byte for byte and
// the start in its own stat's twenty-second field. Once the thread has ended, no row has its ID and
// Born.
//
// What it costs when this fails: a caller that tells threads apart by name reads a cut or an escaped
// one, a name that holds a ")" moves every figure after it, and an ended thread is taken for one
// that waits.
func TestThreadsOfGivesAThreadsNameAsItSetItAndItsRowGoesWithIt(t *testing.T) {
	t.Parallel()
	const name = "a) R 1\n(b"
	tids, end := make(chan int), make(chan struct{})
	lockedOffFirst(func() {
		if err := os.WriteFile("/proc/thread-self/comm", []byte(name), 0); err != nil {
			t.Errorf("naming the thread: %v", err)
		}
		tids <- unix.Gettid()
		<-end
	})
	tid := <-tids
	is := threadsByID(t, os.Getpid())[tid]
	b, err := os.ReadFile("/proc/self/task/" + strconv.Itoa(tid) + "/stat")
	close(end)
	if err != nil {
		t.Fatal(err)
	}
	stat := string(b)
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	ticks, ok := is.Born.Ticks()
	if is.Name != name || !ok || len(fields) < 20 || strconv.FormatUint(ticks, 10) != fields[19] {
		t.Errorf("the thread's row: %+v, want the name %q and the start in its stat, %q", is, name, stat)
	}
	threadEnded(t, tid)
	if again := threadsByID(t, os.Getpid())[tid]; again.ID == tid && again.Born == is.Born && again.Name == name {
		t.Errorf("the ended thread's row: %+v, want none", again)
	}
}

// plantThread writes the stat and the status of a thread or a process of process pid to the folder
// dir, which it makes: name, started at start, with voluntary and 1 involuntary switches.
func plantThread(t *testing.T, dir string, pid int, name string, start, voluntary uint64) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("7 (%s) S%s %d 0 0\n", name, strings.Repeat(" 0", 18), start)
	status := fmt.Sprintf("Name:\t%s\nTgid:\t%d\nvoluntary_ctxt_switches:\t%d\nnonvoluntary_ctxt_switches:\t1\n", name, pid, voluntary)
	for file, body := range map[string]string{"stat": stat, "status": status} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// ownStandIn is a stand-in proc mount for this process (standInProc) that gives a boot and
// namespaces to read a start in, and the Born of start there.
func ownStandIn(t *testing.T) (proc string, born func(start uint64) Born) {
	t.Helper()
	proc = standInProc(t, "NSpid:\t"+strconv.Itoa(os.Getpid())+"\n")
	const boot = "01234567-89ab-cdef-0123-456789abcdef"
	for _, dir := range []string{"self/ns", "sys/kernel/random"} {
		if err := os.MkdirAll(filepath.Join(proc, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(
		os.WriteFile(filepath.Join(proc, "stat"), []byte("btime 1000\n"), 0o600),
		os.WriteFile(filepath.Join(proc, "sys/kernel/random/boot_id"), []byte(boot+"\n"), 0o600),
		os.Symlink("pid:[11]", filepath.Join(proc, "self/ns/pid")),
		os.Symlink("time:[12]", filepath.Join(proc, "self/ns/time")),
	); err != nil {
		t.Fatal(err)
	}
	return proc, func(start uint64) Born {
		return Born{count: start, unit: clockTick, boot: 1000, place: boot + ".11.12"}
	}
}

// TestThreadsOfReadsEachThreadsOwnFilesInOrderAndLeavesOutOneThatEnds: over a stand-in proc folder,
// a process's threads are given in order of ID, each with the name, start and switches of its own
// stat and status, none of them its process's; one listed whose files are gone, as those of a thread
// that ends once it is listed are, is left out. A process none of whose listed threads is left is
// ErrNoProcess with no rows.
//
// What it costs when this fails: a thread that ends during a read fails the read of every other, or
// a row holds its process's start, by which a new thread that takes an ended one's id is taken for
// it.
func TestThreadsOfReadsEachThreadsOwnFilesInOrderAndLeavesOutOneThatEnds(t *testing.T) {
	t.Parallel()
	dir, born := ownStandIn(t)
	const pid, gone = 7, 8
	plantThread(t, filepath.Join(dir, "7"), pid, "process", 100, 1000)
	var want []Thread
	for _, tid := range []int{100, 9, 30, 7, 12, 11, 200, 10} {
		name, start, voluntary := "t"+strconv.Itoa(tid), uint64(tid)+500, uint64(tid)+2000
		plantThread(t, filepath.Join(dir, "7/task", strconv.Itoa(tid)), pid, name, start, voluntary)
		want = append(want, Thread{ID: tid, Name: name, Born: born(start), Switches: split(voluntary, 1)})
	}
	slices.SortFunc(want, func(a, b Thread) int { return a.ID - b.ID })
	for _, ended := range []string{"7/task/8", "8/task/8"} {
		if err := os.MkdirAll(filepath.Join(dir, ended), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	proc := procFS{dir: dir, standIn: true}
	if threads, err := threadsIn(proc, pid); err != nil || !slices.Equal(threads, want) {
		t.Errorf("the threads of the planted process: %+v, %v, want %+v", threads, err, want)
	}
	if threads, err := threadsIn(proc, gone); !errors.Is(err, ErrNoProcess) || threads != nil {
		t.Errorf("the threads of a process whose threads have all ended: %+v, %v, want no rows and ErrNoProcess", threads, err)
	}
}

// TestAThreadsRowIsOfTheOneThreadWhoseFolderWasOpened: over a stand-in proc folder, a thread's
// folder is opened, and then another thread's is put at its path. The row read from the open folder
// is the first thread's, its name, start and switches alike, and holds nothing of the second's.
//
// What it costs when this fails: a thread that ends between the read of its start and that of its
// switches, and whose id another takes, gives a row of the first one's start and the second's
// counts, which a caller reads as a thread that slept or raced.
func TestAThreadsRowIsOfTheOneThreadWhoseFolderWasOpened(t *testing.T) {
	t.Parallel()
	proc, born := ownStandIn(t)
	r, err := procOwn(procFS{dir: proc, standIn: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.close() }()
	task := filepath.Join(proc, "7/task")
	plantThread(t, filepath.Join(task, "9"), 7, "first", 500, 40)
	dir, err := r.at(r.fd, "7/task/9", unix.O_PATH|unix.O_DIRECTORY, below)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(dir) }()
	if err := os.Rename(filepath.Join(task, "9"), filepath.Join(task, "ended")); err != nil {
		t.Fatal(err)
	}
	plantThread(t, filepath.Join(task, "9"), 7, "second", 600, 90)
	want := Thread{ID: 9, Name: "first", Born: born(500), Switches: split(40, 1)}
	if thread, err := threadFrom(r, dir, 7, 9, born(0)); err != nil || thread != want {
		t.Errorf("the row read from the first thread's open folder: %+v, %v, want %+v", thread, err, want)
	}
}

// TestStatusTgidRefusesAStatusWithNoTgidOrOneThatIsNoNumber: statusTgid gives the number of a
// status's Tgid line, and a status with no such line, or with one that is no number, is an error.
//
// What it costs when this fails: a thread whose status does not say which process it is of is given
// as the asked one's, or a live process is reported as none.
func TestStatusTgidRefusesAStatusWithNoTgidOrOneThatIsNoNumber(t *testing.T) {
	t.Parallel()
	if tgid, err := statusTgid("Name:\tTgid:\nNgid:\t3\nTgid:\t41\nPid:\t42\n"); err != nil || tgid != 41 {
		t.Errorf("statusTgid(a status of process 41) = %d, %v, want 41 and no error", tgid, err)
	}
	for _, status := range []string{"Name:\tx\nPid:\t42\n", "Name:\tx\nTgid:\tx\n"} {
		if tgid, err := statusTgid(status); err == nil {
			t.Errorf("statusTgid(%q) = %d and no error, want one", status, tgid)
		}
	}
}
