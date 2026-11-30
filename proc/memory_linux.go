package proc

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

// memoryReads is whether this system gives Sampling a figure, and disclaimHere whether it runs a
// Disclaim.
const (
	memoryReads  = true
	disclaimHere = false
)

// symbol is no private function: Linux has none to look up.
func symbol(string) uintptr { return 0 }

// responsibleOther is 0: Linux has no responsible process.
func responsibleOther(int) int { return 0 }

// responsibleFor gives none: Linux has no responsible process.
func responsibleFor(int) (int, bool) { return 0, false }

// memoryOf is pid's figure, the Pss of its smaps_rollup, which the kernel gives in kB. A process
// that has exited, a zombie's empty file among them, is gone; one whose file cannot be read, as
// another user's, is unread.
func memoryOf(pid int) (int64, figureState) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/smaps_rollup")
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ESRCH), err == nil && len(b) == 0:
		return 0, figureGone
	case err != nil:
		return 0, figureUnread
	}
	for line := range bytes.Lines(b) {
		f := bytes.Fields(line)
		if len(f) == 3 && string(f[0]) == "Pss:" && string(f[2]) == "kB" {
			if kb, err := strconv.ParseInt(string(f[1]), 10, 64); err == nil && kb >= 0 {
				return kb * 1024, figureRead
			}
		}
	}
	return 0, figureUnread
}
