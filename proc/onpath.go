package proc

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrProgramName is a name OnPath refuses, since it is not the plain name of a file: each refusal
// wraps it, and nothing is looked for.
var ErrProgramName = errors.New("proc: the name is not a plain file name, and nothing was looked for")

// errProgramName is what each refusal wraps: the value ErrProgramName was given here, so a value
// stored in ErrProgramName later, nil included, never lets a name through.
var errProgramName = ErrProgramName

// PathHit is what OnPath found, each as the path of the file; its zero value is nothing found. The
// two are looked for apart, so both can be set, in different folders too.
type PathHit struct {
	// Program is the first file the system starts itself, or "". On Unix that is a regular file this
	// process's user may execute, a script that starts with #! among them. On Windows it is the
	// name with .exe after it, and no folder, device or pipe; a Store app's alias counts.
	Program string
	// Script is, on Windows alone, the first regular file of exactly that name that starts with #!,
	// or "". Windows does not start it, and Run refuses it: a shell such as Git's sh does. That the
	// interpreter it names is there is not checked. On every other system it is always "".
	Script string
}

// OnPath looks for the program name in the folders of path, a PATH value as this system writes one
// and filepath.SplitList splits it. It is for a caller that asks what another process, given that
// PATH, would find: this process's own PATH, which exec.LookPath reads, is not read. Nothing it finds
// is started. Nothing found is the zero PathHit and no error.
//
// An empty entry and a relative one are skipped, on Windows one with no drive or no root too, and
// nothing tells the caller so. Each names a folder by the current folder of whoever looks, which is
// not this process's to answer for; a Unix shell does look there, so a program only it would find is
// not found here. A folder or a file that can't be read counts as not there, and the search goes on.
// Each entry is cleaned by its text first, as exec.LookPath does it: /a/link/../bin is looked for as
// /a/bin, where a shell follows the link.
//
// name is without its extension, as FileName has it: on Windows sh is looked for as sh.exe, and
// sh.exe as sh.exe.exe. PATHEXT is not read, so a .com, .bat or .cmd file is not found. Windows drops
// a name's last dots and spaces, so a Script asked for as "sh." can be the file sh. A name that is
// empty, . or .., or that holds a NUL or a separator (/, and on Windows \ and : too), is refused with
// an error that wraps ErrProgramName.
//
// The answer is of the moment it is given, and is no proof that the file runs: what a Program holds is
// not read, and on Windows whether this user may execute it is not asked. Nor does it say that the
// file is safe to run.
func OnPath(name, path string) (PathHit, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\x00"+separators) {
		return PathHit{}, fmt.Errorf("%w: %q", errProgramName, name)
	}
	var hit PathHit
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if file := filepath.Join(dir, LocalFileName(name)); hit.Program == "" && startable(file) {
			hit.Program = file
		}
		if file := filepath.Join(dir, name); hit.Script == "" && shellScript(file) {
			hit.Script = file
		}
	}
	return hit, nil
}
