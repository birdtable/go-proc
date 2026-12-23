//go:build live

package service

import (
	"slices"
	"strings"
	"testing"
)

// TestAMadeUpUnitIsListedAndRemovedByItsNameAlone: built with -tags live, on this system's own tool in
// the user's scope, a made-up unit is in Units of its own name's start only while it is installed.
// Stored of the name Units gave reads installed and enabled, is stopped, and is removed, after which
// Units lists it no more. On Windows this is schtasks' own listing, read by position. A system with no
// tool checks nothing.
//
// What it costs when this fails: the listing schtasks prints has another form than the one the package
// reads, or a unit found by its name can't be removed by it.
func TestAMadeUpUnitIsListedAndRemovedByItsNameAlone(t *testing.T) { //nolint:paralleltest // serial: it lists every task, while parallel tests make and delete theirs
	h := here()
	if !hasTool(h.goos) {
		return
	}
	p, run := runningPlan(t)
	if h.goos == "linux" {
		h.folders = h.folders[1:] // the runtime folder, where runningPlan's file goes
	}
	name := strings.TrimSuffix(p.Name, ".service")
	listed := func(step string, want bool) {
		t.Helper()
		got, err := units(t.Context(), h, name[:len(name)-1], User, run)
		if err != nil || slices.Contains(got, name) != want {
			t.Fatalf("%s Units is %q, %v; want %s listed %t", step, got, err, name, want)
		}
	}
	listed("before the install", false)
	installed(t, p, run)
	listed("after the install", true)
	if h.goos == "windows" {
		logListings(t, run, name)
	}
	s, err := stored(h, name, User)
	if err != nil || s.Name != p.Name {
		t.Fatalf("Stored(%q) is %+v, %v; want the plan of %s", name, s, err, p.Name)
	}
	if st, err := query(t.Context(), h, s, run); err != nil || !st.Installed || !st.Enabled {
		t.Errorf("Query of the stored plan reads %+v, %v; want installed and enabled", st, err)
	}
	if err := stop(t.Context(), h, s, run); err != nil {
		t.Errorf("Stop of the stored plan: %v", err)
	}
	if err := remove(t.Context(), h, s, run); err != nil {
		t.Fatalf("Remove of the stored plan: %v", err)
	}
	listed("after the removal", false)
}

// logListings logs the form of schtasks' two listings of every task: the CSV that Units reads, and the
// XML, with how many of its tasks name themselves in a URI, and 300 bytes of each from name on.
func logListings(t *testing.T, run Runner, name string) {
	t.Helper()
	for _, argv := range [][]string{{"schtasks", "/query", "/fo", "csv", "/nh"}, {"schtasks", "/query", "/xml"}} {
		out, code, err := run(t.Context(), argv)
		text := strings.ReplaceAll(string(out), "\x00", "") // so that ASCII in UTF-16 reads as ASCII
		quoted := 0
		for line := range strings.Lines(text) {
			if strings.HasPrefix(line, `"`) {
				quoted++
			}
		}
		t.Logf("%q: exit %d, %v, %d bytes that start with %x: %d lines start with a quote, %d <Task> and %d <URI>",
			argv, code, err, len(out), out[:min(len(out), 4)], quoted, strings.Count(text, "<Task "), strings.Count(text, "<URI>"))
		if i := strings.Index(text, name); i >= 0 {
			t.Logf("from the made-up task's name: %q", text[i:min(len(text), i+300)])
		}
	}
}
