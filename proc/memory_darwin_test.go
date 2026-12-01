package proc

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a row names each sampled process by the path it execs, from kern.procargs2, which syscall does not give
)

// webKitHelpers are the names of the XPC helpers WebKit starts for a WKWebView, which launchd
// starts, so no process of the app's is their parent.
var webKitHelpers = []string{"com.apple.WebKit.WebContent", "com.apple.WebKit.Networking", "com.apple.WebKit.GPU"} //nolint:gochecknoglobals // the rows' fixed list

// webKitRequired are the helpers a Disclaimed app's set must hold once its page holds what it
// allocates: WebContent, the process that allocates it, and Networking. WebKit starts its GPU helper
// when it chooses to: on 30 Nov, a CI runner whose only Metal device was Apple Paravirtual device
// started none for either app in a run, so GPU is held to its own app's set only while it runs.
var webKitRequired = webKitHelpers[:2] //nolint:gochecknoglobals // the rows' fixed list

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

// hostBound is a web host's Timeout. Its page allocates in one synchronous loop, so it holds what
// it allocates within a second or two of launch, the screen locked or not; a run that reaches the
// bound never got there, and hostEnd says why.
const hostBound = time.Minute

// hostEvery is the time between a web host's samples, so the two reads that make a steady one are
// hostEvery apart.
const hostEvery = 250 * time.Millisecond

// steadyTicks bounds the ticks a test waits, once the page holds what it allocates, for two reads
// in a row to agree within half a percent: WebContent's figure still moves after the page says it
// holds its arrays, by 88 MB in one tick on 30 Nov.
const steadyTicks = 40

// hostCmd runs the web host, which writes mark once its page holds what it allocates, sampled
// every hostEvery.
func hostCmd(t *testing.T, host, mark string, disclaim bool) Cmd {
	t.Helper()
	return Cmd{Path: host, Args: []string{mark}, Dir: t.TempDir(), Timeout: hostBound, MaxOutput: 1 << 20, Drain: drainWait, Disclaim: disclaim, Memory: Sampling{Every: hostEvery}}
}

// lockedLine is the line the web host writes to stderr at launch: whether the session's screen is
// locked, as CGSessionCopyCurrentDictionary gives CGSSessionScreenIsLocked.
var lockedLine = regexp.MustCompile(`CGSSessionScreenIsLocked=(true|false)`)

// hostEnd says how a web host's run ended, with the screen's lock as the host found it at launch.
// It decides nothing: it names the likely cause of a run that reached hostBound, since a locked
// screen hides the host's window, and WebKit throttles a hidden page's timers and then suspends it.
func hostEnd(err error, res Result) string {
	lock := "unsaid"
	if m := lockedLine.FindSubmatch(res.Stderr); m != nil {
		lock = string(m[1])
	}
	return fmt.Sprintf("%v, Code %d, CGSSessionScreenIsLocked %s at the host's launch (a locked screen hides the page, which WebKit then throttles and suspends), stderr %q", err, res.Code, lock, res.Stderr)
}

