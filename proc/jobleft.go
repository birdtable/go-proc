package proc

import (
	"errors"
	"slices"
	"unicode/utf8"
)

// maxWaitObjects is MAXIMUM_WAIT_OBJECTS of winnt.h: the most handles WaitForMultipleObjects takes.
const maxWaitObjects = 64

// heldImagesMax is the most bytes of image Result.Held carries, its entries' images in all.
const heldImagesMax = 4096

// errNoConsoleHost is a process of the job whose image is not the system's console host.
var errNoConsoleHost = errors.New("proc: the process is not the system's console host")

// errGone is a process that ended between the job's listing and its opening.
var errGone = errors.New("proc: the process has ended")

// listingReads is the most reads of the job's listing jobView makes while it holds fewer processes
// than the count read just before it says are active, the count read again before each: Windows
// may count a process milliseconds before its listing shows it, and hold one that has ended in its
// count for as long. A listing still short at the last read leaves Left true.
const listingReads = 50

// jobView is what jobLeft reads of a Windows job, by calls a test of the package stands in for, H
// being a handle to a process. Each read is its own instant: a process the count saw may be gone by
// the listing, the snapshot of parents or the opening, which ends no wait and counts as nothing,
// as the count read again after the wait decides; or not in the listing yet, which is read again.
type jobView[H any] struct {
	// live is the job's count of active processes.
	live func() (int, error)
	// listed is the pids of the job's processes.
	listed func() ([]int, error)
	// parents is the parent of each process of the system, by its pid, as a snapshot gives it.
	parents func() (map[int]int, error)
	// host opens process pid for its end when its image is the system's console host, by full path;
	// errNoConsoleHost when it is another, errGone when no process has the pid or it has ended. A
	// process that has begun to exit, whose image cannot be read then, is opened for its end too.
	// The string is the image it read, by full path, with or without an error, and empty where it
	// read none.
	host func(pid int) (H, string, error)
	// wait waits for each of hs to end, up to consoleHostWithin; a wait that runs out is no error.
	wait func(hs []H) error
	// ended is whether the process h, still open, names has ended: its handle says so. One whose
	// handle cannot say is not ended.
	ended func(h H) bool
	// release closes each of hs.
	release func(hs []H) error
	// pause waits between a listing that holds fewer processes than the count and the next reads.
	pause func()
}

// waited is a process of the job host opened for its end, and what was read of it, as Result.Held
// names it should it not end. over is whether its handle said it had ended once the wait for it had
// returned, read before the job's count and listing after the wait.
type waited[H any] struct {
	h    H
	held HeldProcess
	over bool
}

// handles is the handle of each of ps.
func handles[H any](ps []waited[H]) []H {
	hs := make([]H, len(ps))
	for i, o := range ps {
		hs[i] = o.h
	}
	return hs
}

// unread is Result.Held for a read that failed: one entry, which names no process.
func unread() []HeldProcess { return []HeldProcess{{Why: HeldUnread}} }

