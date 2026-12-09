//go:build !windows

package workflows

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
	"github.com/birdtable/go-testkit"
)

// TestVerdictIsRedForARunByHandWithRunSet runs verdict's step as Actions does, under bash, with
// each row's results of the jobs it needs and its run input, read from inputs.run, and wants its
// exit. A run by hand with run set is one system's named tests and no other job: a green verdict
// there would stand at the head it ran on as the whole run's, the check main's rules require, so it
// is red whatever its jobs end as, the change the changelog alone included, and never skips.
// Without run, it is green on every job green or on scope's skip of a change that is no code, and red on any
// other job's red, cancel or skip.
//
// What it costs when this fails: one test dispatched at a pull request's head puts a green verdict
// there, and the pull request can land on that test alone.
func TestVerdictIsRedForARunByHandWithRunSet(t *testing.T) {
	t.Parallel()
	script := stepScript(t, testYML, "  verdict:", "      - name: every job of the run is green")
	b, err := os.ReadFile(testYML)
	if err != nil {
		t.Fatal(err)
	}
	if _, job, ok := strings.Cut(string(b), "\n  verdict:\n"); !ok || !strings.Contains(job, "\n          RUN: ${{ inputs.run }}\n") {
		t.Errorf("%s's verdict step does not read run from inputs.run as RUN", testYML)
	}
	green := map[string]string{
		"SCOPE": "success", "CODE": "true", "LIVE_WANTED": "true", "RUN": "",
		"TEST": "success", "CHECKS": "success", "GRAGAS": "success", "CONTAINED": "success", "LIVE": "success",
	}
	for _, c := range []struct {
		name string
		set  map[string]string
		code int
		says string
	}{
		{name: "a full run, every job green", code: 0},
		{name: "a full run, checks red", set: map[string]string{"CHECKS": "failure"}, code: 1},
		{name: "a full run, contained cancelled", set: map[string]string{"CONTAINED": "cancelled"}, code: 1},
		{name: "a full run, scope red", set: map[string]string{
			"SCOPE": "failure", "CODE": "", "LIVE_WANTED": "", "TEST": "skipped", "CHECKS": "skipped",
			"GRAGAS": "skipped", "CONTAINED": "skipped", "LIVE": "skipped",
		}, code: 1},
		{name: "a changelog change alone", set: map[string]string{
			"CODE": "false", "LIVE_WANTED": "false", "TEST": "skipped", "CHECKS": "skipped",
			"GRAGAS": "skipped", "CONTAINED": "skipped", "LIVE": "skipped",
		}, code: 0},
		{name: "a run by hand with run set, its test job green", set: map[string]string{
			"RUN": "^TestX$", "CHECKS": "skipped", "GRAGAS": "skipped", "CONTAINED": "skipped", "LIVE": "skipped",
		}, code: 1, says: "a run by hand with run set gives no verdict"},
		{name: "a run by hand with run set, scope reading no code", set: map[string]string{
			"RUN": "^TestX$", "CODE": "false", "CHECKS": "skipped", "GRAGAS": "skipped",
			"CONTAINED": "skipped", "LIVE": "skipped",
		}, code: 1, says: "a run by hand with run set gives no verdict"},
		{name: "a run by hand with run set, scope red", set: map[string]string{
			"RUN": "^TestX$", "SCOPE": "failure", "CODE": "", "LIVE_WANTED": "", "TEST": "skipped",
			"CHECKS": "skipped", "GRAGAS": "skipped", "CONTAINED": "skipped", "LIVE": "skipped",
		}, code: 1, says: "a run by hand with run set gives no verdict"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := append(testkit.Clean(os.Environ()), "GITHUB_STEP_SUMMARY="+filepath.Join(t.TempDir(), "summary"))
			for k, v := range green {
				if s, ok := c.set[k]; ok {
					v = s
				}
				env = append(env, k+"="+v)
			}
			r, err := proc.Run(t.Context(), proc.Cmd{
				Path:      bash,
				Args:      []string{"--noprofile", "--norc", "-eo", "pipefail", "-c", script},
				Dir:       t.TempDir(),
				Env:       env,
				Timeout:   time.Minute,
				MaxOutput: 1 << 20,
			})
			if err != nil {
				t.Fatalf("verdict's step: %v", err)
			}
			if r.Code != c.code {
				t.Errorf("%s: verdict's step exited %d, want %d; it printed %q", c.name, r.Code, c.code, r.Stdout)
			}
			if !strings.Contains(string(r.Stdout), c.says) {
				t.Errorf("%s: verdict's step printed %q, want it to say %q", c.name, r.Stdout, c.says)
			}
		})
	}
}
