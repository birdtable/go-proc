package proc

// reaperScript is the reaper of a run with EndWithParent: it reads the group's id, then waits for
// the word. A pipe that ends with no word is a caller that died, so it kills the group, and again
// until a kill fails, up to 100 kills. Every kill and test is the shell's own, which forks nothing.
// The word, or a pipe that ends before the group's id, kills nothing. One kill reaches the whole
// group here: the kernel holds tasklist_lock from the first process of the group to the last
// (v6.12 kernel/signal.c:1614), and a fork takes that lock to join the group, and fails where a
// fatal signal is pending (kernel/fork.c:2502, 2535). So a failed kill needs no second look, and an
// exited process nobody reaps, which answers as if alive, holds the reaper for 100 kills alone.
// The form is go-testkit v0.15.0's tree_unix.go, which go-proc cannot import.
const reaperScript = `read -r g || exit 0; read -r w && exit 0; n=0; while [ "$n" -lt 100 ] && kill -s KILL -- "-$g" 2>/dev/null; do n=$((n + 1)); done; exit 0`
