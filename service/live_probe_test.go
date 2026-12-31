//go:build live && darwin

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAPlistWrittenBeforeACutIsLoadedByTheNextInstall: with a changed plist on disk already, as an
// Install that ended between its write and its bootout leaves it, the same Install has launchd run the
// new one.
func TestAPlistWrittenBeforeACutIsLoadedByTheNextInstall(t *testing.T) {
	t.Parallel()
	made, run := runningPlan(t)
	folder := filepath.Dir(made.Files[0].Path)
	from := launchdPlan(made.Name, folder, "/bin/sleep", "600", true)
	to := launchdPlan(made.Name, folder, "/bin/sleep", "601", true)
	installed(t, from, run)
	u := loginUnit{p: from, run: run}
	pid := u.runs(t, "Install", 0)
	if err := os.WriteFile(to.Files[0].Path, to.Files[0].Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Install(t.Context(), to, run); err != nil {
		t.Fatalf("the Install after the cut: %v", err)
	}
	if !within(15*time.Second, func() bool { return u.now(t) != pid }) {
		t.Errorf("the Install after the cut is no error, and 15 seconds later launchd still runs pid %d, the old plist's", pid)
	}
}

const translocate = `import Foundation
let app = URL(fileURLWithPath: CommandLine.arguments[1]) as CFURL
typealias Create = @convention(c) (CFURL, CFURL?, UnsafeMutablePointer<Unmanaged<CFError>?>?) -> Unmanaged<CFURL>?
guard let lib = dlopen("/System/Library/Frameworks/Security.framework/Security", RTLD_NOW),
  let sym = dlsym(lib, "SecTranslocateCreateSecureDirectoryForURL") else { print("no such function"); exit(3) }
var err: Unmanaged<CFError>?
guard let made = unsafeBitCast(sym, to: Create.self)(app, nil, &err) else {
  print("not translocated: \(String(describing: err?.takeRetainedValue()))"); exit(4) }
print((made.takeRetainedValue() as URL).path)
`

// TestATranslocatedAppIsOnAMountOfTheKindNullfs: macOS's own App Translocation, asked for a made-up app
// in quarantine, gives a place whose mount's kind is nullfs, and a Move to a program there is refused.
func TestATranslocatedAppIsOnAMountOfTheKindNullfs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	app := filepath.Join(dir, "App.app")
	program := filepath.Join(app, "Contents", "MacOS", "App")
	if err := os.MkdirAll(filepath.Dir(program), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		program: "#!/bin/sh\nexec /bin/sleep 600\n",
		filepath.Join(app, "Contents", "Info.plist"): `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleExecutable</key><string>App</string><key>CFBundleIdentifier</key><string>com.example.app</string><key>CFBundlePackageType</key><string>APPL</string></dict></plist>
`,
		filepath.Join(dir, "translocate.swift"): translocate,
	} {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	run := realTool()
	if out, code, err := run(t.Context(), []string{"/usr/bin/xattr", "-w", "com.apple.quarantine", "0081;00000000;App;", app}); err != nil || code != 0 {
		t.Fatalf("xattr: %d, %v: %s", code, err, out)
	}
	out, code, err := run(t.Context(), []string{"/usr/bin/swift", filepath.Join(dir, "translocate.swift"), app})
	if err != nil || code != 0 {
		t.Fatalf("the translocation: exit %d, %v: %s", code, err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	place := lines[len(lines)-1]
	at := filepath.Join(place, "Contents", "MacOS", "App")
	kind, err := mountKind(at)
	t.Logf("macOS put %s at %s, on a mount of the kind %q (%v)", app, place, kind, err)
	if place == app || kind != "nullfs" {
		t.Errorf("the mount of the translocated app is %q at %s, want nullfs at another place", kind, place)
	}
	refused := here().notTranslocated(at)
	t.Logf("Move would answer: %v", refused)
	if refused == nil {
		t.Error("a program there is not refused")
	}
}
