package proc

import (
	"errors"
	"fmt"
	"slices"
	"sync"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: WatchExits holds each process by a handle that may wait on it, and waits with WaitForMultipleObjects, which syscall does not give
)

// exitGroupSize is how many process handles one wait takes: WaitForMultipleObjects takes 64
// handles at most (MAXIMUM_WAIT_OBJECTS, which x/sys does not name), and each group's first is its
// event.
const exitGroupSize = 64 - 1

// handleExits is the watch on Windows: a handle of each process watched, which may wait on it and
// query it and which no child of the caller inherits, signalled once the process has exited.
// Windows gives no pid again while a handle of its process is open. The handles are in groups of
// exitGroupSize, each waited on by one goroutine with an event that add, remove and wake set to
// make it wait again on the group as it is then, or end.
type handleExits struct {
	mu     sync.Mutex
	groups []*exitGroup
	ending bool
	exited chan int      // each pid a group's wait found exited
	stop   chan struct{} // closed by wake
	failed chan error    // a group's failed wait
	wg     sync.WaitGroup
}

// exitGroup is one group's event and its handles, by pid, guarded by handleExits' mu.
type exitGroup struct {
	event   windows.Handle
	handles map[int]windows.Handle
	dropped []windows.Handle // handles remove took out, closed by the group once its wait has returned
}

func newExitKernel() (*handleExits, error) {
	return &handleExits{exited: make(chan int), stop: make(chan struct{}), failed: make(chan error, 1)}, nil
}

func (k *handleExits) add(pid int) (bool, error) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // G115: add took a pid within 1 and math.MaxInt32
	switch {
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("proc: watching process %d for its exit: OpenProcess: %w", pid, err)
	}
	// OpenProcess takes a pid's low two bits for none, so pid+1 to pid+3 open pid's process: a
	// process whose own pid is another is not this pid's, and no process has this one.
	if got, err := windows.GetProcessId(h); err != nil || int(got) != pid {
		closeErr := windows.CloseHandle(h)
		if err != nil {
			return false, errors.Join(fmt.Errorf("proc: watching process %d for its exit: GetProcessId: %w", pid, err), closeErr)
		}
		return false, errors.Join(fmt.Errorf("proc: watching process %d for its exit: it opens process %d: %w", pid, got, errNoProcess), closeErr)
	}
	// A process that has exited is opened while any handle of it is open, another process's
	// included: it has ended, as one no handle held would be gone.
	switch w, err := windows.WaitForSingleObject(h, 0); {
	case err != nil:
		return false, errors.Join(fmt.Errorf("proc: watching process %d for its exit: WaitForSingleObject: %w", pid, err), windows.CloseHandle(h))
	case w == windows.WAIT_OBJECT_0:
		if err := windows.CloseHandle(h); err != nil {
			return true, fmt.Errorf("proc: watching process %d for its exit: CloseHandle: %w", pid, err)
		}
		return true, nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	g, err := k.room()
	if err != nil {
		return false, errors.Join(err, windows.CloseHandle(h))
	}
	g.handles[pid] = h
	return false, again(g)
}

// again sets g's event, so its wait waits again on its handles as they are now.
func again(g *exitGroup) error {
	if err := windows.SetEvent(g.event); err != nil {
		return fmt.Errorf("proc: WatchExits: SetEvent: %w", err)
	}
	return nil
}

// room is a group with room for one more handle, a new one where every group is full, mu held.
func (k *handleExits) room() (*exitGroup, error) {
	for _, g := range k.groups {
		if len(g.handles) < exitGroupSize {
			return g, nil
		}
	}
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("proc: WatchExits: CreateEvent: %w", err)
	}
	g := &exitGroup{event: ev, handles: map[int]windows.Handle{}}
	k.groups = append(k.groups, g)
	k.wg.Go(func() { k.waitGroup(g) })
	return g, nil
}

