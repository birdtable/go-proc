//go:build windows

package proc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the row makes a program by CreateProcess itself, with no go-proc or os/exec code between
)

// TestCreateProcessSetsOnlyWhatTheSystemSets: a program made by CreateProcessW alone, with no
// go-proc or os/exec code between, given an environment block, holds that block as the system
// changes it and no more. Three programs are made: the test binary's env helper and System32's
// cmd.exe, of the system's own architecture, which hold ownHeld, and SysWOW64's cmd.exe, a 32-bit x86
// program that WOW64 runs, which holds wow64Held; cmd.exe's own COMSPEC, PATHEXT and PROMPT, which
// it sets when the block has none, are left out of what it lists. Each block is written raw: a name
// of the row's own; the same with PROCESSOR_ARCHITECTURE given; none at all; and the row's name with
// every name the system was seen to change given, each with a value of its own but
// PROCESSOR_ARCHITEW6432, given PROCESSOR_ARCHITECTURE's; then blocks that split those names'
// pairs: PROCESSOR_ARCHITEW6432 with a value of its own beside PROCESSOR_ARCHITECTURE;
// PROCESSOR_ARCHITEW6432, ProgramW6432 and ProgramFiles(x86), each without its pair; ProgramW6432
// alone; ProgramFiles(x86) alone; and CommonProgramW6432 and CommonProgramFiles(x86) without
// CommonProgramFiles.
//
// What it costs when this fails: the system sets a name go-proc cannot keep out of a program's
// environment, and that Env's and Bare's docs do not name, so a consumer's program holds a name it
// never gave, or a value other than the one it gave.
func TestCreateProcessSetsOnlyWhatTheSystemSets(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range [][]string{
		{"PROC_GIVEN=1"},
		{"PROC_GIVEN=1", "PROCESSOR_ARCHITECTURE=GIVEN"},
		{},
		{
			"PROC_GIVEN=1", "PROCESSOR_ARCHITECTURE=GIVEN", "PROCESSOR_ARCHITEW6432=GIVEN",
			"ProgramFiles=GIVEN_PF", "ProgramFiles(x86)=GIVEN_PF86", "ProgramW6432=GIVEN_PW",
			"CommonProgramFiles=GIVEN_CPF", "CommonProgramFiles(x86)=GIVEN_CPF86", "CommonProgramW6432=GIVEN_CPW",
		},
		{"PROC_GIVEN=1", "PROCESSOR_ARCHITECTURE=GIVEN", "PROCESSOR_ARCHITEW6432=GIVEN_W6432"},
		{"PROC_GIVEN=1", "PROCESSOR_ARCHITEW6432=GIVEN_W6432", "ProgramW6432=GIVEN_PW", "ProgramFiles(x86)=GIVEN_PF86"},
		{"PROC_GIVEN=1", "ProgramW6432=GIVEN_PW"},
		{"PROC_GIVEN=1", "ProgramFiles(x86)=GIVEN_PF86"},
		{"PROC_GIVEN=1", "CommonProgramW6432=GIVEN_CPW", "CommonProgramFiles(x86)=GIVEN_CPF86"},
	} {
		for _, made := range []struct {
			what      string
			got, want []string
		}{
			{"the env helper", rawChildEnv(t, exe, block), ownHeld(block)},
			{`System32\cmd.exe`, withoutCmds(cmdSet(t, filepath.Join(dir, "System32", "cmd.exe"), block)), ownHeld(block)},
			{`SysWOW64\cmd.exe`, withoutCmds(cmdSet(t, filepath.Join(dir, "SysWOW64", "cmd.exe"), block)), wow64Held(block)},
		} {
			if !slices.Equal(slices.Sorted(slices.Values(made.got)), slices.Sorted(slices.Values(made.want))) {
				t.Errorf("%s made by CreateProcessW given %q holds %q, want exactly %q", made.what, block, made.got, made.want)
			}
		}
	}
}

// ownHeld is what a program of the system's own architecture holds, made by CreateProcessW given
// block, as the row has measured it: the block without PROCESSOR_ARCHITEW6432, and where the block
// gives it, PROCESSOR_ARCHITECTURE with its value, over the block's or with none; where the block
// gives ProgramW6432, ProgramFiles with its value, over the block's or with none, and the same of
// CommonProgramFiles and CommonProgramW6432; and systemSet over that.
func ownHeld(block []string) []string {
	env := envOf(block)
	if v, ok := env["PROCESSOR_ARCHITEW6432"]; ok {
		env["PROCESSOR_ARCHITECTURE"] = v
		delete(env, "PROCESSOR_ARCHITEW6432")
	}
	takes(env, "ProgramFiles", "ProgramW6432")
	takes(env, "CommonProgramFiles", "CommonProgramW6432")
	return setBySystem(listOf(env))
}

