// Package execsites holds go-proc to the execs it has: its tests list each reference to syscall.Exec,
// to x/sys/unix's Exec, to the sandbox's spawnExec and to proc's disclaimExec (each a posix_spawn
// with POSIX_SPAWN_SETEXEC on macOS: the blocks' execs, and the Disclaim shim's) in the module's
// non-test source, by file and enclosing function, and want exactly the Linux shim's two, the
// LeaveUnitBy shim's one, the Disclaim shim's one, Replace's one, and the sandbox blocks' three. They
// also list each reference to a spawnAddr, posix_spawn's trampoline, outside
// sandbox/spawn_darwin.go in the sandbox and outside proc/libc_darwin.go in proc, and want none: rawSyscall6 calls it from any file of its package
// without the exec. Lint bans both Execs, but a //nolint line passes lint, and no lint row names
// spawnExec, disclaimExec or spawnAddr, so only a reading of the source holds that no other exec is
// added.
//
// A file could also make an exec of its own: import posix_spawn or execve by //go:cgo_import_dynamic,
// link syscall's rawSyscall6 by //go:linkname, and call it. So the tests also list each reference to
// syscall6 and rawSyscall6, and each //go:linkname and //go:cgo_import_dynamic directive, in every Go
// file of the module, test files included, outside sandbox/spawn_darwin.go, proc/libc_darwin.go,
// memory/libc_darwin.go and screen/libc_darwin.go, by file and line, and want none. The compiler
// refuses the other //go:cgo_ directives outside cgo's own files. memory/libc_darwin.go makes no
// exec, and its directives are held to exactly its own: syscall6 linked, and mach_host_self and
// host_statistics64 imported, so it links no rawSyscall6 and imports no posix_spawn or execve.
//
// screen/libc_darwin.go is the one file that reaches a framework of Apple's: IOKit and
// CoreFoundation, for the I/O Registry. Its directives are held the same way, syscall6 linked, and
// dlopen and dlsym imported. As dlsym finds any function by its name, and any file of the package can
// reach it, each string of screen's non-test files that could be a name is held too, to a list for each
// file of the frameworks, the functions and the registry's keys it uses. No other Go file of the
// module names a framework, and none outside screen imports screen.
//
// Nor may a file call libc through cgo, or the kernel through code no row of Go reads. The tests
// list each import of "C" in every Go file of the module, test files included, by file and line,
// and want none. They also list every file outside testdata that the go command builds into a
// package but is not Go, by go/build's own list of extensions, whatever system or tag it builds for:
// C, C++, Objective-C, Fortran, assembly, headers, SWIG and .syso objects. They want exactly the
// trampolines of the four files that call libSystem, sandbox/spawn_darwin_{amd64,arm64}.s,
// proc/libc_darwin_{amd64,arm64}.s, memory/libc_darwin_{amd64,arm64}.s and
// screen/libc_darwin_{amd64,arm64}.s. So cgo comes in by
// neither import "C" nor SWIG, and assembly only by those eight files. The module has no
// cgo, and a later need for it, or for another such file, is a ruling, not an entry here.
//
// A //go:cgo_import_dynamic symbol is the binary's, not its package's: a trampoline could jump to
// another package's posix_spawn wherever that package is linked in. So the tests read each
// trampoline file line by line, and want each line, after trimming, to be a blank, a comment
// beginning "//", textflag.h's #include, or one of a trampoline's four lines: its TEXT, a JMP to
// a name and (SB), and its address word's GLOBL and DATA. Any other line is red, whether a CALL, a
// #define, another #include, an SVC or a SYSCALL, or a jump spelt with a blank or through a
// register. The JMPs reach exactly the symbols the sibling Go file imports, and each import has its
// trampoline.
//
// Not held here, and held by review: a raw execve, Syscall(SYS_EXECVE, ...), which the raw-syscall
// lint row keeps to a file built for one system; and, in proc's and the block's Go files, which
// function each import names and from which library. memory's and screen's imports are held whole,
// library included, by heldDirectives.
// It has no code of its own; its tests read the module's source.
package execsites
