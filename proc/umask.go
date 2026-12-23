package proc

// NarrowUmask adds 022 to this process's umask, so that group and others can't write a file or a
// folder the process makes after it. It only ever takes rights: a mask that is stricter already, as
// 077, stays as it is. On Windows, which has no umask, it does nothing.
//
// It holds for the whole process, and for every child started after it, which inherits the mask.
//
// Call it once, first thing in main, before any goroutine makes a file. The one way to read a umask
// that every Unix has is to set another, so for a moment the mask is 0777: a file or a folder that
// another goroutine makes in that moment has no rights at all, for its owner neither, and keeps none.
// A child started by os/exec or this package waits for the moment to pass, and so does another call.
//
// It covers what is made after it by the mask alone: not a file that was there before, nor one whose
// mode is set by a chmod.
//
// It doesn't make a file private: group and others can still read one where the old mask let them.
func NarrowUmask() { narrowUmask() }
