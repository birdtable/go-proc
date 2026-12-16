package awake

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the power request is kernel32's, called through x/sys alone

	"github.com/birdtable/go-proc/proc"
)

// The values of winnt.h and minwinbase.h a power request takes: the version and kind of its
// REASON_CONTEXT, and the request that keeps the system from idle sleep.
const (
	reasonVersion        = 0   // POWER_REQUEST_CONTEXT_VERSION
	reasonSimpleString   = 0x1 // POWER_REQUEST_CONTEXT_SIMPLE_STRING
	powerSystemRequired  = 1   // PowerRequestSystemRequired, of POWER_REQUEST_TYPE
	waitProcess, waitEnd = windows.WAIT_OBJECT_0, windows.WAIT_OBJECT_0 + 1
)

// OutlivesCaller is whether a hold outlives a caller of Hold that exits before its pid ends,
// without a release. It is false here: the power request is the caller's own, and ends with it. A
// caller that exits before its pid reads it, and reports the machine unheld once it has exited
// where OutlivesCaller is false.
const OutlivesCaller = false

// reasonContext is minwinbase.h's REASON_CONTEXT with a simple string: its union is as wide as
// the detailed form's HMODULE, two ULONGs and a pointer, of which the string's pointer is the first.
type reasonContext struct {
	version uint32
	flags   uint32
	reason  *uint16
	_       [2]uint32 // LocalizedReasonId and ReasonStringCount of the detailed form
	_       uintptr   // ReasonStrings of the detailed form
}

// kernel32 is the DLL loaded from the system folder alone, never by the search path; x/sys wraps
// none of the power request's calls.
func kernel32() *windows.LazyDLL {
	return windows.NewLazySystemDLL("kernel32.dll")
}

// start opens pid's process for its end, makes and sets a power request that names this program
// and pid, and clears it when the process ends or the hold is ended, as hold ends it at ctx's end.
func start(_ context.Context, pid int) (*holding, error) {
	p, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // G115: hold keeps pid within 1 and math.MaxInt32
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil, fmt.Errorf("awake: pid %d: %w", pid, proc.ErrNoProcess)
	}
	if err != nil {
		return nil, fmt.Errorf("awake: pid %d: OpenProcess: %w", pid, err)
	}
	// A process that has exited is no process, though Windows opens it while any handle of it is
	// open, another process's included, and keeps its pid from any other process until then; nor is
	// a handle whose own pid is another, as pid+1 to pid+3 open pid's (OpenProcess ignores 2 bits).
	got, gerr := windows.GetProcessId(p)
	switch w, err := windows.WaitForSingleObject(p, 0); {
	case err != nil || gerr != nil:
		return nil, errors.Join(fmt.Errorf("awake: pid %d: WaitForSingleObject, GetProcessId: %w", pid, errors.Join(err, gerr)), windows.CloseHandle(p))
	case w == windows.WAIT_OBJECT_0 || got != uint32(pid): //nolint:gosec // G115: as above
		return nil, errors.Join(fmt.Errorf("awake: pid %d has exited or is pid %d's: %w", pid, got, proc.ErrNoProcess), windows.CloseHandle(p))
	}
	req, err := request(program() + " holds the machine awake while pid " + strconv.Itoa(pid) + " runs")
	if err != nil {
		return nil, errors.Join(err, windows.CloseHandle(p))
	}
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("awake: CreateEvent: %w", err), drop(req), windows.CloseHandle(p))
	}
	var mu sync.Mutex
	closed := false
	var setErr error // SetEvent's failure, under mu
	h := newHolding(func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			if err := windows.SetEvent(ev); err != nil {
				setErr = fmt.Errorf("awake: SetEvent: %w", err)
			}
		}
	})
	go func() {
		defer close(h.done)
		w, err := windows.WaitForMultipleObjects([]windows.Handle{p, ev}, false, windows.INFINITE)
		var waitErr error
		if err != nil || (w != waitProcess && w != waitEnd) {
			waitErr = fmt.Errorf("awake: the wait on pid %d gave %#x: %w", pid, w, err)
		}
		dropErr := drop(req)
		mu.Lock()
		closed = true
		evErr, set := windows.CloseHandle(ev), setErr
		mu.Unlock()
		h.err = errors.Join(waitErr, set, dropErr, evErr, windows.CloseHandle(p))
	}()
	return h, nil
}

// request makes a power request whose reason is text, and sets it to keep the system from idle sleep.
func request(text string) (windows.Handle, error) {
	s, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return 0, fmt.Errorf("awake: the reason: %w", err)
	}
	rc := reasonContext{version: reasonVersion, flags: reasonSimpleString, reason: s}
	r, _, callErr := kernel32().NewProc("PowerCreateRequest").Call(uintptr(unsafe.Pointer(&rc))) //nolint:gosec // G103: the call reads the REASON_CONTEXT Windows defines, by its address
	runtime.KeepAlive(s)
	if h := windows.Handle(r); h == windows.InvalidHandle || h == 0 {
		return 0, fmt.Errorf("awake: PowerCreateRequest: %w", callErr)
	}
	req := windows.Handle(r)
	if ok, _, callErr := kernel32().NewProc("PowerSetRequest").Call(r, powerSystemRequired); ok == 0 {
		return 0, errors.Join(fmt.Errorf("awake: PowerSetRequest: %w", callErr), windows.CloseHandle(req))
	}
	return req, nil
}

// drop clears req's request and closes it.
func drop(req windows.Handle) error {
	ok, _, callErr := kernel32().NewProc("PowerClearRequest").Call(uintptr(req), powerSystemRequired)
	var clearErr, closeErr error
	if ok == 0 {
		clearErr = fmt.Errorf("awake: PowerClearRequest: %w", callErr)
	}
	if err := windows.CloseHandle(req); err != nil {
		closeErr = fmt.Errorf("awake: the power request's CloseHandle: %w", err)
	}
	return errors.Join(clearErr, closeErr)
}
