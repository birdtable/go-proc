package proc

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a row names each sampled process by the path it execs, from kern.procargs2, which syscall does not give
)

// webKitHelpers are the names of the XPC helpers WebKit starts for a WKWebView, which launchd
// starts, so no process of the app's is their parent.
var webKitHelpers = []string{"com.apple.WebKit.WebContent", "com.apple.WebKit.Networking", "com.apple.WebKit.GPU"} //nolint:gochecknoglobals // the rows' fixed list

// webHost is testdata/webhost.swift, built by swiftc into a folder of the test's own.
func webHost(t *testing.T) string {
	t.Helper()
	src, err := filepath.Abs(filepath.Join("testdata", "webhost.swift"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "webhost")
	res, err := Run(t.Context(), Cmd{Path: "/usr/bin/swiftc", Args: []string{"-o", out, src}, Dir: t.TempDir(), Timeout: longEnough, MaxOutput: 1 << 20, Drain: drainWait})
	if err != nil || res.Code != 0 {
		t.Fatalf("swiftc of the WKWebView host: %v, Code %d, stderr %q", err, res.Code, res.Stderr)
	}
	return out
}

// hostCmd runs the web host, which writes mark once its page holds what it allocates, sampled
// every SampleFloor.
func hostCmd(t *testing.T, host, mark string, disclaim bool) Cmd {
	t.Helper()
	return Cmd{Path: host, Args: []string{mark}, Dir: t.TempDir(), Timeout: longEnough, MaxOutput: 1 << 20, Drain: drainWait, Disclaim: disclaim, Memory: Sampling{Every: SampleFloor}}
}

// execName is the base name of the file pid execs, by kern.procargs2: empty where macOS will not say.
func execName(pid int) string {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return ""
	}
	b = b[4:]
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return filepath.Base(string(b))
}

// webKitOf is each WebKit helper of s, by name.
func webKitOf(s MemorySample) map[string]int {
	got := map[string]int{}
	for pid := range s.Bytes {
		if name := execName(pid); slices.Contains(webKitHelpers, name) {
			got[name] = pid
		}
	}
	return got
}

// helpersUp is whether s holds each of the three WebKit helpers and the host has written mark.
func helpersUp(s MemorySample, mark string) bool {
	_, err := os.Stat(mark)
	return err == nil && len(webKitOf(s)) == len(webKitHelpers)
}

// footprintLine is one process's line in footprint -f bytes: its pid and its footprint in bytes.
var footprintLine = regexp.MustCompile(`\[(\d+)\]: \S+\s+Footprint: (\d+) B`)

// footprintOf is footprint(1)'s figure for each of pids, in bytes, by pid.
func footprintOf(t *testing.T, pids []int) map[int]int64 {
	t.Helper()
	args := []string{"-f", "bytes", "--noCategories"}
	for _, pid := range pids {
		args = append(args, "-p", strconv.Itoa(pid))
	}
	res, err := Run(t.Context(), Cmd{Path: "/usr/bin/footprint", Args: args, Dir: t.TempDir(), Timeout: longEnough, MaxOutput: 1 << 20, Drain: drainWait})
	if err != nil || res.Code != 0 {
		t.Errorf("footprint of %v: %v, Code %d, stderr %q", pids, err, res.Code, res.Stderr)
		return nil
	}
	got := map[int]int64{}
	for _, m := range footprintLine.FindAllStringSubmatch(string(res.Stdout), -1) {
		pid, errP := strconv.Atoi(m[1])
		n, errN := strconv.ParseInt(m[2], 10, 64)
		if errP != nil || errN != nil {
			t.Errorf("footprint's line %q", m[0])
		}
		got[pid] = n
	}
	return got
}

// within1 is whether a is within 1% of b.
func within1(a, b int64) bool {
	return 100*a >= 99*b && 100*a <= 101*b
}

