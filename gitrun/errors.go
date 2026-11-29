package gitrun

import (
	"bytes"
	"errors"
	"fmt"
)

// The refusals and failures of a run. Each refusal wraps the value its variable was built with, so
// errors.Is matches it by that variable even if a package of the binary stores another value in it.
var (
	// ErrProgram is a path gitrun will not start git at: not absolute, not clean, or holding a
	// control character or an =. New refuses it, and so does a run whose check answers one.
	ErrProgram = errors.New("gitrun: not a path gitrun starts git at")
	// ErrBadRev is a text refused as a revision (Rev) or a tag's name (TagName): one git could read
	// as an option or as more than a name.
	ErrBadRev = errors.New("gitrun: not a revision gitrun runs")
	// ErrBadPath is a text refused as a path of this system (Path): not absolute, not clean, not
	// UTF-8, or holding a control character. A run's folder and every path of its Input are one.
	ErrBadPath = errors.New("gitrun: not a path gitrun hands git")
	// ErrValue is a text refused by OID, by a caller's kind, or by a slot it is written at, and a
	// value New refuses for an Option: a deadline out of its range, or a nil check.
	ErrValue = errors.New("gitrun: not a value of its kind")
	// ErrSlots is a run whose values or input do not fit its verb: a value of another kind, one
	// value too many or too few, an Input the verb's flags do not take, or an Input.Env entry Input
	// refuses.
	ErrSlots = errors.New("gitrun: the values or the input do not fit the verb")
	// ErrUnknownVerb is a Verb gitrun does not run: one that breaks a rule Verb names.
	ErrUnknownVerb = errors.New("gitrun: a verb gitrun does not run")
	// ErrPastCap is a run that printed past its verb's cap on stdout, or past 4 KiB on stderr. What
	// it printed is never cut and read as if it were whole.
	ErrPastCap = errors.New("gitrun: git printed more than its cap")
	// ErrDeadline is a run that did not end before its deadline, and was ended.
	ErrDeadline = errors.New("gitrun: git did not end before the deadline")
	// ErrEscaped is a run whose output a process outside git's tree still held once the tree was
	// ended: one that left the group, as setsid does.
	ErrEscaped = errors.New("gitrun: git ended, and a process outside its tree still holds its output")
	// ErrHidden is a commit whose message cannot be read whole: its header names an encoding other
	// than UTF-8, so git log would answer it re-coded, or the message holds a NUL, at which git log
	// stops. A reader of the text would read less than the object holds, so no message is answered.
	ErrHidden = errors.New("gitrun: a commit's message cannot be read whole")
	// ErrNoRev is a revision the repository holds no commit for, which *Missing matches. A path a
	// tree or the index does not hold is fs.ErrNotExist instead.
	ErrNoRev = errors.New("gitrun: the repository holds no commit by that name")
	// ErrNoBase is two commits that have not exactly one merge base, which *NoBase matches.
	ErrNoBase = errors.New("gitrun: the commits have not exactly one merge base")
)

// The values the variables above were built with, which every refusal wraps.
var (
	errProgram, errBadRev, errBadPath, errValue = ErrProgram, ErrBadRev, ErrBadPath, ErrValue
	errSlots, errUnknownVerb                    = ErrSlots, ErrUnknownVerb
	errPastCap, errDeadline, errEscaped         = ErrPastCap, ErrDeadline, ErrEscaped
	errHidden, errNoRev, errNoBase              = ErrHidden, ErrNoRev, ErrNoBase
)

// Missing is a revision the repository holds no commit for: a name git resolves to nothing, or to
// an object that is not a commit and peels to none. It matches ErrNoRev, and never fs.ErrNotExist,
// which a path keeps.
type Missing struct {
	Rev string
}

func (e *Missing) Error() string {
	return fmt.Sprintf("the repository holds no commit named %q", clip(e.Rev))
}

func (e *Missing) Unwrap() error { return errNoRev }

// NoBase is two revisions, A and B as the caller named them, that have not exactly one merge base.
// Bases is how many they have: 0 when they share no commit.
type NoBase struct {
	A, B  string
	Bases int
}

