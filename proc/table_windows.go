package proc

import (
	"errors"
	"fmt"
	"maps"
	"time"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the table is a Toolhelp snapshot, each process's times and working set kernel32's calls, and a child's parent ntdll's, in x/sys alone
)

// tableHere is whether StartOf and Table read this system's process table, and footprintHere the
// figure Footprint gives.
const (
	tableHere     = true
	footprintHere = FootprintPrivate
)

// startOf is pid's creation time, by GetProcessTimes. A process that has exited, though a handle to
// it is still open, is no process.
func startOf(pid int) (Born, error) {
	o, state := readHandle(uint32(pid)) //nolint:gosec // G115: StartOf took a pid of 1 or more
	switch state {
	case figureGone:
		return Born{}, errNoProcess
	case figureUnread:
		return Born{}, fmt.Errorf("proc: Windows would not open process %d", pid)
	case figureRead:
	}
	return o.born, nil
}

// table is Table: the processes eachProcess walks, each opened for its times and its working set.
// pid 0, the idle process, is no process here.
func table() (map[int]Proc, error) {
	return tableWhere(func(int, int) bool { return true }, readHandle)
}

// tableNear is what SelfAndChildren keeps its processes from: self and each process whose parent's
// pid is self's, no other opened, less those withoutStrangers and withoutOlder take out. A child's
// parent is read from the handle its start is read from, so both are of one process.
func tableNear(self int) (map[int]Proc, error) {
	parents := map[int]uintptr{}
	procs, err := tableWhere(
		func(pid, ppid int) bool { return pid == self || ppid == self },
		func(pid uint32) (o handleRead, state figureState) {
			state = onLive(pid, func(h windows.Handle) (read figureState) {
				if int(pid) != self {
					parents[int(pid)] = handleParent(h)
				}
				o, read = readOpen(h)
				return read
			})
			return o, state
		})
	if err != nil {
		return nil, err
	}
	return withoutOlder(withoutStrangers(procs, parents, self), self)
}

// withoutStrangers is procs with each process but self taken out whose parent, as its own handle
// gave it in parents, is not self, or was not read. The snapshot's word is not enough: a child can end
// after it, and Windows give its pid to another process before that pid is opened.
func withoutStrangers(procs map[int]Proc, parents map[int]uintptr, self int) map[int]Proc {
	maps.DeleteFunc(procs, func(pid int, _ Proc) bool { return pid != self && parents[pid] != uintptr(self) })
	return procs
}

// handleParent is the pid of the parent of the process h opens, by NtQueryInformationProcess's
// ProcessBasicInformation, and 0, which is no parent's here, where Windows won't say. The answer is
// read as six words, as PROCESS_BASIC_INFORMATION is on 32 and 64 bits, the parent's pid the last:
// x/sys's struct holds an address of the other process as a Go pointer, which the garbage collector
// may take for one of its own.
func handleParent(h windows.Handle) uintptr {
	var info [6]uintptr
	if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil { //nolint:gosec // G103: the call fills the words of the struct Windows defines, by their address and size
		return 0
	}
	return info[5]
}

// withoutOlder is procs with each process but self taken out that started before self, or whose start
// was not read. Windows keeps a parent's pid past that parent's end, so a process that names self's
// pid is self's child only where it started after self. Self's own start not read is an error.
func withoutOlder(procs map[int]Proc, self int) (map[int]Proc, error) {
	me, ok := procs[self]
	if !ok || me.Born == (Born{}) {
		return nil, fmt.Errorf("proc: Windows did not say when this process, %d, started", self)
	}
	maps.DeleteFunc(procs, func(pid int, p Proc) bool {
		return pid != self && (p.Born == (Born{}) || p.Born.count < me.Born.count)
	})
	return procs, nil
}

// tableWhere is Table of the processes want takes, by pid and parent's pid, each opened and read by
// read: no other is opened.
func tableWhere(want func(pid, ppid int) bool, read func(pid uint32) (handleRead, figureState)) (map[int]Proc, error) {
	procs := map[int]Proc{}
	err := eachProcess(func(e *windows.ProcessEntry32) {
		if e.ProcessID == 0 || !want(int(e.ProcessID), int(e.ParentProcessID)) {
			return
		}
		p := Proc{PID: int(e.ProcessID), PPID: int(e.ParentProcessID), Name: windows.UTF16ToString(e.ExeFile[:])}
		switch o, state := read(e.ProcessID); state {
		case figureGone:
			return
		case figureRead:
			p.Born, p.Resident, p.ResidentRead, p.CPU, p.CPURead = o.born, o.resident, o.residentRead, o.cpu, true
		case figureUnread:
		}
		procs[p.PID] = p
	})
	if err != nil {
		return nil, fmt.Errorf("proc: reading the Toolhelp snapshot: %w", err)
	}
	return procs, nil
}

// eachProcess hands each to every process one Toolhelp snapshot of the system lists, and gives the
// error that ended the walk before its last process, or closing the snapshot gave. It is the one
// listing of the system's processes here: Table, the ending (processTable), the sampling through
// it, and parentsOf each walk it.
func eachProcess(each func(*windows.ProcessEntry32)) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		each(&e)
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		err = nil
	}
	return errors.Join(err, windows.CloseHandle(snap))
}

// handleRead is what one handle to a process gives: its creation time, its working set and whether
// that was read, and its user and kernel time.
type handleRead struct {
	born         Born
	resident     int64
	residentRead bool
	cpu          time.Duration
}

// readHandle reads pid by onLive, and says whether it was read, has exited, or would not open.
func readHandle(pid uint32) (o handleRead, state figureState) {
	state = onLive(pid, func(h windows.Handle) (read figureState) {
		o, read = readOpen(h)
		return read
	})
	return o, state
}

// readOpen is what h, a process's open handle, gives, and figureUnread where it gives no times.
func readOpen(h windows.Handle) (handleRead, figureState) {
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return handleRead{}, figureUnread
	}
	o := handleRead{
		born: Born{count: uint64(created.Nanoseconds() / 100), unit: 100 * time.Nanosecond}, //nolint:gosec // G115: a creation time after 1970
		cpu:  time.Duration(filetimeCount(kernel)+filetimeCount(user)) * 100,
	}
	if m, ok := countersOf(h); ok {
		o.resident, o.residentRead = int64(m.workingSet), true //nolint:gosec // G115: a working set is far below 2^63 bytes
	}
	return o, figureRead
}

// filetimeCount is f as a count of 100 ns: a span's, or a time's from 1601, as creation reads it.
func filetimeCount(f windows.Filetime) int64 {
	return int64(f.HighDateTime)<<32 | int64(f.LowDateTime)
}

// openPid is OpenProcess of pid, as StartOf, Table, Attach and WatchExits open a process. Windows
// takes a pid's low two bits for none, so pid+1 to pid+3 open pid's process: a handle whose own pid
// is another is closed, and the pid is one no process has, ERROR_INVALID_PARAMETER as OpenProcess
// gives it.
func openPid(access uint32, inherit bool, pid uint32) (windows.Handle, error) {
	h, err := windows.OpenProcess(access, inherit, pid)
	if err != nil {
		return 0, fmt.Errorf("OpenProcess: %w", err)
	}
	got, err := windows.GetProcessId(h)
	if err == nil && got == pid {
		return h, nil
	} else if err == nil {
		err = windows.ERROR_INVALID_PARAMETER
	}
	return 0, errors.Join(fmt.Errorf("the pid of process %d's handle: %w", pid, err), windows.CloseHandle(h))
}
