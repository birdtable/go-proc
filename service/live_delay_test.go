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
// 0 on SIGTERM, is ended by Stop and run again by Start, once after it ran longer than that delay and
// once after it ran a few seconds. The program makes a file as it starts, whose time is the start's.
// Each time the program starts again within half the delay of Stop's return, so the delay is not
// waited for: counted from the program's last start or from its end, it would hold one of the two cases
// longer. Logged for each, with the macOS version: how long Stop took, how long Start took, and the time
// from Stop's return to the new start, which can come before Start returns. The agent is removed after
// the test, whatever the test found. On another system it checks nothing.
//
// What it costs when this fails: a job that was stopped and started again stays down for as long as its
// RestartDelay, or for good, where the package's doc says that it runs at once.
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
		name string
		ran  time.Duration
	}{
		{"ran longer than the delay", delay + 5*time.Second},
		{"ran a few seconds", 3 * time.Second},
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

			stop := time.Now()
			if err := Stop(t.Context(), p, run); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			stopped := time.Now()
			if !ended() {
				t.Fatal("the program did not end by its own exit 0 at Stop")
			}
			if err := Start(t.Context(), p, run); err != nil {
				t.Fatalf("Start: %v", err)
			}
			returned := time.Now()
			again := started("Start")
			ms := time.Millisecond
			t.Logf("macOS %s, RestartDelay %s, the program ran %s before Stop: Stop took %s, Start took %s, and the program started %s after Stop returned, %s after its last start",
				bytes.TrimSpace(version), delay, stop.Sub(first).Round(ms), stopped.Sub(stop).Round(ms), returned.Sub(stopped).Round(ms), again.Sub(stopped).Round(ms), again.Sub(first).Round(ms))
			if wait := again.Sub(stopped); wait >= delay/2 {
				t.Errorf("the program started %s after Stop returned, want less than %s: launchd waited for the RestartDelay", wait.Round(ms), delay/2)
			}
		})
	}
}
