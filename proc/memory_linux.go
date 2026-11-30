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

// listProcesses is every process /proc lists, by pid, with its parent from its stat: none where
// /proc cannot be read. A process gone before its stat is read is left out.
func listProcesses(bool) map[int]procEntry {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	procs := make(map[int]procEntry, len(ents))
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		// The name, in parentheses, may hold any byte; the state and the parent follow its last ")".
		i := bytes.LastIndexByte(b, ')')
		if err != nil || i < 0 {
			continue
		}
		f := bytes.Fields(b[i+1:])
		if len(f) < 2 {
			continue
		}
		if parent, err := strconv.Atoi(string(f[1])); err == nil {
			procs[pid] = procEntry{parent: parent, responsible: pid}
		}
	}
	return procs
}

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
