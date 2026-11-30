package load_test

import (
	"os"
	"runtime"
	"strconv"
	"testing"

	"github.com/birdtable/go-proc/load"
	"github.com/birdtable/go-testkit"
)

// helperOnline is the argument that makes the test binary a helper in place of the tests, the
// count of CPUs online it expects after it. It answers by its exit code alone: helperAgrees when
// load.Online gives that count with no error and runtime.NumCPU() is 1, helperOnlineDiffers when
// Online gives another count or an error, and helperNumCPUNotOne when NumCPU is not 1.
const helperOnline = "load-helper:online"

// The helper's exit codes.
const (
	helperAgrees        = 0
	helperOnlineDiffers = 10
	helperNumCPUNotOne  = 11
)

// TestMain is a helper when the binary was started as one, and otherwise starts the tests from the
// environment testkit.Main makes, as every package's here does: the go, sysctl, getconf and taskset
// children the tests start get no setting or token of the person's.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == helperOnline {
		os.Exit(onlineHelper(os.Args[2]))
	}
	// go-proc's policy: a go a test starts reads no workspace. testkit pins none, so it is set here and kept.
	if err := os.Setenv("GOWORK", "off"); err != nil {
		panic(err)
	}
	code, err := testkit.Main(m, testkit.Keep("GOWORK"))
	if err != nil {
		panic(err)
	}
	os.Exit(code)
}

// onlineHelper is the helper's exit code for the count it expects, want.
func onlineHelper(want string) int {
	if n, err := load.Online(); err != nil || strconv.Itoa(n) != want {
		return helperOnlineDiffers
	}
	if runtime.NumCPU() != 1 {
		return helperNumCPUNotOne
	}
	return helperAgrees
}