// left is whether the job holds a live process once its leader, pid leader, has been waited for:
// its count of active processes is above zero. A console host Windows started for the tree, its
// image conhost.exe of the system directory by full path and its parent the leader or a process of
// the job, ends only once the last process on its console has, which may be after the leader's wait
// returned. When such hosts alone are left, they are waited for, up to consoleHostWithin, and the
// count is read again; anything in the job then is left, a host included unless its handle said it
// had ended once the wait returned, read before the count and the listing. A count that cannot be
// read is a live process, as is a job one of whose processes is another or cannot be named, unless
// it has begun to exit, when it is waited for as a host is. Each listing is read until it holds as
// many processes as the count read just before it, by settled: a process the count holds and the
// listing does not show yet is judged once it does, and a listing still short at the bound leaves
// left true. A count still above zero whose listing, read after it and holding as many, holds no
// process but the leader is a count that lags, still holding a process that has ended: each
// process of the job that runs is in its listing, and only one that runs can start another in it,
// so none runs then, and left is false; as it is where the listing holds, beside the leader, only
// hosts whose own handles said they had ended before it was read: such a host started nothing after
// it, and what it started before is in it. A host that ends after that read of its handle is held,
// as it ran when the listing was read. The leader's pid names the leader alone in each listing, as
// its group holds a handle of it until left has read, so no process takes the pid.
//
// held is what the job held when left was decided, as Result.Held gives it, and nil when left is
// false: each process not named, by hostsAlone; else each process a listing read after the wait
// holds, by stillHeld; or one HeldUnread entry for a count, listing, snapshot or wait that failed,
// alone or after what a listing still short at the bound holds. Its images are held to
// heldImagesMax in all, by capImages.
func (j jobView[H]) left(leader int) (left bool, held []HeldProcess) {
	n, err := j.live()
	if err != nil {
		return true, unread()
	}
	if n == 0 {
		return false, nil
	}
	hosts, held, err := j.hostsAlone(leader, n)
	switch {
	case len(held) > 0:
		return true, capImages(held)
	case err != nil:
		return true, unread()
	}
	held, err = j.afterWait(leader, hosts)
	if len(hosts) > 0 {
		err = errors.Join(err, j.release(handles(hosts)))
	}
	switch {
	case err != nil:
		return true, unread()
	case len(held) == 0:
		return false, nil
	}
	return true, capImages(held)
}

// afterWait waits for hosts, reads whether each has ended, by its own handle, then the count again
// and, while it is above zero, what the job still holds, by stillHeld. The hosts' handles are open
// through each read, so the pid of each names that host alone in the listing, ended or not: Windows
// reuses no pid while a handle of its process is open. A wait or a count that fails is the error.
func (j jobView[H]) afterWait(leader int, hosts []waited[H]) ([]HeldProcess, error) {
	if len(hosts) > 0 {
		if err := j.wait(handles(hosts)); err != nil {
			return nil, err
		}
	}
	for i := range hosts {
		hosts[i].over = j.ended(hosts[i].h)
	}
	n, err := j.live()
	if err != nil || n == 0 {
		return nil, err
	}
	return j.stillHeld(leader, hosts, n), nil
}

// settled is the job's listing once it holds as many processes as count, the job's count read just
// before it, says are active: while it holds fewer, the count and then the listing are read again,
// a pause apart, up to listingReads listings in all. short is a listing that still holds fewer at
// the last of them; a count read again that is zero is an empty job, and nil. A count or a listing
// that fails is the error.
func (j jobView[H]) settled(count int) (pids []int, short bool, err error) {
	for read := 1; ; read++ {
		if pids, err = j.listed(); err != nil {
			return nil, false, err
		}
		if len(pids) >= count {
			return pids, false, nil
		}
		if read == listingReads {
			return pids, true, nil
		}
		j.pause()
		if count, err = j.live(); err != nil || count == 0 {
			return nil, false, err
		}
	}
}

// capImages holds held's images to heldImagesMax bytes in all, in its order: the image that would
// pass it is cut at the last character's start that fits, and each non-empty one after it is
// emptied, each marked Cut. The image is the tree's text, so this is what of it reaches the caller.
func capImages(held []HeldProcess) []HeldProcess {
	room := heldImagesMax
	for i, p := range held {
		if len(p.Image) <= room {
			room -= len(p.Image)
			continue
		}
		n := room
		for n > 0 && !utf8.RuneStart(p.Image[n]) {
			n--
		}
		held[i].Image, held[i].Cut, room = p.Image[:n], true, 0
	}
	return held
}

