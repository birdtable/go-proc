package proc

import (
	"os"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a test hands its helper a pipe as an inherited handle, which x/sys marks so
)

// foreStopped is the End of a Foreground program a Stop ended here: the job's end, an exit with code
// 1. foreUnsupported is whether this system refuses a Forward, a Left or a Grace.
const (
	foreStopped     = EndExited
	foreUnsupported = true
)

// foreControl hands w to c as a handle it inherits, which Windows passes on only so (os/exec has no
// ExtraFiles here), and gives the handle's number, which the fore helper opens it by. A process the
// helper starts in turn is handed only its own list of handles, so not this one.
func foreControl(t *testing.T, c *process, w *os.File) string {
	t.Helper()
	h := windows.Handle(w.Fd())
	if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		t.Fatal(err)
	}
	c.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(h)}}
	return strconv.FormatUint(uint64(h), 10)
}
