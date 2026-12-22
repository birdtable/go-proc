//go:build windows

package proc

import (
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the row makes and closes the job its starter runs in, which package os does not name
)

// TestATreeThatLeftItsStartersJobsEndsWithTheStarterWhereAsked: a starter in a job that allows
// breakaway starts a tree with Breakaway and EndWithParent. The starter is killed, its job held open,
// and the tree's leader and grandchild are gone within goneWithin. A tree with Breakaway alone runs on
// after its starter is killed, and after that job, which ends all it holds, is closed: it had left.
//
// What it costs when this fails: a worker's session host, started to outlive the worker's run but not
// the worker, is in no job and nobody's to end once the worker is killed.
func TestATreeThatLeftItsStartersJobsEndsWithTheStarterWhereAsked(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	for _, c := range []struct {
		how  string
		ends bool
	}{{"leaves", true}, {"leaves-loose", false}} {
		t.Run(c.how, func(t *testing.T) {
			t.Parallel()
			job, err := killingJob("the starter's job", true)
			if err != nil {
				t.Fatal(err)
			}
			open := true
			closeJob := func() {
				if open {
					open = false
					if err := windows.CloseHandle(job); err != nil {
						t.Errorf("closing the starter's job: %v", err)
					}
				}
			}
			t.Cleanup(closeJob)
			s := startsTree(t, c.how, func(p *process) error { return startInJob(p, job) })
			s.kill(t)
			if c.ends {
				goneBy(t, s.leader)
				goneBy(t, s.grandchild)
				return
			}
			closeJob()
			stillRun(t, "once the starter was killed and its job closed", s.leader, s.grandchild)
		})
	}
}
