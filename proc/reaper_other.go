//go:build unix && !linux

package proc

// reaperScript is the reaper of a run with EndWithParent: it reads the group's id, then waits for
// the word. A pipe that ends with no word is a caller that died, so it kills the group, and again
// until a kill is answered that there is no such process: no process of the group is left then, and
// none is being forked. The word, or a pipe that ends before the group's id, kills nothing.
//
// On macOS a process forked as the group's SIGKILL lands is not reached by it (again_darwin.go), and
// "Operation not permitted" is no end: that kill found no live process, but one whose parent ended
// its fork and exited as the kill went is live all the same. The shell's kill exits alike for both,
// so after a failed kill it is asked once more for its message, whose case differs by shell. That
// asking forks a subshell; a message in no known form, or none as the fork failed, is a kill to make
// again. While kills are answered, the first 99 fork nothing.
//
// It makes 600 kills at most, the last 501 each with a pause of 10ms after it, by /bin/sleep, which
// is a fork too: at least 5s, as Run's own kill has (killTries). Where /bin/sleep cannot be started
// there is no pause, and the 600 kills are the bound alone. Past the bound the reaper exits and has
// nobody to tell. The form is go-testkit v0.15.0's tree_unix.go, which go-proc cannot import.
const reaperScript = `read -r g || exit 0; read -r w && exit 0; n=0; while [ "$n" -lt 600 ]; do n=$((n + 1)); if ! kill -s KILL -- "-$g" 2>/dev/null; then case $(kill -s KILL -- "-$g" 2>&1) in *[Nn]"o "[Ss]"uch "[Pp]"rocess"*) exit 0 ;; esac; fi; [ "$n" -lt 100 ] || /bin/sleep 0.01; done; exit 0`
