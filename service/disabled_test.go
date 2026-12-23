package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestALabelOnLaunchdsDisabledListIsRefusedBeforeAnythingIsWritten: on the fake of macOS, of a User
// and of a System plan whose label is disabled on launchd's list, Enable and Install each return an
// error that matches ErrOnDisabledList and not ErrUsage and names the whole command that enables the
// label in the plan's own domain. That holds with nothing installed, with the plan's plist on disk and
// with another body of it there, while the label is held and its program runs: no plist and no log is
// made or changed, only questions are asked, and the program goes on with its pid. Once the label is
// off the list each call is taken.
//
// What it costs when this fails: a person who disabled the label by hand is told that the program
// starts at login when nothing will start it, or an install at a program's own start boots out the
// program that runs and launchd then refuses to take it back.
func TestALabelOnLaunchdsDisabledListIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	t.Parallel()
	calls := map[string]func(context.Context, host, Plan, Runner) error{"Enable": enable, "Install": install}
	rows := []struct {
		claim     string
		installed bool // the plan is installed and its program runs before the label is disabled
		changed   bool // the plan's plist is not the one on disk
	}{
		{"nothing installed", false, false},
		{"it runs, its plist unchanged", true, false},
		{"it runs, its plist changed", true, true},
	}
	checked := 0
	for name, call := range calls {
		for domain, scope := range map[string]Scope{"gui/501": User, "system": System} {
			for _, r := range rows {
				checked++
				claim := name + " in " + domain + ", " + r.claim
				dir, logs := t.TempDir(), t.TempDir()
				h, p, sys := loginFake("darwin", dir, scope)
				before := ""
				if r.installed {
					if err := install(t.Context(), h, p, sys.run); err != nil {
						t.Fatalf("%s: the install before: %v", claim, err)
					}
					if err := start(t.Context(), h, p, sys.run); err != nil {
						t.Fatalf("%s: the start before: %v", claim, err)
					}
					before = p.Files[0].Body
				}
				if r.changed {
					p.Files = []File{{Path: p.Files[0].Path, Body: strings.Replace(before, "</dict></plist>", "<key>Nice</key><integer>1</integer>\n</dict></plist>", 1)}}
					if p.Files[0].Body == before {
						t.Fatalf("%s: the changed plist is the one on disk", claim)
					}
				}
				if here().goos != "windows" { // where a log is made at all
					p.Log = filepath.ToSlash(filepath.Join(logs, "app.log"))
				}
				pid, held := sys.pid, slices.Clone(sys.labels)
				sys.off, sys.ran = []string{p.Name}, nil

				err := call(t.Context(), h, p, sys.run)
				if !errors.Is(err, ErrOnDisabledList) || errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), "launchctl enable "+domain+"/"+p.Name) {
					t.Errorf("%s: %v, want ErrOnDisabledList, not ErrUsage, naming launchctl enable %s/%s", claim, err, domain, p.Name)
				}
				if want := [][]string{{"launchctl", "print-disabled", domain}}; !slices.EqualFunc(sys.ran, want, slices.Equal) {
					t.Errorf("%s: the refusal ran %q, want %q", claim, sys.ran, want)
				}
				b, rerr := os.ReadFile(p.Files[0].Path)
				if string(b) != before || (rerr == nil) != r.installed {
					t.Errorf("%s: after the refusal the plist holds %q (%v), want %q", claim, b, rerr, before)
				}
				if left, err := os.ReadDir(logs); err != nil || len(left) != 0 {
					t.Errorf("%s: the refusal made %v (%v), want no log", claim, left, err)
				}
				if sys.pid != pid || !slices.Equal(sys.labels, held) || (pid != 0) != r.installed {
					t.Errorf("%s: after the refusal launchd holds %q and runs pid %d, want %q and %d", claim, sys.labels, sys.pid, held, pid)
				}

				p.Log, sys.off = "", nil
				if name == "Enable" && r.changed {
					continue // refused for the label that runs, which is another test's
				}
				if err := call(t.Context(), h, p, sys.run); err != nil {
					t.Errorf("%s: once the label is off the list: %v", claim, err)
				}
			}
		}
	}
	if checked != 12 {
		t.Fatalf("%d rows", checked)
	}
}

