package proc

// foreStopped is the End of a Foreground program a Stop ended here: the job's end, an exit with code
// 1. foreUnsupported is whether this system refuses a Forward, a Left or a Grace.
const (
	foreStopped     = EndExited
	foreUnsupported = true
)