// wow64Held is what a 32-bit x86 program that WOW64 runs holds, made by CreateProcessW given block,
// as the row has measured it. PROCESSOR_ARCHITEW6432 is the value systemSet gives
// PROCESSOR_ARCHITECTURE where it gives one (ARM64 on Arm64, whatever the block gives); else the
// block's own PROCESSOR_ARCHITEW6432 where it gives one, else its PROCESSOR_ARCHITECTURE where it
// gives one, else not there. PROCESSOR_ARCHITECTURE is x86 where the block gives it, else not there.
// Where the block gives ProgramFiles(x86), ProgramFiles has its value, over the block's or with none,
// and the same of CommonProgramFiles and CommonProgramFiles(x86).
func wow64Held(block []string) []string {
	env := envOf(block)
	arch, given := env["PROCESSOR_ARCHITECTURE"]
	w6432, own := env["PROCESSOR_ARCHITEW6432"]
	if !own && given {
		w6432, own = arch, true
	}
	for _, kv := range systemSet {
		if v, ok := strings.CutPrefix(kv, "PROCESSOR_ARCHITECTURE="); ok {
			w6432, own = v, true
		}
	}
	delete(env, "PROCESSOR_ARCHITECTURE")
	if own {
		env["PROCESSOR_ARCHITEW6432"] = w6432
	}
	if given {
		env["PROCESSOR_ARCHITECTURE"] = "x86"
	}
	takes(env, "ProgramFiles", "ProgramFiles(x86)")
	takes(env, "CommonProgramFiles", "CommonProgramFiles(x86)")
	return listOf(env)
}

// takes gives name from's value where env holds from, over name's own or where it has none.
func takes(env map[string]string, name, from string) {
	if v, ok := env[from]; ok {
		env[name] = v
	}
}

// envOf is block as a map of each name to its value.
func envOf(block []string) map[string]string {
	env := make(map[string]string, len(block))
	for _, kv := range block {
		name, v, _ := strings.Cut(kv, "=")
		env[name] = v
	}
	return env
}

// listOf is env as a sorted list of name=value entries.
func listOf(env map[string]string) []string {
	list := make([]string, 0, len(env))
	for name, v := range env {
		list = append(list, name+"="+v)
	}
	slices.Sort(list)
	return list
}

// withoutCmds is what cmd.exe lists, without the COMSPEC, PATHEXT and PROMPT it sets itself where
// its block has none, which no block the row gives has.
func withoutCmds(listed []string) []string {
	return slices.DeleteFunc(listed, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"COMSPEC", "PATHEXT", "PROMPT"}, strings.ToUpper(name))
	})
}

// rawChildEnv makes the test binary's env helper by CreateProcessW given block as its whole
// environment, and gives what it says it holds.
func rawChildEnv(t *testing.T, exe string, block []string) []string {
	t.Helper()
	said := rawRun(t, exe, windows.EscapeArg(exe)+" "+helperMode+"env", block)
	got, ok := strings.CutSuffix(string(said), "\x00")
	if !ok {
		t.Fatalf("the env helper made by CreateProcessW given %q printed %q, want its list ended by a NUL", block, said)
	}
	if got == "" {
		return []string{}
	}
	return strings.Split(got, "\x00")
}

// cmdSet makes the cmd.exe at path by CreateProcessW, its command line /c set, given block as its
// whole environment, and gives the variables it lists.
func cmdSet(t *testing.T, path string, block []string) []string {
	t.Helper()
	said := rawRun(t, path, windows.EscapeArg(path)+" /c set", block)
	var got []string
	for line := range strings.SplitSeq(string(said), "\r\n") {
		if line != "" {
			got = append(got, line)
		}
	}
	return got
}

// rawRun makes the program at path by CreateProcessW, its command line line, given block as its
// whole environment, its stdout and stderr a file it alone inherits, waits for it, and gives what it
// wrote, failing the test unless it exits 0.
func rawRun(t *testing.T, path, line string, block []string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	self := windows.CurrentProcess()
	var h windows.Handle
	if err := windows.DuplicateHandle(self, windows.Handle(f.Fd()), self, &h, 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		t.Fatal(err)
	}
	defer attrs.Delete()
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&h), unsafe.Sizeof(h)); err != nil { //nolint:gosec // G103: the attribute takes the handle's array, by its address and size
		t.Fatal(err)
	}
	// The block as CreateProcessW reads it, written here: each entry ended by a NUL, and a NUL after
	// the last; an empty block is two NULs.
	var raw []uint16
	for _, kv := range slices.Sorted(slices.Values(block)) {
		raw = append(raw, windows.StringToUTF16(kv)...)
	}
	if len(raw) == 0 {
		raw = append(raw, 0)
	}
	raw = append(raw, 0)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	cmdline, err := windows.UTF16PtrFromString(line)
	if err != nil {
		t.Fatal(err)
	}
	si := &windows.StartupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(*si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdOutput, si.StdErr = h, h
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(name, cmdline, nil, nil, true, windows.CREATE_UNICODE_ENVIRONMENT|windows.EXTENDED_STARTUPINFO_PRESENT, &raw[0], nil, &si.StartupInfo, &pi); err != nil {
		t.Fatalf("CreateProcessW of %s given %q: %v", path, block, err)
	}
	defer windows.CloseHandle(pi.Process)
	_ = windows.CloseHandle(pi.Thread)
	if ev, err := windows.WaitForSingleObject(pi.Process, 2*60*1000); err != nil || ev != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(pi.Process, 1)
		t.Fatalf("%s made by CreateProcessW given %q did not end within 2 minutes: %#x, %v", path, block, ev, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(pi.Process, &code); err != nil {
		t.Fatal(err)
	}
	said, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatalf("%s made by CreateProcessW given %q exited %d: %q", path, block, code, said)
	}
	return said
}
