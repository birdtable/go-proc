package proc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// nameCase is a name, the system it is of, and what is asked of it there.
type nameCase struct{ goos, name, want string }

// programNames is each name ProgramName is held to, with the program it means.
func programNames() []nameCase {
	return []nameCase{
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
	for _, tc := range programNames() {
		if got := ProgramName(tc.goos, tc.name); got != tc.want {
			t.Errorf("ProgramName(%q, %q) is %q, want %q", tc.goos, tc.name, got, tc.want)
		}
	}
}

// CommandName reads a name as ProgramName does, but on windows one of .exe, .cmd, .bat and .com goes,
// in any case, and one alone; every other ending stays, and on every other system all four do.
//
// What it costs when this fails: a gate that refuses npm by its name lets npm.cmd through, or refuses
// a program of another name.
func TestCommandNameIsTheCommandRuleOfEachSystem(t *testing.T) {
	t.Parallel()
	for _, tc := range []nameCase{
		{"windows", "npm", "npm"},
		{"windows", "npm.exe", "npm"},
		{"windows", "npm.cmd", "npm"},
		{"windows", "npm.bat", "npm"},
		{"windows", "npm.com", "npm"},
		{"windows", "NPM.EXE", "npm"},
		{"windows", "NPM.CMD", "npm"},
		{"windows", "NPM.BAT", "npm"},
		{"windows", "NPM.COM", "npm"},
		{"windows", `C:\bin\npm.cmd`, "npm"},
		{"windows", "C:/bin/Npm.Bat", "npm"},
		{"windows", `\\host\share\npm.com`, "npm"},
		{"windows", "C:npm.cmd", "npm"},
		{"windows", "npm.cmd. ", "npm"},
		{"windows", "npm.bat .", "npm"},
		{"windows", "tool.cmd.exe", "tool.cmd"},
		{"windows", "tool.exe.cmd", "tool.exe"},
		{"windows", "tool.cmd.cmd", "tool.cmd"},
		{"windows", "tool.com.bat", "tool.com"},
		{"windows", ".cmd", ""},
		{"windows", "tool.ps1", "tool.ps1"},
		{"windows", "Tool.VBS", "tool.vbs"},
		{"windows", "tool.js", "tool.js"},
		{"windows", "toolcmd", "toolcmd"},
		{"windows", "tool.cmd::$DATA", "$data"},
		{"linux", "npm.cmd", "npm.cmd"},
		{"linux", "/opt/bin/NPM.CMD", "NPM.CMD"},
		{"darwin", "npm.cmd", "npm.cmd"},
		{"darwin", "/opt/bin/npm.bat", "npm.bat"},
	} {
		if got := CommandName(tc.goos, tc.name); got != tc.want {
			t.Errorf("CommandName(%q, %q) is %q, want %q", tc.goos, tc.name, got, tc.want)
		}
	}
}

// CommandName gives what ProgramName gives for each name of ProgramName's table that ends in none of
// .cmd, .bat and .com, so the two read a folder, a drive, the end of a name and its case alike.
//
// What it costs when this fails: a gate that refuses by the one and allows by the other reads one name
// as two programs.
func TestCommandNameIsProgramNameWhereNoOtherEndingIsLeft(t *testing.T) {
	t.Parallel()
	same := 0
	for _, tc := range programNames() {
		if strings.HasSuffix(tc.want, ".cmd") || strings.HasSuffix(tc.want, ".bat") || strings.HasSuffix(tc.want, ".com") {
			continue
		}
		same++
		if got, want := CommandName(tc.goos, tc.name), ProgramName(tc.goos, tc.name); got != want {
			t.Errorf("CommandName(%q, %q) is %q, and ProgramName gives %q", tc.goos, tc.name, got, want)
		}
	}
	if same == 0 {
		t.Fatal("no name was compared")
	}
}

// CommandNames gives, on every host, the name as a system that isn't Windows reads it and then each
// that Windows can read in it, each once: the whole answer is compared, its order too.
//
// What it costs when this fails: a gate that refuses npm lets it through under a spelling of the other
// system, behind a stream or a last part of dots, or with a letter a Mac's disk takes for plain ones, or
// refuses by a drive's letter.
func TestCommandNamesIsEachCommandANameCanMeanOnAnySystem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"npm", []string{"npm"}},
		{"/usr/bin/npm", []string{"npm"}},
		{"npm.cmd", []string{"npm.cmd", "npm"}},
		{"/mnt/c/x/NPM.CMD", []string{"NPM.CMD", "npm"}},
		{`C:\x\tool.exe`, []string{`C:\x\tool.exe`, "tool"}},
		{"C:/x/Tool.Bat", []string{"Tool.Bat", "tool"}},
		{`a\npm`, []string{`a\npm`, "npm"}},
		{`/opt/a\npm.com`, []string{`a\npm.com`, "npm"}},
		{"Tool", []string{"Tool", "tool"}},
		{"tool. ", []string{"tool. ", "tool"}},
		{"tool.cmd.exe", []string{"tool.cmd.exe", "tool.cmd"}},
		{"tool.ps1", []string{"tool.ps1"}},
		{"tool.exe::$DATA", []string{"tool.exe::$DATA", "tool", "$data"}},
		{"tool.exe:x", []string{"tool.exe:x", "tool", "x"}},
		{"tool.exe:npm.cmd:$DATA", []string{"tool.exe:npm.cmd:$DATA", "tool", "npm", "$data"}},
		{"npm:npm.cmd", []string{"npm:npm.cmd", "npm"}},
		{`C:\x\tool.exe::$DATA`, []string{`C:\x\tool.exe::$DATA`, "tool", "$data"}},
		{"C:tool.exe", []string{"C:tool.exe", "tool"}},
		{"c:tool.exe:x", []string{"c:tool.exe:x", "tool", "x"}},
		{`C:\x\w:x`, []string{`C:\x\w:x`, "w", "x"}}, // after a folder one letter is a file, not a drive
		{"1:tool", []string{"1:tool", "1", "tool"}},
		{"w", []string{"w"}},
		{"W", []string{"W", "w"}},                                         // one letter and no colon is a name, not a drive
		{"ta\u017Fk.exe", []string{"ta\u017Fk.exe", "ta\u017Fk", "task"}}, // the ten that strings.ToLower leaves
		{"/opt/ta\u017Fk", []string{"ta\u017Fk", "task"}},
		{"\u017F\u017Fh.exe", []string{"\u017F\u017Fh.exe", "\u017F\u017Fh", "ssh"}}, // two in one name
		{"/usr/bin/\u00DFh", []string{"\u00DFh", "ssh"}},
		{"\u00DFh.exe", []string{"\u00DFh.exe", "\u00DFh", "ssh"}},
		{"\u1E9Eh", []string{"\u1E9Eh", "\u00DFh", "ssh"}},
		{"di\uFB00", []string{"di\uFB00", "diff"}},
		{"/usr/bin/\uFB01nd", []string{"\uFB01nd", "find"}},
		{"\uFB02ock", []string{"\uFB02ock", "flock"}},
		{"o\uFB03ce", []string{"o\uFB03ce", "office"}},
		{"ba\uFB04e", []string{"ba\uFB04e", "baffle"}},
		{"\uFB05at", []string{"\uFB05at", "stat"}},
		{"\uFB06at", []string{"\uFB06at", "stat"}},
		{"\uFB01nd.exe:di\uFB00", []string{"\uFB01nd.exe:di\uFB00", "\uFB01nd", "find", "di\uFB00", "diff"}},
		{"tas\u212A", []string{"tas\u212A", "task"}}, // the Kelvin sign, which it gives as k
		{"NPM~1.CMD", []string{"NPM~1.CMD", "npm~1"}},
		{`"npm.cmd"`, []string{`"npm.cmd"`}},
		{`C:\x\npm.cmd\.`, []string{`C:\x\npm.cmd\.`, "x", "npm"}}, // Windows takes the last part off
		{"C:/x/npm.cmd/.", []string{".", "x", "npm"}},
		{`C:\x\tool.exe\y\..`, []string{`C:\x\tool.exe\y\..`, "x", "tool", "y"}},
		{"C:/x/tool.exe/y/..", []string{"..", "x", "tool", "y"}},
		{"C:/x/npm.cmd/...", []string{"...", "x", "npm"}},
		{"n\u200Cpm", []string{"n\u200Cpm"}},
		{`C:\x\`, []string{`C:\x\`}},
		{"C:", []string{"C:"}},
		{"..", []string{".."}},
		{".exe", []string{".exe"}},
		{"bin/", nil},
		{"", nil},
	} {
		if got := CommandNames(tc.name); !slices.Equal(got, tc.want) {
			t.Errorf("CommandNames(%q) is %q, want %q", tc.name, got, tc.want)
		}
	}
}

// CommandNames holds what CommandName gives for windows and for linux, for each name of ProgramName's
// table, unless that is empty.
//
// What it costs when this fails: a gate that asks for any system refuses less than one that asks for
// the right one.
func TestCommandNamesHoldsWhatCommandNameGivesOnEachSystem(t *testing.T) {
	t.Parallel()
	for _, tc := range programNames() {
		got := CommandNames(tc.name)
		for _, goos := range []string{"windows", "linux"} {
			if want := CommandName(goos, tc.name); want != "" && !slices.Contains(got, want) {
				t.Errorf("CommandNames(%q) is %q, without %q, which CommandName gives for %s", tc.name, got, want, goos)
			}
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
