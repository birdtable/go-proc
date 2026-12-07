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
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)) //nolint:gosec // G115: hold keeps pid within 1 and math.MaxInt32
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil, fmt.Errorf("awake: pid %d: %w", pid, proc.ErrNoProcess)
	}
	if err != nil {
		return nil, fmt.Errorf("awake: pid %d: OpenProcess: %w", pid, err)
	}
	req, err := request(program() + " holds the machine awake while pid " + strconv.Itoa(pid) + " runs")
	if err != nil {
		_ = windows.CloseHandle(p)
		return nil, err
	}
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = drop(req)
		_ = windows.CloseHandle(p)
		return nil, fmt.Errorf("awake: CreateEvent: %w", err)
	}
	var mu sync.Mutex
	closed := false
	h := newHolding(func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			_ = windows.SetEvent(ev)
		}
	})
	go func() {
		defer close(h.done)
		w, err := windows.WaitForMultipleObjects([]windows.Handle{p, ev}, false, windows.INFINITE)
		if err != nil || (w != waitProcess && w != waitEnd) {
			h.err = fmt.Errorf("awake: the wait on pid %d gave %#x: %w", pid, w, err)
		}
		if e := drop(req); e != nil && h.err == nil {
			h.err = e
		}
		mu.Lock()
		closed = true
		_ = windows.CloseHandle(ev)
		mu.Unlock()
		_ = windows.CloseHandle(p)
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
		_ = windows.CloseHandle(req)
		return 0, fmt.Errorf("awake: PowerSetRequest: %w", callErr)
	}
	return req, nil
}

// drop clears req's request and closes it.
func drop(req windows.Handle) error {
	ok, _, callErr := kernel32().NewProc("PowerClearRequest").Call(uintptr(req), powerSystemRequired)
	if e := windows.CloseHandle(req); ok != 0 && e != nil {
		return fmt.Errorf("awake: the power request's CloseHandle: %w", e)
	}
	if ok == 0 {
		return fmt.Errorf("awake: PowerClearRequest: %w", callErr)
	}
	return nil
}