// steady is whether b is within half a percent of a.
func steady(a, b int64) bool {
	return 200*b >= 199*a && 200*b <= 201*a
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

// helpersUp is whether s holds each of webKitRequired and the host has written mark.
func helpersUp(s MemorySample, mark string) bool {
	_, err := os.Stat(mark)
	return err == nil && len(missingOf(webKitOf(s))) == 0
}

// missingOf is each of webKitRequired that helpers does not hold.
func missingOf(helpers map[string]int) []string {
	var missing []string
	for _, name := range webKitRequired {
		if _, has := helpers[name]; !has {
			missing = append(missing, name)
		}
	}
	return missing
}

// webKitOwnedBy is every WebKit process, by pid, that macOS names app as the responsible process
// of, from responsibleFor over the whole process list: the oracle each tick's set is held to, apart
// from memorySet's walk.
func webKitOwnedBy(app int) map[int]string {
	got := map[int]string{}
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil || app <= 0 {
		return got
	}
	for _, p := range all {
		pid := int(p.Proc.P_pid)
		if name := execName(pid); strings.HasPrefix(name, "com.apple.WebKit.") {
			if r, ok := responsibleFor(pid); ok && r == app {
				got[pid] = name
			}
		}
	}
	return got
}

// metalLine is the line the web host writes to stderr at launch: the name of the machine's Metal
// device, as MTLCreateSystemDefaultDevice gives it, or none.
var metalLine = regexp.MustCompile(`MTLCreateSystemDefaultDevice=([^\n]*)`)

// metalOf is the Metal device a web host's run named at launch: unsaid where it wrote none.
func metalOf(res Result) string {
	if m := metalLine.FindSubmatch(res.Stderr); m != nil {
		return string(m[1])
	}
	return "unsaid"
}

// sightings is what a Disclaimed web host's ticks have shown: the tick its mark was first seen at
// (-1 before), the last tick's WebKit helpers and the names of its set's processes, and every WebKit
// process macOS named the host's own at a tick, with each the next tick's set left out while it
// still ran. It takes no tick after end, which ends the host's run: those read the host on its way
// out, until Run reaps it. A test reads it once the host's run has returned.
type sightings struct {
	ticks, marked int
	helpers       map[string]int
	names         []string
	stop          func()         // ends the host's run, end's and once a required helper is not coming
	ended         atomic.Bool    // whether end was called
	owned         map[int]string // every WebKit process macOS named the host's own, by pid
	last          map[int]string // those of the last tick, which this tick's set must hold
	missed        []string       // each owned process a later tick's set left out while it ran
}

// newSightings is a sightings before the host's first tick, which calls stop at end and once a
// required helper is not coming.
func newSightings(stop func()) *sightings {
	return &sightings{marked: -1, stop: stop, owned: map[int]string{}}
}

// end ends the host's run, which the test has decided on: see takes no tick after it.
func (g *sightings) end() {
	g.ended.Store(true)
	g.stop()
}

// see takes tick s of the host that writes mark, where end has not been called. Each WebKit process
// macOS named the host's own at the last tick, and still running under its name, must be in s; then
// it takes this tick's, for the next. It calls end where steadyTicks have passed since the mark with
// the set still short of a required helper: then the helper is not coming.
func (g *sightings) see(s MemorySample, mark string) {
	if g.ended.Load() {
		return
	}
	defer func() { g.ticks++ }()
	host := 0
	g.helpers, g.names = webKitOf(s), nil
	for _, pid := range slices.Sorted(maps.Keys(s.Bytes)) {
		name := execName(pid)
		if name == "webhost" {
			host = pid
		}
		g.names = append(g.names, name)
	}
	for pid, name := range g.last {
		if _, has := s.Bytes[pid]; !has && execName(pid) == name {
			g.missed = append(g.missed, fmt.Sprintf("%d (%s) at tick %d", pid, name, g.ticks))
		}
	}
	g.last = webKitOwnedBy(host)
	maps.Copy(g.owned, g.last)
	if _, err := os.Stat(mark); err == nil && g.marked < 0 {
		g.marked = g.ticks
	}
	if g.short() && g.ticks-g.marked >= steadyTicks {
		g.end()
	}
}

// short is whether the host wrote its mark and its set was still short of a required WebKit helper
// at the last tick.
func (g *sightings) short() bool {
	return g.marked >= 0 && len(missingOf(g.helpers)) > 0
}

// String says what the host's ticks showed, with its Metal device from stderr: the mark's tick, the
// helpers the last tick held and the required ones it did not, and its set's processes by name.
func (g *sightings) String(res Result) string {
	return fmt.Sprintf("the mark at tick %d of %d (-1: never), the last tick's WebKit helpers %v, missing %v, its set %q, MTLCreateSystemDefaultDevice %s", g.marked, g.ticks, g.helpers, missingOf(g.helpers), g.names, metalOf(res))
}

// ownedApart fails t where a Disclaimed app's set left out a WebKit process macOS named its own, or
// the other app's set held one; and logs, in one line, each app whose WebKit started no GPU helper,
// so a green run says which case it covered.
func ownedApart(t *testing.T, apps [2]string, seen [2]*sightings, res [2]Result) {
	t.Helper()
	var noGPU []string
	for i, g := range seen {
		if len(g.missed) > 0 {
			t.Errorf("%s's set left out %d times a WebKit process macOS names its own, first %s", apps[i], len(g.missed), g.missed[0])
		}
		for pid, name := range g.owned {
			if at := slices.IndexFunc(res[1-i].Memory.Samples, func(s MemorySample) bool { _, has := s.Bytes[pid]; return has }); at >= 0 {
				t.Errorf("%s's tick %d holds %d (%s), which macOS names %s's own", apps[1-i], at, pid, name, apps[i])
			}
		}
		if !slices.Contains(slices.Collect(maps.Values(g.owned)), webKitHelpers[2]) {
			noGPU = append(noGPU, fmt.Sprintf("%s (MTLCreateSystemDefaultDevice %s)", apps[i], metalOf(res[i])))
		}
	}
	if len(noGPU) > 0 {
		t.Logf("WebKit started no %s for %s, so those sets were checked without it, as on a runner whose Metal device is Apple Paravirtual device", webKitHelpers[2], strings.Join(noGPU, " and "))
	}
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

// readsAgree is whether b, read hostEvery after a, agrees with it within half a percent, in the set's
// Total, which footprint(1) is held to, and in WebContent's figure, most of that Total.
func readsAgree(a, b MemorySample) bool {
	wa, wb := webKitOf(a)[webKitHelpers[0]], webKitOf(b)[webKitHelpers[0]]
	return wa != 0 && wa == wb && steady(a.Bytes[wa], b.Bytes[wb]) && steady(a.Total, b.Total)
}

// totalsAgree is whether b, read hostEvery after a, agrees with it within half a percent in the
// set's Total: the reads of an app that is not its own responsible process, whose set holds no
// WebContent.
func totalsAgree(a, b MemorySample) bool {
	return steady(a.Total, b.Total)
}

// A step is what one tick was to a settle.
type step int

const (
	waiting    step = iota // the page does not yet hold what it allocates, or the reads do not yet agree
	heldNow                // the page holds what it allocates from this tick
	steadyNow              // this read agrees with the one before, after the page held
	pastSteady             // a tick after the steady one
	gaveUpNow              // steadyTicks passed with no two reads agreeing, which the settle reported
	stopped                // a tick after it gave up
)

// settle is a test's wait, once its page holds what it allocates, for two reads in a row that
// agree, bounded by steadyTicks.
type settle struct {
	ticks, held, at int // the tick count, the tick the page held at and the steady one, each -1 before
	last            MemorySample
	gaveUp          bool
}

// newSettle is a settle before its first tick.
func newSettle() *settle {
	return &settle{held: -1, at: -1}
}

// next takes tick s, where up says whether the page holds what it allocates and agree whether two
// reads in a row agree, and says what the tick was. Where steadyTicks pass with no two reads
// agreeing, it reports it to t.
func (w *settle) next(t *testing.T, s MemorySample, up bool, agree func(a, b MemorySample) bool) step {
	t.Helper()
	defer func() { w.ticks++ }()
	switch {
	case w.gaveUp:
		return stopped
	case w.held < 0 && !up:
		return waiting
	case w.held < 0:
		w.held, w.last = w.ticks, s
		return heldNow
	case w.at >= 0:
		return pastSteady
	case agree(w.last, s):
		w.at = w.ticks
		return steadyNow
	case w.ticks-w.held >= steadyTicks:
		t.Errorf("the page held what it allocates at tick %d, and no two reads in a row of the %d after agreed within half a percent: the last two totals %d and %d", w.held, steadyTicks, w.last.Total, s.Total)
		w.gaveUp = true
		return gaveUpNow
	default:
		w.last = s
		return waiting
	}
}

// within1 is whether a is within 1% of b.
func within1(a, b int64) bool {
	return 100*a >= 99*b && 100*a <= 101*b
}

// TestSamplingCountsADisclaimedAppsWebKitHelpersAndNoOtherHosts: a WKWebView app started with
// Disclaim, whose page allocates, is sampled with its WebContent and Networking helpers, which
// launchd starts and no process of the app's is the parent of, and Responsible is zero; a second app
// started the same way at the same time is sampled with its own, and neither's set holds a process
// of the other's. Each tick's set holds every WebKit process macOS named the app's own at the tick
// before, by responsibleFor, while it still runs, and the other app's holds none of them: so GPU is
// checked where WebKit starts it, and a run where it started none logs so, as on a runner whose
// Metal device is Apple Paravirtual device, where WebKit does not always start it. And once the
// page holds what it allocates and two samples in a row agree, footprint(1) on the second's pids
// gives a total within 1% of its, or of the next one's. It passes with the screen locked, as an
// unattended Mac's is. It judges each app's ticks up to its own cancel, and none of those after,
// which read the app on its way out until Run reaps it.
// Where a page holds and its set is still short of WebContent or Networking steadyTicks later, it
// fails then, naming the helpers it saw and the machine's Metal device.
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
	other, sent, otherSeen := hostCmd(t, host, otherMark, true), false, newSightings(otherCancel)
	other.seam = &seams{ticked: func(s MemorySample) {
		otherSeen.see(s, otherMark)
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
		otherSeen.end()
		<-otherOver
	}()

	mark := filepath.Join(t.TempDir(), "held")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var otherSet []int
	var oracle map[int]int64
	var helpers map[string]int
	w, seen := newSettle(), newSightings(cancel)
	c := hostCmd(t, host, mark, true)
	c.seam = &seams{ticked: func(s MemorySample) {
		seen.see(s, mark)
		switch w.next(t, s, helpersUp(s, mark), readsAgree) {
		case heldNow:
			select {
			case otherSet = <-otherUp:
			case <-otherOver:
				t.Error("the second app's run ended before its WebKit helpers were up")
				seen.end()
			}
		case steadyNow:
			oracle, helpers = footprintOf(t, slices.Sorted(maps.Keys(s.Bytes))), webKitOf(s)
		case pastSteady, gaveUpNow:
			seen.end()
		case waiting, stopped:
		}
	}}
	res, err := Run(ctx, c)
	otherSeen.end()
	<-otherOver
	if seen.short() || otherSeen.short() {
		t.Fatalf("a Disclaim app's page held what it allocates, and its set never held both WebContent and Networking: the first app: %s; the second: %s", seen.String(res), otherSeen.String(otherRes))
	}
	if !endedWith(err, WhyCancelled) || !endedWith(otherErr, WhyCancelled) {
		t.Fatalf("two Disclaim apps the test ends once each page holds what it allocates and two reads agree: %s and %s, want both cancelled; the first app: %s; the second: %s", hostEnd(err, res), hostEnd(otherErr, otherRes), seen.String(res), otherSeen.String(otherRes))
	}
	ownedApart(t, [2]string{"the first app", "the second app"}, [2]*sightings{seen, otherSeen}, [2]Result{res, otherRes})
	at := w.at
	mem := res.Memory
	if at < 0 || len(mem.Samples) < at+2 {
		t.Fatalf("the reads were steady at tick %d, of %d samples; want them steady, and a tick after", at, len(mem.Samples))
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
// process, and no sample holds a WebKit helper, though its page loads and allocates and the app's
// figure then holds steady for two samples in a row. It passes with the screen locked.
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
	w := newSettle()
	c := hostCmd(t, host, mark, false)
	c.seam = &seams{ticked: func(s MemorySample) {
		_, errMark := os.Stat(mark)
		if got := w.next(t, s, errMark == nil, totalsAgree); got == steadyNow || got == gaveUpNow {
			cancel()
		}
	}}
	res, err := Run(ctx, c)
	if !endedWith(err, WhyCancelled) {
		t.Fatalf("an app the test ends once its page holds what it allocates and two reads agree: %s, want it cancelled", hostEnd(err, res))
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

// TestSamplingListsThisProcessWithItsResponsibleProcessWhereAsked: the sampling's list of the
// system's processes, read by kern.proc.all, holds this test binary with its parent, and with the
// responsible process macOS gives it where asked, itself where not.
//
// What it costs when this fails: a Disclaimed app's WebKit helpers, whose parent is launchd and
// whose responsible process is the app, are left out of its set.
func TestSamplingListsThisProcessWithItsResponsibleProcessWhereAsked(t *testing.T) {
	t.Parallel()
	pid := os.Getpid()
	want, ok := responsibleFor(pid)
	if !ok {
		t.Fatalf("macOS gives this test binary (%d) no responsible process", pid)
	}
	asked := listProcesses(procFS{dir: procMount}, true)[pid]
	plain := listProcesses(procFS{dir: procMount}, false)[pid]
	if asked != (procEntry{os.Getppid(), want}) || plain != (procEntry{os.Getppid(), pid}) {
		t.Errorf("listProcesses holds this process (%d) as %+v asked and %+v not; want parent %d, and responsible %d asked and itself not", pid, asked, plain, os.Getppid(), want)
	}
}

// TestSamplingKeepsTheLastResponsibleAnswerOfARootOnItsWayOut: a tick on a root that has exited and
// is not yet reaped, as a run's root is from a cancel's signal until Run reaps it, still lists it,
// and macOS names no responsible process for it; Memory.Responsible keeps the answer of the tick
// before. A root macOS answered for at no tick, as one sampled only once it has exited, gives -1.
//
// What it costs when this fails: a run cancelled while it is sampled ends with Responsible -1 for a
// program macOS answered for at every tick but the last, and that last tick's set drops a Disclaim
// app's WebKit helpers, so a caller that reads the last tick takes the app alone for its memory.
func TestSamplingKeepsTheLastResponsibleAnswerOfARootOnItsWayOut(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name    string
		running bool // whether a tick reads the root before it exits
	}{
		{"read while it ran, then on its way out", true},
		{"read only on its way out", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			child := &process{Path: "/bin/sleep", Args: []string{"sleep", "60"}}
			if err := startTestProcess(child); err != nil {
				t.Fatal(err)
			}
			p := child.Process
			t.Cleanup(func() { // killed already where the row got that far; the reap alone is wanted
				_ = signalPid(syscall.Kill, p.Pid, syscall.SIGKILL)
				_ = child.Wait()
			})
			sm, want := &sampler{}, -1
			if row.running {
				if _, ok := sm.tick(p.Pid, 0); !ok || sm.mem.Responsible < 0 {
					t.Fatalf("a tick on a running child of this test: listed %t, Responsible %d, want listed and an answer", ok, sm.mem.Responsible)
				}
				want = sm.mem.Responsible
			}
			if err := signalPid(syscall.Kill, p.Pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			if err := exited(p.Pid); err != nil {
				t.Fatal(err)
			}
			if got := responsibleOther(p.Pid); got >= 0 {
				t.Errorf("macOS names %d for an exited, unreaped root, so the row reads no tick without an answer", got)
			}
			if _, ok := sm.tick(p.Pid, 0); !ok || sm.mem.Responsible != want {
				t.Errorf("a tick on the exited, unreaped root: listed %t, Responsible %d, want listed and %d", ok, sm.mem.Responsible, want)
			}
		})
	}
}
