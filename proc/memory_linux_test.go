package proc

import (
	"os"
	"testing"
)

// TestSamplingListsNothingFromAFolderThatIsNoProcMount: the sampling's list of the system's
// processes is read below the proc mount procOwn checks: a folder that is no proc mount lists
// nothing, and the proc mount lists this process with its parent.
//
// What it costs when this fails: a /proc that a container's runtime mounted over, or another pid
// namespace's, gives a run's memory set processes that are none of the run's, whose pids name
// other processes than the ones whose figures are then read.
func TestSamplingListsNothingFromAFolderThatIsNoProcMount(t *testing.T) {
	t.Parallel()
	if got := listProcesses(procFS{dir: t.TempDir()}, false); got != nil {
		t.Errorf("listProcesses of a folder that is no proc mount = %d processes, want none", len(got))
	}
	got := listProcesses(procFS{dir: procMount}, false)
	if e, ok := got[os.Getpid()]; !ok || e.parent != os.Getppid() || e.responsible != os.Getpid() {
		t.Errorf("listProcesses of %s holds this process (%d) as %+v, %v; want its parent %d and itself", procMount, os.Getpid(), e, ok, os.Getppid())
	}
}
