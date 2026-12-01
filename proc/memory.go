package proc

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
)

// SampleFloor is the shortest Sampling.Every a run takes: each tick lists every process of the
// system and reads a figure for each of the set.
const SampleFloor = 50 * time.Millisecond

// Sampling asks Run to sample the memory of the run's process set while it runs. A zero Every
// samples nothing.
//
// The set is the program and its descendants, listed again at every tick, so a process started
// mid-run counts from the tick after it starts. On macOS it also holds every process whose
// responsible process is in the set, as an app's XPC helpers are (WebKit's WebContent, Networking
// and GPU), which launchd starts with no parent in the set; but only where the program is its own
// responsible process (Cmd.Disclaim), and never the helpers of a process that only shares its
// responsible process. Memory.Responsible says which.
//
// The figure is, on macOS, a process's physical footprint, the phys_footprint of
// proc_pid_rusage that Activity Monitor and footprint(1) show; on Linux, its proportional set
// size, Pss in /proc/<pid>/smaps_rollup; on Windows, its private working set. Another system
// refuses a Sampling.
type Sampling struct {
	// Every is the time between ticks: zero, or at least SampleFloor.
	Every time.Duration
	// Limit, in bytes, is what Memory.Over reads the peak against; zero is none.
	Limit int64
}

// MemorySample is one tick: each process of the set when it was listed, by pid. A process that
// exited between the listing and its reading is in neither Bytes nor Unread.
type MemorySample struct {
	At time.Time
	// Bytes is each figure read, by pid, and Total their sum.
	Bytes map[int]int64
	Total int64
	// Unread is each pid of the set whose figure the system would not give, which counts nothing
	// toward Total, never zero.
	Unread []int
}

// Memory is what a run's Sampling read: each tick's sample in order, the largest Total, and
// whether that passed the Limit.
type Memory struct {
	Samples []MemorySample
	Peak    int64
	Over    bool
	// Responsible is, on macOS, the program's responsible process where that is another process,
	// as for a program started from a terminal without Disclaim: the set is then the program and
	// its descendants alone, and counts no helper by its responsible process. It is zero where the
	// program is its own, and zero on every other system. It is the last answer macOS gave at a
	// tick: a tick macOS gives none at, as for a program on its way out, keeps the one before, and
	// that tick's set is taken by it. It is -1 where macOS gave none at any tick.
	Responsible int
}

var errNoSampling = notHeld{fmt.Errorf("%w: this system gives go-proc no per-process memory figure, so a run with a Sampling starts nothing here: %w", ErrRefused, errors.ErrUnsupported)}

// sampler is a run's Sampling under way: a goroutine that reads a tick every s.Every until stop.
type sampler struct {
	done     chan struct{}
	wg       sync.WaitGroup
	mem      Memory
	answered bool // whether macOS gave the root's responsible process at a tick: mem.Responsible is then its last answer
}

// samplingRefused is why s is not a Sampling this system takes, or nil.
func samplingRefused(s Sampling) error {
	switch {
	case s.Every == 0:
		return nil
	case !memoryReads:
		return errNoSampling
	case s.Every < SampleFloor:
		return fmt.Errorf("%w: a Sampling's Every of %v is under SampleFloor, %v", errRefused, s.Every, SampleFloor)
	case s.Limit < 0:
		return fmt.Errorf("%w: a Sampling's Limit of %d is negative", errRefused, s.Limit)
	}
	return nil
}

// sample starts sampling the set rooted at root, the run's program, every s.Every, its first tick at
// once, and hands each sample to ticked where that is set, a test's seam; a zero Every samples
// nothing. The Memory is stop's.
func sample(root int, s Sampling, ticked func(MemorySample)) *sampler {
	sm := &sampler{done: make(chan struct{})}
	if s.Every == 0 {
		return sm
	}
	sm.wg.Go(func() {
		tick := time.NewTicker(s.Every)
		defer tick.Stop()
		for {
			if one, ok := sm.tick(root, s.Limit); ok && ticked != nil {
				ticked(one)
			}
			select {
			case <-sm.done:
				return
			case <-tick.C:
			}
		}
	})
	return sm
}

