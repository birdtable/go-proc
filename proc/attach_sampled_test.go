//go:build darwin || linux || windows

package proc

import (
	"bufio"
	"context"
	"io"
	"os"
	"reflect"
	"strconv"
	"sync"
	"testing"
)

// attachedTicks is how many ticks counting both of a hog-tree's processes each sampling of the
// Attach rows reads before the test ends it.
const attachedTicks = 3

// hogTreeOf starts the hog-tree helper, each of its two processes holding hogMiB, and gives it once
// it says it is ready, with end, which ends it by a line on its stdin, once, and does not reap it.
// The test's cleanup ends it and reaps it.
func hogTreeOf(t *testing.T) (tree *process, end func()) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ready, says, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	in, feed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	tree = &process{Path: exe, Args: []string{exe, helperMode + "hog-tree", strconv.Itoa(hogMiB)}, Stdin: in, Stdout: says}
	err = startTestProcess(tree)
	_, _ = in.Close(), says.Close()
	if err != nil {
		_, _ = feed.Close(), ready.Close()
		t.Fatal(err)
	}
	var once sync.Once
	end = func() {
		once.Do(func() {
			_, _ = feed.WriteString("end\n")
			_ = feed.Close()
		})
	}
	t.Cleanup(func() {
		end()
		_, _ = tree.Wait(), ready.Close()
	})
	if line, err := bufio.NewReader(ready).ReadString('\n'); line != "ready\n" {
		t.Fatalf("hog-tree said %q, %v, want ready", line, err)
	}
	return tree, end
}

// bigOf is each pid of one whose figure is at least hogMiB.
func bigOf(one MemorySample) []int {
	var big []int
	for pid, n := range one.Bytes {
		if n >= hogMiB<<20 {
			big = append(big, pid)
		}
	}
	return big
}

