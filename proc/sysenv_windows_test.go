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
// go-proc or os/exec code between, given an environment block, holds that block and only what the
// system sets in every program's, systemSet: nothing on Windows on amd64, and on Arm64
// PROCESSOR_ARCHITECTURE=ARM64, over a value the block gives. Each block is written raw: a name of the
// row's own, the same with PROCESSOR_ARCHITECTURE given, and none at all.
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
	for _, block := range [][]string{
		{"PROC_GIVEN=1"},
		{"PROC_GIVEN=1", "PROCESSOR_ARCHITECTURE=GIVEN"},
		{},
	} {
		got := rawChildEnv(t, exe, block)
		if want := setBySystem(block); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
			t.Errorf("CreateProcessW given %q made a program that holds %q, want exactly %q", block, got, want)
		}
	}
}

// rawChildEnv makes the test binary's env helper by CreateProcessW given block as its whole
// environment, its stdout a file it alone inherits, waits for it, and gives what it says it holds.
func rawChildEnv(t *testing.T, exe string, block []string) []string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "env")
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
	name, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		t.Fatal(err)
	}
	line, err := windows.UTF16PtrFromString(windows.EscapeArg(exe) + " " + helperMode + "env")
	if err != nil {
		t.Fatal(err)
	}
	si := &windows.StartupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(*si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdOutput, si.StdErr = h, h
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(name, line, nil, nil, true, windows.CREATE_UNICODE_ENVIRONMENT|windows.EXTENDED_STARTUPINFO_PRESENT, &raw[0], nil, &si.StartupInfo, &pi); err != nil {
		t.Fatalf("CreateProcessW given %q: %v", block, err)
	}
	defer windows.CloseHandle(pi.Process)
	_ = windows.CloseHandle(pi.Thread)
	if ev, err := windows.WaitForSingleObject(pi.Process, 2*60*1000); err != nil || ev != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(pi.Process, 1)
		t.Fatalf("the env helper made by CreateProcessW given %q did not end within 2 minutes: %#x, %v", block, ev, err)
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
		t.Fatalf("the env helper made by CreateProcessW given %q exited %d: %q", block, code, said)
	}
	got, ok := strings.CutSuffix(string(said), "\x00")
	if !ok {
		t.Fatalf("the env helper made by CreateProcessW given %q printed %q, want its list ended by a NUL", block, said)
	}
	if got == "" {
		return []string{}
	}
	return strings.Split(got, "\x00")
}
