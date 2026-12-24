package proc

import (
	"slices"
	"strings"

	"github.com/birdtable/go-proc/internal/homevars"
)

// FileName is the file name the program id has on the system goos, named as runtime.GOOS names
// one: id with .exe after it on windows, and id as given on every other system. It is for code that
// writes, copies, links or looks for a program's file by its name; Run, and exec.LookPath, complete
// .exe by PATHEXT themselves when they find a program. id is the name without its extension, so one
// that already ends in .exe is given a second. goos is an argument, so a caller tests every
// system's name on any host.
func FileName(goos, id string) string {
	if goos == "windows" {
		return id + ".exe"
	}
	return id
}

// LocalFileName is the file name the program id has on the system this process runs on, as
// FileName gives it for that system: id with .exe after it on Windows, and id as given elsewhere.
// Code that names every system's name, or tests one system's on another, calls FileName. id is the
// name without its extension, so one that already ends in .exe is given a second on Windows.
func LocalFileName(id string) string {
	return FileName(homevars.Here, id)
}

// ProgramName is the program that name, a file name or a path, means on the system goos: the other
// way of FileName. It is for code that reads a name another process or a person wrote, as argv[0] or
// one out of the process table. goos, named as runtime.GOOS names one, is the system the name is of,
// not the one it is read on.
//
// On windows it is what follows the last /, \ or :, without the dots and spaces it ends in, then
// without one .exe in any case, in lower case as strings.ToLower gives it: tool, TOOL.EXE and
// C:\bin\Tool.exe are all tool. On every other system it is what follows the last /, as written: a
// backslash, a capital and .exe are part of a name there. A Mac's usual disk finds a program in any
// case, and folding case for that is the caller's choice.
//
// On windows a name with a stream after it, such as tool.exe::$DATA, is read as the stream's name and
// not as tool, so code that refuses a program by its name has to refuse a name with such a colon by
// itself. strings.ToLower also folds the Kelvin sign to k and U+0130 to i, so code that allows a
// program by its name has to compare the name as written too.
//
// Any other extension, as .cmd, .bat or .com, stays on the name, and so do quotes; CommandName takes
// those three off too. Where nothing is left, as of an empty name or one that ends in a separator, it
// is the empty string. Nothing is read from the disk, and programs in two folders may have one name,
// so it is no proof of which file runs.
// ProgramName(goos, FileName(goos, id)) is id for an id in lower case that holds no separator and no
// .exe of its own.
func ProgramName(goos, name string) string {
	return bareName(goos, name, ".exe")
}

// CommandName is the command that name, a file name or a path, means on the system goos, whichever of
// Windows' forms its file has. It is for code that refuses a command by its name, as a gate does.
//
// On windows it is what ProgramName gives, but the one ending taken off is any of .exe, .cmd, .bat
// and .com, in any case: npm, NPM.CMD and C:\bin\npm.cmd are all npm. One ending alone goes, so
// tool.cmd.exe is tool.cmd. The four are fixed and PATHEXT is not read: .ps1, .vbs and .js stay on the
// name. On every other system it is what ProgramName gives.
//
// npm.exe and npm.cmd are two files with one answer, so code that allows a program by its name calls
// ProgramName, and compares the name as written. What ProgramName says of a stream after the name and
// of the letters strings.ToLower folds holds here too.
func CommandName(goos, name string) string {
	return bareName(goos, name, ".exe", ".cmd", ".bat", ".com")
}

// CommandNames is each command that name, a file name or a path, can mean on any system, each once. It
// is for code that refuses a command by its name and can't tell which system the name is of, as under
// WSL, where npm and /mnt/c/x/npm.cmd stand in one line: it refuses if any of the names is one it
// refuses. Write the names you refuse in lower case and without the four endings. Code that allows a
// program calls ProgramName for its system.
//
// The first is the name on a system that isn't Windows, as CommandName gives it: what follows the last
// /, as written. After it come Windows' readings, as CommandName gives them, in lower case and without
// one ending: /mnt/c/x/NPM.CMD is NPM.CMD and npm, and a\npm is a\npm and npm. A stream hides no file
// here: what follows the last / or \ is cut at its colons and each part is read, so tool.exe::$DATA
// gives tool and $data too. Where only dots and spaces follow the last / or \, Windows takes that part
// off the path, so each part before it is read as well: C:\x\npm.cmd\. gives x and npm. One letter
// before the first colon, with no folder before it, is a drive and gives no name. A Mac's usual disk
// takes ten letters for plain ones that strings.ToLower doesn't, as the long s for s, U+00DF for ss and
// the ligature U+FB01 for fi: a reading that holds one stands as it is, and then with the plain letters.
//
// It is empty for a name of which nothing is left, which means no command, and not that the name is
// allowed. It can't see a link or a copy under another name, a Windows short name such as NPM~1.CMD,
// a letter that an HFS+ disk leaves out when it compares names, such as U+200C, quotes, or a command
// inside a shell's own line. Nothing is read from the disk, and the answer is the same on every host.
func CommandNames(name string) []string {
	var names []string
	add := func(n string) {
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	add(CommandName("linux", name))
	files := strings.Split(strings.ReplaceAll(name, `\`, "/"), "/")
	first := len(files) - 1
	if last := files[first]; last != "" && strings.Trim(last, ". ") == "" {
		first = 0
	}
	for i := first; i < len(files); i++ {
		parts := strings.Split(files[i], ":")
		if i == 0 && len(parts) > 1 && isLetter(parts[0]) {
			parts = parts[1:]
		}
		for _, part := range parts {
			read := CommandName("windows", part)
			add(read)
			add(plainLetters(read))
		}
	}
	return names
}

// plainLetters is s, which is in lower case, with each letter that a Mac's usual disk takes for plain
// ones as those. The tenth, U+1E9E, isn't here, as strings.ToLower makes it U+00DF.
func plainLetters(s string) string {
	return strings.NewReplacer("\u017F", "s", "\u00DF", "ss", "\uFB00", "ff", "\uFB01", "fi", "\uFB02", "fl",
		"\uFB03", "ffi", "\uFB04", "ffl", "\uFB05", "st", "\uFB06", "st").Replace(s)
}

// isLetter says whether s is one letter from A to Z, in either case, as a drive's name is.
func isLetter(s string) bool {
	return len(s) == 1 && ('a' <= s[0]|0x20 && s[0]|0x20 <= 'z')
}

// bareName is what follows the folder in name on the system goos, and on windows that without the dots
// and spaces it ends in, in lower case, and then without the first of endings it ends in, once.
func bareName(goos, name string, endings ...string) string {
	if goos != "windows" {
		return name[strings.LastIndex(name, "/")+1:]
	}
	name = name[strings.LastIndexAny(name, `/\:`)+1:]
	name = strings.ToLower(strings.TrimRight(name, ". "))
	for _, e := range endings {
		if bare, ok := strings.CutSuffix(name, e); ok {
			return bare
		}
	}
	return name
}

// LocalProgramName is the program that name, a file name or a path, means on the system this process
// runs on, as ProgramName gives it for that system. Code that reads a name of another system, as a
// Windows program's under WSL, calls ProgramName.
func LocalProgramName(name string) string {
	return ProgramName(homevars.Here, name)
}
