//go:build unix && !linux

package proc

// reaperScript is the reaper of a run with EndWithParent: it reads the group's id, then waits for
// the word. A pipe that ends with no word is a caller that died, so it kills the group, and again
// while it knows that the group is there. The word, or a pipe that ends before the group's id, kills
// nothing.
//
// On macOS a process forked as the group's SIGKILL lands is not reached by it (again_darwin.go), and
// "Operation not permitted" is no end: that kill found no live process, but one whose parent ended
// its fork and exited as the kill went is live all the same. The shell's kill exits alike for every
// failure, so after a failed kill it is asked for its message by a signal 0. The loop goes on where
// that is answered yes, or "Operation not permitted", whose case differs by shell. All else ends it:
// no such process, words in no known form, or none. The group's number may be another's by then, and
// a stranger's group killed is worse than a process missed.
//
// It makes 600 kills at most, the last 501 each with a pause of 10ms after it, by /bin/sleep: 5s at
// least, as Run's own kill has (killTries). The first 99 fork nothing while they are answered yes. The
// ask and the pause are each a fork, and a fork that fails, as at the user's process limit, ends the
// shell and so the reaper, which has nobody to tell, as it has none past the bound.
// The form is go-testkit v0.15.0's tree_unix.go, which go-proc cannot import.
const reaperScript = `read -r g || exit 0; read -r w && exit 0; n=0; while [ "$n" -lt 600 ]; do n=$((n + 1)); if ! kill -s KILL -- "-$g" 2>/dev/null; then a=$(kill -s 0 -- "-$g" 2>&1) || case $a in *[Oo]"peration "[Nn]"ot "[Pp]"ermitted"*) ;; *) exit 0 ;; esac; fi; [ "$n" -lt 100 ] || /bin/sleep 0.01; done; exit 0`
