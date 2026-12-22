package proc

import (
	"path/filepath"
	"testing"
)

// TestOnWindowsOnPathTellsAShellsScriptFromAProgram: a file of exactly the name that starts with #! is
// a Script and no Program, and with a .exe in another folder both are given, the .exe's folder first
// or last. A file of the name that is empty, holds one # or other text is neither, nor is a .cmd, .bat
// or .com, or a .exe.bat, with PATHEXT naming all of them. A quoted entry is one folder, its ; with it.
// A device is neither, asked by nul's own device path: only before Windows 11 is a folder's nul.exe one.
//
// What it costs when this fails: a caller takes a file only a shell runs for one Windows starts, or a
// batch file, which Run refuses, for a program.
func TestOnWindowsOnPathTellsAShellsScriptFromAProgram(t *testing.T) {
	// serial: sets this process's PATHEXT
	t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")
	tmp := t.TempDir()
	script := plant(t, filepath.Join(tmp, "script"), "tool", "#!/bin/sh\n", 0o600)
	exe := plant(t, filepath.Join(tmp, "exe"), "tool.exe", "", 0o600)
	wantHit(t, "a #! file", "tool", filepath.Dir(script), PathHit{Script: script})
	wantHit(t, "a .exe", "tool", filepath.Dir(exe), PathHit{Program: exe})
	wantHit(t, "both, the #! file first", "tool", pathOf(filepath.Dir(script), filepath.Dir(exe)), PathHit{Program: exe, Script: script})
	wantHit(t, "both, the .exe first", "tool", pathOf(filepath.Dir(exe), filepath.Dir(script)), PathHit{Program: exe, Script: script})

	for _, tc := range []struct{ dir, name, text string }{
		{"empty", "tool", ""},
		{"one", "tool", "#"},
		{"text", "tool", "echo #!\n"},
		{"cmd", "tool.cmd", "#!"},
		{"bat", "tool.bat", "#!"},
		{"com", "tool.com", "#!"},
		{"exebat", "tool.exe.bat", "#!"},
	} {
		file := plant(t, filepath.Join(tmp, tc.dir), tc.name, tc.text, 0o600)
		wantHit(t, tc.name+" holding "+tc.text, "tool", filepath.Dir(file), PathHit{})
	}

	split := plant(t, filepath.Join(tmp, "a;b"), "tool.exe", "", 0o600)
	wantHit(t, "a quoted entry holding ;", "tool", pathOf(`"`+filepath.Dir(split)+`"`, filepath.Dir(exe)), PathHit{Program: split})

	const nul = `\\.\nul`
	if program, script := startable(nul), shellScript(nul); program || script {
		t.Errorf("the device %s: a program %t, a shell's script %t, want neither", nul, program, script)
	}
}
