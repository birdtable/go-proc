package proc

import (
	"os"
	"testing"
)

// TestALeadersPidStaysTheOneItWasStartedWith: Leader.Pid gives the same pid after Release, and after
// a Wait that reaped, as it gave while the Leader held the leader. Each leader exits by itself, and
// this row sends no signal to either pid: once the leader is reaped or released it may be another
// process's.
//
// What it costs when this fails: Pid is -1 after Release, as an *os.Process's is on Unix, and a caller
// that hands it to kill(2) ends every process it may signal.
func TestALeadersPidStaysTheOneItWasStartedWith(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		name string
		end  func(*Leader) error
	}{
		{"Release", (*Leader).Release},
		{"Wait", func(l *Leader) error { _, err := l.Wait(); return err }},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "exit-code", "0"}})
			if err != nil {
				t.Fatal(err)
			}
			started := tree.Leader.Pid()
			if started < 2 {
				t.Errorf("Pid of a started leader is %d, want a process's", started)
			}
			if err := r.end(tree.Leader); err != nil {
				t.Errorf("%s: %v", r.name, err)
			}
			if got := tree.Leader.Pid(); got != started {
				t.Errorf("Pid after %s is %d, want %d, the leader's own", r.name, got, started)
			}
		})
	}
}
