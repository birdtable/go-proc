package service

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// TestADescriptionIsRenderedAsEachSystemsBody: one description renders, on each system and in each
// scope, as exactly this unit, plist or task, in the scope's first folder; each rendered plan
// installs and removes on the fake of its system's tool, by an administrator for a System plan.
//
// What it costs when this fails: a program's argument, environment value or account reaches the
// system's manager as something else, a service is not run again where its description said it is,
// or a rendered plan is refused by the package's own check.
func TestADescriptionIsRenderedAsEachSystemsBody(t *testing.T) {
	t.Parallel()
	unixArgs := []string{"/usr/bin/app", "--to", "a b", "50%"}
	env := []string{"HOME=/var/lib/app", `MSG=a "b" $5 10%`}
	rows := []struct {
		goos string
		d    Description
		name string
		body string
	}{
		{"linux", Description{Name: "app", Scope: System, Argv: unixArgs, Env: env, Restart: RestartOnFailure, Account: "app"}, "app.service",
			"[Service]\nExecStart=/usr/bin/app --to \"a b\" 50%%\nEnvironment=HOME=/var/lib/app\nEnvironment=\"MSG=a \\\"b\\\" $5 10%%\"\nRestart=on-failure\nUser=app\n\n[Install]\nWantedBy=multi-user.target\n"},
		{"linux", Description{Name: "app", Scope: System, Argv: []string{"/usr/bin/app", "a\nUser=root"}, Env: []string{"A=b\r\nUser=root"}, Account: "svc$"}, "app.service",
			"[Service]\nExecStart=/usr/bin/app \"a\\nUser=root\"\nEnvironment=\"A=b\\r\\nUser=root\"\nRestart=no\nUser=svc$\n\n[Install]\nWantedBy=multi-user.target\n"},
		{"linux", Description{Name: "app", Argv: []string{"/usr/bin/app"}, OneShot: true}, "app.service",
			"[Service]\nType=oneshot\nExecStart=/usr/bin/app\nRestart=no\n\n[Install]\nWantedBy=default.target\n"},
		{"darwin", Description{Name: "com.example.app", Scope: System, Argv: unixArgs, Env: env, Restart: RestartOnFailure, Account: "app"}, "com.example.app",
			"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\"><dict>\n<key>Label</key><string>com.example.app</string>\n<key>ProgramArguments</key><array><string>/usr/bin/app</string><string>--to</string><string>a b</string><string>50%</string></array>\n<key>RunAtLoad</key><true/>\n<key>EnvironmentVariables</key><dict><key>HOME</key><string>/var/lib/app</string><key>MSG</key><string>a &#34;b&#34; $5 10%</string></dict>\n<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>\n<key>UserName</key><string>app</string>\n</dict></plist>\n"},
		{"darwin", Description{Name: "com.example.app", Argv: []string{"/usr/bin/app"}, Restart: RestartAlways}, "com.example.app",
			"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\"><dict>\n<key>Label</key><string>com.example.app</string>\n<key>ProgramArguments</key><array><string>/usr/bin/app</string></array>\n<key>RunAtLoad</key><true/>\n<key>KeepAlive</key><true/>\n</dict></plist>\n"},
		{"windows", Description{Name: "app", Scope: System, Argv: []string{`C:\Program Files\App\app.exe`, "--to", "a b"}, Restart: RestartOnFailure, Account: "S-1-5-19"}, "app",
			"<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\n<RegistrationInfo><SecurityDescriptor>D:P(A;;FA;;;BA)(A;;FA;;;SY)</SecurityDescriptor></RegistrationInfo>\n<Triggers><BootTrigger><Enabled>true</Enabled></BootTrigger></Triggers>\n<Principals><Principal id=\"Author\"><UserId>S-1-5-19</UserId><LogonType>ServiceAccount</LogonType></Principal></Principals>\n<Settings><Enabled>true</Enabled><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><RestartOnFailure><Interval>PT1M</Interval><Count>999</Count></RestartOnFailure></Settings>\n<Actions Context=\"Author\"><Exec><Command>C:\\Program Files\\App\\app.exe</Command><Arguments>--to &#34;a b&#34;</Arguments></Exec></Actions>\n</Task>\n"},
		{"windows", Description{Name: "app", Scope: System, Argv: []string{`C:\app.exe`}, Account: `example\app`}, "app",
			"<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\n<RegistrationInfo><SecurityDescriptor>D:P(A;;FA;;;BA)(A;;FA;;;SY)</SecurityDescriptor></RegistrationInfo>\n<Triggers><BootTrigger><Enabled>true</Enabled></BootTrigger></Triggers>\n<Principals><Principal id=\"Author\"><UserId>example\\app</UserId><LogonType>S4U</LogonType></Principal></Principals>\n<Settings><Enabled>true</Enabled><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy></Settings>\n<Actions Context=\"Author\"><Exec><Command>C:\\app.exe</Command></Exec></Actions>\n</Task>\n"},
		{"windows", Description{Name: "app", Argv: []string{`\\server\share\app.exe`}}, "app",
			"<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\n<Triggers><LogonTrigger><Enabled>true</Enabled></LogonTrigger></Triggers>\n<Settings><Enabled>true</Enabled><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy></Settings>\n<Actions><Exec><Command>\\\\server\\share\\app.exe</Command></Exec></Actions>\n</Task>\n"},
		{"windows", Description{Name: "app", Argv: []string{`C:\app.exe`, "--to"}, Dir: `C:\srv\a&b`}, "app",
			"<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\n<Triggers><LogonTrigger><Enabled>true</Enabled></LogonTrigger></Triggers>\n<Settings><Enabled>true</Enabled><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy></Settings>\n<Actions><Exec><Command>C:\\app.exe</Command><Arguments>--to</Arguments><WorkingDirectory>C:\\srv\\a&amp;b</WorkingDirectory></Exec></Actions>\n</Task>\n"},
	}
	for _, r := range rows {
		user, sys := t.TempDir(), t.TempDir()
		h := systemHost(r.goos, user, sys, true)
		p, err := render(h, r.d)
		if err != nil {
			t.Errorf("%s, %+v: %v", r.goos, r.d, err)
			continue
		}
		folder := map[Scope]string{User: user, System: sys}[r.d.Scope]
		path := filepath.Join(folder, strings.TrimSuffix(r.name, ".service")+map[string]string{"linux": ".service", "darwin": ".plist"}[r.goos])
		if r.goos == "windows" {
			path = ""
		}
		if p.Name != r.name || p.Scope != r.d.Scope || len(p.Files) != 1 || p.Files[0].Path != path || p.Files[0].Body != r.body || p.Files[0].UTF16 != (r.goos == "windows") {
			t.Errorf("%s, %+v renders\n%+v\nwant the name %s, the path %q and the body\n%s", r.goos, r.d, p, r.name, path, r.body)
		}
		fake := &system{goos: r.goos, files: []string{p.Files[0].Path}}
		if r.d.Scope == System {
			fake.session = "system"
		}
		if err := errors.Join(install(t.Context(), h, p, fake.run), remove(t.Context(), h, p, fake.run)); err != nil {
			t.Errorf("%s, the rendered plan %s on the fake tool: %v", r.goos, p.Name, err)
		}
	}
}

