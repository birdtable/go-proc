package service

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// TestEachNewFieldIsInThePlannedUnitAndProgramReadsTheArgvBack: a description's Dir, Log and
// RestartDelay render on Linux as WorkingDirectory=, StandardOutput= and StandardError= each
// append: to the one file, and RestartSec=, and on macOS as WorkingDirectory, StandardOutPath and
// StandardErrorPath to the one file, and ThrottleInterval, each exactly so, with the plan's Log the
// description's; and Program reads back from the written file the argv the description gave, with
// spaces, quotes, a %, a $, a newline, a carriage return, a tab, a backslash, a semicolon and an
// empty argument among them, on both systems.
//
// What it costs when this fails: a service runs in another folder than its description names,
// writes its output nowhere the app reads, restarts at once where it was told to wait, or skein reads
// back from a stored unit a program other than the one it is run with.
func TestEachNewFieldIsInThePlannedUnitAndProgramReadsTheArgvBack(t *testing.T) {
	t.Parallel()
	rows := []struct {
		goos string
		d    Description
		body string
	}{
		{"linux", Description{Name: "app", Argv: []string{"/usr/bin/app", "a b"}, Dir: "/srv/app 50%", Log: "/var/log/app 10%.log", Restart: RestartOnFailure, RestartDelay: 5 * time.Second},
			"[Service]\nExecStart=/usr/bin/app \"a b\"\nWorkingDirectory=/srv/app 50%%\nStandardOutput=append:/var/log/app 10%%.log\nStandardError=append:/var/log/app 10%%.log\nRestart=on-failure\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n"},
		{"darwin", Description{Name: "com.example.app", Argv: []string{"/usr/bin/app", "a<b"}, Dir: "/srv/a&b", Log: "/var/log/app.log", Restart: RestartAlways, RestartDelay: 10 * time.Second},
			"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\"><dict>\n<key>Label</key><string>com.example.app</string>\n<key>ProgramArguments</key><array><string>/usr/bin/app</string><string>a&lt;b</string></array>\n<key>WorkingDirectory</key><string>/srv/a&amp;b</string>\n<key>RunAtLoad</key><true/>\n<key>StandardOutPath</key><string>/var/log/app.log</string>\n<key>StandardErrorPath</key><string>/var/log/app.log</string>\n<key>KeepAlive</key><true/>\n<key>ThrottleInterval</key><integer>10</integer>\n</dict></plist>\n"},
	}
	for _, r := range rows {
		h := hostOf(r.goos, t.TempDir())
		p, err := render(h, r.d)
		if err != nil {
			t.Errorf("%s, %+v: %v", r.goos, r.d, err)
			continue
		}
		if len(p.Files) != 1 || p.Files[0].Body != r.body || p.Log != r.d.Log {
			t.Errorf("%s, %+v renders\n%+v\nwant the log %s and the body\n%s", r.goos, r.d, p, r.d.Log, r.body)
		}
	}
	argv := []string{"/usr/bin/my app", "--to", "a b", "50%", "$HOME", "%%$$", `q"t`, "a\nb\rc", "", `back\slash\`, "semi;colon", "it's", "\ttab", "<&>"}
	for goos, name := range map[string]string{"linux": "app", "darwin": "com.example.app"} {
		h := hostOf(goos, t.TempDir())
		d := Description{Name: name, Argv: argv, Dir: "/srv/app", Log: "/var/log/app.log", Restart: RestartOnFailure, RestartDelay: time.Second}
		p, err := render(h, d)
		if err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		if _, err := write(p.Files); err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		got, err := program(h, p)
		if err != nil || !slices.Equal(got, argv) {
			t.Errorf("%s: Program of\n%s\nreads %q, %v; want %q", goos, p.Files[0].Body, got, err, argv)
		}
	}
}

// TestANewFieldTheSystemCannotTakeIsRefusedNotDropped: on every system a Dir or Log that is not an
// absolute path, a RestartDelay below zero or not a whole number of seconds, and a RestartDelay with
// RestartNever are refused with ErrUsage; on Linux and macOS so is a Dir or Log not in its clean
// form, and on Linux one that holds a control character or a backslash or ends in whitespace; on
// Windows a Log or a RestartDelay is refused with ErrUsage and a % in Dir with ErrPercent, while a
// Dir is carried (TestADescriptionIsRenderedAsEachSystemsBody); and a Plan with a Log is refused on
// Windows, and with one not absolute and clean elsewhere, before anything is run.
//
// What it costs when this fails: a description's folder, log or delay is dropped without a word on
// the system that cannot carry it, or reaches systemd as another path or a second setting.
func TestANewFieldTheSystemCannotTakeIsRefusedNotDropped(t *testing.T) {
	t.Parallel()
	ok := map[string][]string{"linux": {"/usr/bin/app"}, "darwin": {"/usr/bin/app"}, "windows": {`C:\app.exe`}}
	for _, goos := range []string{"linux", "darwin", "windows"} {
		h := systemHost(goos, t.TempDir(), t.TempDir(), true)
		app := func(d Description) Description {
			d.Name, d.Argv = "app", ok[goos]
			return d
		}
		refused := map[string]Description{
			"a relative folder":        app(Description{Dir: "srv/app"}),
			"a relative log":           app(Description{Log: "app.log"}),
			"a delay of 1.5 s":         app(Description{Restart: RestartOnFailure, RestartDelay: 1500 * time.Millisecond}),
			"a delay of 500 ms":        app(Description{Restart: RestartOnFailure, RestartDelay: 500 * time.Millisecond}),
			"a delay of -1 s":          app(Description{Restart: RestartOnFailure, RestartDelay: -time.Second}),
			"a delay with no restarts": app(Description{Restart: RestartNever, RestartDelay: time.Second}),
		}
		switch goos {
		case "windows":
			refused["a log"] = app(Description{Log: `C:\app.log`})
			refused["a delay of 1 s"] = app(Description{Restart: RestartOnFailure, RestartDelay: time.Second})
			if _, err := render(h, app(Description{Dir: `C:\100%`})); !errors.Is(err, ErrPercent) {
				t.Errorf("windows, a %% in the folder: %v, want ErrPercent", err)
			}
		default:
			for _, p := range []string{"/srv/../app", "/srv/app/", "/srv//app", "/srv/./app"} {
				refused["the folder "+p] = app(Description{Dir: p})
				refused["the log "+p] = app(Description{Log: p})
			}
		}
		if goos == "linux" {
			for _, c := range []string{"\n", "\r", "\x00", "\x7f", `\`} {
				refused["a folder with "+c] = app(Description{Dir: "/srv/a" + c + "b"})
				refused["a log with "+c] = app(Description{Log: "/var/a" + c + "b"})
			}
			refused["a folder that ends in a space"] = app(Description{Dir: "/srv/app "})
			refused["a log that ends in a tab"] = app(Description{Log: "/var/app\t"})
		}
		for what, d := range refused {
			if _, err := render(h, d); !errors.Is(err, ErrUsage) {
				t.Errorf("%s, %s: %v, want ErrUsage", goos, what, err)
			}
		}
		if len(refused) != 6+2*boolInt(goos == "windows")+8*boolInt(goos != "windows")+12*boolInt(goos == "linux") {
			t.Fatalf("%s: %d refusals", goos, len(refused))
		}
	}
	for goos, log := range map[string]string{"windows": `C:\app.log`, "linux": "var/log/app.log", "darwin": "/var/log/../app.log"} {
		user := t.TempDir()
		h := systemHost(goos, user, t.TempDir(), true)
		p := plans(user)[goos]
		p.Log = log
		fake := &system{goos: goos}
		if err := install(t.Context(), h, p, fake.run); !errors.Is(err, ErrUsage) || len(fake.ran) != 0 {
			t.Errorf("%s, a plan with the log %q: %v and ran %q, want ErrUsage and nothing run", goos, log, err, fake.ran)
		}
	}
}
