package service

import (
	"os"
	"slices"
	"testing"

	"github.com/birdtable/go-testkit"
)

// TestMain starts the tests from the environment testkit.Main makes: no GIT_ variable, no setting of
// the person's, and the home, temp and XDG_ folders beneath one removed after the run.
func TestMain(m *testing.M) {
	// go-proc's policy: a go a test starts reads no workspace. testkit pins none, so it is set here and kept.
	if err := os.Setenv("GOWORK", "off"); err != nil {
		panic(err)
	}
	// RUNNER_ENVIRONMENT says whether this is a runner GitHub hosts, which a live test that leaves a
	// line behind for good asks (hostedOnly).
	code, err := testkit.Main(m, testkit.Keep("GOWORK", "RUNNER_ENVIRONMENT"))
	if err != nil {
		panic(err)
	}
	os.Exit(code)
}

// TestTheTestsRunUnderTheIsolateOfTestkitMain: the process's HOME passes testkit.Clean, which keeps
// it only while an Isolate is in force, so TestMain calls testkit.Main.
//
// What it costs when this fails: TestMain no longer calls testkit.Main, and a test that writes a
// unit's files under the home writes them into the person's own.
func TestTheTestsRunUnderTheIsolateOfTestkitMain(t *testing.T) {
	t.Parallel()
	if home := []string{"HOME=" + os.Getenv("HOME")}; !slices.Equal(testkit.Clean(home), home) {
		t.Fatalf("testkit.Clean drops %q, so no Isolate is in force: TestMain does not call testkit.Main", home)
	}
}
