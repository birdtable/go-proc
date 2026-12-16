package proc

import (
	"encoding/binary"
	"testing"
	"unsafe"
)

// processList is a buffer laid out as SystemProcessInformation's: an entry for each pid, with the
// thread switch counts given, each entry's next offset to the one after, the last's 0.
func processList(entries map[uint64][]uint32, order []uint64) []byte {
	var buf []byte
	for i, pid := range order {
		threads := entries[pid]
		e := make([]byte, processEntrySize+len(threads)*threadEntrySize)
		if i < len(order)-1 {
			binary.LittleEndian.PutUint32(e, uint32(len(e))) //nolint:gosec // G115: a test entry of a few hundred bytes
		}
		binary.LittleEndian.PutUint32(e[threadsOffset:], uint32(len(threads))) //nolint:gosec // G115: a few threads
		if unsafe.Sizeof(uintptr(0)) == 8 {
			binary.LittleEndian.PutUint64(e[pidOffset:], pid)
		} else {
			binary.LittleEndian.PutUint32(e[pidOffset:], uint32(pid)) //nolint:gosec // G115: a test pid
		}
		for j, n := range threads {
			binary.LittleEndian.PutUint32(e[processEntrySize+j*threadEntrySize+switchesOffset:], n)
		}
		buf = append(buf, e...)
	}
	return buf
}

// TestSwitchesInSumsAProcesssThreadsAndRefusesAListThatRunsPastItsBuffer: switchesIn of a list of
// three entries sums the switches of each thread of the pid's entry alone, the last entry's
// included, and gives found false for a pid none has. A list whose pid's threads run past the
// buffer, whose entry is cut short, or whose next offset points inside its own entry is an error,
// never a sum of what was there.
//
// What it costs when this fails: a caller on Windows reads another process's switches, a share of
// its own, or bytes past the list as a count.
func TestSwitchesInSumsAProcesssThreadsAndRefusesAListThatRunsPastItsBuffer(t *testing.T) {
	t.Parallel()
	order := []uint64{4, 812, 9000}
	buf := processList(map[uint64][]uint32{4: {5, 6}, 812: {100, 20, 3}, 9000: {7}}, order)
	for pid, want := range map[uint64]uint64{4: 11, 812: 123, 9000: 7} {
		if n, found, err := switchesIn(buf, pid); err != nil || !found || n != want {
			t.Errorf("switchesIn(the list, %d) = %d, %v, %v, want %d, true and no error", pid, n, found, err, want)
		}
	}
	if n, found, err := switchesIn(buf, 77); err != nil || found || n != 0 {
		t.Errorf("switchesIn(the list, a pid none has) = %d, %v, %v, want 0, false and no error", n, found, err)
	}
	cut := buf[:len(buf)-threadEntrySize/2]
	inside := processList(map[uint64][]uint32{4: {5}, 812: {1}}, []uint64{4, 812})
	binary.LittleEndian.PutUint32(inside, 8)
	for name, c := range map[string]struct {
		buf []byte
		pid uint64
	}{
		"threads past the end": {cut, 9000},
		"an entry cut short":   {buf[:processEntrySize/2], 4},
		"a next inside":        {inside, 812},
	} {
		if n, found, err := switchesIn(c.buf, c.pid); err == nil || found || n != 0 {
			t.Errorf("switchesIn(%s, %d) = %d, %v, %v, want 0, false and an error", name, c.pid, n, found, err)
		}
	}
}
