//go:build live && unix

package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-testkit"
)

// activated is service/testdata/activated, the program that takes its socket by go-socket's
// listen.Activated as a caller's does, built and copied into dir, which the system's own manager
// can run it from.
func activated(t *testing.T, dir string) string {
	t.Helper()
	return testkit.Build("service/testdata/activated").Install(t, dir, "activated")
}

// liveID is a made-up name's random part.
func liveID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// logOf is the program's log at path, for a failure's message, or why it could not be read.
func logOf(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "the program's log could not be read: " + err.Error()
	}
	return "the program's log:\n" + string(b)
}

// listening fails the test unless the path holds a socket of mode 0600 and a connection to it,
// tried for 30 seconds while it is refused, is answered with name, as activated answers when it
// took the socket passed under that name.
func listening(t *testing.T, step, path, name, log string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Type() != fs.ModeSocket || info.Mode().Perm() != 0o600 {
		t.Fatalf("after %s the socket's path %s holds %v (%v), want a socket of mode 0600", step, path, info, err)
	}
	deadline := time.Now().Add(30 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var d net.Dialer
	for {
		c, err := d.DialContext(t.Context(), "unix", path)
		if err == nil {
			got, rerr := answerOf(c)
			if rerr != nil || got != name {
				t.Fatalf("after %s a connection to %s was answered %q (%v), want %q\n%s", step, path, got, rerr, name, logOf(log))
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s no connection to %s was answered in 30 seconds: %v\n%s", step, path, err, logOf(log))
		}
		<-tick.C
	}
}

// answerOf is the line c is answered with, its line end taken off, read within 30 seconds; c is
// closed.
func answerOf(c net.Conn) (string, error) {
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	return strings.TrimSuffix(line, "\n"), err
}

// TestALinuxPathSocketIsPassedToItsServiceAndFollowsTheDescription: built with -tags live, on
// systemd's user manager, a made-up service of activated with a path socket is installed: the path
// holds a socket of mode 0600, and a connection is answered by the program, which took the socket by
// listen.Activated(Name). Installed again with no socket, its socket unit's file is gone and the
// path is refused. Installed again with the socket added back, and again with the path changed, a
// connection to the path it now names is answered and one to the path it named before is refused.
// It is removed after the test whatever the test found. Another system checks nothing, and one with
// no user manager skips, with the reason.
//
// What it costs when this fails: an Install with a socket added to a service that runs fails, as
// systemd refuses to start a socket unit whose service runs, or one with the path changed leaves the
// program listening on the old path and not the new, or a Description with no socket left the old
// path answered by the program that still holds it.
func TestALinuxPathSocketIsPassedToItsServiceAndFollowsTheDescription(t *testing.T) {
	t.Parallel()
	if here().goos != "linux" {
		return
	}
	run := realTool("XDG_RUNTIME_DIR=/run/user/" + strconv.Itoa(os.Getuid()))
	if out, code, err := run(t.Context(), []string{"systemctl", "--user", "show-environment"}); code != 0 || err != nil {
		t.Skipf("this system has no user manager for systemctl --user to reach (exit %d, %v): %s", code, err, bytes.TrimSpace(out))
	}
	dir := testkit.ShortDir(t)
	name, log := "app-"+liveID(t), filepath.Join(dir, "log")
	bin := activated(t, dir)
	// The runtime folder of the user's manager is on its search path; the config folder under the
	// test's own home is not.
	h := here()
	h.folders = h.folders[1:]
	plan := func(sock string) Plan {
		d := Description{Name: name, Argv: []string{bin, name}, Log: log}
		if sock != "" {
			d.Sockets = []string{sock}
		}
		p, err := render(h, d)
		if err != nil {
			t.Fatalf("the plan with the socket %q: %v", sock, err)
		}
		return p
	}
	t.Cleanup(func() {
		if err := Remove(context.WithoutCancel(t.Context()), plan(""), run); err != nil {
			t.Errorf("the made-up service %s could not be removed after the test: %v", name, err)
		}
	})
	first, second := filepath.Join(dir, "1.sock"), filepath.Join(dir, "2.sock")
	unit := filepath.Join(h.folders[0], name+".socket")
	for _, s := range []struct{ step, sock, refused string }{
		{"the install with a socket", first, ""},
		{"the install again with none", "", first},
		{"the install again with the socket added", first, ""},
		{"the install again with its path changed", second, first},
	} {
		if err := Install(t.Context(), plan(s.sock), run); err != nil {
			t.Fatalf("%s: %v\n%s", s.step, err, logOf(log))
		}
		if s.sock != "" {
			listening(t, s.step, s.sock, name, log)
		} else if _, err := os.Lstat(unit); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("after %s the socket unit %s is there: %v", s.step, unit, err)
		}
		if s.refused == "" {
			continue
		}
		var d net.Dialer
		if c, err := d.DialContext(t.Context(), "unix", s.refused); err == nil {
			got, _ := answerOf(c)
			t.Errorf("after %s a connection to %s, which the plan no longer names, was taken and answered %q", s.step, s.refused, got)
		}
	}
}

// TestAMacOSPathSocketIsPassedToItsJob: built with -tags live, in launchd's login session, a
// made-up job of activated with a path socket is installed: the path holds a socket of mode 0600,
// and a connection is answered by the program, which took the socket by listen.Activated(Name). It
// is removed after the test whatever the test found. Another system checks nothing, and one with no
// login session skips, with the reason.
//
// What it costs when this fails: the plist's Sockets key is not one launchd passes under the name
// Activated asks for, or its path is made with a mode that lets another account connect.
func TestAMacOSPathSocketIsPassedToItsJob(t *testing.T) {
	t.Parallel()
	if here().goos != "darwin" {
		return
	}
	run := realTool()
	session := "gui/" + strconv.Itoa(os.Getuid())
	if _, code, err := run(t.Context(), []string{"launchctl", "print", session}); code != 0 || err != nil {
		t.Skipf("this system has no login session %s for launchctl to bootstrap into (exit %d, %v)", session, code, err)
	}
	dir := testkit.ShortDir(t)
	name, log, sock := "com.example.app."+liveID(t), filepath.Join(dir, "log"), filepath.Join(dir, "1.sock")
	p, err := Description{Name: name, Argv: []string{activated(t, dir), name}, Log: log, Sockets: []string{sock}}.Plan()
	if err != nil {
		t.Fatalf("the plan: %v", err)
	}
	installed(t, p, run)
	listening(t, "the install", sock, name, log)
}

// TestALinuxSocketServiceStoppedListensNoMoreAndStartedListensAgain: built with -tags live, on
// systemd's user manager, a made-up service of activated with a path socket, installed and
// answering on its path, is stopped: Query reads it installed, enabled and not active, and a
// connection to the path is refused, as systemd stopped its socket unit with it. Started, a
// connection is answered by the program again. Then its service's file is removed and its socket unit
// left alone, which Units lists, and Stop and Remove take by its name (leftAlone). It is removed after
// the test whatever the test found. Another system checks nothing, and one with no user manager skips,
// with the reason. Before the stop, systemctl show gives back its Title, with every kind of odd
// character, exactly; and installed again with another, it shows that one, and the program runs on as
// the same pid.
//
// What it costs when this fails: systemd shows a person another text than the service's title, or a new
// title ends the program; a stopped service's socket still takes connections and starts its
// program again on the first one, or a service started again has no socket listening for it; or a
// program that clears up by what Units lists is told that a stop failed which did not, as systemctl
// exits 5 for the service that is gone, or leaves the path listening.
func TestALinuxSocketServiceStoppedListensNoMoreAndStartedListensAgain(t *testing.T) {
	t.Parallel()
	if here().goos != "linux" {
		return
	}
	run := realTool("XDG_RUNTIME_DIR=/run/user/" + strconv.Itoa(os.Getuid()))
	if out, code, err := run(t.Context(), []string{"systemctl", "--user", "show-environment"}); code != 0 || err != nil {
		t.Skipf("this system has no user manager for systemctl --user to reach (exit %d, %v): %s", code, err, bytes.TrimSpace(out))
	}
	dir := testkit.ShortDir(t)
	name, log, sock := "app-"+liveID(t), filepath.Join(dir, "log"), filepath.Join(dir, "1.sock")
	// The runtime folder of the user's manager is on its search path; the config folder under the
	// test's own home is not.
	h := here()
	h.folders = h.folders[1:]
	d := Description{Name: name, Title: oddTitle, Argv: []string{activated(t, dir), name}, Log: log, Sockets: []string{sock}}
	p, err := render(h, d)
	if err != nil {
		t.Fatalf("the plan: %v", err)
	}
	installed(t, p, run)
	listening(t, "the install", sock, name, log)
	pid := titled(t, p, run, d.Title)
	d.Title = "Another title"
	if p, err = render(h, d); err != nil {
		t.Fatalf("the plan with another title: %v", err)
	}
	if err := Install(t.Context(), p, run); err != nil {
		t.Fatalf("the install with another title: %v\n%s", err, logOf(log))
	}
	if now := titled(t, p, run, d.Title); now != pid {
		t.Errorf("after the install with another title the program is %d, want %d as before it", now, pid)
	}
	listening(t, "the install with another title", sock, name, log)
	if err := Stop(t.Context(), p, run); err != nil {
		t.Fatalf("Stop: %v\n%s", err, logOf(log))
	}
	if st, err := Query(t.Context(), p, run); err != nil || !st.Installed || !st.Enabled || !st.ActiveKnown || st.Active {
		t.Errorf("after Stop Query reads %+v, %v; want installed, enabled and not active", st, err)
	}
	var dialer net.Dialer
	if c, err := dialer.DialContext(t.Context(), "unix", sock); err == nil {
		got, _ := answerOf(c)
		t.Errorf("after Stop a connection to %s was taken and answered %q; want it refused", sock, got)
	}
	if err := Start(t.Context(), p, run); err != nil {
		t.Fatalf("Start: %v\n%s", err, logOf(log))
	}
	listening(t, "Start after Stop", sock, name, log)
	leftAlone(t, h, name, sock, run)
}

// titled is the pid of the installed service p, which runs. It fails the test unless systemd's
// Description of it is title, exactly.
func titled(t *testing.T, p Plan, run Runner, title string) int {
	t.Helper()
	out, code, err := run(t.Context(), []string{"systemctl", "--user", "show", "-p", "Description", "--value", p.Name})
	if err != nil || code != 0 || string(out) != title+"\n" {
		t.Errorf("systemd shows %s as %q (exit %d, %v), want the title %q", p.Name, out, code, err, title)
	}
	d, err := Detail(t.Context(), p, run)
	if err != nil || d.PID <= 0 {
		t.Fatalf("Detail of %s reads %+v, %v; want a pid", p.Name, d, err)
	}
	return d.PID
}

// leftAlone disables and stops the installed service name and removes its file, as by hand, so systemd
// listens on its socket's path sock still. It fails the test unless Units then lists the name, Stop of
// the plan Stored gives of it is no error and has a connection to the path refused, and Remove of that
// plan has Units list the name no more.
func leftAlone(t *testing.T, h host, name, sock string, run Runner) {
	t.Helper()
	service := name + ".service"
	must := func(argv ...string) {
		t.Helper()
		if out, code, err := run(t.Context(), argv); code != 0 || err != nil {
			t.Fatalf("%q exited %d (%v): %s", argv, code, err, bytes.TrimSpace(out))
		}
	}
	must("systemctl", "--user", "disable", "--now", service)
	if err := os.Remove(filepath.Join(h.folders[0], service)); err != nil {
		t.Fatal(err)
	}
	must("systemctl", "--user", "daemon-reload")
	must("systemctl", "--user", "is-active", name+".socket")

	listed := func(step string, want bool) {
		t.Helper()
		if got, err := units(t.Context(), h, name, User, run); err != nil || slices.Contains(got, name) != want {
			t.Errorf("%s Units is %q, %v; want %s listed %t", step, got, err, name, want)
		}
	}
	listed("with the socket unit alone", true)
	s, err := stored(h, name, User)
	if err != nil {
		t.Fatalf("Stored(%q): %v", name, err)
	}
	if err := stop(t.Context(), h, s, run); err != nil {
		t.Errorf("Stop of the socket unit alone: %v", err)
	}
	var d net.Dialer
	if c, err := d.DialContext(t.Context(), "unix", sock); err == nil {
		_ = c.Close()
		t.Errorf("after Stop a connection to %s was taken; want it refused", sock)
	}
	if err := remove(t.Context(), h, s, run); err != nil {
		t.Errorf("Remove of the socket unit alone: %v", err)
	}
	listed("after Remove", false)
}

// TestALinuxSocketServiceIsSetToStartAtLoginAndNotWithItsSocket: built with -tags live, on systemd's
// user manager, Enable of a made-up service of activated with a path socket has systemd answer enabled
// for the service and for its socket unit, and a connection to the path is refused. Started, a
// connection is answered. Disable while it runs has systemd answer disabled for both, and a connection
// is answered still. Enabled again, and then disabled by a plan of the Description with no socket,
// both are disabled, and a connection is answered still. It is removed after the test whatever the
// test found. Another system checks nothing, and one with no user manager skips, with the reason.
//
// What it costs when this fails: a service set not to start at login has its socket listen from the
// next login on, and the first connection starts it; or Enable leaves the service with no socket.
func TestALinuxSocketServiceIsSetToStartAtLoginAndNotWithItsSocket(t *testing.T) {
	t.Parallel()
	if here().goos != "linux" {
		return
	}
	run := realTool("XDG_RUNTIME_DIR=/run/user/" + strconv.Itoa(os.Getuid()))
	if out, code, err := run(t.Context(), []string{"systemctl", "--user", "show-environment"}); code != 0 || err != nil {
		t.Skipf("this system has no user manager for systemctl --user to reach (exit %d, %v): %s", code, err, bytes.TrimSpace(out))
	}
	dir := testkit.ShortDir(t)
	name, log, sock := "app-"+liveID(t), filepath.Join(dir, "log"), filepath.Join(dir, "1.sock")
	// The runtime folder of the user's manager is on its search path; the config folder under the
	// test's own home is not.
	h := here()
	h.folders = h.folders[1:]
	d := Description{Name: name, Argv: []string{activated(t, dir), name}, Log: log, Sockets: []string{sock}}
	p, err := render(h, d)
	if err != nil {
		t.Fatalf("the plan: %v", err)
	}
	d.Sockets = nil
	without, err := render(h, d)
	if err != nil {
		t.Fatalf("the plan with no socket: %v", err)
	}
	t.Cleanup(func() {
		if err := Remove(context.WithoutCancel(t.Context()), p, run); err != nil {
			t.Errorf("the made-up service %s could not be removed after the test: %v", name, err)
		}
	})
	both := func(step, want string) {
		t.Helper()
		var got []string
		for _, unit := range []string{name + ".service", name + ".socket"} {
			out, _, err := run(t.Context(), []string{"systemctl", "--user", "is-enabled", unit}) // it exits 1 for disabled
			if err != nil {
				t.Fatalf("systemctl is-enabled %s: %v", unit, err)
			}
			got = append(got, string(bytes.TrimSpace(out)))
		}
		if !slices.Equal(got, []string{want, want}) {
			t.Errorf("after %s systemd answers %q for the service and its socket unit, want %s for each", step, got, want)
		}
	}

	if err := Enable(t.Context(), p, run); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	both("Enable", "enabled")
	var dial net.Dialer
	if c, err := dial.DialContext(t.Context(), "unix", sock); err == nil {
		got, _ := answerOf(c)
		t.Errorf("after Enable a connection to %s was taken and answered %q; want it refused, as nothing was started", sock, got)
	}
	if err := Start(t.Context(), p, run); err != nil {
		t.Fatalf("Start: %v\n%s", err, logOf(log))
	}
	listening(t, "Start after Enable", sock, name, log)
	if err := Disable(t.Context(), p, run); err != nil {
		t.Fatalf("Disable while it runs: %v", err)
	}
	both("Disable while it runs", "disabled")
	listening(t, "Disable while it runs", sock, name, log)
	if err := Enable(t.Context(), p, run); err != nil {
		t.Fatalf("Enable while it runs: %v", err)
	}
	both("Enable while it runs", "enabled")
	if err := Disable(t.Context(), without, run); err != nil {
		t.Fatalf("Disable by a plan with no socket: %v", err)
	}
	both("Disable by a plan with no socket", "disabled")
	listening(t, "Disable by a plan with no socket", sock, name, log)
}
