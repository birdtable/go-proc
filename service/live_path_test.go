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

// TestAnAgentWithNoPATHOfItsOwnGetsTheDefaultPATHOnMacOS: built with -tags live, on macOS, a made-up
// agent of the user's scope whose Description sets no Env, and whose program is /usr/bin/printenv PATH
// with no shell between, prints the PATH that ManagerLaunchd's DefaultPATH gives. The agent is removed
// after the test, whatever the test found. A Mac with no login session fails it at the install, so no
// run passes that did not look. On another system it checks nothing.
//
// What it costs when this fails: launchd gives a job another PATH than the package says, so a caller
// that builds on it runs another program than the one meant, or finds none.
func TestAnAgentWithNoPATHOfItsOwnGetsTheDefaultPATHOnMacOS(t *testing.T) {
	t.Parallel()
	if here().goos != "darwin" {
		return
	}
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "path")
	p, err := Description{Name: "com.example.app." + hex.EncodeToString(b), Argv: []string{"/usr/bin/printenv", "PATH"}, OneShot: true, Log: log}.Plan()
	if err != nil {
		t.Fatal(err)
	}
	installed(t, p, realTool())
	var got []byte
	if !within(30*time.Second, func() bool {
		got, err = os.ReadFile(log)
		return err == nil && bytes.HasSuffix(got, []byte("\n"))
	}) {
		t.Fatalf("the agent %s printed no PATH in 30s: its log is %q, %v", p.Name, got, err)
	}
	want, ok := ManagerLaunchd.DefaultPATH()
	path := string(bytes.TrimSuffix(got, []byte("\n")))
	if !ok || path != want {
		t.Fatalf("launchd gave an agent with no PATH of its own %q, and DefaultPATH is %q, %t", path, want, ok)
	}
	t.Logf("launchd gave an agent with no PATH of its own %q", path)
}
