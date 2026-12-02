package proc

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// fakeJob is a Windows job as jobView reads it, one read at a time: counts are its counts of
// active processes, in order, and the rest as each read answers. Handles are pids.
type fakeJob struct {
	counts   []int
	countErr error
	pids     []int
	listErr  error
	// after is the listing each read after the first gives, and afterErr its error; pids and listErr
	// when after is nil.
	after    []int
	afterErr error
	// catch is the listing each read after the second gives; after's when nil.
	catch   []int
	lists   int
	pauses  int
	parents map[int]int
	snapErr error
	// images is each pid's image: conhost for the console host, gone for a pid no process has.
	images map[int]string
	// over is each host whose handle says it has ended once it has been waited for; a handle closed
	// says nothing, as a closed handle of Windows does.
	over map[int]bool
	// overLate is each host whose handle says it has ended only once the listing after the wait has
	// been read: one that ran when that listing was read.
	overLate map[int]bool
	waitErr  error
	waited   [][]int
	opened   []int
	closed   []int
	// shut is whether a listing after the first was read once a handle the view had opened was closed.
	shut bool
}

const (
	fakeLeader = 100
	fakeCaller = 1
	conhost    = `C:\Windows\System32\conhost.exe`
)

func (f *fakeJob) view() jobView[int] {
	return jobView[int]{
		live: func() (int, error) {
			if f.countErr != nil {
				return 0, f.countErr
			}
			n := f.counts[0]
			if len(f.counts) > 1 {
				f.counts = f.counts[1:]
			}
			return n, nil
		},
		listed: func() ([]int, error) {
			f.lists++
			if f.lists > 1 && slices.ContainsFunc(f.opened, func(h int) bool { return slices.Contains(f.closed, h) }) {
				f.shut = true
			}
			if f.lists > 2 && f.catch != nil {
				return f.catch, nil
			}
			if f.lists > 1 && (f.after != nil || f.afterErr != nil) {
				return f.after, f.afterErr
			}
			return f.pids, f.listErr
		},
		parents: func() (map[int]int, error) { return f.parents, f.snapErr },
		host: func(pid int) (int, string, error) {
			switch image := f.images[pid]; image {
			case conhost:
				f.opened = append(f.opened, pid)
				return pid, image, nil
			case "gone":
				return 0, "", errGone
			default:
				return 0, image, errNoConsoleHost
			}
		},
		wait: func(hs []int) error {
			f.waited = append(f.waited, slices.Clone(hs))
			return f.waitErr
		},
		ended: func(h int) bool {
			return (f.over[h] || (f.overLate[h] && f.lists > 1)) && len(f.waited) > 0 && !slices.Contains(f.closed, h)
		},
		release: func(hs []int) error {
			f.closed = append(f.closed, hs...)
			return nil
		},
		pause: func() { f.pauses++ },
	}
}

