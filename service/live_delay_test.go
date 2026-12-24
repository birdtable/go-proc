//go:build live

package service

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAJobStoppedAndStartedAgainAndItsRestartDelayOnMacOS: built with -tags live, on macOS, a made-up
// agent of the user's scope with RestartOnFailure and a RestartDelay of 20 seconds, whose program exits
// 0 on SIGTERM, is ended and run again, by Stop and then Start and by Restart, each once after it ran
// longer than that delay and once after it ran a few seconds. The program makes a file as it starts,
// whose time is the start's. After Stop and Start it starts again within half the delay of Stop's
// return, in both cases. Restart of one that ran longer starts it within half the delay of the call,
// and of one that ran a few seconds only once the delay has passed since its last start, at most half
// the delay later. Logged for each, with the macOS version: how long the calls took and when the
// program started again. The agent is removed after the test, whatever the test found. On another
// system it checks nothing.
//
// What it costs when this fails: a job stays down for its RestartDelay, or for good, where the
// package's doc says that it runs at once, or a caller of Restart is told of a wait there is none of.
func TestAJobStoppedAndStartedAgainAndItsRestartDelayOnMacOS(t *testing.T) {
	t.Parallel()
	if here().goos != "darwin" {
		return
	}
	const delay = 20 * time.Second
	run := realTool()
	version, code, err := run(t.Context(), []string{"sw_vers", "-productVersion"})
	if err != nil || code != 0 {
		t.Fatalf("sw_vers -productVersion: exit %d, %v", code, err)
	}
	for _, c := range []struct {
		name    string
		ran     time.Duration
		restart bool // by Restart, and not by Stop and then Start
		held    bool // launchd waits until the delay has passed since the last start
	}{
		{"ran longer than the delay", delay + 5*time.Second, false, false},
		{"ran a few seconds", 3 * time.Second, false, false},
		{"ran longer than the delay, by Restart", delay + 5*time.Second, true, false},
		{"ran a few seconds, by Restart", 3 * time.Second, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := make([]byte, 6)
			if _, err := rand.Read(b); err != nil {
				t.Fatal(err)
			}
			script := filepath.Join(t.TempDir(), "job.sh")
			// The loop's sleep is short, as sh runs a trap only once the command it waits for has ended.
			body := "trap ': > \"$0.ended\"; exit 0' TERM\n: > \"$0.started\"\nwhile :; do sleep 0.1; done\n"
			if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			p, err := Description{Name: "com.example.app." + hex.EncodeToString(b), Argv: []string{"/bin/sh", script}, Restart: RestartOnFailure, RestartDelay: delay}.Plan()
			if err != nil {
				t.Fatal(err)
			}
			// started is when the program last started, by the file it made then, which is taken away.
			started := func(step string) time.Time {
				t.Helper()
				var at time.Time
				if !within(delay+40*time.Second, func() bool {
					st, err := os.Stat(script + ".started")
					if err == nil {
						at = st.ModTime()
					}
					return err == nil
				}) {
					t.Fatalf("after %s the program did not start in %s", step, delay+40*time.Second)
				}
				if err := os.Remove(script + ".started"); err != nil {
					t.Fatal(err)
				}
				return at
			}
			installed(t, p, run)
			first := started("Install")
			ended := func() bool { _, err := os.Stat(script + ".ended"); return err == nil }
			if within(time.Until(first.Add(c.ran)), ended) {
				t.Fatalf("the program ended before it had run %s, and nothing had stopped it", c.ran)
			}

			// from is when the wait for the new start begins: Stop's return, or Restart's call.
			call := time.Now()
			from, step := call, "Restart"
			if c.restart {
				err = Restart(t.Context(), p, run)
			} else {
				if err := Stop(t.Context(), p, run); err != nil {
					t.Fatalf("Stop: %v", err)
				}
				from, step = time.Now(), "Start"
				err = Start(t.Context(), p, run)
			}
			returned := time.Now()
			if err != nil {
				t.Fatalf("%s: %v", step, err)
			}
			if !ended() {
				t.Errorf("the program did not end by its own exit 0 before %s ran it again", step)
			}
			again := started(step)
			wait, apart, ms := again.Sub(from), again.Sub(first), time.Millisecond
			t.Logf("macOS %s, RestartDelay %s, the program ran %s: Stop took %s, %s took %s, and the program started %s after Stop returned or Restart was called, %s after its last start",
				bytes.TrimSpace(version), delay, call.Sub(first).Round(ms), from.Sub(call).Round(ms), step, returned.Sub(from).Round(ms), wait.Round(ms), apart.Round(ms))
			// A start's time is read a little after launchd's own, so a second less than the delay is still it.
			if c.held && (apart < delay-time.Second || apart >= delay+delay/2) {
				t.Errorf("after %s the program started %s after its last start, want the delay of %s and less than half of it more", step, apart.Round(ms), delay)
			}
			if !c.held && wait >= delay/2 {
				t.Errorf("after %s the program started after %s, want less than %s: launchd waited for the RestartDelay", step, wait.Round(ms), delay/2)
			}
		})
	}
}