// hostsAlone opens each process of the job, for its end, when every one is a console host Windows
// started for the tree: none more than WaitForMultipleObjects takes, its parent the leader or a
// process of the job, and its image conhost.exe of the system directory by full path. A name alone
// is not enough, as a program may give its worker that name. The leader, which has been waited for,
// and a process gone since the listing, are not waited for: the count read again sees either if it
// is still live. The listing is the one settled gives for count, the job's count read before it. A
// count read again, a listing or a snapshot that fails is an error.
//
// When one is not a host, or cannot be read, held names each such process, HeldNotNamed, with the
// parent the snapshot gave and the image host read, and nothing is held open, a close that fails
// the error: a host is named only once it has been waited for. With more processes than one wait takes, held is every one but
// the leader, none opened, so no image is read; no more entries than the listing holds. So it is
// with a listing still short at settled's bound, and one HeldUnread entry after them, for what the
// count held that no listing showed.
func (j jobView[H]) hostsAlone(leader, count int) (hosts []waited[H], held []HeldProcess, err error) {
	pids, short, err := j.settled(count)
	if err != nil || (len(pids) == 0 && !short) {
		return nil, nil, err
	}
	parents, err := j.parents()
	if err != nil {
		return nil, nil, err
	}
	if short || len(pids) > maxWaitObjects {
		return nil, notWaited(leader, pids, parents, short), nil
	}
	inJob := map[int]bool{leader: true}
	for _, pid := range pids {
		inJob[pid] = true
	}
	var spare []H
	for _, pid := range pids {
		ppid, ok := parents[pid]
		if pid == leader || !ok {
			continue
		}
		outside := ppid == pid || !inJob[ppid]
		h, image, err := j.host(pid)
		p := HeldProcess{Pid: pid, Image: image, Parent: ppid, Why: HeldNotNamed}
		switch {
		case err == nil && outside:
			spare = append(spare, h)
			held = append(held, p)
		case err == nil:
			p.Why = HeldNotEnded
			hosts = append(hosts, waited[H]{h: h, held: p})
		case outside, !errors.Is(err, errGone):
			held = append(held, p)
		}
	}
	if len(held) > 0 {
		return nil, held, j.release(append(spare, handles(hosts)...))
	}
	return hosts, nil, nil
}

// notWaited is hostsAlone's held where no process is waited for: each of pids but the leader,
// HeldNotNamed with its parent, none opened, and one HeldUnread entry after them for a listing
// still short.
func notWaited(leader int, pids []int, parents map[int]int, short bool) []HeldProcess {
	var held []HeldProcess
	for _, pid := range pids {
		if pid != leader {
			held = append(held, HeldProcess{Pid: pid, Parent: parents[pid], Why: HeldNotNamed})
		}
	}
	if short {
		held = append(held, unread()...)
	}
	return held
}

// stillHeld is each process a listing read after the wait for hosts holds, their handles open, the
// leader aside, in its order: a host waited for, HeldNotEnded, with its image and parent as read
// before the wait, and any other, one the first listing did not hold, HeldNotNamed with its pid
// alone, as nothing more of it was read. A host whose own handle said it had ended before this
// listing was read, its over, is not held: its handle is signalled as it ends, and the job's count
// and listing may each still hold it for a while after, so neither says it runs. One whose handle
// said so only after is held, as it ran when the listing was read. The listing is the one settled
// gives for count, the job's count read after the wait: one still short at settled's bound is
// followed by one HeldUnread entry, for what the count held that no listing showed. A count read
// again or a listing that fails is one HeldUnread entry. No more entries than the listing holds,
// but that one.
func (j jobView[H]) stillHeld(leader int, hosts []waited[H], count int) []HeldProcess {
	pids, short, err := j.settled(count)
	if err != nil {
		return unread()
	}
	var held []HeldProcess
	for _, pid := range pids {
		if pid == leader {
			continue
		}
		p := HeldProcess{Pid: pid, Why: HeldNotNamed}
		if i := slices.IndexFunc(hosts, func(o waited[H]) bool { return o.held.Pid == pid }); i >= 0 {
			if hosts[i].over {
				continue
			}
			p = hosts[i].held
		}
		held = append(held, p)
	}
	if short {
		held = append(held, unread()...)
	}
	return held
}
