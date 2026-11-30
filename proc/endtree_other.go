//go:build unix && !linux && !darwin

package proc

// processEntry reads nothing here: no start time is read on this Unix, so EndTree refuses first.
func processEntry(procRoot, int) (tabEntry, error) { return tabEntry{}, errNoTreeID }

// processTable reads nothing here, as processEntry.
func processTable(procRoot) (map[int]tabEntry, error) { return nil, errNoTreeID }

// runCgroupsEnder ends no container here: a process is in no cgroup to end whole.
func runCgroupsEnder(procRoot) func(map[int]uint64) error { return nil }
