package proc

import (
	"os"
	"testing"
)

// TestSamplingListsNothingFromAFolderThatIsNoProcMount: the sampling's list of the system's
// processes is read below the proc mount procOwn checks: a folder that is no proc mount lists
// nothing, and the proc mount lists this process with its parent, and as its own responsible
// process whether that is asked or not: Linux has none.
//
// What it costs when this fails: a /proc that a container's runtime mounted over, or another pid
// namespace's, gives a run's memory set processes that are none of the run's, whose pids name
// other processes than the ones whose figures are then read; or a set holds processes by a
// responsible process Linux never gave.
func TestSamplingListsNothingFromAFolderThatIsNoProcMount(t *testing.T) {
	t.Parallel()
	if got := listProcesses(procFS{dir: t.TempDir()}, false); got != nil {
		t.Errorf("listProcesses of a folder that is no proc mount = %d processes, want none", len(got))
	}
	for _, asked := range []bool{false, true} {
		got := listProcesses(procFS{dir: procMount}, asked)
		if e, ok := got[os.Getpid()]; !ok || e.parent != os.Getppid() || e.responsible != os.Getpid() {
			t.Errorf("listProcesses of %s, asked %v, holds this process (%d) as %+v, %v; want its parent %d and itself", procMount, asked, os.Getpid(), e, ok, os.Getppid())
		}
	}
}