// TestAJobsLeftReadsEachProcessAsItIsThen: jobView.left over a job whose reads are each their own
// instant. A count of one, then a listing in which the console host has already ended, or a host
// listed that the snapshot of parents no longer has, or that is gone by its opening, or the leader
// itself, waited for and listed still, each read the count again, and Left is what it says: false
// once the job is empty, with nothing held. A count that lags, still above zero while the listing
// read after it holds the leader alone, before a host's wait or after it, or that holds more
// processes than the listing until both are read again, reads Left false too, with nothing held:
// Left true never comes with Held nil. So does a count that lags while the
// listing after the wait holds, beside the leader, only hosts whose handles, read while still open,
// said they had ended before it was read. A host that is there is waited for,
// and none is waited
// for with no handle. And the guards: a process of the job that is not the console host, or whose
// parent is outside the job, gone at its opening or not, or a count, listing, snapshot or wait that fails, or more processes
// than one wait takes, or a count still above zero after the wait, each read Left true, and Held
// names what counted: each process not named, with its image and parent, the hosts beside it not
// named; each process past one wait's take, the leader aside, with its parent and no image; each
// host a listing after the wait still holds that has not ended, beside one that has, a host whose
// handle says it has ended only once that listing has been read, as one that ran then, and one that
// listing holds that the first did not, beside a host that has ended; a process the count holds
// before the first listing shows it, or the listing after the wait, named once a listing read
// again does; and a listing that holds fewer processes than the count to the last read again,
// before the wait or after it, each process it shows, the leader and a host that has ended aside,
// and one entry naming no process after them; one entry naming no process for a read that failed,
// the listing after the wait among them. The listing is read again no more than listingReads times.
// Held's images, the tree's own text, are held to the cap in all: images that fill it exactly are
// whole, and past it the image that would pass it is cut at the last letter's start that fits and
// each after it emptied, each marked Cut.
//
// What it costs when this fails: under load, where a host ends between two reads, a program run
// without Terminal that left nothing running reads Left true, so a caller that fails closed refuses it,
// as it does where the host has ended while a handle of it the system holds keeps it listed; or a
// host's pid read after its handle is closed names a process that took it; or a host that runs at
// the listing, starts a process after it and then ends passes, and the process it started with it;
// or a process Windows counts before its listing shows it is passed over, so a program whose worker
// has just started reads Left false, or a job is read again without end; or, for a guard, a program
// whose worker runs on reads Left false; or a caller handed Left true cannot tell which process the
// job held, or why, or is told of one that did not count; or a tree of processes with long names
// hands the caller as much of its own text as it likes.
func TestAJobsLeftReadsEachProcessAsItIsThen(t *testing.T) {
	t.Parallel()
	const host, host2, other, gone, late = 200, 201, 300, 400, 500
	const worker = `C:\work\worker.exe`
	// full fills the cap beside worker; long leaves four bytes of it, which fall inside accent's é.
	const full, long, accent = 600, 601, 602
	fullImage := `C:\` + strings.Repeat("f", heldImagesMax-len(worker)-3)
	longImage := `C:\` + strings.Repeat("l", heldImagesMax-4-3)
	hostOf := map[int]int{host: fakeLeader}
	images := map[int]string{host: conhost, host2: conhost, gone: "gone", other: worker, fakeLeader: `C:\work\program.exe`, full: fullImage, long: longImage, accent: `C:\é.exe`}
	hostHeld := HeldProcess{Pid: host, Image: conhost, Parent: fakeLeader, Why: HeldNotEnded}
	unread := []HeldProcess{{Why: HeldUnread}}
	// many is the leader and a chain of processes it started, one more than one wait takes.
	many, manyParents, manyHeld := []int{fakeLeader}, map[int]int{}, []HeldProcess(nil)
	for pid := 1001; len(many) <= maxWaitObjects; pid++ {
		parent := many[len(many)-1]
		many = append(many, pid)
		manyParents[pid] = parent
		manyHeld = append(manyHeld, HeldProcess{Pid: pid, Parent: parent, Why: HeldNotNamed})
	}
	for _, row := range []struct {
		name string
		job  fakeJob
		want bool
		// waits is the handles each wait was given.
		waits [][]int
		held  []HeldProcess
	}{
		{"a job empty at its first count", fakeJob{counts: []int{0}}, false, nil, nil},
		{"a host that ends before the listing", fakeJob{counts: []int{1, 0}, pids: nil}, false, nil, nil},
		{"a host that ends before the snapshot", fakeJob{counts: []int{1, 0}, pids: []int{host}, parents: map[int]int{}, images: images}, false, nil, nil},
		{"a host that ends before its opening", fakeJob{counts: []int{1, 0}, pids: []int{gone}, parents: map[int]int{gone: fakeLeader}, images: images}, false, nil, nil},
		{"the leader listed still", fakeJob{counts: []int{2, 0}, pids: []int{fakeLeader, host}, parents: map[int]int{fakeLeader: fakeCaller, host: fakeLeader}, images: images}, false, [][]int{{host}}, nil},
		{"a host that ends within the wait", fakeJob{counts: []int{1, 0}, pids: []int{host}, parents: hostOf, images: images}, false, [][]int{{host}}, nil},
		{"a count that lags a listing of the leader alone", fakeJob{counts: []int{1, 1}, pids: []int{fakeLeader}, parents: map[int]int{fakeLeader: fakeCaller}, images: images}, false, nil, nil},
		{"a count that lags an empty listing until both are read again", fakeJob{counts: []int{1, 1, 0}, pids: nil}, false, nil, nil},
		{"a count that lags the listing after the wait until both are read again", fakeJob{counts: []int{1, 2, 1}, pids: []int{host}, parents: hostOf, images: images, over: map[int]bool{host: true}}, false, [][]int{{host}}, nil},
		{"a count that lags a host's wait", fakeJob{counts: []int{2, 1}, pids: []int{fakeLeader, host}, after: []int{fakeLeader}, parents: map[int]int{fakeLeader: fakeCaller, host: fakeLeader}, images: images}, false, [][]int{{host}}, nil},
		{"a host still there after the wait", fakeJob{counts: []int{1, 1}, pids: []int{host}, parents: hostOf, images: images}, true, [][]int{{host}}, []HeldProcess{hostHeld}},
		{"a host that has ended, listed still after a count that lags", fakeJob{counts: []int{1, 1}, pids: []int{host}, parents: hostOf, images: images, over: map[int]bool{host: true}}, false, [][]int{{host}}, nil},
		{"the leader and a host that has ended, listed still after a count that lags", fakeJob{counts: []int{2, 2}, pids: []int{fakeLeader, host}, parents: map[int]int{fakeLeader: fakeCaller, host: fakeLeader}, images: images, over: map[int]bool{host: true}}, false, [][]int{{host}}, nil},
		{"a host that has ended and one still there", fakeJob{counts: []int{2, 2}, pids: []int{host, host2}, parents: map[int]int{host: fakeLeader, host2: fakeLeader}, images: images, over: map[int]bool{host: true}}, true, [][]int{{host, host2}}, []HeldProcess{{Pid: host2, Image: conhost, Parent: fakeLeader, Why: HeldNotEnded}}},
		{"a host that ends only once the listing after the wait has been read", fakeJob{counts: []int{1, 1}, pids: []int{host}, parents: hostOf, images: images, overLate: map[int]bool{host: true}}, true, [][]int{{host}}, []HeldProcess{hostHeld}},
		{"a host that has ended and a process listed only after the wait", fakeJob{counts: []int{1, 2}, pids: []int{host}, after: []int{host, late}, parents: hostOf, images: images, over: map[int]bool{host: true}}, true, [][]int{{host}}, []HeldProcess{{Pid: late, Why: HeldNotNamed}}},
		{"a host gone and one still there", fakeJob{counts: []int{2, 1}, pids: []int{gone, host}, after: []int{host}, parents: map[int]int{gone: fakeLeader, host: fakeLeader}, images: images}, true, [][]int{{host}}, []HeldProcess{hostHeld}},
		{"a process listed only after the wait", fakeJob{counts: []int{1, 2}, pids: []int{host}, after: []int{fakeLeader, host, late}, parents: hostOf, images: images}, true, [][]int{{host}}, []HeldProcess{hostHeld, {Pid: late, Why: HeldNotNamed}}},
		{"a worker of the program", fakeJob{counts: []int{2, 0}, pids: []int{host, other}, parents: map[int]int{host: fakeLeader, other: fakeLeader}, images: images}, true, nil, []HeldProcess{{Pid: other, Image: worker, Parent: fakeLeader, Why: HeldNotNamed}}},
		{"a host whose parent is outside the job", fakeJob{counts: []int{1, 0}, pids: []int{host}, parents: map[int]int{host: fakeCaller}, images: images}, true, nil, []HeldProcess{{Pid: host, Image: conhost, Parent: fakeCaller, Why: HeldNotNamed}}},
		{"a host whose parent is outside the job, gone at its opening", fakeJob{counts: []int{1, 0}, pids: []int{gone}, parents: map[int]int{gone: fakeCaller}, images: images}, true, nil, []HeldProcess{{Pid: gone, Parent: fakeCaller, Why: HeldNotNamed}}},
		{"a worker the count holds before the first listing shows it", fakeJob{counts: []int{2, 2, 0}, pids: []int{host}, after: []int{host, other}, parents: map[int]int{host: fakeLeader, other: fakeLeader}, images: images}, true, nil, []HeldProcess{{Pid: other, Image: worker, Parent: fakeLeader, Why: HeldNotNamed}}},
		{"a process the count holds before the listing after the wait shows it", fakeJob{counts: []int{1, 2}, pids: []int{host}, after: []int{host}, catch: []int{host, late}, parents: hostOf, images: images, over: map[int]bool{host: true}}, true, [][]int{{host}}, []HeldProcess{{Pid: late, Why: HeldNotNamed}}},
		{"a count above an empty listing to the last read", fakeJob{counts: []int{1}, pids: nil}, true, nil, unread},
		{"a count above the first listing to the last read", fakeJob{counts: []int{3}, pids: []int{fakeLeader, host}, parents: map[int]int{fakeLeader: fakeCaller, host: fakeLeader}, images: images}, true, nil, []HeldProcess{{Pid: host, Parent: fakeLeader, Why: HeldNotNamed}, {Why: HeldUnread}}},
		{"a count above the listing after the wait to the last read", fakeJob{counts: []int{1, 2}, pids: []int{host}, parents: hostOf, images: images, over: map[int]bool{host: true}}, true, [][]int{{host}}, unread},
		{"a count above the listing after the wait to the last read, a host there", fakeJob{counts: []int{2, 3}, pids: []int{host, host2}, parents: map[int]int{host: fakeLeader, host2: fakeLeader}, images: images, over: map[int]bool{host: true}}, true, [][]int{{host, host2}}, []HeldProcess{{Pid: host2, Image: conhost, Parent: fakeLeader, Why: HeldNotEnded}, {Why: HeldUnread}}},
		{"a count that fails", fakeJob{countErr: errors.New("no count")}, true, nil, unread},
		{"a listing that fails", fakeJob{counts: []int{1, 0}, listErr: errors.New("no listing")}, true, nil, unread},
		{"a snapshot that fails", fakeJob{counts: []int{1, 0}, pids: []int{host}, snapErr: errors.New("no snapshot")}, true, nil, unread},
		{"a wait that fails", fakeJob{counts: []int{1, 0}, pids: []int{host}, parents: hostOf, images: images, waitErr: errors.New("no wait")}, true, [][]int{{host}}, unread},
		{"a listing after the wait that fails", fakeJob{counts: []int{1, 1}, pids: []int{host}, afterErr: errors.New("no listing"), parents: hostOf, images: images}, true, [][]int{{host}}, unread},
		{"images that fill Held's cap", fakeJob{counts: []int{2, 0}, pids: []int{full, other}, parents: map[int]int{full: fakeLeader, other: fakeLeader}, images: images}, true, nil, []HeldProcess{{Pid: full, Image: fullImage, Parent: fakeLeader, Why: HeldNotNamed}, {Pid: other, Image: worker, Parent: fakeLeader, Why: HeldNotNamed}}},
		{"images past Held's cap", fakeJob{counts: []int{3, 0}, pids: []int{long, accent, other}, parents: map[int]int{long: fakeLeader, accent: fakeLeader, other: fakeLeader}, images: images}, true, nil, []HeldProcess{{Pid: long, Image: longImage, Parent: fakeLeader, Why: HeldNotNamed}, {Pid: accent, Image: `C:\`, Cut: true, Parent: fakeLeader, Why: HeldNotNamed}, {Pid: other, Cut: true, Parent: fakeLeader, Why: HeldNotNamed}}},
		{"more processes than one wait takes", fakeJob{counts: []int{len(many), 0}, pids: many, parents: manyParents, images: images}, true, nil, manyHeld},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			job := row.job
			got, held := job.view().left(fakeLeader)
			if got != row.want {
				t.Errorf("Left %v, want %v", got, row.want)
			}
			if !slices.Equal(held, row.held) || (held == nil) != (row.held == nil) {
				t.Errorf("held %+v, want %+v", held, row.held)
			}
			if !slices.EqualFunc(job.waited, row.waits, slices.Equal) {
				t.Errorf("waited for %v, want %v", job.waited, row.waits)
			}
			slices.Sort(job.opened)
			slices.Sort(job.closed)
			if !slices.Equal(job.opened, job.closed) {
				t.Errorf("opened %v, closed %v, want each opened closed", job.opened, job.closed)
			}
			if job.shut {
				t.Errorf("a listing after the wait was read with a host's handle closed, want each open until it is read")
			}
			if job.lists > 2*listingReads || job.pauses > 2*(listingReads-1) {
				t.Errorf("the listing read %d times, %d pauses, want at most %d reads of it each side of the wait", job.lists, job.pauses, listingReads)
			}
		})
	}
}