func (e *NoBase) Error() string {
	if e.Bases == 0 {
		return fmt.Sprintf("%q and %q share no commit", clip(e.A), clip(e.B))
	}
	return fmt.Sprintf("%q and %q have %d merge bases, and no one is picked", clip(e.A), clip(e.B), e.Bases)
}

func (e *NoBase) Unwrap() error { return errNoBase }

// Exited is a run that ended with a code other than 0. Stderr is what git printed there, at most
// 4 KiB, which Error quotes.
type Exited struct {
	Code   int
	Stderr []byte
}

func (e *Exited) Error() string {
	// %q: git's own words reach a log or JSON escaped, never raw
	return fmt.Sprintf("git exited %d: %q", e.Code, bytes.TrimSpace(e.Stderr))
}

// Failed is git itself failing at what a method of Git asked of it: past the deadline or the cap,
// an exit the method does not expect, or output git does not print. What says what was being done;
// Err is the cause, which Failed unwraps to.
type Failed struct {
	What string
	Err  error
}

func (e *Failed) Error() string { return e.What + ": " + e.Err.Error() }

func (e *Failed) Unwrap() error { return e.Err }

// Reason is why a repository or a git is not ready for what was asked.
type Reason int

const (
	// TooOld is a git before 2.38, which lacks the formats gitrun reads.
	TooOld Reason = iota + 1
	// PartialClone is a git before 2.44 in a repository that names a promisor remote: such a git
	// fetches a missing object from it, and only 2.44 can be told not to.
	PartialClone
	// Shallow is a shallow clone, which may not hold a commit that was asked for.
	Shallow
	// BelowTop is a folder below the top of its repository.
	BelowTop
	// MergeInProgress is an index that holds a path at more than one stage.
	MergeInProgress
	// NoIdentity is a repository whose configuration names no one to commit as.
	NoIdentity
	// HookConfig is git 2.54 or later, for a Writes verb, in a repository whose configuration or
	// the account's names a hook of its own (hook.<name>.command or hook.<name>.event), which such
	// a git runs beside the hooks folder and no pin turns off.
	HookConfig
)

// NotReady is what must be set before git can do what was asked. Found is the version of git found,
// for TooOld, PartialClone and HookConfig; Missing is the configuration missing, for NoIdentity.
type NotReady struct {
	Reason  Reason
	Found   string
	Missing string
}

func (e *NotReady) Error() string {
	switch e.Reason {
	case TooOld:
		return fmt.Sprintf("git %q is older than 2.38, which gitrun's reads need", e.Found)
	case PartialClone:
		return fmt.Sprintf("the repository names a promisor remote, and git %q would fetch a missing object from it; git 2.44 or newer reads a partial clone without fetching", e.Found)
	case Shallow:
		return "the repository is a shallow clone, so a commit asked for may not be in it"
	case BelowTop:
		return "the folder is not the top of its git repository"
	case MergeInProgress:
		return "the index holds a merge in progress, so it has no one file at each path"
	case NoIdentity:
		return fmt.Sprintf("git config sets no %s, so there is no one to commit as", e.Missing)
	case HookConfig:
		return fmt.Sprintf("the configuration names a hook (hook.<name>.command or hook.<name>.event), which git %q runs and no setting of gitrun's turns off", e.Found)
	}
	return fmt.Sprintf("not ready, for reason %d", e.Reason)
}

// Fix is a line that makes the repository or the machine ready: what to install, or what to type.
func (e *NotReady) Fix() string {
	switch e.Reason {
	case TooOld:
		return "install git 2.38 or later"
	case PartialClone:
		return "install git 2.44 or later"
	case HookConfig:
		return `git config --get-regexp '^hook\.', and unset each command and event it lists`
	case Shallow:
		return "git fetch --unshallow"
	case BelowTop:
		return "run in the top folder of the repository, or run git init in this folder"
	case MergeInProgress:
		return "git merge --continue, or git merge --abort"
	case NoIdentity:
		return `git config --global user.name "Your Name" && git config --global user.email you@example.com`
	}
	return ""
}
