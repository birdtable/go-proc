package proc

import (
	"errors"
	"fmt"
	"io/fs"
)

// errUmaskBits is a NarrowUmaskBy whose mask takes no right, or holds a bit that is no right.
var errUmaskBits = errors.New("proc: the mask is 0, which takes no right, or holds a bit outside 0777, and the umask was not changed")

// NarrowUmask adds 022 to this process's umask, so that group and others can't write a file or a
// folder the process makes after it. It only ever takes rights: a mask that is stricter already, as
// 077, stays as it is. On Windows, which has no umask, it does nothing.
//
// It holds for the whole process, and for every child started after it, which inherits the mask.
//
// Call it once, first thing in main, before any goroutine makes a file. The one way to read a umask
// that every Unix has is to set another, so for a moment the mask is 0777: a file or a folder that
// another goroutine makes in that moment has no rights at all, for its owner neither, and keeps none.
// A child started by os/exec or this package waits for the moment to pass, and so does another call;
// and the call waits for a start that is under way.
//
// It covers what is made after it by the mask alone: not a file that was there before, nor one whose
// mode is set by a chmod, nor one made in a folder whose ACL hands a write right down to what is made
// in it: Linux then leaves the umask out, and macOS adds the ACL's rights to the mode.
//
// It doesn't make a file private: group and others can still read one where the old mask let them.
// NarrowUmaskBy(0o077) does.
func NarrowUmask() {
	_ = narrowUmask(0o022) //nolint:errcheck // its one error is a system with no umask, where NarrowUmask does nothing, as its doc says
}

// NarrowUmaskBy takes mask's rights from every file this process, and what it starts, makes from here
// on: it adds mask to the process's umask, as NarrowUmask adds 022, and what is said there of when to
// call it and what it covers holds here too. NarrowUmaskBy(0o077) leaves group and others no right at
// all. A right the umask takes already stays taken, and none is ever given back, so a program that is
// to run with a narrower mask than this process's own is given it by a process of its own, which
// narrows its mask and then calls Replace.
//
// A mask of 0, and one with a bit outside 0777, is refused, and the umask stays as it was. On a system
// with no umask, as Windows, the error matches errors.ErrUnsupported and nothing changes.
func NarrowUmaskBy(mask fs.FileMode) error {
	if mask == 0 || mask&^fs.ModePerm != 0 {
		return fmt.Errorf("%w: %#o", errUmaskBits, uint32(mask))
	}
	return narrowUmask(int(mask))
}