// tick reads one sample of the set rooted at root, adds it to the Memory and gives it: none where
// root is no longer listed. The root's responsible
// process is asked at every tick, as a Disclaim run's root is first the caller's own binary, which
// becomes the program its own responsible process. A tick macOS gives no answer at keeps the last
// it gave, for Memory.Responsible and for this tick's set: a root on its way out, as one a cancel
// has signalled is until it is reaped, is still listed and gets none, and its set would otherwise
// drop the helpers it held a tick before.
func (sm *sampler) tick(root int, limit int64) (MemorySample, bool) {
	at := time.Now()
	other := responsibleOther(root)
	if other < 0 && sm.answered {
		other = sm.mem.Responsible
	}
	set := memorySet(root, other == 0)
	if len(set) == 0 {
		return MemorySample{}, false
	}
	sm.mem.Responsible = other
	sm.answered = other >= 0
	one := MemorySample{At: at, Bytes: make(map[int]int64, len(set))}
	for _, pid := range set {
		switch n, state := memoryOf(pid); state {
		case figureRead:
			one.Bytes[pid] = n
			one.Total += n
		case figureUnread:
			one.Unread = append(one.Unread, pid)
		case figureGone: // exited since the listing: in neither, as MemorySample's doc says
		}
	}
	sm.mem.Samples = append(sm.mem.Samples, one)
	sm.mem.Peak = max(sm.mem.Peak, one.Total)
	sm.mem.Over = limit > 0 && sm.mem.Peak > limit
	return one, true
}

// stop ends the sampling and gives what it read.
func (sm *sampler) stop() Memory {
	close(sm.done)
	sm.wg.Wait()
	return sm.mem
}

// figureState is what reading one process's figure gave.
type figureState int

const (
	figureRead   figureState = iota
	figureGone               // the process exited before it was read
	figureUnread             // the system would not give it
)

// memorySet is the set rooted at root, in pid order: root and every descendant of it, by the
// system's list of processes and their parents, and, where byResponsible, every process whose
// responsible process is in the set (macOS alone gives one), and so on until it grows no more. A
// root that is no longer listed gives none.
func memorySet(root int, byResponsible bool) []int {
	procs := listProcesses(procFS{dir: procMount}, byResponsible)
	set := map[int]bool{}
	if _, ok := procs[root]; ok {
		set[root] = true
	}
	for grew := len(set) > 0; grew; {
		grew = false
		for pid, p := range procs {
			if !set[pid] && (set[p.parent] || byResponsible && p.responsible != pid && set[p.responsible]) {
				set[pid], grew = true, true
			}
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// procEntry is one process of the system's list: its parent, and its responsible process where
// listProcesses was asked for it, on macOS; itself where it is its own, where macOS would not say,
// and on every other system.
type procEntry struct{ parent, responsible int }

// listProcesses is every process of the ending's read of the system (processTable), below the proc
// mount procOwn checks at proc, by pid: none where proc is refused or nothing was read, and a read
// that failed partway, as a Toolhelp snapshot may, as far as it went.
func listProcesses(proc procFS, byResponsible bool) map[int]procEntry {
	r, err := procOwn(proc)
	if err != nil {
		return nil
	}
	defer r.close()           //nolint:errcheck // a mount only read
	tab, _ := processTable(r) //nolint:errcheck // a read that failed partway is listed as far as it went
	return procsOf(tab, byResponsible, responsibleFor)
}

// procsOf is tab as the sampling lists it: each process's parent, and, where byResponsible, its
// responsible process as responsible gives it, or itself where that gives none.
func procsOf(tab map[int]tabEntry, byResponsible bool, responsible func(int) (int, bool)) map[int]procEntry {
	procs := make(map[int]procEntry, len(tab))
	for pid, e := range tab {
		one := procEntry{parent: e.ppid, responsible: pid}
		if byResponsible {
			if r, ok := responsible(pid); ok {
				one.responsible = r
			}
		}
		procs[pid] = one
	}
	return procs
}
