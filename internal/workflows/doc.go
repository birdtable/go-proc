// Package workflows holds CI's test workflow to what its scope job skips. A pull request's run
// skips every job but scope when the pull request changes only the changelog (CHANGELOG.md and
// .changes/), and skips the live rows when it touches none of service/, sandbox/, keep/ and awake/;
// its verdict passes both skips. So scope's diff step decides which jobs prove a change, and a path
// it does not print is a change no job tests.
//
// On Linux and macOS the tests take that step's script from .github/workflows/test.yml as it is, and
// run it as Actions runs a bash step, in a git repository made for each row, against a commit that
// makes that row's change: a change to the changelog alone skips the jobs, and a code file renamed
// into .changes/, or a file of service/ renamed out of it, runs them, as git's rename detection would
// otherwise print only the new name. go test ./... runs them on CI.
//
// Not held here, and held by review: what the jobs do when they run, and the verdict's reading of
// scope's outputs.
//
// It has no code of its own; its tests read the module's tree and run its test workflow's step.
package workflows
