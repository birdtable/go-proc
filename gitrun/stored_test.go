package gitrun

import (
	"errors"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// TestANilStoredInEachErrRefusesStill: with nil stored in every exported error, as any package of
// the binary can, each refusal still matches the value its variable was built with; once the
// variables hold their values again, errors.Is matches each refusal by them.
//
// What it costs when this fails: `gitrun.ErrUnknownVerb = nil` anywhere in the binary makes every
// refusal match nothing, and a caller that tells a refusal from a failure by errors.Is retries one.
func TestANilStoredInEachErrRefusesStill(t *testing.T) {
	// serial: stores nil in every exported error, which the package's other tests read
	vars := []*error{&ErrProgram, &ErrBadRev, &ErrBadPath, &ErrValue, &ErrSlots, &ErrUnknownVerb, &ErrPastCap, &ErrDeadline, &ErrEscaped, &ErrHidden}
	was := make([]error, len(vars))
	for i, p := range vars {
		was[i], *p = *p, nil
	}
	t.Cleanup(func() {
		for i, p := range vars {
			*p = was[i]
		}
	})
	ended := func(why string) error {
		_, err := result(t.Context(), time.Second, proc.Result{Code: -1}, proc.Ended{Why: why})
		return err
	}
	refusals := make([]error, len(vars))
	_, refusals[0] = New("git")
	_, refusals[1] = Rev().Value("-x")
	_, refusals[2] = Path().Value("a")
	_, refusals[3] = OID().Value("a")
	_, refusals[4] = fill(revParse(), nil)
	refusals[5] = held(Verb{})
	refusals[6], refusals[7], refusals[8] = ended(proc.WhyCap), ended(proc.WhyDeadline), ended(proc.WhyEscaped)
	_, refusals[9] = parseCommits([]byte(seedCommit+" commit 3\n\n\n\x00\n"), []Value{value(t, OID(), seedCommit)})
	for i, err := range refusals {
		if err == nil || !errors.Is(err, was[i]) {
			t.Errorf("refusal %d with nil in its variable: %v, want %v as built", i, err, was[i])
		}
	}
	for i, p := range vars {
		if *p = was[i]; !errors.Is(refusals[i], *p) {
			t.Errorf("refusal %d %v does not match its variable once it holds its value again", i, refusals[i])
		}
	}
}