// TestSamplingCountsADisclaimedAppsWebKitHelpersAndNoOtherHosts: a WKWebView app started with
// Disclaim, whose page allocates, is sampled with its WebContent, Networking and GPU helpers, which
// launchd starts and no process of the app's is the parent of, and Responsible is zero; a second app
// started the same way at the same time is sampled with its own, and neither's set holds a process
// of the other's; and once the page holds what it allocates, footprint(1) on the sample's pids gives
// a total within 1% of the sample's, or of the next one's.
//
// What it costs when this fails: a caller that sizes a machine by an app's memory sees its own
// process and none of the WebKit helpers that hold most of it; or a sampler that takes in every
// process that names the same responsible process counts Safari's helpers as the app's.
func TestSamplingCountsADisclaimedAppsWebKitHelpersAndNoOtherHosts(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("release tier: builds a Swift app and starts WebKit")
	}
	host := webHost(t)
	otherMark := filepath.Join(t.TempDir(), "held")
	otherCtx, otherCancel := context.WithCancel(t.Context())
	otherUp, otherOver := make(chan []int, 1), make(chan struct{})
	other, sent := hostCmd(t, host, otherMark, true), false
	other.seam = &seams{ticked: func(s MemorySample) {
		if !sent && helpersUp(s, otherMark) {
			sent = true
			otherUp <- slices.Sorted(maps.Keys(s.Bytes))
		}
	}}
	var otherRes Result
	var otherErr error
	go func() {
		defer close(otherOver)
		otherRes, otherErr = Run(otherCtx, other)
	}()
	defer func() {
		otherCancel()
		<-otherOver
	}()

	mark := filepath.Join(t.TempDir(), "held")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var otherSet []int
	var oracle map[int]int64
	var helpers map[string]int
	at, ticks := -1, 0
	c := hostCmd(t, host, mark, true)
	c.seam = &seams{ticked: func(s MemorySample) {
		defer func() { ticks++ }()
		switch {
		case at < 0 && helpersUp(s, mark):
			select {
			case otherSet = <-otherUp:
			case <-otherOver:
				t.Error("the second app's run ended before its WebKit helpers were up")
				cancel()
				return
			}
			oracle, helpers, at = footprintOf(t, slices.Sorted(maps.Keys(s.Bytes))), webKitOf(s), ticks
		case at >= 0:
			cancel()
		}
	}}
	res, err := Run(ctx, c)
	otherCancel()
	<-otherOver
	if !endedWith(err, WhyCancelled) || !endedWith(otherErr, WhyCancelled) {
		t.Fatalf("two Disclaim apps the test ends once each page holds what it allocates: %v (stderr %q) and %v (stderr %q), want both cancelled", err, res.Stderr, otherErr, otherRes.Stderr)
	}
	mem := res.Memory
	if at < 0 || len(mem.Samples) < at+2 {
		t.Fatalf("the helpers were up at tick %d, of %d samples; want them up, and a tick after", at, len(mem.Samples))
	}
	if mem.Responsible != 0 || otherRes.Memory.Responsible != 0 {
		t.Errorf("Responsible %d and %d, want 0 for an app started with Disclaim", mem.Responsible, otherRes.Memory.Responsible)
	}
	mine := slices.Sorted(maps.Keys(mem.Samples[at].Bytes))
	for i, s := range mem.Samples {
		for _, pid := range otherSet {
			if _, has := s.Bytes[pid]; has {
				t.Errorf("tick %d holds %d (%s), of the second app's set %v", i, pid, execName(pid), otherSet)
			}
		}
	}
	for i, s := range otherRes.Memory.Samples {
		for _, pid := range mine {
			if _, has := s.Bytes[pid]; has {
				t.Errorf("the second app's tick %d holds %d (%s), of the first's set %v", i, pid, execName(pid), mine)
			}
		}
	}
	if oracle == nil {
		return
	}
	var oracleTotal int64
	for _, pid := range mine {
		n, ok := oracle[pid]
		if !ok {
			t.Errorf("footprint gave no figure for %d (%s), of the sample's set %v", pid, execName(pid), mine)
		}
		oracleTotal += n
	}
	before, after := mem.Samples[at].Total, mem.Samples[at+1].Total
	t.Logf("the set %v, WebKit helpers %v: sampled %d then %d bytes, footprint %d", mine, helpers, before, after, oracleTotal)
	if !within1(before, oracleTotal) && !within1(after, oracleTotal) {
		t.Errorf("the sample's total %d, and the next's %d, against footprint's %d over %v: want one within 1%%", before, after, oracleTotal, mine)
	}
}

// TestSamplingWithoutDisclaimNamesTheInheritedResponsibleProcess: a WKWebView app started without
// Disclaim has this test's responsible process as its own, so its sample's Responsible names that
// process, and no sample holds a WebKit helper, though its page loads and allocates.
//
// What it costs when this fails: an app started from a terminal is sampled as itself alone with
// nothing to say so, and the caller takes that for the app's memory; or a sampler that follows the
// terminal's responsible process counts every app the terminal started.
func TestSamplingWithoutDisclaimNamesTheInheritedResponsibleProcess(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("release tier: builds a Swift app and starts WebKit")
	}
	want, ok := responsibleFor(os.Getpid())
	if !ok {
		t.Fatalf("macOS gives this test binary (%d) no responsible process", os.Getpid())
	}
	host := webHost(t)
	mark := filepath.Join(t.TempDir(), "held")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := hostCmd(t, host, mark, false)
	c.seam = &seams{ticked: func(MemorySample) {
		if _, err := os.Stat(mark); err == nil {
			cancel()
		}
	}}
	res, err := Run(ctx, c)
	if !endedWith(err, WhyCancelled) {
		t.Fatalf("an app the test ends once its page holds what it allocates: %v, Code %d, stderr %q, want it cancelled", err, res.Code, res.Stderr)
	}
	if len(res.Memory.Samples) == 0 || res.Memory.Responsible != want {
		t.Errorf("%d samples, Responsible %d, want some and %d, this test's responsible process", len(res.Memory.Samples), res.Memory.Responsible, want)
	}
	for i, s := range res.Memory.Samples {
		if got := webKitOf(s); len(got) > 0 {
			t.Errorf("tick %d holds WebKit helpers %v of an app that is not its own responsible process", i, got)
		}
	}
}
