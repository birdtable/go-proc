package proc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/birdtable/go-proc/internal/homevars"
)

// FileName gives .exe on windows alone, for any id, on any host.
//
// What it costs when this fails: a program written under a name without .exe does not run on
// Windows, or one written with it is not found by its name on Unix.
func TestFileNameIsTheExeRuleOfEachSystem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ goos, id, want string }{
		{"windows", "tool", "tool.exe"},
		{"windows", "bin/tool", "bin/tool.exe"},
		{"windows", "tool.exe", "tool.exe.exe"},
		{"linux", "tool", "tool"},
		{"darwin", "tool", "tool"},
		{"freebsd", "tool.exe", "tool.exe"},
		{"Windows", "tool", "tool"},
	} {
		if got := FileName(tc.goos, tc.id); got != tc.want {
			t.Errorf("FileName(%q, %q) is %q, want %q", tc.goos, tc.id, got, tc.want)
		}
	}
}

// LocalFileName gives what FileName gives for the system the test runs on, as runtime.GOOS names
// it, so the name it gives is this system's and no other's.
//
// What it costs when this fails: a caller that may not name the system writes or looks
// for a program by a name this system doesn't give it, with .exe missing on Windows or added on Unix.
func TestLocalFileNameIsTheNameOnThisSystem(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"tool", "bin/tool", "tool.exe"} {
		if got, want := LocalFileName(id), FileName(hostGOOS(), id); got != want {
			t.Errorf("LocalFileName(%q) is %q, and FileName(%q, %q) is %q", id, got, hostGOOS(), id, want)
		}
	}
}

// ProgramName reads a name by the rule of the system it is of, on any host: on windows either slash
// and a drive's colon end the folder, the dots and spaces at the end go, then one .exe in any case,
// and the rest is in lower case; elsewhere the slash alone ends the folder and the rest is as written.
//
// What it costs when this fails: a caller that asks which program a name means, as a gate does, takes
// one spelling of a program for another program, or two programs of a Unix for one.
func TestProgramNameIsTheNameRuleOfEachSystem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ goos, name, want string }{
		{"windows", "tool", "tool"},
		{"windows", "tool.exe", "tool"},
		{"windows", "TOOL.EXE", "tool"},
		{"windows", `C:\bin\Tool.exe`, "tool"},
		{"windows", "C:/bin/Tool.exe", "tool"},
		{"windows", `C:\bin/Tool.exe`, "tool"},
		{"windows", `\\host\share\Tool.Exe`, "tool"},
		{"windows", "C:tool.exe", "tool"},
		{"windows", "tool.exe::$DATA", "$data"},
		{"windows", "tas\u212A.exe", "task"}, // the Kelvin sign, which strings.ToLower gives as k
		{"windows", "W\u0130N.exe", "win"},   // the capital I with a dot, which it gives as i
		{"windows", "tool.exe.exe", "tool.exe"},
		{"windows", "tool.exe. ", "tool"},
		{"windows", "tool. .", "tool"},
		{"windows", "Tool.CMD", "tool.cmd"},
		{"windows", "tool.bat", "tool.bat"},
		{"windows", "tool.com", "tool.com"},
		{"windows", `"tool.exe"`, `"tool.exe"`},
		{"windows", ".exe", ""},
		{"windows", "", ""},
		{"windows", `C:\bin\`, ""},
		{"windows", "bin/", ""},
		{"windows", "C:", ""},
		{"windows", "..", ""},
		{"linux", "tool", "tool"},
		{"linux", "/usr/bin/tool", "tool"},
		{"linux", `bin\tool`, `bin\tool`},
		{"linux", `/opt/bin\tool`, `bin\tool`},
		{"linux", "C:tool", "C:tool"},
		{"linux", "/opt/Tool.EXE", "Tool.EXE"},
		{"linux", "tool.exe", "tool.exe"},
		{"linux", "tool. ", "tool. "},
		{"linux", "", ""},
		{"linux", "/usr/bin/", ""},
		{"darwin", "/opt/bin/Tool", "Tool"},
		{"darwin", `bin\tool.exe`, `bin\tool.exe`},
		{"darwin", "", ""},
		{"darwin", "bin/", ""},
		{"freebsd", "/usr/bin/tool.exe", "tool.exe"},
		{"Windows", `bin\Tool.exe`, `bin\Tool.exe`},
	} {
		if got := ProgramName(tc.goos, tc.name); got != tc.want {
			t.Errorf("ProgramName(%q, %q) is %q, want %q", tc.goos, tc.name, got, tc.want)
		}
	}
}

// ProgramName gives back the id FileName was given, on each system, for an id in lower case with no
// separator and no .exe of its own.
//
// What it costs when this fails: a program written under FileName's name is not known again by it.
func TestProgramNameGivesBackTheIDOfItsFileName(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"windows", "linux", "darwin", "freebsd"} {
		for _, id := range []string{"tool", "go-tool", "tool.cmd", "tool1.2", "a tool", "tool."} {
			if got := ProgramName(goos, FileName(goos, id)); got != id {
				t.Errorf("ProgramName(%q, %q) is %q, want %q", goos, FileName(goos, id), got, id)
			}
		}
	}
}

// LocalProgramName gives what ProgramName gives for the system the test runs on, as runtime.GOOS
// names it.
//
// What it costs when this fails: a caller that may not name the system reads this system's names by
// another's rule, and TOOL.EXE is not tool on Windows, or is on Unix.
func TestLocalProgramNameIsTheNameOnThisSystem(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"tool", "bin/tool", `bin\Tool.exe`, "TOOL.EXE", "tool. ", ""} {
		if got, want := LocalProgramName(name), ProgramName(hostGOOS(), name); got != want {
			t.Errorf("LocalProgramName(%q) is %q, and ProgramName(%q, %q) is %q", name, got, hostGOOS(), name, want)
		}
	}
}

// A program copied to FileName(homevars.Here, id) runs by that path here, on every system.
//
// What it costs when this fails: code that writes a program's file by FileName writes one this
// system does not start.
//
// The copy is written by writeExe, which no fork of this process starts within, so that no child a
// test beside this one starts holds it open for writing when it runs: on Linux that run fails
// `text file busy`, as it once did.
func TestAProgramWrittenByFileNameRunsHere(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), FileName(homevars.Here, "copied"))
	if err := writeExe(path, b); err != nil {
		t.Fatal(err)
	}
	c := helperCmd(t, "argv")
	c.Path = path
	r, err := Run(t.Context(), c)
	if err != nil || r.Code != 0 {
		t.Fatalf("the copy at %s: %v, code %d, stderr %q", path, err, r.Code, r.Stderr)
	}
}