// TestAnInstalledLabelOnLaunchdsDisabledListIsReadNotEnabled: on the fake of macOS a label disabled on
// launchd's list, whose plist is the plan's, is read by Query and Detail as installed and not enabled,
// both while launchd holds it and after Stop booted it out, and enabled again once it is off the list.
//
// What it costs when this fails: a settings page shows "starts at login" for a program launchd will
// not start.
func TestAnInstalledLabelOnLaunchdsDisabledListIsReadNotEnabled(t *testing.T) {
	t.Parallel()
	h, p, sys := loginFake("darwin", t.TempDir(), User)
	if err := install(t.Context(), h, p, sys.run); err != nil {
		t.Fatal(err)
	}
	reads := func(claim string, enabled bool) {
		t.Helper()
		want := State{Installed: true, Enabled: enabled}
		if st, err := query(t.Context(), h, p, sys.run); err != nil || st != want {
			t.Errorf("%s: Query reads %+v (%v), want %+v", claim, st, err, want)
		}
		if d, err := detail(t.Context(), h, p, sys.run); err != nil || d.State != want {
			t.Errorf("%s: Detail reads %+v (%v), want %+v", claim, d.State, err, want)
		}
	}
	for _, claim := range []string{"held", "booted out"} {
		if claim == "booted out" {
			if err := stop(t.Context(), h, p, sys.run); err != nil {
				t.Fatal(err)
			}
		}
		sys.off = []string{p.Name}
		reads(claim+", on the list", false)
		sys.off = nil
		reads(claim+", off the list", true)
	}
}

// TestLaunchdsDisabledListIsReadWholeOrIsAnError: of what launchctl print-disabled prints, a line that
// says disabled of the plan's label is a label on the list; one that says enabled, no line, and a line
// of a label that only begins or ends as the plan's are not. A word that is neither, as the true and
// false of macOS 12, output with no list or with one that does not end, and an exit that is not 0 are
// errors of Query, Detail, Enable and Install, and an error quotes no other label.
//
// What it costs when this fails: a macOS that words its list another way reads as one with nothing
// disabled, so the package says a program starts at login that does not, or an error a person pastes
// in a report tells what else is on their computer.
func TestLaunchdsDisabledListIsReadWholeOrIsAnError(t *testing.T) {
	t.Parallel()
	const head, end = "\n\tdisabled services = {\n\t\t\"com.example.secret\" => disabled\n", "\t}\n"
	const own = "\t\t\"com.example.app\" => "
	rows := []struct {
		claim, out string
		code       int
		listed     bool
		fails      bool
	}{
		{"disabled", head + own + "disabled\n" + end, 0, true, false},
		{"enabled", head + own + "enabled\n" + end, 0, false, false},
		{"no line", head + end, 0, false, false},
		{"longer and shorter labels", head + "\t\t\"com.example.app.v2\" => disabled\n\t\t\"example.app\" => disabled\n" + end, 0, false, false},
		{"a second block after the list", head + end + "\tother = {\n" + own + "disabled\n" + end, 0, false, false},
		{"true", head + own + "true\n" + end, 0, false, true},
		{"false", head + own + "false\n" + end, 0, false, true},
		{"no word", head + own + "\n" + end, 0, false, true},
		{"nothing printed", "", 0, false, true},
		{"no list", own + "disabled\n" + end, 0, false, true},
		{"a list that does not end", head + own + "disabled\n", 0, false, true},
		{"an exit of 113", "Could not find domain", 113, false, true},
	}
	for _, r := range rows {
		h, p, sys := loginFake("darwin", t.TempDir(), User)
		if err := install(t.Context(), h, p, sys.run); err != nil {
			t.Fatal(err)
		}
		run := func(ctx context.Context, argv []string) ([]byte, int, error) {
			if argv[1] == "print-disabled" {
				return []byte(r.out), r.code, nil
			}
			return sys.run(ctx, argv)
		}
		st, qerr := query(t.Context(), h, p, run)
		d, derr := detail(t.Context(), h, p, run)
		if !r.fails && (st.Enabled == r.listed || d.Enabled == r.listed) {
			t.Errorf("%s: Query reads enabled %t and Detail %t, want %t", r.claim, st.Enabled, d.Enabled, !r.listed)
		}
		for call, err := range map[string]error{"Query": qerr, "Detail": derr, "Enable": enable(t.Context(), h, p, run), "Install": install(t.Context(), h, p, run)} {
			refused := r.listed && (call == "Enable" || call == "Install")
			if (err != nil) != (r.fails || refused) || errors.Is(err, ErrOnDisabledList) != refused {
				t.Errorf("%s: %s gives %v; want an error: %t, and ErrOnDisabledList: %t", r.claim, call, err, r.fails || refused, refused)
			}
			if err != nil && strings.Contains(err.Error(), "com.example.secret") {
				t.Errorf("%s: %s names another label on the list: %v", r.claim, call, err)
			}
		}
	}
	if len(rows) != 12 {
		t.Fatalf("%d rows", len(rows))
	}
}