// TestADescriptionTheSystemCannotRenderIsRefused: a description with no program, a program that
// is not an absolute path on its system, a name the package refuses, a scope or restart that is
// none of the package's, an account for a User plan, a one-shot that restarts always, or an
// environment entry that is not NAME=value is refused with ErrUsage on every system; on Linux so
// is an account with whitespace, a control character, a quote, a backslash or a %; on Windows so
// is any environment and a restart always, and a % in the program or its arguments is ErrPercent.
//
// What it costs when this fails: a description renders as a plan whose program the manager cannot
// find, whose environment or restart the system silently drops, that runs as the caller where it
// named another account, or whose User= systemd reads as another account's name.
func TestADescriptionTheSystemCannotRenderIsRefused(t *testing.T) {
	t.Parallel()
	ok := map[string][]string{"linux": {"/usr/bin/app"}, "darwin": {"/usr/bin/app"}, "windows": {`C:\app.exe`}}
	for _, goos := range []string{"linux", "darwin", "windows"} {
		h := systemHost(goos, t.TempDir(), t.TempDir(), true)
		d := Description{Name: "app", Argv: ok[goos]}
		if _, err := render(h, d); err != nil {
			t.Fatalf("%s: the plain description %+v: %v", goos, d, err)
		}
		refused := map[string]Description{
			"no program":                 {Name: "app"},
			"a relative program":         {Name: "app", Argv: []string{"app"}},
			"the other system's program": {Name: "app", Argv: ok[map[string]string{"linux": "windows", "darwin": "windows", "windows": "linux"}[goos]]},
			"a refused name":             {Name: "App", Argv: ok[goos]},
			"a scope of 2":               {Name: "app", Scope: 2, Argv: ok[goos]},
			"a restart of 3":             {Name: "app", Argv: ok[goos], Restart: 3},
			"a restart of -1":            {Name: "app", Argv: ok[goos], Restart: -1},
			"an account for a User plan": {Name: "app", Argv: ok[goos], Account: "nobody"},
			"a one-shot always":          {Name: "app", Argv: ok[goos], OneShot: true, Restart: RestartAlways},
			"an entry with no =":         {Name: "app", Argv: ok[goos], Env: []string{"HOME"}},
			"an entry named 1A":          {Name: "app", Argv: ok[goos], Env: []string{"1A=b"}},
			"an entry named A-B":         {Name: "app", Argv: ok[goos], Env: []string{"A-B=c"}},
			"an entry named nothing":     {Name: "app", Argv: ok[goos], Env: []string{"=c"}},
		}
		if goos == "linux" {
			for _, c := range []string{" ", "\t", "\n", "\r", "\x00", "\x7f", `"`, "'", `\`, "%"} {
				refused[fmt.Sprintf("an account with %q", c)] = Description{Name: "app", Scope: System, Argv: ok[goos], Account: "svc" + c + "x"}
			}
		}
		if goos == "windows" {
			refused["any environment"] = Description{Name: "app", Argv: ok[goos], Env: []string{"A=b"}}
			refused["a restart always"] = Description{Name: "app", Argv: ok[goos], Restart: RestartAlways}
		}
		for what, d := range refused {
			if _, err := render(h, d); !errors.Is(err, ErrUsage) {
				t.Errorf("%s, %s: %v, want ErrUsage", goos, what, err)
			}
		}
		if len(refused) != 13+2*boolInt(goos == "windows")+10*boolInt(goos == "linux") {
			t.Fatalf("%s: %d refusals", goos, len(refused))
		}
	}
	for _, argv := range [][]string{{`C:\100%\app.exe`}, {`C:\app.exe`, "%PATH%"}} {
		if _, err := render(systemHost("windows", "", "", true), Description{Name: "app", Argv: argv}); !errors.Is(err, ErrPercent) {
			t.Errorf("windows, %q: %v, want ErrPercent", argv, err)
		}
	}
	if _, err := render(host{goos: "plan9"}, Description{Name: "app", Argv: []string{"/bin/app"}}); !errors.Is(err, ErrAbsent) {
		t.Errorf("plan9: %v, want ErrAbsent", err)
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
