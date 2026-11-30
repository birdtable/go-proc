//go:build darwin || linux || windows

package proc

import (
	"context"
	"io"
	"strconv"
	"testing"
)

// hogMiB is what each child of the Sampling rows holds: far above a helper's own footprint, its
// race runtime's shadow included, so a figure at or above it is a child's.
const hogMiB = 64

// TestSamplingCountsTheProgramAndEachChildFromItsFirstTick: a program that starts one child holding
// hogMiB, and, once a sample has counted that child, a second, is sampled every SampleFloor: the
// second is in no sample before the test let it start, and in every sample from the first that
// lists it to the test's cancel, three ticks on; no figure of those is unread; the peak is at least both children's; it passes a Limit under that;
// and Responsible is zero, but on macOS, where the test binary is not its own responsible process
// and the program shares it, and names it.
//
// What it costs when this fails: a sampler that reads the program alone sizes a build by its
// driver; one that lists its set once misses every process started after; one that reads a figure
// it cannot as zero gives a total too low with nothing to say so.
func TestSamplingCountsTheProgramAndEachChildFromItsFirstTick(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stdin, said := io.Pipe()
	defer func() { _ = stdin.Close() }()
	var first, second int
	firstAt, secondAt, endAt, ticks := -1, -1, -1, 0
	// heldTicks is how many ticks past the second child's first the test lets the run go before it
	// cancels: a sample after the cancel is read as the tree is killed, and may list either child
	// or neither, so the samples the test holds to the listing end at the cancel's tick.
	const heldTicks = 3
	c := helperCmd(t, "hog-kids", strconv.Itoa(hogMiB))
	c.Stdin = stdin
	c.Memory = Sampling{Every: SampleFloor, Limit: hogMiB << 20}
	c.seam = &seams{ticked: func(s MemorySample) {
		defer func() { ticks++ }()
		var big []int
		for pid, n := range s.Bytes {
			if n >= hogMiB<<20 {
				big = append(big, pid)
			}
		}
		switch {
		case firstAt < 0 && len(big) == 1:
			first, firstAt = big[0], ticks
			if _, err := said.Write([]byte("go\n")); err != nil {
				t.Errorf("the line that starts the second child: %v", err)
				cancel()
			}
		case firstAt >= 0 && secondAt < 0 && len(big) == 2:
			second, secondAt = big[0]+big[1]-first, ticks
		case secondAt >= 0 && endAt < 0 && ticks >= secondAt+heldTicks:
			endAt = ticks
			cancel()
		}
	}}
	res, err := Run(ctx, c)
	if !endedWith(err, WhyCancelled) {
		t.Fatalf("a run the test ends once both children hold %d MiB: %v, Code %d, stderr %q, want it cancelled", hogMiB, err, res.Code, res.Stderr)
	}
	mem := res.Memory
	if firstAt < 0 || secondAt <= firstAt || endAt < secondAt+heldTicks || len(mem.Samples) <= endAt {
		t.Fatalf("the first child counted at tick %d, the second at %d, the run cancelled at %d, of %d samples; want both, the second later, and %d ticks more", firstAt, secondAt, endAt, len(mem.Samples), heldTicks)
	}
	for i, s := range mem.Samples[:endAt+1] {
		_, has := s.Bytes[second]
		if i <= firstAt && has || i >= secondAt && !has {
			t.Errorf("tick %d: the second child (%d) is listed %v; it started after tick %d and was first counted at %d", i, second, has, firstAt, secondAt)
		}
		if len(s.Unread) > 0 {
			t.Errorf("tick %d: unread %v, want every figure of the run's own processes read", i, s.Unread)
		}
	}
	if mem.Peak < 2*hogMiB<<20 || !mem.Over {
		t.Errorf("Peak %d, Over %v, want %d or more, and over a Limit of %d", mem.Peak, mem.Over, 2*hogMiB<<20, hogMiB<<20)
	}
	if (mem.Responsible == 0) == disclaimHere {
		t.Errorf("Responsible %d, want another process on macOS, and 0 elsewhere", mem.Responsible)
	}
}