func (k *handleExits) remove(pid int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, g := range k.groups {
		if h, ok := g.handles[pid]; ok {
			delete(g.handles, pid)
			g.dropped = append(g.dropped, h)
			return again(g)
		}
	}
	return nil
}

// waitGroup waits on g's event and handles until wake, sending the pid of each handle signalled to
// exited and closing it; a failed wait is sent to failed.
func (k *handleExits) waitGroup(g *exitGroup) {
	for {
		pids, hs, ok := k.groupNow(g)
		if !ok {
			return
		}
		w, err := windows.WaitForMultipleObjects(hs, false, windows.INFINITE)
		i := int(w - windows.WAIT_OBJECT_0)
		switch {
		case err != nil || i < 0 || i >= len(hs):
			k.fail(fmt.Errorf("WaitForMultipleObjects gave %#x: %w", w, err))
			return
		case i == 0:
			continue
		}
		if !k.exitOf(g, pids[i-1], hs[i]) {
			return
		}
	}
}

// groupNow closes the handles remove took out of g, and gives g's pids, sorted, and the handles its
// wait waits on: g's event, then the handle of each pid. ok is false where the watch is ending, or
// where a close failed, which it sends to failed.
func (k *handleExits) groupNow(g *exitGroup) (pids []int, hs []windows.Handle, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := closeAll(g.dropped); err != nil {
		k.fail(fmt.Errorf("CloseHandle: %w", err))
		return nil, nil, false
	}
	g.dropped = nil
	if k.ending {
		return nil, nil, false
	}
	pids = make([]int, 0, len(g.handles))
	for pid := range g.handles {
		pids = append(pids, pid)
	}
	slices.Sort(pids)
	hs = []windows.Handle{g.event}
	for _, pid := range pids {
		hs = append(hs, g.handles[pid])
	}
	return pids, hs, true
}

// exitOf takes h, the handle of pid that g's wait found signalled, out of g, closes it and sends pid
// to exited, unless remove took it out while the wait ran. It is false where the watch is ending, or
// where the close failed, which it sends to failed.
func (k *handleExits) exitOf(g *exitGroup, pid int, h windows.Handle) bool {
	k.mu.Lock()
	held, ok := g.handles[pid]
	ok = ok && held == h
	if ok {
		delete(g.handles, pid)
	}
	k.mu.Unlock()
	if !ok {
		return true // removed while the wait ran
	}
	closeErr := windows.CloseHandle(h)
	select {
	case k.exited <- pid:
	case <-k.stop:
		return false
	}
	if closeErr != nil {
		k.fail(fmt.Errorf("CloseHandle: %w", closeErr))
		return false
	}
	return true
}

func (k *handleExits) wait() ([]int, bool, error) {
	select {
	case pid := <-k.exited:
		return []int{pid}, false, nil
	case err := <-k.failed:
		return nil, false, err
	case <-k.stop:
		return nil, true, nil
	}
}

func (k *handleExits) wake() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.ending {
		return nil
	}
	k.ending = true
	close(k.stop)
	var errs []error
	for _, g := range k.groups {
		errs = append(errs, again(g))
	}
	return errors.Join(errs...)
}

func (k *handleExits) close() error {
	if err := k.wake(); err != nil {
		return err
	}
	k.wg.Wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	var errs []error
	for _, g := range k.groups {
		errs = append(errs, closeAll(g.dropped))
		for _, h := range g.handles {
			errs = append(errs, windows.CloseHandle(h))
		}
		errs = append(errs, windows.CloseHandle(g.event))
	}
	k.groups = nil
	return errors.Join(errs...)
}

// fail hands err, a group's failed wait, to wait, where no failure is waiting there already.
func (k *handleExits) fail(err error) {
	select {
	case k.failed <- err:
	default:
	}
}

// execWindow is false: a process's handle opens while it runs, so a read that finds none is a pid
// no process has.
func execWindow(int) bool { return false }