// TestAnAttachedSamplerGivesWhatARunsSamplingGives: a Sampler Attach started on a hog-tree the test
// started, a program holding hogMiB and its child holding as much, gives, from its first sample
// that counts both, samples whose set is the program and its child alone, no figure unread, until
// attachedTicks of them; its Peak is the largest Total of its samples and at least both, Over is
// set past a Limit under that, and the Peak is within a third of a run's Sampling of the same
// program with the same Sampling, read the same way, whose Peak is at least both too. Two
// hog-trees do not hold the same figure: in CI's pid namespace one read a fifth above the other,
// so the two Peaks are compared no closer than a third; a Sampler that misses the child reads half
// the run's, as macOS read it, which is more than a third off.
//
// What it costs when this fails: hatch's peak --pid gives an app's peak by another figure, or
// another set, than a run of the same app gives, so the two cannot be compared; or reads the
// program alone, or misses its child.
func TestAnAttachedSamplerGivesWhatARunsSamplingGives(t *testing.T) {
	t.Parallel()
	s := Sampling{Every: SampleFloor, Limit: hogMiB << 20}
	tree, _ := hogTreeOf(t)
	root := tree.Process.Pid
	full := make(chan struct{})
	counted := 0
	a, err := attach(root, s, attachSeams{hold: holdStart, ticked: func(one MemorySample) {
		if len(bigOf(one)) == 2 {
			if counted++; counted == attachedTicks {
				close(full)
			}
		}
	}})
	if err != nil {
		t.Fatalf("Attach of the hog-tree %d: %v", root, err)
	}
	select {
	case <-full:
	case <-a.Done():
		t.Fatalf("the Sampler of the hog-tree %d ended on its own, the tree running", root)
	}
	attached := a.Stop()
	from := -1
	for i, one := range attached.Samples {
		big := bigOf(one)
		if from < 0 && len(big) == 2 {
			from = i
		}
		if from < 0 {
			continue
		}
		if _, ok := one.Bytes[root]; !ok || len(big) != 2 || len(one.Bytes) != 2 || len(one.Unread) > 0 {
			t.Errorf("sample %d: figures %v, unread %v, want the program %d and its child alone, each at least %d MiB, none unread", i, one.Bytes, one.Unread, root, hogMiB)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stdin, feed := io.Pipe()
	defer func() { _, _ = stdin.Close(), feed.Close() }()
	ranCounted := 0
	c := helperCmd(t, "hog-tree", strconv.Itoa(hogMiB))
	c.Stdin = stdin
	c.Memory = s
	c.seam = &seams{ticked: func(one MemorySample) {
		if len(bigOf(one)) == 2 {
			if ranCounted++; ranCounted == attachedTicks {
				cancel()
			}
		}
	}}
	res, err := Run(ctx, c)
	if !endedWith(err, WhyCancelled) {
		t.Fatalf("a run of hog-tree the test ends after %d ticks counting both: %v, Code %d, stderr %q, want it cancelled", attachedTicks, err, res.Code, res.Stderr)
	}
	ran := res.Memory
	var most int64
	for _, one := range attached.Samples {
		most = max(most, one.Total)
	}
	lo, hi := min(attached.Peak, ran.Peak), max(attached.Peak, ran.Peak)
	if attached.Peak != most || lo < 2*hogMiB<<20 || !attached.Over || hi-lo > hi/3 {
		t.Errorf("attached: Peak %d, its samples' largest Total %d, Over %v; a run's Sampling: Peak %d; want the attached Peak that Total, both Peaks at least %d, over a Limit of %d, and within a third of each other", attached.Peak, most, attached.Over, ran.Peak, 2*hogMiB<<20, hogMiB<<20)
	}
}

// TestAnAttachedSamplerEndsWithItsProcess: a Sampler of a hog-tree that the test ends once a sample
// is read closes Done on its own before the test reaps the program, so a program that has exited
// and is not yet reaped ends it too; Stop gives at least one sample, each holding the program's own
// figure, read; and Stop again gives the same Memory.
//
// What it costs when this fails: hatch's peak --pid waits on an app that has ended until its
// caller stops it, or keeps samples of a process that has ended, its figure gone, counting nothing
// for it; or a second Stop panics or gives another Memory.
func TestAnAttachedSamplerEndsWithItsProcess(t *testing.T) {
	t.Parallel()
	tree, end := hogTreeOf(t)
	root := tree.Process.Pid
	a, err := Attach(root, Sampling{Every: SampleFloor})
	if err != nil {
		t.Fatalf("Attach of the hog-tree %d: %v", root, err)
	}
	end()
	<-a.Done()
	mem := a.Stop()
	if len(mem.Samples) == 0 {
		t.Fatalf("the Sampler of the hog-tree %d, which ended, kept no sample, want the one Attach read at least", root)
	}
	for i, one := range mem.Samples {
		if _, ok := one.Bytes[root]; !ok {
			t.Errorf("sample %d: figures %v, unread %v, want the program %d's own figure read in each sample kept", i, one.Bytes, one.Unread, root)
		}
	}
	if again := a.Stop(); !reflect.DeepEqual(again, mem) {
		t.Errorf("Stop again gave %+v, want %+v, as the first did", again, mem)
	}
}

// TestAnAttachedSamplerEndsAtAPidThatNamesAnotherProcess: a Sampler of a hog-tree whose hold, the
// package's seam, says at the check after the second tick that the pid names another process, as
// a pid given again would, ends at that tick: Done closes with no Stop, the hold is released once,
// and Stop gives the first sample alone, none of that tick's.
//
// What it costs when this fails: a pid the system gave again while it was sampled is sampled as
// the one attached, and its figures are read into another app's peak.
func TestAnAttachedSamplerEndsAtAPidThatNamesAnotherProcess(t *testing.T) {
	t.Parallel()
	tree, _ := hogTreeOf(t)
	root := tree.Process.Pid
	var held *turnedHold
	ticks := 0
	a, err := attach(root, Sampling{Every: SampleFloor}, attachSeams{hold: func(pid int) (startHold, error) {
		h, err := holdStart(pid)
		if err != nil {
			return nil, err
		}
		held = &turnedHold{startHold: h, turnAt: 3}
		return held, nil
	}, ticked: func(MemorySample) { ticks++ }})
	if err != nil {
		t.Fatalf("Attach of the hog-tree %d: %v", root, err)
	}
	<-a.Done()
	mem := a.Stop()
	if len(mem.Samples) != 1 || ticks != 1 || held.released != 1 {
		t.Errorf("a pid that names another at the check after the second tick: %d samples kept, %d handed on, the hold released %d times; want 1, 1 and 1", len(mem.Samples), ticks, held.released)
	}
}

// TestAnAttachedSamplerEndsAtARefusalOfItsOwnFigure: a Sampler of a hog-tree whose second
// tick, by the package's seam, holds the program's own figure refused, in Unread, as a process that
// has run a set-id program has it, ends at that tick: Done closes with no Stop, the hold is released
// once, and Stop gives the first sample alone, the program's figure read in it, none at 0 and none
// of that tick's.
//
// What it costs when this fails: an app that runs a program the caller may not read is sampled on
// with its own figure missing, so its peak counts nothing for it from then on, with nothing to say
// so, or reads it as 0.
func TestAnAttachedSamplerEndsAtARefusalOfItsOwnFigure(t *testing.T) {
	t.Parallel()
	tree, _ := hogTreeOf(t)
	root := tree.Process.Pid
	var held *turnedHold
	reads, ticks := 0, 0
	a, err := attach(root, Sampling{Every: SampleFloor}, attachSeams{
		hold: func(pid int) (startHold, error) {
			h, err := holdStart(pid)
			if err != nil {
				return nil, err
			}
			held = &turnedHold{startHold: h, turnAt: -1}
			return held, nil
		},
		read: func(one MemorySample) MemorySample {
			if reads++; reads >= 2 {
				delete(one.Bytes, root)
				one.Unread = append(one.Unread, root)
			}
			return one
		},
		ticked: func(MemorySample) { ticks++ },
	})
	if err != nil {
		t.Fatalf("Attach of the hog-tree %d: %v", root, err)
	}
	<-a.Done()
	mem := a.Stop()
	if len(mem.Samples) != 1 || ticks != 1 || held.released != 1 {
		t.Fatalf("the program's own figure refused at the second tick: %d samples kept, %d handed on, the hold released %d times; want 1, 1 and 1", len(mem.Samples), ticks, held.released)
	}
	if n, ok := mem.Samples[0].Bytes[root]; !ok || n == 0 {
		t.Errorf("the sample kept holds the program %d's figure %d, read %v, want it read and above 0", root, n, ok)
	}
}

// turnedHold is a startHold whose still says the pid names another process from its turnAt-th
// check on, the checks before going by the hold it wraps, and never where turnAt is below 1;
// released counts its releases.
type turnedHold struct {
	startHold
	turnAt   int
	checks   int
	released int
}

func (h *turnedHold) still() bool {
	h.checks++
	return (h.turnAt < 1 || h.checks < h.turnAt) && h.startHold.still()
}

func (h *turnedHold) release() error {
	h.released++
	return h.startHold.release()
}
